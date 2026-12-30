package chatmemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrSessionNotDeletable = errors.New("chat session is not in a deletable state")

func deletionKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func chatSubjectKey(tenantID, channelID, subjectType, subjectID string) string {
	return deletionKey(tenantID, channelID, subjectType, subjectID)
}

func profileRevision(tx *gorm.DB, tenantID string) (uint64, error) {
	var row models.ChatMemoryRevision
	err := tx.First(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	return row.Revision, err
}

// Lock the tenant revision before changing profiles. Summaries calculated
// using a pre-deletion snapshot must be recalculated before publishing.
func lockProfileRevision(tx *gorm.DB, tenantID string) (uint64, error) {
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&models.ChatMemoryRevision{TenantID: tenantID}).Error; err != nil {
		return 0, err
	}
	var row models.ChatMemoryRevision
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, "tenant_id = ?", tenantID).Error
	return row.Revision, err
}

func advanceProfileRevision(tx *gorm.DB, tenantID string) error {
	return tx.Model(&models.ChatMemoryRevision{}).Where("tenant_id = ?", tenantID).
		UpdateColumn("revision", gorm.Expr("revision + 1")).Error
}

// DeleteProfile removes one learned snapshot without removing source sessions.
func DeleteProfile(ctx context.Context, tenantID, profileID string) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockProfileRevision(tx, tenantID); err != nil {
			return err
		}
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, profileID).Delete(&models.ChatCustomerProfile{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return advanceProfileRevision(tx, tenantID)
	})
}

// DeleteClosedSession hard-deletes a terminal session and cleans up any
// published summary. The receipt preserves replay and transcript boundaries.
func DeleteClosedSession(ctx context.Context, tenantID, sessionID string, vectorConfigured bool) (auditID string, vectorPending bool, err error) {
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockProfileRevision(tx, tenantID); err != nil {
			return err
		}
		var sess models.ChatSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&sess, "tenant_id = ? AND id = ?", tenantID, sessionID).Error; err != nil {
			return err
		}
		switch sess.Status {
		case "summarized", "failed", "skipped":
		default:
			return ErrSessionNotDeletable
		}
		// A failed or skipped rerun can still carry a previously published summary.
		hadSummary := sess.Status == "summarized" || sess.SummarizedAt != nil || sess.Summary != ""

		receipt := models.ChatSessionDeletion{
			Key: deletionKey(tenantID, sess.ID), TenantID: tenantID,
		}
		if IsPersonal(sess) {
			receipt.SubjectKey = chatSubjectKey(tenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID)
			receipt.StartedAt, receipt.LastActivityAt, receipt.SessionCreatedAt = &sess.StartedAt, &sess.LastActivityAt, &sess.CreatedAt
		}
		if (vectorConfigured && hadSummary) || sess.VectorID != "" {
			// An upsert that timed out can exist even without indexed_at.
			receipt.VectorID = sess.ID
			receipt.LegacyVectorID = sess.VectorID
			if receipt.LegacyVectorID == sess.ID {
				receipt.LegacyVectorID = ""
			}
			next := time.Now()
			receipt.VectorRetryAt = &next
		}
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}

		if hadSummary {
			profiles := tx.Where("channel_id = ? AND subject_type = ? AND subject_id = ?", sess.ChannelID, sess.SubjectType, sess.SubjectID)
			if IsPersonal(sess) {
				profiles = personalCustomerScope(profiles, sess.CustomerCode, sess.CustomerCodes)
			}
			scope := tx.Where(profiles)
			if inheritsByCustomerCode(sess.SubjectType, sess.CustomerCode) {
				// A new group can inherit a profile from an earlier group with
				// this code. Older rows have no per-session provenance.
				scope = scope.Or("subject_type = 'group' AND customer_code = ?", strings.TrimSpace(sess.CustomerCode))
			}
			if err := tx.Where("tenant_id = ?", tenantID).
				Where(scope).Delete(&models.ChatCustomerProfile{}).Error; err != nil {
				return err
			}
			if err := advanceProfileRevision(tx, tenantID); err != nil {
				return err
			}
		}
		if err := detachCaseSummary(tx, sess); err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND id = ?", tenantID, sess.ID).Delete(&models.ChatSession{}).Error; err != nil {
			return err
		}
		auditID, vectorPending = receipt.Key, receipt.VectorRetryAt != nil
		return nil
	})
	return auditID, vectorPending, err
}

// Keep complaint workflow and staff notes. Remove the exact summary copy and
// unlink the removed session from case history.
func detachCaseSummary(tx *gorm.DB, sess models.ChatSession) error {
	cases := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND opened_session_id = ?", sess.TenantID, sess.ID)
	events := tx.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ? AND session_id = ?", sess.TenantID, sess.ID)
	summary := truncate(strings.TrimSpace(sess.Summary), 4000)
	if summary != "" {
		if err := cases.Session(&gorm.Session{}).Where("source = 'summary' AND BINARY detail = BINARY ?", summary).
			UpdateColumn("detail", "").Error; err != nil {
			return err
		}
		if err := events.Session(&gorm.Session{}).Where("actor = 'summary'").
			UpdateColumn("text", gorm.Expr("TRIM(REPLACE(text, ?, ''))", summary)).Error; err != nil {
			return err
		}
	}
	if err := cases.UpdateColumn("opened_session_id", "").Error; err != nil {
		return err
	}
	return events.UpdateColumn("session_id", "").Error
}

// Retrying the idempotent vector delete is independent of the original HTTP
// request. Failed entries get a later time so they cannot block the queue.
func (s *Service) deletePendingVectors(ctx context.Context) {
	if s.index == nil || db.DB == nil {
		return
	}
	now := time.Now()
	var pending []models.ChatSessionDeletion
	if err := db.DB.WithContext(ctx).Where("vector_retry_at <= ?", now).
		Order("vector_retry_at").Limit(vectorDeleteBatch).Find(&pending).Error; err != nil {
		log.Printf("[chat-memory] list pending vector deletes: %v", err)
		return
	}
	for _, row := range pending {
		if ctx.Err() != nil {
			return
		}
		q := db.DB.WithContext(ctx).Model(&models.ChatSessionDeletion{}).
			Where("deletion_key = ? AND vector_retry_at = ?", row.Key, row.VectorRetryAt)
		ids := []string{row.VectorID}
		if row.LegacyVectorID != "" {
			ids = append(ids, row.LegacyVectorID)
		}
		deleteCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := s.index.Delete(deleteCtx, ids)
		cancel()
		updates := map[string]interface{}{"vector_id": "", "legacy_vector_id": "", "vector_retry_at": nil}
		if err != nil {
			log.Printf("[chat-memory] pending vector delete %s in %s: %v", row.Key, s.index.Name(), err)
			updates = map[string]interface{}{"vector_retry_at": time.Now().Add(5 * time.Minute)}
		}
		if err := q.UpdateColumns(updates).Error; err != nil {
			log.Printf("[chat-memory] update pending vector delete %s: %v", row.Key, err)
		}
	}
}
