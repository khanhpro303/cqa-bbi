package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

func TestPersonalZaloSalesAssignmentCreatesCanonicalMissionMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Now().UTC().Truncate(time.Millisecond)
	userID, channelID := uuid.NewString(), uuid.NewString()
	const sender, account = "99111", "99222"
	const trigger = "Bạn ơi, thời sales tới rồi"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, item := range []any{
			&models.SalesAssignmentSession{}, &models.SalesMissionEvent{}, &models.SalesMission{},
			&models.ActivityLog{}, &models.ZaloWhitelist{}, &models.CachedCustomer{},
			&models.CachedProduct{}, &models.UserTenant{}, &models.Channel{},
		} {
			db.DB.Where("tenant_id = ?", tenant).Delete(item)
		}
		db.DB.Where("id = ?", userID).Delete(&models.User{})
	})
	must(db.DB.Create(&models.User{
		ID: userID, Email: userID + "@example.com", PasswordHash: "test",
	}).Error)
	must(db.DB.Create(&models.UserTenant{TenantID: tenant, UserID: userID, Role: "member", Permissions: `{"sales_missions":"rw"}`}).Error)
	channel := models.Channel{
		ID: channelID, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: account,
		Name: "Sales assistant", IsActive: true, Metadata: `{"sync_scope":"direct"}`, CredentialsEncrypted: []byte("fixture"),
	}
	var err error
	channel.Metadata, err = encodePersonalZaloSalesAssignmentConfig(channel, personalZaloSalesAssignmentConfig{
		Enabled: true, TriggerPhrase: trigger, SessionTimeoutMinutes: 15,
	})
	must(err)
	must(db.DB.Create(&channel).Error)
	must(db.DB.Model(&channel).Update("personal_zalo_auto_reply_enabled", false).Error)
	roster := personalZaloRosterSnapshot{
		AccountExternalID: account, CapturedAt: now.Add(-time.Second),
		Entries: []personalZaloRosterEntry{
			{ThreadType: personalZaloThreadUser, ThreadID: sender, DisplayName: "Nhân viên"},
			{ThreadType: personalZaloThreadGroup, ThreadID: "123456", DisplayName: "Nhóm ngoài phạm vi"},
		},
	}
	gin.SetMode(gin.TestMode)
	rosterRouter := gin.New()
	rosterRouter.POST("/roster", func(c *gin.Context) {
		c.Set("internal_request_id", "roster-1")
		IngestPersonalZaloRoster(c)
	})
	ingest := func(checkOnly bool) int {
		t.Helper()
		body, err := json.Marshal(struct {
			RequestID string `json:"request_id"`
			TenantID  string `json:"tenant_id"`
			ChannelID string `json:"channel_id"`
			CheckOnly bool   `json:"check_only"`
			personalZaloRosterSnapshot
		}{"roster-1", tenant, channelID, checkOnly, roster})
		must(err)
		out := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/roster", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rosterRouter.ServeHTTP(out, req)
		return out.Code
	}
	if code := ingest(true); code != http.StatusOK {
		t.Fatalf("could not start roster discovery for Sales-only channel: %d", code)
	}
	if code := ingest(false); code != http.StatusNoContent {
		t.Fatalf("could not ingest roster for Sales-only channel: %d", code)
	}
	var discovered []models.PersonalZaloThreadApproval
	must(db.DB.Where("channel_id = ?", channelID).Find(&discovered).Error)
	if len(discovered) != 1 || discovered[0].ThreadID != sender || discovered[0].Status != personalZaloPending {
		t.Fatalf("expected only pending direct thread, got %+v", discovered)
	}
	must(db.DB.Model(&discovered[0]).Update("status", personalZaloApproved).Error)
	must(db.DB.Create(&models.ZaloWhitelist{
		ID: uuid.NewString(), TenantID: tenant, ChannelID: channelID, ZaloUserID: sender, UserID: userID, Status: "active",
	}).Error)
	must(db.DB.Create(&models.CachedCustomer{
		ID: uuid.NewString(), TenantID: tenant, MA: "S062", HO_VA_TEN: "Đại lý A",
	}).Error)
	must(db.DB.Create(&models.CachedProduct{
		ID: uuid.NewString(), TenantID: tenant, MA: "FF800-2205", TEN: "Mũ bảo hiểm", DVT: "Cái", DON_GIA_BAN: 2_030_000,
	}).Error)
	_, err = agents.SaveAgent(ctx, tenant, userID, agents.Agent{
		Key: "sale-frontier", Name: "Sales trực Zalo", Kind: agents.KindSales, IsActive: true,
		Options: agents.Options{AssignmentChannelID: channelID}, SystemPrompt: "Bán hàng theo nhiệm vụ.",
	})
	must(err)
	must(agents.SetEnabled(ctx, tenant, userID, true))
	events, err := realtime.Subscribe(ctx, tenant)
	must(err)

	handler := newPersonalZaloChatbotHandler(&config.Config{EncryptionKey: stockFixtureSigningKey}, func() time.Time { return now })
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	call := func(req personalZaloChatbotRequest, wantStatus int) map[string]any {
		t.Helper()
		payload, err := json.Marshal(req)
		must(err)
		turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(payload))
		turn.Header.Set("X-Request-ID", req.RequestID)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, turn)
		if out.Code != wantStatus {
			t.Fatalf("message %q got status %d, want %d: %s", req.Text, out.Code, wantStatus, out.Body.String())
		}
		var response map[string]any
		if wantStatus == http.StatusOK {
			must(json.Unmarshal(out.Body.Bytes(), &response))
		}
		return response
	}
	turn := func(text string) personalZaloChatbotRequest {
		now = now.Add(time.Millisecond)
		return personalZaloChatbotRequest{
			SchemaVersion: personalZaloDirectProtocol, TenantID: tenant, ChannelID: channelID,
			AccountExternalID: account, ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			SentAt: now, RequestID: uuid.NewString(), MessageID: uuid.NewString(), Text: text,
		}
	}
	start := turn(trigger)
	first := call(start, http.StatusOK)
	if !strings.Contains(first["reply"].(string), "khách hàng") {
		t.Fatalf("first question = %v", first)
	}
	preflight := start
	preflight.Text = ""
	preflight.DeliveryPart = "text"
	preflight.DeliveryToken = first["delivery_token"].(string)
	preflight.DeliveryDigest = personalZaloIdentityDigest(first["reply"].(string))
	call(preflight, http.StatusOK)
	setPermissions := func(value string) {
		must(db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenant, userID).Update("permissions", value).Error)
	}
	setPermissions(`{"sales_missions":"r"}`)
	call(preflight, http.StatusNoContent)
	call(turn(trigger), http.StatusNoContent)
	setPermissions(`{"sales_missions":"rw"}`)

	for _, value := range []string{"S062", "FF800-2205", "100", "nguyên lô", "1.700.000", "1.500.000"} {
		call(turn(value), http.StatusOK)
	}
	confirm := turn("XÁC NHẬN")
	result := call(confirm, http.StatusOK)
	if !strings.Contains(result["reply"].(string), "Đã giao nhiệm vụ") {
		t.Fatalf("confirmation reply = %v", result)
	}
	confirm.RequestID = uuid.NewString()
	call(confirm, http.StatusOK)

	missions, err := salesmissions.List(ctx, tenant, "")
	must(err)
	if len(missions) != 1 || missions[0].AgentKey != "sale-frontier" || missions[0].CreatedBy != userID ||
		missions[0].OwnerUserID != userID || missions[0].Quantity != 100 || missions[0].FloorPrice != 1_500_000 {
		t.Fatalf("expected one canonical mission, got %+v", missions)
	}
	select {
	case event := <-events:
		if event != realtime.EventSalesMissionsUpdated {
			t.Fatalf("unexpected realtime event %q", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mission creation did not notify the app")
	}
	select {
	case event := <-events:
		t.Fatalf("confirmation replay published another event: %q", event)
	default:
	}
	call(turn(trigger), http.StatusOK)
	call(turn("Thời tiết ngày mai thế nào?"), http.StatusOK)
	call(turn("S062"), http.StatusNoContent)
}
