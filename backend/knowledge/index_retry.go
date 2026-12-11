package knowledge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	indexRetryInterval = 15 * time.Second
	indexRetryBatch    = 16
	indexingTimeout    = 30 * time.Minute
)

// RunIndexRetries resumes failed indexing from MySQL, including jobs queued by
// a previous process. Already indexed chunks are reused by indexDocument.
func (s *Service) RunIndexRetries(ctx context.Context) {
	if !s.HasVectorIndex() || s.embed == nil {
		return
	}
	// Older rows lack a retry timestamp. Only adopt errors known to have
	// occurred after the source text was saved, when generating the vectors.
	if err := db.DB.WithContext(ctx).Model(&models.KnowledgeDocument{}).
		Where("status = ? AND chunk_count > 0 AND index_retry_at IS NULL", StatusFailed).
		Where("(error LIKE ? OR error LIKE ?)", "vector upsert:%", "embed chunk %:%").
		UpdateColumn("index_retry_at", time.Now()).Error; err != nil && ctx.Err() == nil {
		log.Printf("[knowledge] queue previous vector indexing failures: %v", err)
	}
	ticker := time.NewTicker(indexRetryInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.retryDueIndexes(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) retryDueIndexes(ctx context.Context) {
	var ids []string
	if err := db.DB.WithContext(ctx).Model(&models.KnowledgeDocument{}).
		Where("status IN ? AND enabled = ? AND chunk_count > 0 AND index_retry_at <= ?", []string{StatusFailed, StatusProcessing}, true, time.Now()).
		Order("index_retry_at, id").Limit(indexRetryBatch).Pluck("id", &ids).Error; err != nil {
		if ctx.Err() == nil {
			log.Printf("[knowledge] read queued index retries: %v", err)
		}
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if err := s.indexDocument(ctx, id, true); err != nil && ctx.Err() == nil {
			log.Printf("[knowledge] retry indexing document %s: %v", id, err)
		}
	}
}

func indexingDocument(database *gorm.DB, doc *models.KnowledgeDocument) *gorm.DB {
	q := database.Model(&models.KnowledgeDocument{}).Where("id = ? AND status = ? AND enabled = ?", doc.ID, StatusProcessing, true)
	if doc.IndexRetryAt == nil {
		return q.Where("index_retry_at IS NULL")
	}
	return q.Where("index_retry_at = ?", doc.IndexRetryAt)
}

func scheduleIndexRetry(doc *models.KnowledgeDocument, stage string, cause error) error {
	delay := min(30*time.Second<<min(doc.IndexRetryCount, 5), 15*time.Minute)
	// The provider may have used the indexing deadline. Keep retry state even
	// after the original operation timed out or a worker was asked to stop.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := indexingDocument(db.DB.WithContext(ctx), doc).
		Updates(map[string]interface{}{
			"status": StatusFailed, "error": truncateRunes(cause.Error(), 1000),
			"index_retry_at": time.Now().Add(delay), "index_retry_count": doc.IndexRetryCount + 1,
		})
	if result.Error != nil {
		return errors.Join(cause, fmt.Errorf("save next indexing retry: %w", result.Error))
	}
	if result.RowsAffected > 0 && doc.IndexRetryCount == 0 {
		recordVectorActivity(doc.TenantID, doc.ID, "knowledge.vector_index.error",
			fmt.Sprintf("Tự thử lại sau khoảng %s: %s", delay, doc.Title), stage)
	}
	return cause
}

// A read gets one retry inside its existing vector budget. The caller keeps a
// separate budget for MySQL so a slow vector store cannot block the fallback.
func retryVectorRead(ctx context.Context, read func(context.Context) ([]chatmemory.VectorHit, error)) ([]chatmemory.VectorHit, error) {
	timeout := 5 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline)/2)
	}
	attempt, cancel := context.WithTimeout(ctx, timeout)
	hits, err := read(attempt)
	cancel()
	if err == nil || ctx.Err() != nil {
		return hits, err
	}
	timer := time.NewTimer(150 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return read(ctx)
	}
}

type vectorSearchActivity struct {
	mu          sync.Mutex
	observed    bool
	logged      bool
	initialized bool
	writing     bool
}

func (s *Service) recordVectorSearchState(tenantID string, failed bool) {
	if tenantID == "" {
		return
	}
	entry, exists := s.vectorSearchFallback.Load(tenantID)
	if !exists {
		entry, _ = s.vectorSearchFallback.LoadOrStore(tenantID, &vectorSearchActivity{})
	}
	state := entry.(*vectorSearchActivity)
	state.mu.Lock()
	defer state.mu.Unlock()
	state.observed = failed
	if !state.writing && (!state.initialized || state.logged != failed) {
		state.writing = true
		go state.write(tenantID, failed)
	}
}

// Audit writes run outside the search of the current turn. They are ordered
// per tenant, and a failed INSERT leaves the transition pending for a later turn.
func (state *vectorSearchActivity) write(tenantID string, failed bool) {
	state.mu.Lock()
	if !state.initialized {
		state.mu.Unlock()
		previous, ok := lastVectorSearchFailure(tenantID)
		state.mu.Lock()
		if !ok {
			state.writing = false
			state.mu.Unlock()
			return
		}
		state.initialized = true
		state.logged = previous
	}
	for {
		if failed == state.logged {
			failed = state.observed
			if failed == state.logged {
				state.writing = false
				state.mu.Unlock()
				return
			}
		}
		state.mu.Unlock()
		var saved bool
		if failed {
			saved = recordVectorActivity(tenantID, "", "knowledge.vector_search.error",
				"Đang tra tài liệu bằng từ khóa MySQL. Bot sẽ thử lại kho vector ở lượt sau.", "Tra cứu vector thất bại sau khi thử lại")
		} else {
			saved = recordVectorActivity(tenantID, "", "knowledge.vector_search.recovered", "Đã kết nối lại để tra cứu tài liệu bằng vector.", "")
		}
		state.mu.Lock()
		if !saved {
			state.writing = false
			state.mu.Unlock()
			return
		}
		state.logged = failed
		failed = state.observed
	}
}

func lastVectorSearchFailure(tenantID string) (bool, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var actions []string
	if err := db.DB.WithContext(ctx).Model(&models.ActivityLog{}).
		Where("tenant_id = ? AND action IN ?", tenantID, []string{"knowledge.vector_search.error", "knowledge.vector_search.recovered"}).
		Order("created_at DESC, id DESC").Limit(1).Pluck("action", &actions).Error; err != nil {
		log.Printf("[knowledge] read last vector search activity for tenant %s: %v", tenantID, err)
		return false, false
	}
	return len(actions) > 0 && actions[0] == "knowledge.vector_search.error", true
}

func recordVectorActivity(tenantID, docID, action, detail, summary string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	entry := models.ActivityLog{
		ID: pkg.NewUUID(), TenantID: tenantID, UserEmail: "system", Action: action,
		ResourceType: "knowledge_vector", ResourceID: docID, Detail: detail, ErrorMessage: summary, CreatedAt: time.Now(),
	}
	if err := db.DB.WithContext(ctx).Create(&entry).Error; err != nil {
		log.Printf("[knowledge] write system activity %s for tenant %s: %v", action, tenantID, err)
		return false
	}
	return true
}
