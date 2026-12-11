package knowledge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestJoinManualPassagesRemovesOverlapAtWordAndRuneBoundaries(t *testing.T) {
	for _, paragraph := range []string{
		strings.Repeat("công nợ ", 140) + "hạn thanh toán",
		strings.Repeat("ữ", ChunkTargetChars),
	} {
		original := paragraph + "\n\n" + strings.Repeat("đổi trả ", 140) + "điều kiện"
		passages := SplitChunks(original, ChunkTargetChars, ChunkOverlapChars)
		if len(passages) < 2 {
			t.Fatal("expected overlapping passages")
		}
		if restored := joinManualPassages(passages); restored != original {
			t.Fatal("legacy text changed while removing the overlapping passage boundaries")
		}
	}
}

func TestReplaceManualTextReindexesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	idx := &memIndex{docs: map[string]chatmemory.VectorDoc{}}
	svc := NewService(idx, bowEmbed)
	original := "Đổi trả trong 7 ngày.\n\n  -  Giữ tem"
	doc, err := svc.CreateDocument(NewDocumentInput{
		TenantID: tenant, Title: "Đổi trả", Source: "text", Text: NormalizeText(original), TextContent: &original,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeChunk{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.KnowledgeDocument{})
	})
	waitStatus(t, doc.ID, StatusReady)
	if err := db.DB.First(doc, "id = ?", doc.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved, err := ReadManualDocumentText(ctx, doc); err != nil || saved != original {
		t.Fatalf("original text = %q, error = %v", saved, err)
	}

	lockCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	release, locked := LockDocumentIndex(lockCtx, tenant, doc.ID, true)
	if !locked {
		t.Fatal("could not lock the ready document")
	}
	updated := "Bảo hành 24 tháng kể từ ngày mua."
	err = svc.ReplaceManualDocumentText(ctx, doc, updated, true, map[string]interface{}{})
	release()
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, doc.ID, StatusReady)
	hits, err := svc.Search(ctx, tenant, "public", "bảo hành", 5)
	if err != nil || len(hits) != 1 || hits[0].Content != updated {
		t.Fatalf("updated vector search = %+v, error = %v", hits, err)
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		idx.mu.Lock()
		count := len(idx.docs)
		idx.mu.Unlock()
		if count == 1 {
			return
		}
	}
	t.Fatal("superseded vector was not removed")
}
