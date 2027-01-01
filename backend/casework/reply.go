package casework

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type ReplyInput struct {
	TenantID, ChannelID, ThreadType, ThreadID string
	SenderID, TurnID, Source                  string
	Text, OriginalMessageID, OriginalTurnID   string
	ExpectedCaseID                            string
	MessageIDs                                []string
	Attachments                               []models.WorkAttachmentSource
	// AssigneeCandidates are the people tagged in the reply, in message order.
	// Open work without a person in charge goes to the first verified staff.
	AssigneeCandidates []AssigneeCandidate
	At                 time.Time
	// Deadline is a due time stated in the reply, when the channel reads them.
	Deadline *RecordedDeadline
}

type ReplyResult struct {
	Work     models.CustomerCase
	Event    models.CustomerCaseEvent
	Repeated bool
	Matched  bool
	Open     bool
	Updated  bool
}

// RecordReply links a native Zalo reply to the exact internal work created by
// the original message. It is independent of short-lived handover state.
func RecordReply(ctx context.Context, input ReplyInput) (ReplyResult, error) {
	input = normalizeReplyInput(input)
	if err := validateReplyInput(input); err != nil {
		return ReplyResult{}, err
	}
	unlock, err := lock(ctx, input.TenantID+"\x00"+input.ChannelID+"\x00"+input.ThreadType+"\x00"+input.ThreadID)
	if err != nil {
		return ReplyResult{}, err
	}
	defer unlock()

	var result ReplyResult
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Staff are resolved before the work row is locked: the channel row
		// is always locked before work rows, as in the assignee mapping update.
		assignee, err := firstVerifiedAssignee(tx, Input{TenantID: input.TenantID, ChannelID: input.ChannelID, Source: input.Source},
			input.AssigneeCandidates)
		if err != nil {
			return err
		}
		work, found, err := linkedReplyWork(tx, input)
		if err != nil {
			return err
		}
		if !found {
			work, found, err = legacyReplyWork(tx, input)
			if err != nil {
				return err
			}
			if !found {
				if input.ExpectedCaseID != "" {
					return ErrUpdateTargetUnavailable
				}
				return nil
			}
			if err := saveMessageLinks(tx, work, []string{input.OriginalMessageID}, input.At); err != nil {
				return err
			}
		}
		result.Open = work.Status == "open" || work.Status == "in_progress"
		if input.ExpectedCaseID != "" && (work.ID != input.ExpectedCaseID || !result.Open) {
			return ErrUpdateTargetUnavailable
		}
		result.Work, result.Matched = work, true
		if err := saveMessageLinks(tx, work, input.MessageIDs, input.At); err != nil {
			return err
		}
		if !result.Open {
			return nil
		}

		var event models.CustomerCaseEvent
		err = tx.Where("tenant_id = ? AND turn_id = ?", input.TenantID, normalizedReplyTurn(input)).First(&event).Error
		if err == nil {
			if event.CaseID != work.ID {
				return errors.New("reply turn is already linked to another internal work item")
			}
			result.Event, result.Repeated = event, true
			return saveWorkAttachments(tx, work, input.Attachments, input.At)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		updatedAt := input.At
		if updatedAt.Before(work.UpdatedAt) {
			updatedAt = work.UpdatedAt
		}
		if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", input.TenantID, work.ID).
			Update("updated_at", updatedAt).Error; err != nil {
			return err
		}
		eventInput := Input{
			TenantID: input.TenantID, SenderID: input.SenderID, TurnID: normalizedReplyTurn(input), Source: input.Source,
			Detail: input.Text, At: input.At,
		}
		if unassigned(work) && !assignee.empty() {
			if err := setAssignee(tx, &work, assignee, input.Source, "", input.At); err != nil {
				return err
			}
		}
		result.Event, err = addEvent(tx, work, eventInput, "followup")
		if err != nil {
			return err
		}
		if err := saveWorkAttachments(tx, work, input.Attachments, input.At); err != nil {
			return err
		}
		if err := followupDeadline(tx, work, input.Deadline, input.Source, input.At); err != nil {
			return err
		}
		result.Updated = true
		return tx.Where("tenant_id = ? AND id = ?", input.TenantID, work.ID).First(&result.Work).Error
	})
	if err != nil {
		return ReplyResult{}, err
	}
	return result, nil
}

// FindReplyTarget checks the original message within the native reply's conversation.
func FindReplyTarget(ctx context.Context, input ReplyInput) (models.CustomerCase, error) {
	input = normalizeReplyInput(input)
	if err := validateReplyInput(input); err != nil {
		return models.CustomerCase{}, err
	}
	var work models.CustomerCase
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		match, found, err := linkedReplyWork(tx, input)
		if err == nil && !found {
			match, _, err = legacyReplyWork(tx, input)
		}
		work = match
		return err
	})
	return work, err
}

func normalizeReplyInput(input ReplyInput) ReplyInput {
	input.TenantID = strings.TrimSpace(input.TenantID)
	input.ChannelID = strings.TrimSpace(input.ChannelID)
	input.ThreadType = strings.TrimSpace(input.ThreadType)
	input.ThreadID = strings.TrimSpace(input.ThreadID)
	input.SenderID = strings.TrimSpace(input.SenderID)
	input.TurnID = strings.TrimSpace(input.TurnID)
	input.Source = strings.TrimSpace(input.Source)
	input.Text = clip(strings.TrimSpace(input.Text), 6000)
	input.OriginalMessageID = strings.TrimSpace(input.OriginalMessageID)
	input.OriginalTurnID = strings.TrimSpace(input.OriginalTurnID)
	if input.OriginalTurnID == "" {
		input.OriginalTurnID = input.OriginalMessageID
	}
	if len(input.MessageIDs) == 0 && input.Source != "zalo_oa" {
		input.MessageIDs = []string{input.TurnID}
	}
	input.MessageIDs = normalizeMessageIDs(input.MessageIDs)
	input.Attachments = NormalizeAttachments(input.Attachments)
	input.AssigneeCandidates = assigneeCandidates("", "", input.AssigneeCandidates, maxAssigneeCandidates)
	if input.At.IsZero() {
		input.At = time.Now()
	}
	if input.Text == "" && len(input.Attachments) > 0 {
		input.Text = "Khách gửi ảnh hoặc tệp đính kèm."
	}
	return input
}

func validateReplyInput(input ReplyInput) error {
	if db.DB == nil {
		return errors.New("database is unavailable")
	}
	if input.TenantID == "" || input.ChannelID == "" || input.ThreadID == "" || input.SenderID == "" ||
		input.TurnID == "" || input.Text == "" || !validMessageID(input.OriginalMessageID) {
		return errors.New("internal work reply needs tenant, channel, conversation, sender, turn, text and original message")
	}
	if input.ThreadType != "user" && input.ThreadType != "group" {
		return errors.New("internal work reply has an invalid conversation type")
	}
	if !allowedSources[input.Source] {
		return errors.New("internal work reply has an invalid source")
	}
	return nil
}

func normalizedReplyTurn(input ReplyInput) string {
	return normalizeTurnID(strings.Join([]string{
		input.TenantID, input.ChannelID, input.ThreadType, input.ThreadID, input.SenderID, input.TurnID,
	}, "\x00"))
}

func linkedReplyWork(tx *gorm.DB, input ReplyInput) (models.CustomerCase, bool, error) {
	var link models.InternalWorkMessageLink
	id := messageLinkID(input.TenantID, input.ChannelID, input.ThreadType, input.ThreadID, input.OriginalMessageID)
	err := tx.Where("id = ?", id).First(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.CustomerCase{}, false, nil
	}
	if err != nil {
		return models.CustomerCase{}, false, err
	}
	if !sameMessageScope(link, input.TenantID, input.ChannelID, input.ThreadType, input.ThreadID, input.OriginalMessageID) {
		return models.CustomerCase{}, false, errors.New("internal work message digest collision")
	}
	var work models.CustomerCase
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
		"tenant_id = ? AND id = ? AND case_kind = ?", input.TenantID, link.CaseID, Kind).First(&work).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if deleteErr := tx.Where("id = ?", link.ID).Delete(&models.InternalWorkMessageLink{}).Error; deleteErr != nil {
			return models.CustomerCase{}, false, deleteErr
		}
		return models.CustomerCase{}, false, nil
	}
	if err != nil {
		return models.CustomerCase{}, false, err
	}
	if work.ChannelID != input.ChannelID || work.SubjectType != input.ThreadType || work.SubjectID != input.ThreadID {
		return models.CustomerCase{}, false, errors.New("internal work message link escaped its conversation scope")
	}
	return work, true, nil
}

type legacyReplyRow struct {
	CaseID, ChannelID, SubjectType, SubjectID, TurnID string
}

func legacyReplyWork(tx *gorm.DB, input ReplyInput) (models.CustomerCase, bool, error) {
	var senders []string
	err := tx.Table("customer_case_events AS events").
		Distinct("events.zalo_user_id").
		Joins("JOIN customer_cases AS cases ON cases.id = events.case_id AND cases.tenant_id = events.tenant_id").
		Where("events.tenant_id = ? AND cases.case_kind = ? AND cases.channel_id = ? AND cases.subject_type = ? AND cases.subject_id = ?",
			input.TenantID, Kind, input.ChannelID, input.ThreadType, input.ThreadID).
		Where("events.zalo_user_id <> ''").Pluck("events.zalo_user_id", &senders).Error
	if err != nil {
		return models.CustomerCase{}, false, err
	}
	turnIDs := make([]string, 0, len(senders))
	for _, sender := range senders {
		turnIDs = append(turnIDs, legacyReplyTurn(input, sender))
	}
	var rows []legacyReplyRow
	const batchSize = 200
	for start := 0; start < len(turnIDs); start += batchSize {
		end := min(start+batchSize, len(turnIDs))
		var batch []legacyReplyRow
		err = tx.Table("customer_case_events AS events").
			Select("events.case_id, cases.channel_id, cases.subject_type, cases.subject_id, events.turn_id").
			Joins("JOIN customer_cases AS cases ON cases.id = events.case_id AND cases.tenant_id = events.tenant_id").
			Where("events.tenant_id = ? AND cases.case_kind = ? AND events.turn_id IN ?", input.TenantID, Kind, turnIDs[start:end]).
			Find(&batch).Error
		if err != nil {
			return models.CustomerCase{}, false, err
		}
		rows = append(rows, batch...)
	}
	caseID, err := matchLegacyReplyRows(input, rows, turnIDs)
	if err != nil {
		return models.CustomerCase{}, false, err
	}
	if caseID == "" {
		return models.CustomerCase{}, false, nil
	}
	var work models.CustomerCase
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
		"tenant_id = ? AND id = ? AND case_kind = ?", input.TenantID, caseID, Kind).First(&work).Error
	return work, err == nil, err
}

func matchLegacyReplyRows(input ReplyInput, rows []legacyReplyRow, validTurnIDs []string) (string, error) {
	valid := make(map[string]bool, len(validTurnIDs))
	for _, turnID := range validTurnIDs {
		valid[turnID] = true
	}
	caseID := ""
	for _, row := range rows {
		if row.ChannelID != input.ChannelID || row.SubjectType != input.ThreadType || row.SubjectID != input.ThreadID || !valid[row.TurnID] {
			continue
		}
		if caseID != "" && caseID != row.CaseID {
			return "", errors.New("original message is linked to multiple internal work items")
		}
		caseID = row.CaseID
	}
	return caseID, nil
}

func legacyReplyTurn(input ReplyInput, senderID string) string {
	return normalizeTurnID(strings.Join([]string{
		input.TenantID, input.ChannelID, input.ThreadType, input.ThreadID, senderID, input.OriginalTurnID,
	}, "\x00"))
}

// LegacyMessageTurnID derives the saved work turn key for a single archived
// provider message. It lets old work events be linked without guessing by text.
func LegacyMessageTurnID(work models.CustomerCase, senderID, messageID string, zaloOA bool) string {
	if zaloOA {
		messageID = ZaloOAMessageTurnID(work.ChannelID, messageID)
	}
	return legacyReplyTurn(ReplyInput{
		TenantID: work.TenantID, ChannelID: work.ChannelID, ThreadType: work.SubjectType,
		ThreadID: work.SubjectID, OriginalTurnID: messageID,
	}, senderID)
}

// ZaloOAMessageTurnID is the webhook turn key for a message with a provider ID.
func ZaloOAMessageTurnID(channelID, messageID string) string {
	sum := sha256.Sum256([]byte(channelID + ":" + messageID))
	return "m" + hex.EncodeToString(sum[:])[:35]
}

func saveMessageLinks(tx *gorm.DB, work models.CustomerCase, messageIDs []string, at time.Time) error {
	for _, messageID := range normalizeMessageIDs(messageIDs) {
		link := models.InternalWorkMessageLink{
			ID:       messageLinkID(work.TenantID, work.ChannelID, work.SubjectType, work.SubjectID, messageID),
			TenantID: work.TenantID, CaseID: work.ID, ChannelID: work.ChannelID,
			ThreadType: work.SubjectType, ThreadID: work.SubjectID, MessageID: messageID, CreatedAt: at,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&link).Error; err != nil {
			return err
		}
		var stored models.InternalWorkMessageLink
		if err := tx.Where("id = ?", link.ID).First(&stored).Error; err != nil {
			return err
		}
		if stored.CaseID != work.ID || !sameMessageScope(stored, work.TenantID, work.ChannelID, work.SubjectType, work.SubjectID, messageID) {
			return fmt.Errorf("Zalo message %q is already linked to another internal work item", messageID)
		}
	}
	return nil
}

func normalizeMessageIDs(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if !validMessageID(value) || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func validMessageID(value string) bool {
	return value != "" && len(value) <= 255 && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '<' || r == '>'
	}) < 0
}

func messageLinkID(tenantID, channelID, threadType, threadID, messageID string) string {
	hash := sha256.New()
	var size [4]byte
	for _, value := range []string{tenantID, channelID, threadType, threadID, messageID} {
		binary.BigEndian.PutUint32(size[:], uint32(len(value)))
		_, _ = hash.Write(size[:])
		_, _ = hash.Write([]byte(value))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func sameMessageScope(link models.InternalWorkMessageLink, tenantID, channelID, threadType, threadID, messageID string) bool {
	return link.TenantID == tenantID && link.ChannelID == channelID && link.ThreadType == threadType &&
		link.ThreadID == threadID && link.MessageID == messageID
}
