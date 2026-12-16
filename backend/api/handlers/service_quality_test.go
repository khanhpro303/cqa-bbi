package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/servicequality"
)

func TestMySQLServiceQualityCompactReportAndDetails(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.Conversation{}, &models.Message{}, &models.ServiceResolution{}, &models.Job{}, &models.JobRun{}, &models.JobResult{}); err != nil {
		t.Fatal(err)
	}
	tid, channel, cid := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	createFacebookOAuthTenant(t, database, tid)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-100 * 24 * time.Hour)
	end := start.Add(time.Minute)
	for _, model := range []any{
		&models.Channel{ID: channel, TenantID: tid, ChannelType: "facebook", Name: "Page", ExternalID: "external", CredentialsEncrypted: []byte("x"), Metadata: "{}"},
		&models.Conversation{ID: cid, TenantID: tid, ChannelID: channel, ExternalConversationID: "one", Metadata: "{}", LastMessageAt: &end},
		&models.Message{ID: pkg.NewUUID(), TenantID: tid, ConversationID: cid, ExternalMessageID: "question", SentAt: start, SenderType: "customer", Content: "hello", Attachments: "[]", RawData: "{}"},
		&models.Message{ID: pkg.NewUUID(), TenantID: tid, ConversationID: cid, ExternalMessageID: "answer", SentAt: end, SenderType: "agent", Attachments: "[]", RawData: "{}"},
	} {
		if err := database.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	request := func(params string, want int) []byte {
		t.Helper()
		w := groupingJobRequest("member", tid, http.MethodGet, "/jobs/report?"+params, "", GetServiceQuality)
		if w.Code != want {
			t.Fatalf("status %d for %s: %s", w.Code, params, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var compact servicequality.Report
	if err := json.Unmarshal(request("from=all&batch=1", 200), &compact); err != nil {
		t.Fatal(err)
	}
	if len(compact.Rows) != 1 || len(compact.AnswerSeconds) != 1 || !compact.Rows[0].TurnsDeferred || len(compact.Rows[0].Turns) != 0 {
		t.Fatalf("bad compact report %+v", compact)
	}
	query := "from=all&conversation_id=" + cid + "&as_of=" + url.QueryEscape(compact.GeneratedAt.Format(time.RFC3339Nano))
	var detail servicequality.Report
	if err := json.Unmarshal(request(query, 200), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Rows) != 1 || len(detail.Rows[0].Turns) != 1 || detail.Rows[0].Turns[0].Seconds != compact.AnswerSeconds[0] || !detail.GeneratedAt.Equal(compact.GeneratedAt) {
		t.Fatalf("detail mismatch %+v", detail)
	}
	request(query+"&channel_id="+pkg.NewUUID(), 404)
	request("batch=1&cursor=abc", 400)
	request("batch=1&as_of=invalid", 400)
	request("batch=1&conversation_id="+cid, 400)
}

func TestServiceQualityRejectsInvalidMutationsBeforeDB(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body string
		handler    gin.HandlerFunc
	}{
		{"missing policy", `{}`, SaveServiceQualityPolicy},
		{"invalid timezone", `{"timezone":"Not/AZone","work_start":"08:00","work_end":"22:00","target_minutes":5,"overdue_minutes":15}`, SaveServiceQualityPolicy},
		{"invalid thresholds", `{"timezone":"Asia/Ho_Chi_Minh","work_start":"08:00","work_end":"22:00","target_minutes":15,"overdue_minutes":5}`, SaveServiceQualityPolicy},
		{"missing resolution marker", `{"note":"Đã gọi khách"}`, ResolveServiceConversation},
		{"blank reason", `{"through_message_id":"message","note":"   "}`, ResolveServiceConversation},
		{"oversized reason", `{"through_message_id":"message","note":"` + strings.Repeat("a", 501) + `"}`, ResolveServiceConversation},
		{"missing stale conversation ids", `{}`, ReanalyseStaleJobConversations},
		{"empty stale conversation ids", `{"conversation_ids":[]}`, ReanalyseStaleJobConversations},
		{"blank stale conversation id", `{"conversation_ids":[" "]}`, ReanalyseStaleJobConversations},
		{"invalid product grouping filters", `{`, GroupServiceQualityProducts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.POST("/test", tc.handler)
			req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestServiceQualityPermissionsDenyWithoutDatabaseAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		resource, action string
		handler          gin.HandlerFunc
	}{
		{models.PermServiceQuality, "r", GetServiceQuality},
		{models.PermServiceQuality, "r", GroupServiceQualityProducts},
		{"settings", "w", SaveServiceQualityPolicy},
		{models.PermServiceQuality, "w", ResolveServiceConversation},
	} {
		t.Run(tc.resource+tc.action, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("tenant_role", "member")
				c.Set("tenant_permissions", `{"jobs":"rw","messages":"rw"}`)
			})
			r.POST("/test", middleware.RequirePermission(tc.resource, tc.action), tc.handler)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/test", nil))
			if w.Code != http.StatusForbidden {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestStaleReanalysisRequiresJobWritePermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("tenant_role", "member"); c.Set("tenant_permissions", `{}`) })
	r.POST("/test", middleware.RequirePermission("jobs", "w"), ReanalyseStaleJobConversations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"conversation_ids":["conversation"]}`)))
	if w.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
}

func TestSingleConversationReanalysisRequiresJobWritePermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("tenant_role", "member"); c.Set("tenant_permissions", `{}`) })
	r.POST("/test/:conversationId", middleware.RequirePermission("jobs", "w"), ReanalyseServiceConversation)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/test/conv-123", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
}

func TestMySQLServiceQualityEvidenceAndTranscript(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Conversation{}, &models.Message{}); err != nil {
		t.Fatal(err)
	}
	tid, ch, cid := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	createFacebookOAuthTenant(t, database, tid)
	if err := database.Create(&models.Channel{ID: ch, TenantID: tid, ChannelType: "facebook", Name: "Page", ExternalID: "fb", CredentialsEncrypted: []byte("x"), Metadata: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	messages := make([]models.Message, 102)
	start := time.Now().UTC().Truncate(time.Second)
	for i := range messages {
		id := cid
		if i == 101 {
			id = pkg.NewUUID()
		}
		if i == 0 || i == 101 {
			if err := database.Create(&models.Conversation{ID: id, TenantID: tid, ChannelID: ch, ExternalConversationID: id, Metadata: "{}"}).Error; err != nil {
				t.Fatal(err)
			}
		}
		messages[i] = models.Message{ID: pkg.NewUUID(), TenantID: tid, ConversationID: id, ExternalMessageID: pkg.NewUUID(), SentAt: start.Add(time.Duration(i) * time.Second), SenderType: "customer", Content: "question", Attachments: "[]", RawData: "{}"}
	}
	if err := database.Create(&messages).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/:conversationId", func(c *gin.Context) { c.Set("tenant_id", tid); GetConversationMessages(c) })
	request := func(params string, want int) ([]models.Message, bool) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/"+cid+"?"+params, nil))
		if w.Code != want {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var data struct {
			Messages []models.Message `json:"messages"`
			More     bool             `json:"has_more"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Messages, data.More
	}
	got, more := request("message_ids="+messages[0].ID+","+messages[101].ID, 200)
	if len(got) != 1 || got[0].ID != messages[0].ID || more {
		t.Fatal("evidence crossed conversations")
	}
	got, more = request("transcript_page=1", 200)
	if len(got) != 100 || !more || got[99].ID != messages[99].ID {
		t.Fatal("incorrect transcript first page")
	}
	got, more = request("transcript_page=2", 200)
	if len(got) != 1 || more || got[0].ID != messages[100].ID {
		t.Fatal("incorrect transcript last page")
	}
	got, _ = request("", 200)
	if len(got) != 101 {
		t.Fatal("legacy message retrieval changed")
	}
	request("message_ids=", 400)
	request("transcript_page=0", 400)
	request("message_ids="+strings.Repeat("x,", 50)+"x", 400)
}
