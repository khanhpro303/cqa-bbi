package knowledge

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type retryTestIndex struct {
	*memIndex
	upserts, failUpsertAt, queries, queryFailures atomic.Int32
}

func (m *retryTestIndex) Upsert(ctx context.Context, docs []chatmemory.VectorDoc) error {
	if m.upserts.Add(1) == m.failUpsertAt.Load() {
		return errors.New("test vector write outage")
	}
	return m.memIndex.Upsert(ctx, docs)
}

func (m *retryTestIndex) Query(ctx context.Context, vector []float32, filter map[string]string, topK int) ([]chatmemory.VectorHit, error) {
	if m.queries.Add(1) <= m.queryFailures.Load() {
		return nil, errors.New("test vector read outage")
	}
	return m.memIndex.Query(ctx, vector, filter, topK)
}

func TestVectorIndexAutomaticallyRetriesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := retryTestTenant(t)
	index := &retryTestIndex{memIndex: &memIndex{docs: map[string]chatmemory.VectorDoc{}}}
	index.failUpsertAt.Store(2)
	svc := NewService(index, bowEmbed)
	var chunks []string
	for i := 0; i < 21; i++ {
		chunks = append(chunks, fmt.Sprintf("Mục %d quy định đổi trả.", i))
	}
	text := "Quy định đổi trả."
	doc, err := svc.CreateDocument(NewDocumentInput{TenantID: tenant, Title: "Đổi trả", Source: "text", TextContent: &text, Chunks: chunks})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, doc.ID, StatusFailed)
	read := func() models.KnowledgeDocument {
		t.Helper()
		var saved models.KnowledgeDocument
		if err := db.DB.First(&saved, "id = ?", doc.ID).Error; err != nil {
			t.Fatal(err)
		}
		return saved
	}
	retryAt := read().IndexRetryAt
	if retryAt == nil || time.Until(*retryAt) < 20*time.Second {
		t.Fatalf("first retry was not scheduled: %v", retryAt)
	}
	svc.retryDueIndexes(ctx)
	if index.upserts.Load() != 2 {
		t.Fatal("attempt ran before its due time")
	}
	awaitVectorLog(t, tenant, "knowledge.vector_index.error")
	makeRetryDue := func() {
		t.Helper()
		if err := db.DB.Model(doc).UpdateColumn("index_retry_at", time.Now().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
	}
	makeRetryDue()
	index.failUpsertAt.Store(3)
	NewService(index, bowEmbed).retryDueIndexes(ctx)
	second := read()
	if second.IndexRetryAt == nil || time.Until(*second.IndexRetryAt) < 45*time.Second || second.IndexRetryCount != 2 {
		t.Fatalf("second retry did not back off: status=%s next=%v count=%d", second.Status, second.IndexRetryAt, second.IndexRetryCount)
	}
	makeRetryDue()
	NewService(index, bowEmbed).retryDueIndexes(ctx)
	ready := read()
	if ready.Status != StatusReady || ready.IndexRetryAt != nil || ready.IndexRetryCount != 0 || index.upserts.Load() != 4 {
		t.Fatalf("retry did not resume only the unfinished batch: status=%s next=%v writes=%d", ready.Status, ready.IndexRetryAt, index.upserts.Load())
	}
	awaitVectorLog(t, tenant, "knowledge.vector_index.recovered")
	assertVectorLogCount(t, tenant, "knowledge.vector_index.error", 1)
}

func TestVectorQueryRetriesAndLogsFallbackMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := retryTestTenant(t)
	index := &retryTestIndex{memIndex: &memIndex{docs: map[string]chatmemory.VectorDoc{}}}
	var embeddings atomic.Int32
	svc := NewService(index, func(ctx context.Context, tenant, input string) ([]float32, error) {
		embeddings.Add(1)
		return bowEmbed(ctx, tenant, input)
	})
	doc, err := svc.CreateDocument(NewDocumentInput{TenantID: tenant, Title: "Bảo hành", Text: "Bảo hành 12 tháng."})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, doc.ID, StatusReady)
	// The query has no shared keyword with the passage, so the test requires a
	// successful vector read rather than a successful keyword fallback.
	index.queryFailures.Store(1)
	hits, err := svc.Search(ctx, tenant, "public", "mua rồi gửi lại", 3)
	if err != nil || len(hits) != 1 || hits[0].DocumentID != doc.ID || index.queries.Load() != 2 || embeddings.Load() != 2 {
		t.Fatalf("transient vector read was not retried with the same embedding: hits=%+v err=%v queries=%d embeddings=%d", hits, err, index.queries.Load(), embeddings.Load())
	}
	assertVectorLogCount(t, tenant, "knowledge.vector_search.error", 0)
	index.queryFailures.Store(100)
	for range 2 {
		hits, err := svc.Search(ctx, tenant, "public", "bảo hành", 3)
		if err != nil || len(hits) != 1 || hits[0].DocumentID != doc.ID {
			t.Fatalf("keyword fallback missing: hits=%+v err=%v", hits, err)
		}
	}
	awaitVectorLog(t, tenant, "knowledge.vector_search.error")
	index.queryFailures.Store(0)
	if _, err := NewService(index, bowEmbed).Search(ctx, tenant, "public", "mua rồi gửi lại", 3); err != nil {
		t.Fatal(err)
	}
	awaitVectorLog(t, tenant, "knowledge.vector_search.recovered")
	assertVectorLogCount(t, tenant, "knowledge.vector_search.error", 1)
}

func TestIndexRetryWorkerRecoversPendingJobsMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant := retryTestTenant(t)
	expired := time.Now().Add(-time.Minute)
	active := time.Now().Add(time.Minute)
	legacy := models.KnowledgeDocument{Status: StatusFailed, Error: "vector upsert: timeout"}
	interrupted := models.KnowledgeDocument{Status: StatusProcessing, IndexRetryAt: &expired}
	claimed := models.KnowledgeDocument{Status: StatusProcessing, IndexRetryAt: &active}
	for _, doc := range []*models.KnowledgeDocument{&legacy, &interrupted, &claimed} {
		doc.ID, doc.TenantID, doc.Title, doc.ChunkCount = pkg.NewUUID(), tenant, "Bảo hành", 1
		if err := db.DB.Create(doc).Error; err != nil {
			t.Fatal(err)
		}
		chunk := models.KnowledgeChunk{ID: pkg.NewUUID(), TenantID: tenant, DocumentID: doc.ID, Content: "Bảo hành 12 tháng."}
		if err := db.DB.Create(&chunk).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		NewService(&memIndex{docs: map[string]chatmemory.VectorDoc{}}, bowEmbed).RunIndexRetries(ctx)
	}()
	defer func() {
		cancel()
		<-finished
	}()
	waitStatus(t, legacy.ID, StatusReady)
	waitStatus(t, interrupted.ID, StatusReady)
	var saved models.KnowledgeDocument
	if err := db.DB.First(&saved, "id = ?", claimed.ID).Error; err != nil || saved.Status != StatusProcessing {
		t.Fatalf("worker took over an active retry: status=%s err=%v", saved.Status, err)
	}
}

func retryTestTenant(t *testing.T) string {
	t.Helper()
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		for _, model := range []interface{}{&models.KnowledgeChunk{}, &models.KnowledgeDocument{}, &models.ActivityLog{}} {
			if err := db.DB.Where("tenant_id = ?", tenant).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
	})
	return tenant
}

func awaitVectorLog(t *testing.T, tenant, action string) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var count int64
		if err := db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, action).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			return
		}
	}
	t.Fatalf("did not find activity %q", action)
}

func assertVectorLogCount(t *testing.T, tenant, action string, want int64) {
	t.Helper()
	var count int64
	if err := db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, action).Count(&count).Error; err != nil || count != want {
		t.Fatalf("activity %s count = %d, want %d, error = %v", action, count, want, err)
	}
}
