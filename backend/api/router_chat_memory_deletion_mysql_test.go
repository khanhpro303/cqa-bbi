package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestChatMemoryDeletionRoutesMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}

	tenant, outsider, userID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	profileID, removedID, openID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	const summary = "Full session summary to remove"
	now := time.Now().Truncate(time.Millisecond)
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{tenant, outsider} {
		insert(&models.Tenant{ID: id, Name: "Deletion fixture", Slug: id, Settings: "{}"})
	}
	email := userID + "@example.test"
	insert(&models.User{ID: userID, Email: email, PasswordHash: "fixture"})
	membership := &models.UserTenant{UserID: userID, TenantID: tenant, Role: "member", Permissions: `{"messages":"rw"}`}
	insert(membership)
	insert(&models.ChatCustomerProfile{ID: profileID, TenantID: tenant, ChannelID: "channel",
		SubjectType: "user", SubjectID: "profile-only", Profile: "{}", Card: "learned card"})
	insert(&models.ChatSession{ID: openID, TenantID: tenant, ChannelID: "channel",
		SubjectType: "user", SubjectID: "profile-only", Status: "open",
		StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: "[]"})
	insert(&models.ChatSession{ID: removedID, TenantID: tenant, ChannelID: "channel",
		SubjectType: "user", SubjectID: "session-only", Status: "summarized", Summary: summary, SummarizedAt: &now,
		StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: "[]"})
	failedID, skippedID, summarizingID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	for _, session := range []struct{ id, status string }{
		{failedID, "failed"}, {skippedID, "skipped"}, {summarizingID, "summarizing"},
	} {
		insert(&models.ChatSession{ID: session.id, TenantID: tenant, ChannelID: "channel",
			SubjectType: "user", SubjectID: "session-only", Status: session.status,
			StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: "[]"})
	}
	caseID, eventID := pkg.NewUUID(), pkg.NewUUID()
	insert(&models.CustomerCase{ID: caseID, TenantID: tenant, ChannelID: "channel",
		Source: "summary", OpenedSessionID: removedID, Status: "in_progress", Title: "Case title", Detail: summary, Images: "[]"})
	insert(&models.CustomerCaseEvent{ID: eventID, TenantID: tenant, CaseID: caseID,
		Actor: "summary", SessionID: removedID, Text: "Case title\n" + summary + "\nEvidence", Images: "[]"})

	middleware.SetJWTSecret("chat-memory-deletion-testing-secret")
	token, err := middleware.GenerateAccessToken(userID, email, false)
	if err != nil {
		t.Fatal(err)
	}
	router := SetupRouter(&config.Config{RateLimitPerIP: 100})
	request := func(method, tenantID, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/tenants/"+tenantID+"/chat-memory/"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body.String())
		}
		return res
	}
	request(http.MethodDelete, tenant, "sessions/"+removedID, http.StatusForbidden)
	request(http.MethodDelete, tenant, "sessions/"+failedID, http.StatusForbidden)
	request(http.MethodDelete, tenant, "sessions/"+skippedID, http.StatusForbidden)
	request(http.MethodDelete, tenant, "profiles/"+profileID, http.StatusForbidden)
	if err := db.DB.Model(membership).Update("permissions", `{"messages":"rd"}`).Error; err != nil {
		t.Fatal(err)
	}
	request(http.MethodDelete, outsider, "sessions/"+removedID, http.StatusForbidden)
	request(http.MethodDelete, tenant, "sessions/"+openID, http.StatusConflict)
	request(http.MethodDelete, tenant, "sessions/"+summarizingID, http.StatusConflict)
	request(http.MethodDelete, tenant, "profiles/"+profileID, http.StatusOK)
	request(http.MethodDelete, tenant, "profiles/"+profileID, http.StatusNotFound)
	request(http.MethodGet, tenant, "sessions?id="+openID, http.StatusOK)
	for _, id := range []string{removedID, failedID, skippedID} {
		request(http.MethodDelete, tenant, "sessions/"+id, http.StatusOK)
		request(http.MethodGet, tenant, "sessions/"+id+"/messages", http.StatusNotFound)
		request(http.MethodDelete, tenant, "sessions/"+id, http.StatusNotFound)
	}

	var savedCase models.CustomerCase
	if err := db.DB.First(&savedCase, "id = ?", caseID).Error; err != nil {
		t.Fatal(err)
	}
	if savedCase.Detail != "" || savedCase.OpenedSessionID != "" || savedCase.Status != "in_progress" {
		t.Fatalf("case after deletion = %+v", savedCase)
	}
	var savedEvent models.CustomerCaseEvent
	if err := db.DB.First(&savedEvent, "id = ?", eventID).Error; err != nil {
		t.Fatal(err)
	}
	if savedEvent.SessionID != "" || strings.Contains(savedEvent.Text, summary) || !strings.Contains(savedEvent.Text, "Evidence") {
		t.Fatalf("case event after deletion = %+v", savedEvent)
	}
	var audit []models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action IN ?", tenant,
		[]string{"chat_memory.profile_deleted", "chat_memory.session_deleted"}).Find(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if len(audit) != 4 {
		t.Fatalf("expected an audit row per successful delete, got %d", len(audit))
	}
	for _, entry := range audit {
		if entry.UserID != userID || strings.Contains(entry.Detail, summary) {
			t.Fatalf("unexpected audit entry: %+v", entry)
		}
	}
}
