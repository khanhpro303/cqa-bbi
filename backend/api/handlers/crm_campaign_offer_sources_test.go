package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestCampaignOfferSourceExtraction(t *testing.T) {
	docx := campaignOfferTestArchive(t, map[string]string{
		"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Mũ bảo hiểm</w:t></w:r></w:p></w:body></w:document>`,
	})
	tests := []struct {
		name string
		text string
		code int
		key  string
		want string
	}{
		{"details.md", " # Mũ bảo hiểm\r\n\r\n- Màu bạc ", http.StatusOK, "markdown", "# Mũ bảo hiểm\n\n- Màu bạc"},
		{"details.docx", string(docx), http.StatusOK, "markdown", "Mũ bảo hiểm"},
		{"invalid.docx", "invalid ZIP", http.StatusUnprocessableEntity, "error", "source_extraction_failed"},
		{"oversized.txt", strings.Repeat("ộ", campaignOfferSourceMaxRunes+1), http.StatusRequestEntityTooLarge, "error", "source_too_long"},
		{"app.exe", "unsupported", http.StatusBadRequest, "error", "unsupported_type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("file", tt.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write([]byte(tt.text)); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Set("tenant_id", "test")
			c.Request = httptest.NewRequest(http.MethodPost, "/", &body)
			c.Request.Header.Set("Content-Type", form.FormDataContentType())
			ExtractCampaignOfferSource(c)
			var got map[string]json.RawMessage
			encoded, _ := json.Marshal(tt.want)
			if rec.Code != tt.code || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !bytes.Equal(got[tt.key], encoded) {
				t.Fatalf("got %d %s, want %d %s=%q", rec.Code, rec.Body, tt.code, tt.key, tt.want)
			}
		})
	}
}

func TestCampaignOfferSourceArchiveExpandedLimit(t *testing.T) {
	contents := strings.Repeat("Vật liệu bạc\n", 20)
	data := campaignOfferTestArchive(t, map[string]string{
		"xl/worksheets/sheet1.xml": contents,
		"xl/worksheets/sheet2.xml": contents,
	})
	total := uint64(2 * len(contents))
	if err := checkCampaignOfferArchive("products.XLSX", data, total); err != nil {
		t.Fatalf("valid archive at the expanded limit: %v", err)
	}
	if err := checkCampaignOfferArchive("products.XLSX", data, total-1); !errors.Is(err, errCampaignOfferArchiveTooLarge) {
		t.Fatalf("archive exceeding the expanded limit: %v", err)
	}
}

func campaignOfferTestArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for name, contents := range files {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestCampaignOfferSourceRejectsNonpublicURL(t *testing.T) {
	for _, url := range []string{"http://127.0.0.1", "https://shop.internal/products", "file:///etc/hosts"} {
		rec := callKnowledgeFirecrawl("tenant", http.MethodPost, `{"url":"`+url+`"}`, ScrapeCampaignOfferSource)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_url"`) {
			t.Fatalf("%s returned %d %s", url, rec.Code, rec.Body)
		}
	}
}

func TestCampaignOfferDocumentScopeMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.KnowledgeDocument{}, &models.KnowledgeChunk{}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	tenant, other := pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		db.DB = previous
		for _, model := range []any{&models.KnowledgeChunk{}, &models.KnowledgeDocument{}} {
			if err := database.Where("tenant_id IN ?", []string{tenant, other}).Delete(model).Error; err != nil {
				t.Error(err)
			}
		}
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	create := func(tenantID, title, audience, status string, enabled bool) string {
		t.Helper()
		doc := models.KnowledgeDocument{ID: pkg.NewUUID(), TenantID: tenantID, Title: title, Audience: audience, Status: status, Enabled: true}
		if err := database.Create(&doc).Error; err != nil {
			t.Fatal(err)
		}
		if !enabled {
			if err := database.Model(&doc).Update("enabled", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		parts := []models.KnowledgeChunk{
			{ID: pkg.NewUUID(), TenantID: tenantID, DocumentID: doc.ID, Position: 1, Content: "Phần hai"},
			{ID: pkg.NewUUID(), TenantID: tenantID, DocumentID: doc.ID, Position: 0, Content: "Phần một"},
		}
		if err := database.Create(&parts).Error; err != nil {
			t.Fatal(err)
		}
		return doc.ID
	}
	allowed := create(tenant, "Mũ 100%", knowledge.AudiencePublic, knowledge.StatusReady, true)
	create(tenant, "Mũ 100 bộ", knowledge.AudiencePublic, knowledge.StatusReady, true)
	internal := create(tenant, "Nội bộ %", knowledge.AudienceInternal, knowledge.StatusReady, true)
	archived := create(tenant, "Đã lưu trữ %", knowledge.AudiencePublic, knowledge.StatusArchived, true)
	disabled := create(tenant, "Đã tắt %", knowledge.AudiencePublic, knowledge.StatusReady, false)
	foreign := create(other, "Tenant khác %", knowledge.AudiencePublic, knowledge.StatusReady, true)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("tenant_id", tenant)
	c.Request = httptest.NewRequest(http.MethodGet, "/?q=%25", nil)
	ListCampaignOfferDocuments(c)
	var out struct {
		Documents []campaignOfferDocumentOption `json:"documents"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Documents) != 1 || out.Documents[0].ID != allowed {
		t.Fatalf("documents: %d %s", rec.Code, rec.Body)
	}
	ctx := context.Background()
	if text, err := LoadCampaignOfferDocumentText(ctx, tenant, allowed); err != nil || text != "Phần một\n\nPhần hai" {
		t.Fatalf("document text = %q, %v", text, err)
	}
	for _, denied := range []string{internal, archived, disabled, foreign, pkg.NewUUID()} {
		if text, err := LoadCampaignOfferDocumentText(ctx, tenant, denied); text != "" || !errors.Is(err, ErrCampaignOfferDocumentUnavailable) {
			t.Fatalf("document %q text = %q, %v", denied, text, err)
		}
	}
}
