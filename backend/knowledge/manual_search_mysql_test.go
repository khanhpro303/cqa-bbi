package knowledge

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

type manualFallbackTestIndex struct {
	*memIndex
	failUpsert, delayUpsert, failQuery, stallQuery, failDelete atomic.Bool
}

func (m *manualFallbackTestIndex) Upsert(ctx context.Context, docs []chatmemory.VectorDoc) error {
	if m.failUpsert.Load() {
		return errors.New("vector writes unavailable")
	}
	if m.delayUpsert.Load() {
		return nil // Accepted by the store, with the new vectors still invisible to Query.
	}
	return m.memIndex.Upsert(ctx, docs)
}

func (m *manualFallbackTestIndex) Query(ctx context.Context, vec []float32, filter map[string]string, topK int) ([]chatmemory.VectorHit, error) {
	if m.stallQuery.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if m.failQuery.Load() {
		return nil, errors.New("vector searches unavailable")
	}
	return m.memIndex.Query(ctx, vec, filter, topK)
}

func (m *manualFallbackTestIndex) Delete(ctx context.Context, ids []string) error {
	if m.failDelete.Load() {
		return errors.New("vector deletes unavailable")
	}
	return m.memIndex.Delete(ctx, ids)
}

func TestEditedManualTextSearchFallbackMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	index := &manualFallbackTestIndex{memIndex: &memIndex{docs: map[string]chatmemory.VectorDoc{}}}
	svc := NewService(index, bowEmbed)
	oldText := "Quy định xevanchuyencu."
	newText := "Quy định taubaymoi."
	tags := []string{"vận chuyển"}
	doc, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Title: "Vận chuyển", Source: "text", Text: oldText, Audience: AudienceInternal, Tags: tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Title: "Thanh toán", Source: "upload", Text: "Quy định thanhtoannganphieu.", Tags: tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeChunk{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeDocument{})
	})
	waitStatus(t, doc.ID, StatusReady)
	waitStatus(t, other.ID, StatusReady)
	assertNewText := func(ctx context.Context) {
		t.Helper()
		hits, err := svc.SearchTagged(ctx, tenant, "private", "taubaymoi", 2, tags)
		if err != nil || len(hits) == 0 || hits[0].DocumentID != doc.ID || hits[0].Content != newText {
			t.Fatalf("new text unavailable: hits=%+v, error=%v", hits, err)
		}
		for _, hit := range hits[1:] {
			if hit.DocumentID == doc.ID {
				t.Fatalf("unexpected extra version of edited text: %+v", hit)
			}
		}
	}
	assertHidden := func(tenant, agent, query string, tags []string) {
		t.Helper()
		hits, err := svc.SearchTagged(ctx, tenant, agent, query, 5, tags)
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range hits {
			if hit.DocumentID == doc.ID {
				t.Fatalf("unexpected hit for %q: %+v", query, hit)
			}
		}
	}
	lock := func() func() {
		t.Helper()
		lockCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		release, ok := LockDocumentIndex(lockCtx, tenant, doc.ID, true)
		if !ok {
			t.Fatal("could not lock the document")
		}
		return release
	}

	index.failUpsert.Store(true)
	index.failDelete.Store(true)
	func() {
		release := lock()
		defer release()
		if err := svc.ReplaceManualDocumentText(ctx, doc, newText, true, map[string]interface{}{}); err != nil {
			t.Fatal(err)
		}
		// The worker is blocked by our lock. Vector queries still return the
		// unrelated ready document, so an empty-result fallback is insufficient.
		assertNewText(ctx)
		assertHidden(tenant, "private", "xevanchuyencu", tags)
	}()
	waitStatus(t, doc.ID, StatusFailed)
	assertNewText(ctx)
	index.failQuery.Store(true)
	assertNewText(ctx)
	assertHidden(tenant, "private", "xevanchuyencu", tags)
	assertHidden(tenant, "public", "taubaymoi", tags)
	assertHidden(tenant, "private", "taubaymoi", []string{"thanh toán"})
	assertHidden(pkg.NewUUID(), "private", "taubaymoi", tags)
	if hits, err := svc.Search(ctx, tenant, "public", "thanhtoannganphieu", 2); err != nil || len(hits) != 1 || hits[0].DocumentID != other.ID {
		t.Fatalf("ready document unavailable during vector outage: hits=%+v, error=%v", hits, err)
	}

	index.stallQuery.Store(true)
	searchCtx, cancel := context.WithTimeout(ctx, time.Second)
	assertNewText(searchCtx)
	cancel()
	index.stallQuery.Store(false)
	index.failQuery.Store(false)
	index.failUpsert.Store(false)
	index.failDelete.Store(false)
	index.delayUpsert.Store(true)
	release := lock()
	err = svc.Reindex(ctx, doc.ID)
	release()
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, doc.ID, StatusReady)
	assertNewText(ctx)
	assertHidden(tenant, "private", "xevanchuyencu", tags)

	if err := db.DB.Model(doc).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	assertHidden(tenant, "private", "taubaymoi", tags)
	if err := db.DB.Model(doc).Updates(map[string]interface{}{"enabled": true, "status": StatusArchived}).Error; err != nil {
		t.Fatal(err)
	}
	assertHidden(tenant, "private", "taubaymoi", tags)
}

func TestManualSearchUsesOneDocumentVersionMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	svc := NewService(nil, nil)
	oldText, newText := "Bảo hành 6 tháng.", "Bảo hành 12 tháng."
	doc, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Title: "Bảo hành", Source: "text", Text: oldText, TextContent: &oldText,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeChunk{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeDocument{})
	})
	waitStatus(t, doc.ID, StatusReady)
	var oldChunk models.KnowledgeChunk
	if err := db.DB.Where("document_id = ?", doc.ID).First(&oldChunk).Error; err != nil {
		t.Fatal(err)
	}

	// Commit the edit after the vector IDs are read and before the keyword query.
	// With separate SQL snapshots the one response would contain both versions.
	rows := db.DB.Callback().Row()
	const callback = "test:edit-manual-between-search-reads"
	edited := false
	if err := rows.After("gorm:row").Register(callback, func(tx *gorm.DB) {
		if edited || !strings.Contains(tx.Statement.SQL.String(), "c.id IN") {
			return
		}
		edited = true
		lockCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		release, ok := LockDocumentIndex(lockCtx, tenant, doc.ID, true)
		if !ok {
			tx.AddError(lockCtx.Err())
			return
		}
		defer release()
		if err := svc.ReplaceManualDocumentText(ctx, doc, newText, true, map[string]interface{}{}); err != nil {
			tx.AddError(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Remove(callback) }()

	neighbors := []chatmemory.VectorHit{{ID: oldChunk.ID, Score: 1}}
	search := func(want string) {
		t.Helper()
		hits, err := searchCurrentPassages(db.DB.WithContext(ctx), tenant, documentScope{}, "bảo hành", 5, neighbors)
		if err != nil || len(hits) != 1 || hits[0].DocumentID != doc.ID || hits[0].Content != want {
			t.Fatalf("search: hits=%+v, want %q, error=%v", hits, want, err)
		}
	}
	search(oldText)
	if !edited {
		t.Fatal("edit did not run between SQL reads")
	}
	search(newText)
}
