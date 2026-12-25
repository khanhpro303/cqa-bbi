package knowledge

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var (
	ErrManualTextRequired = errors.New("document has no text")
	ErrManualTextTooLong  = errors.New("document text is too long")
)

// ReadManualDocumentText returns the original text when available. Older
// documents only have searchable passages, with overlap at their boundaries.
func ReadManualDocumentText(ctx context.Context, doc *models.KnowledgeDocument) (string, error) {
	if doc.TextContent != nil {
		return *doc.TextContent, nil
	}
	var passages []string
	err := db.DB.WithContext(ctx).Model(&models.KnowledgeChunk{}).
		Where("tenant_id = ? AND document_id = ?", doc.TenantID, doc.ID).
		Order("position, id").Pluck("content", &passages).Error
	return joinManualPassages(passages), err
}

func joinManualPassages(passages []string) string {
	if len(passages) == 0 {
		return ""
	}
	var text strings.Builder
	text.WriteString(passages[0])
	for i := 1; i < len(passages); i++ {
		text.WriteString("\n\n")
		text.WriteString(WithoutOverlap(passages[i-1], passages[i]))
	}
	return text.String()
}

// WithoutOverlap is a passage of SplitChunks without the end of the one before
// it, which it may begin with.
func WithoutOverlap(before, passage string) string {
	overlap := strings.TrimSpace(tailRunes(before, ChunkOverlapChars))
	return strings.TrimPrefix(passage, overlap+"\n\n")
}

// ReplaceManualDocumentText saves the new text and search passages together.
// The caller holds the document index lock and verifies that it is editable.
func (s *Service) ReplaceManualDocumentText(ctx context.Context, doc *models.KnowledgeDocument, content string, enabled bool, updates map[string]interface{}) error {
	text := NormalizeText(content)
	if text == "" {
		return ErrManualTextRequired
	}
	if utf8.RuneCountInString(text) > MaxTextChars {
		return ErrManualTextTooLong
	}
	rows := chunkRows(doc, SplitChunks(text, ChunkTargetChars, ChunkOverlapChars))
	updates["text_content"] = content
	updates["size_bytes"] = len(content)
	updates["char_count"] = doc.CharCount
	updates["chunk_count"] = doc.ChunkCount
	updates["indexed_at"] = nil
	updates["index_retry_at"] = nil
	updates["index_retry_count"] = 0
	updates["status"] = StatusReady
	updates["error"] = ""
	updates["summary"] = ""
	// A newly saved document that is still queued should summarize the latest text.
	updates["summary_status"] = gorm.Expr("CASE WHEN summary_status = ? THEN ? ELSE '' END", summaryQueued, summaryQueued)
	updates["summary_error"] = ""
	updates["summary_attempted"] = false
	updates["summary_started_at"] = nil
	if enabled && s.HasVectorIndex() {
		updates["status"] = StatusProcessing
	}

	var oldIDs []string
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.KnowledgeDocument{}).
			Where("tenant_id = ? AND id = ? AND source = ? AND status <> ?", doc.TenantID, doc.ID, "text", StatusArchived).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		chunks := tx.Where("tenant_id = ? AND document_id = ?", doc.TenantID, doc.ID).Session(&gorm.Session{})
		if s.HasVectorIndex() {
			if err := chunks.Model(&models.KnowledgeChunk{}).Pluck("id", &oldIDs).Error; err != nil {
				return err
			}
		}
		if err := chunks.Delete(&models.KnowledgeChunk{}).Error; err != nil {
			return err
		}
		return tx.CreateInBatches(rows, 200).Error
	})
	if err != nil {
		return err
	}

	// Search checks the current SQL rows, so these IDs stop being results as
	// soon as the transaction commits, even if vector cleanup has to time out.
	if s.HasVectorIndex() && len(oldIDs) > 0 {
		go func(docID string) {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := s.deleteChunkVectors(cleanupCtx, oldIDs); err != nil {
				log.Printf("[knowledge] remove superseded vectors for %s: %v", docID, err)
			}
		}(doc.ID)
	}
	if enabled && s.HasVectorIndex() {
		s.IndexAsync(doc.ID)
	}
	return nil
}

func (s *Service) deleteChunkVectors(ctx context.Context, ids []string) error {
	if s.index == nil {
		return nil
	}
	// Astra's $in takes at most 100 values.
	for start := 0; start < len(ids); start += 100 {
		end := min(start+100, len(ids))
		if err := s.index.Delete(ctx, ids[start:end]); err != nil {
			return err
		}
	}
	return nil
}
