package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/artifactview"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestMessageFilePath(t *testing.T) {
	for _, c := range []struct {
		rel, conversation, dir string
		ok                     bool
	}{
		{"conv/bao gia #1.pdf", "conv", "", true},
		{"conv/personal-zalo/ab.bin", "conv", channels.PersonalZaloAttachmentDirectory, true},
		{"conv/other/ab.bin", "", "", false},
		{"conv", "", "", false},
		{"", "", "", false},
		{"conv/../x.pdf", "", "", false},
		{"../t2/x.pdf", "", "", false},
		{"conv//x.pdf", "", "", false},
		{`conv/..\x.pdf`, "", "", false},
	} {
		conversation, dir, ok := messageFilePath(c.rel)
		if conversation != c.conversation || dir != c.dir || ok != c.ok {
			t.Errorf("messageFilePath(%q) = %q, %q, %t", c.rel, conversation, dir, ok)
		}
	}
}

func TestMessageFileMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previous := db.DB
	t.Cleanup(func() { db.DB = previous })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	base, tenant, channel, conversation := t.TempDir(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	dir := filepath.Join(base, tenant, conversation, channels.PersonalZaloAttachmentDirectory)
	if err := os.MkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sent.bin", "stray.bin"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("Đơn YCSC101339"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	local := strings.Join([]string{tenant, conversation, channels.PersonalZaloAttachmentDirectory, "sent.bin"}, "/")
	attachments, _ := json.Marshal([]channels.Attachment{{Type: "file", Name: "Ghi chú.txt", LocalPath: local}})
	t.Cleanup(func() {
		for _, row := range []any{&models.Message{}, &models.Conversation{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	now := time.Now().UTC()
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "Message files", Slug: tenant, Settings: "{}"},
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo", ExternalID: channel, CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		&models.Conversation{ID: conversation, TenantID: tenant, ChannelID: channel, ExternalConversationID: conversation, Metadata: "{}", LastMessageAt: &now},
		&models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: conversation, ExternalMessageID: pkg.NewUUID(),
			SenderType: "customer", ContentType: "file", Attachments: string(attachments), RawData: "{}", SentAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	get := func(tenantID, file, query string) *httptest.ResponseRecorder {
		r := gin.New()
		r.GET("/message-files/*filepath", func(c *gin.Context) { c.Set("tenant_id", tenantID); serveMessageFile(c, base) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/message-files/"+conversation+"/personal-zalo/"+file+query, nil))
		return w
	}
	w := get(tenant, "sent.bin", "?view=1")
	var view artifactview.View
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK {
		t.Fatalf("preview = %d %s", w.Code, w.Body)
	}
	// The kind comes from the name the message gave the file.
	if view.Kind != artifactview.KindText || view.Name != "Ghi chú.txt" || view.Text != "Đơn YCSC101339" {
		t.Fatalf("view = %+v", view)
	}
	w = get(tenant, "sent.bin", "")
	if w.Code != http.StatusOK || w.Body.String() != "Đơn YCSC101339" || w.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.Contains(w.Header().Get("Content-Disposition"), url.PathEscape("Ghi chú.txt")) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download = %d %v", w.Code, w.Header())
	}
	// A file no message refers to, and another tenant's file, are not there.
	for _, w := range []*httptest.ResponseRecorder{get(tenant, "stray.bin", "?view=1"), get(tenant, "missing.bin", ""), get(pkg.NewUUID(), "sent.bin", "")} {
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d %s", w.Code, w.Body)
		}
	}
}
