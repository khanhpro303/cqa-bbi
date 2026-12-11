package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestEditManualKnowledgeDocumentMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	tables := []interface{}{&models.KnowledgeDocumentImage{}, &models.KnowledgeChunk{}, &models.KnowledgeDocument{}, &models.ActivityLog{}}
	if err := database.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	prevDB, prevKnowledge := db.DB, knowledge.Default()
	db.DB = database
	svc := knowledge.NewService(nil, nil)
	knowledge.SetDefault(svc)
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB = prevDB
		knowledge.SetDefault(prevKnowledge)
		for _, model := range tables {
			if err := database.Where("tenant_id = ?", tenant).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
	})

	started := time.Now().UTC().Truncate(time.Millisecond)
	legacy := models.KnowledgeDocument{
		ID: pkg.NewUUID(), TenantID: tenant, Title: "Vận chuyển", Source: "text", Enabled: true,
		Status: knowledge.StatusReady, ChunkCount: 1, Summary: "Tóm tắt cũ", SummaryAttempted: true, SummaryStartedAt: &started,
	}
	upload := models.KnowledgeDocument{ID: pkg.NewUUID(), TenantID: tenant, Title: "Tệp", Source: "upload", Status: knowledge.StatusReady}
	archived := models.KnowledgeDocument{ID: pkg.NewUUID(), TenantID: tenant, Title: "Lưu trữ", Source: "text", Status: knowledge.StatusArchived}
	if err := database.Create(&[]models.KnowledgeDocument{legacy, upload, archived}).Error; err != nil {
		t.Fatal(err)
	}
	old := models.KnowledgeChunk{ID: pkg.NewUUID(), TenantID: tenant, DocumentID: legacy.ID, Content: "Giao bằng xe đạp."}
	if err := database.Create(&old).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	call := func(tenantID, id, method, path, payload string, handler gin.HandlerFunc, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("tenant_id", tenantID)
		c.Params = gin.Params{{Key: "docId", Value: id}}
		c.Request = httptest.NewRequest(method, path, strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		if rec.Code != want {
			t.Fatalf("%s %s: status = %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	read := func(id string, include bool) map[string]json.RawMessage {
		t.Helper()
		path := "/knowledge/" + id
		if include {
			path += "?include_content=true"
		}
		rec := call(tenant, id, http.MethodGet, path, "", GetKnowledgeDocument, http.StatusOK)
		var response map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	assertContent := func(id, want string) {
		t.Helper()
		var content string
		if err := json.Unmarshal(read(id, true)["content"], &content); err != nil || content != want {
			t.Fatalf("content = %q, want %q, error = %v", content, want, err)
		}
	}
	assertContent(legacy.ID, old.Content)
	if body := read(upload.ID, true); body["content"] != nil {
		t.Fatal("uploaded document returned editable content")
	}

	updated := "Giao bằng tàu hỏa.\n\n  -  Giữ nguyên định dạng"
	payload, err := json.Marshal(map[string]string{"title": "Giao hàng", "content": updated})
	if err != nil {
		t.Fatal(err)
	}
	call(pkg.NewUUID(), legacy.ID, http.MethodPatch, "/", string(payload), UpdateKnowledgeDocument, http.StatusNotFound)
	call(tenant, upload.ID, http.MethodPatch, "/", string(payload), UpdateKnowledgeDocument, http.StatusBadRequest)
	call(tenant, archived.ID, http.MethodPatch, "/", string(payload), UpdateKnowledgeDocument, http.StatusConflict)
	call(tenant, legacy.ID, http.MethodPatch, "/", `{"content":" \n\u0000 "}`, UpdateKnowledgeDocument, http.StatusBadRequest)
	call(tenant, legacy.ID, http.MethodPatch, "/", string(payload), UpdateKnowledgeDocument, http.StatusOK)
	assertContent(legacy.ID, updated)

	var saved models.KnowledgeDocument
	if err := database.First(&saved, "id = ?", legacy.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Title != "Giao hàng" || saved.Status != knowledge.StatusReady || saved.ChunkCount != 1 || saved.SizeBytes != int64(len(updated)) ||
		saved.Summary != "" || saved.SummaryAttempted || saved.SummaryStartedAt != nil {
		t.Fatalf("unexpected document after editing: %+v", saved)
	}
	if body := read(legacy.ID, false); body["content"] != nil || strings.Contains(string(body["document"]), "Giữ nguyên") {
		t.Fatal("unexpanded detail returned the original text")
	}
	for query, wantHits := range map[string]int{"xe đạp": 0, "tàu hỏa": 1} {
		hits, err := svc.Search(context.Background(), tenant, "public", query, 5)
		if err != nil || len(hits) != wantHits || (wantHits > 0 && hits[0].DocumentID != legacy.ID) {
			t.Fatalf("search %q = %+v, want %d hits, error = %v", query, hits, wantHits, err)
		}
	}
}
