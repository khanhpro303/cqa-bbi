// Package casework persists internal work handed to staff by Zalo bots.
// It shares the customer case workflow without exposing work to complaint
// matching, customer prompts, or complaint reports.
package casework

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const Kind = "internal_work"

// RecentOpenLimit bounds open-work matching when only recent items are needed.
const RecentOpenLimit = 8

var allowedSources = map[string]bool{
	"internbot": true, "personal_zalo": true, "zalo_oa": true,
}

type Input struct {
	TenantID, ChannelID, ThreadType, ThreadID  string
	SenderID, TurnID, Source, Ref, ExistingID  string
	Title, Detail, Evidence                    string
	AssigneeName, AssigneeZaloID, ReporterName string
	At                                         time.Time
	Attachments                                []models.WorkAttachmentSource
	MessageIDs                                 []string
}

func FindOpen(ctx context.Context, tenantID, channelID, threadType, threadID string) ([]models.CustomerCase, error) {
	if db.DB == nil || tenantID == "" || channelID == "" || threadID == "" {
		return nil, nil
	}
	var rows []models.CustomerCase
	query := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND case_kind = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND status IN ?",
			tenantID, Kind, channelID, threadType, threadID, []string{"open", "in_progress"}).
		Order("updated_at DESC, id DESC")
	if threadType != "group" {
		query = query.Limit(RecentOpenLimit)
	}
	err := query.Find(&rows).Error
	return rows, err
}

func Save(ctx context.Context, input Input) (models.CustomerCase, error) {
	input = normalize(input)
	if err := validate(input); err != nil {
		return models.CustomerCase{}, err
	}
	unlock, err := lock(ctx, input.TenantID+"\x00"+input.ChannelID+"\x00"+input.ThreadType+"\x00"+input.ThreadID)
	if err != nil {
		return models.CustomerCase{}, err
	}
	defer unlock()

	var saved models.CustomerCase
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if input.TurnID != "" {
			var event models.CustomerCaseEvent
			err := tx.Model(&models.CustomerCaseEvent{}).Select("customer_case_events.case_id").
				Joins("JOIN customer_cases ON customer_cases.id = customer_case_events.case_id").
				Where("customer_case_events.tenant_id = ? AND customer_case_events.turn_id = ? AND customer_cases.case_kind = ?",
					input.TenantID, input.TurnID, Kind).
				Where("customer_cases.channel_id = ? AND customer_cases.subject_type = ? AND customer_cases.subject_id = ?",
					input.ChannelID, input.ThreadType, input.ThreadID).
				Order("customer_case_events.created_at DESC").First(&event).Error
			if err == nil {
				if err := tx.Where("tenant_id = ? AND id = ?", input.TenantID, event.CaseID).First(&saved).Error; err != nil {
					return err
				}
				if err := saveMessageLinks(tx, saved, input.MessageIDs, input.At); err != nil {
					return err
				}
				return saveWorkAttachments(tx, saved, input.Attachments, input.At)
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		assignee, err := linkedAssignee(tx, input)
		if err != nil {
			return err
		}

		query := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND case_kind = ? AND channel_id = ? AND subject_type = ? AND subject_id = ?",
			input.TenantID, Kind, input.ChannelID, input.ThreadType, input.ThreadID)
		var current models.CustomerCase
		var findErr error
		if input.ExistingID != "" {
			findErr = query.Where("id = ?", input.ExistingID).First(&current).Error
		} else if input.Ref != "" {
			findErr = query.Where("work_ref = ?", input.Ref).First(&current).Error
		} else {
			findErr = gorm.ErrRecordNotFound
		}
		if findErr == nil {
			if err := saveMessageLinks(tx, current, input.MessageIDs, input.At); err != nil {
				return err
			}
			if current.Status == "resolved" || current.Status == "cancelled" {
				saved = current
				return nil
			}
			updates := map[string]any{"updated_at": input.At}
			if input.At.Before(current.UpdatedAt) {
				updates["updated_at"] = current.UpdatedAt
			}
			if input.Title != "" {
				updates["title"] = input.Title
			}
			if input.Detail != "" {
				updates["detail"] = input.Detail
			}
			if input.Evidence != "" {
				updates["evidence"] = input.Evidence
			}
			if err := tx.Model(&current).Updates(updates).Error; err != nil {
				return err
			}
			if err := addEvent(tx, current, input, "followup"); err != nil {
				return err
			}
			if err := saveWorkAttachments(tx, current, input.Attachments, input.At); err != nil {
				return err
			}
			return tx.Where("id = ?", current.ID).First(&saved).Error
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) || input.ExistingID != "" {
			return findErr
		}
		current = models.CustomerCase{
			ID: pkg.NewUUID(), TenantID: input.TenantID, ChannelID: input.ChannelID,
			CaseKind: Kind, WorkRef: input.Ref, WorkSource: input.Source,
			SubjectType: input.ThreadType, SubjectID: input.ThreadID, ZaloUserID: input.SenderID,
			ReporterName: input.ReporterName, Type: "staff_request", Severity: "medium",
			Title: input.Title, Detail: input.Detail, Evidence: input.Evidence, Images: "[]",
			Status: "open", Source: "bot", AssigneeID: assignee.userID, AssigneeWhitelistID: assignee.whitelistID, AssigneeName: assignee.name, AssigneeZaloID: assignee.zaloID,
			CreatedAt: input.At, UpdatedAt: input.At,
		}
		if input.ThreadType == "group" {
			current.ZaloGroupID = input.ThreadID
		}
		if err := tx.Create(&current).Error; err != nil {
			return err
		}
		saved = current
		if err := saveMessageLinks(tx, current, input.MessageIDs, input.At); err != nil {
			return err
		}
		if err := saveWorkAttachments(tx, current, input.Attachments, input.At); err != nil {
			return err
		}
		return addEvent(tx, current, input, "opened")
	})
	return saved, err
}

func normalize(input Input) Input {
	input.TenantID = strings.TrimSpace(input.TenantID)
	input.ChannelID = strings.TrimSpace(input.ChannelID)
	input.ThreadType = strings.TrimSpace(input.ThreadType)
	input.ThreadID = strings.TrimSpace(input.ThreadID)
	input.SenderID = strings.TrimSpace(input.SenderID)
	input.Source = strings.TrimSpace(input.Source)
	if turn := strings.TrimSpace(input.TurnID); turn != "" {
		if len(input.MessageIDs) == 0 && input.Source != "zalo_oa" {
			input.MessageIDs = []string{turn}
		}
		input.TurnID = normalizeTurnID(strings.Join([]string{
			input.TenantID, input.ChannelID, input.ThreadType, input.ThreadID, input.SenderID, turn,
		}, "\x00"))
	}
	input.Ref = clip(strings.TrimSpace(input.Ref), 64)
	if input.Ref == "" && input.TurnID != "" {
		input.Ref = input.TurnID[:12]
	}
	input.ExistingID = strings.TrimSpace(input.ExistingID)
	input.Title = clip(strings.Join(strings.Fields(input.Title), " "), 250)
	input.Detail = clip(strings.TrimSpace(input.Detail), 4000)
	input.Evidence = clip(strings.TrimSpace(input.Evidence), 1000)
	input.ReporterName = clip(strings.TrimSpace(input.ReporterName), 250)
	input.AssigneeZaloID = clip(strings.TrimSpace(input.AssigneeZaloID), 128)
	input.AssigneeName = clip(strings.TrimSpace(input.AssigneeName), 250)
	input.MessageIDs = normalizeMessageIDs(input.MessageIDs)
	if input.At.IsZero() {
		input.At = time.Now()
	}
	if input.Title == "" {
		input.Title = clip(strings.Join(strings.Fields(input.Detail), " "), 250)
	}
	return input
}

func validate(input Input) error {
	if db.DB == nil {
		return errors.New("database is unavailable")
	}
	if input.TenantID == "" || input.ChannelID == "" || input.ThreadID == "" || input.TurnID == "" || input.Title == "" {
		return errors.New("internal work needs tenant, channel, conversation, turn and title")
	}
	if input.ThreadType != "user" && input.ThreadType != "group" {
		return errors.New("internal work has an invalid conversation type")
	}
	if !allowedSources[input.Source] {
		return errors.New("internal work has an invalid source")
	}
	return nil
}

func formatWorkEventText(kind, title, detail string) string {
	title = strings.TrimSpace(title)
	detail = strings.TrimSpace(detail)
	if kind == "opened" {
		if title != "" {
			return title
		}
		return detail
	}
	if detail == "" {
		return title
	}
	if title == "" || title == detail || strings.HasPrefix(detail, title) {
		return detail
	}
	return title + "\n" + detail
}

func addEvent(tx *gorm.DB, work models.CustomerCase, input Input, kind string) error {
	text := formatWorkEventText(kind, input.Title, input.Detail)
	return tx.Create(&models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: kind,
		Actor: "bot", ActorName: input.Source, ZaloUserID: input.SenderID,
		TurnID: input.TurnID, Text: clip(text, 6000),
		Images: "[]", CreatedAt: input.At,
	}).Error
}

func clip(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

func normalizeTurnID(value string) string {
	value = strings.TrimSpace(value)
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:36]
}

const lockWait = 10 * time.Second

var localLocks sync.Map

func lock(ctx context.Context, key string) (func(), error) {
	if db.DB.Dialector.Name() != "mysql" {
		entry, _ := localLocks.LoadOrStore(key, make(chan struct{}, 1))
		ch := entry.(chan struct{})
		select {
		case ch <- struct{}{}:
			return func() { <-ch }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	sqlDB, err := db.DB.DB()
	if err != nil {
		return nil, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(key))
	name := "cqa_work_" + hex.EncodeToString(sum[:])[:40]
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", name, int(lockWait.Seconds())).Scan(&got); err != nil || !got.Valid || got.Int64 != 1 {
		conn.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("timed out waiting for another update to the same work queue")
	}
	return func() {
		bg, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(bg, "SELECT RELEASE_LOCK(?)", name); err != nil {
			log.Printf("[casework] release lock: %v", err)
		}
		conn.Close()
	}, nil
}
