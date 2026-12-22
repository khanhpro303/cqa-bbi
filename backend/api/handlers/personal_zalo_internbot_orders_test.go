package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloOrderDraftSenderScopesSupervisorToCustomerAccountMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.PersonalZaloInternbotRoster{}, &models.ZaloCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	const tenantID, channelID, accountID = "order-draft-tenant", "order-draft-channel", "111"
	const sourceGroupID, supervisorGroupID = "555", "777"
	createFacebookOAuthTenant(t, database, tenantID)
	detectedAt := time.Now().UTC().Truncate(time.Millisecond)
	metadata, _ := json.Marshal(map[string]any{
		"chatbot_mode": "internbot", "internbot_enabled": true,
		"supervisor_group_id": supervisorGroupID, "internbot_config_version": "draft-v1",
		"internbot_activated_at": detectedAt.Add(-time.Minute), "internbot_supervisor_account_id": accountID,
	})
	channel := models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo cá nhân",
		IsActive: true, ExternalID: accountID, Metadata: string(metadata), CredentialsEncrypted: []byte("fixture"),
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	oa := models.Channel{ID: "oa-channel", TenantID: tenantID, ChannelType: "zalo_oa", Name: "Zalo OA", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
	if err := database.Create(&oa).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	source := models.CRMGroup{
		ID: "crm-source", TenantID: tenantID, Name: "Đại lý", ZaloGroupID: sourceGroupID,
		ChannelID: "oa-channel", CustomerCode: "KH01", CreatedAt: now, UpdatedAt: now,
	}
	if err := database.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	rosterJSON, _ := json.Marshal([]personalZaloInternbotGroup{{ID: sourceGroupID, Name: "Khách"}, {ID: supervisorGroupID, Name: "Giám thị"}})
	if err := database.Create(&models.PersonalZaloInternbotRoster{
		ChannelID: channelID, AccountExternalID: accountID, CapturedAt: now, Groups: string(rosterJSON),
	}).Error; err != nil {
		t.Fatal(err)
	}

	var posts atomic.Int64
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("s", 32) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "gateway-account", TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID,
				ZaloUID: accountID, Status: "connected",
			}}})
		case "/api/v1/accounts/gateway-account/orders/receipt":
			posts.Add(1)
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["tenantId"] != tenantID || body["channelId"] != channelID ||
				body["accountExternalId"] != accountID || body["groupId"] != supervisorGroupID || body["caption"] != "Bản nháp" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	sender := &personalZaloOrderDraftSender{
		cfg: &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}, database: database,
	}
	recipients, err := sender.Recipients(context.Background(), tenantID, "KH01", detectedAt)
	if err != nil || len(recipients) != 1 {
		t.Fatalf("recipients = %+v, err = %v", recipients, err)
	}
	if err := sender.SendPage(context.Background(), tenantID, "KH01", detectedAt, recipients[0], strings.Repeat("a", 64), "receipt.png", []byte{0x89, 'P', 'N', 'G'}, "Bản nháp"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 {
		t.Fatalf("gateway posts = %d, want 1", posts.Load())
	}

	// A group that later becomes a customer-facing CRM group is no longer a
	// valid internal supervisor destination, including for already queued pages.
	supervisor := models.CRMGroup{
		ID: "crm-supervisor", TenantID: tenantID, Name: "Không còn nội bộ", ZaloGroupID: supervisorGroupID,
		ChannelID: oa.ID, CustomerCode: "KH99", CreatedAt: now, UpdatedAt: now,
	}
	if err := database.Create(&supervisor).Error; err != nil {
		t.Fatal(err)
	}
	err = sender.SendPage(context.Background(), tenantID, "KH01", detectedAt, recipients[0], strings.Repeat("b", 64), "receipt.png", []byte{0x89, 'P', 'N', 'G'}, "Bản nháp")
	if !errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) || posts.Load() != 1 {
		t.Fatalf("revoked destination err = %v, posts = %d", err, posts.Load())
	}
	if err := database.Delete(&supervisor).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&channel).Update("metadata", `{"chatbot_mode":"chatbot"}`).Error; err != nil {
		t.Fatal(err)
	}
	recipients, err = sender.Recipients(t.Context(), tenantID, "KH01", detectedAt)
	if err != nil || len(recipients) != 0 {
		t.Fatalf("chatbot mode exposed supervisor targets: %+v, %v", recipients, err)
	}
}

func TestPersonalZaloOrderDraftGatewayStatus(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	tests := []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusNoContent, "", nil},
		{http.StatusUnprocessableEntity, `{"error":"order_draft_delivery_unknown"}`, cloudifyorders.ErrInternbotDraftDeliveryUnknown},
		{http.StatusConflict, `{"error":"delivery_id_conflict"}`, cloudifyorders.ErrInternbotDraftDeliveryUnknown},
		{http.StatusConflict, `{"error":"account_binding_mismatch"}`, cloudifyorders.ErrInternbotDraftTargetChanged},
		{http.StatusConflict, `{"error":"supervisor_group_unavailable"}`, cloudifyorders.ErrInternbotDraftTargetChanged},
	}
	for _, test := range tests {
		t.Run(http.StatusText(test.status)+test.body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			err := postPersonalZaloOrderDraft(context.Background(), server.URL, "/draft", map[string]string{"x": "y"})
			if test.want == nil && err != nil || test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("err = %v, want %v", err, test.want)
			}
		})
	}
}

func TestPersonalZaloCustomerGroupsMatchOnlyTheAssignedERPCodeMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	const tenantID = "exact-receipt-customer"
	createFacebookOAuthTenant(t, database, tenantID)
	channel := models.Channel{ID: "exact-code-channel", TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Personal",
		ExternalID: "111", CredentialsEncrypted: []byte("test"), Metadata: `{}`}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	groups := []models.CRMGroup{
		{ID: "primary", TenantID: tenantID, ChannelID: channel.ID, Name: "Primary", ZaloGroupID: "555", CustomerCode: "S084 - Chợ Bảo Hộ"},
		{ID: "secondary", TenantID: tenantID, ChannelID: channel.ID, Name: "Secondary", ZaloGroupID: "556", CustomerCode: "S001"},
		{ID: "short", TenantID: tenantID, ChannelID: channel.ID, Name: "Short", ZaloGroupID: "557", CustomerCode: "s084"},
		{ID: "sibling", TenantID: tenantID, ChannelID: channel.ID, Name: "Sibling", ZaloGroupID: "558", CustomerCode: "S084 - Thuần"},
		{ID: "accent", TenantID: tenantID, ChannelID: channel.ID, Name: "Accent", ZaloGroupID: "559", CustomerCode: "S084 - Cho Bao Ho"},
	}
	if err := database.Create(&groups).Error; err != nil {
		t.Fatal(err)
	}
	linked := models.CRMGroupCustomerCode{ID: "linked-full-code", TenantID: tenantID, GroupID: "secondary", CustomerCode: "S084 - Chợ Bảo Hộ"}
	if err := database.Create(&linked).Error; err != nil {
		t.Fatal(err)
	}
	match, err := personalZaloCustomerGroups(database, tenantID, "S084 - Chợ Bảo Hộ")
	if err != nil {
		t.Fatal(err)
	}
	matched := personalZaloCustomerGroupIDs(match)
	if len(matched) != 2 || !matched["555"] || !matched["556"] {
		t.Fatalf("unexpected CRM matches for full MA: %v", matched)
	}
	if match, err := personalZaloCustomerGroups(database, tenantID, "s084 - chợ bảo hộ"); err != nil || len(match) != 0 {
		t.Fatalf("ERP MA with different case matched: %v, %v", match, err)
	}
}

func TestPersonalZaloOrderReceiptRoutesToApprovedCustomerGroupMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.PersonalZaloThreadApproval{}, &models.ZaloCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	const tenantID, channelID, accountID = "receipt-tenant", "personal", "111"
	const approvedGroupID, unapprovedGroupID, oaGroupID = "555", "666", "777"
	createFacebookOAuthTenant(t, database, tenantID)
	if err := agentswitch.Set(database, tenantID, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	channels := []models.Channel{
		{ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Personal", ExternalID: accountID, IsActive: true,
			PersonalZaloAutoReplyEnabled: true, Metadata: `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`, CredentialsEncrypted: []byte("fixture")},
		{ID: "oa", TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA", ExternalID: "222", Metadata: "{}", CredentialsEncrypted: []byte("fixture")},
	}
	if err := database.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	groups := []models.CRMGroup{
		{ID: "crm-approved", TenantID: tenantID, Name: "Approved", ChannelID: channelID, ZaloGroupID: approvedGroupID},
		{ID: "crm-unapproved", TenantID: tenantID, Name: "Pending", ChannelID: channelID, ZaloGroupID: unapprovedGroupID, CustomerCode: "S084"},
		{ID: "crm-personal-overlap", TenantID: tenantID, Name: "Overlap", ChannelID: channelID, ZaloGroupID: oaGroupID, CustomerCode: "S084"},
		{ID: "crm-oa-owned", TenantID: tenantID, Name: "OA-owned", ChannelID: "oa", ZaloGroupID: oaGroupID, CustomerCode: "S084"},
	}
	if err := database.Create(&groups).Error; err != nil {
		t.Fatal(err)
	}
	link := models.CRMGroupCustomerCode{ID: "group-approval-link", TenantID: tenantID, GroupID: groups[0].ID, CustomerCode: "S084"}
	if err := database.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	approvals := []models.PersonalZaloThreadApproval{
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: approvedGroupID, Present: true, Status: personalZaloApproved, FirstSeenAt: now.Add(-time.Minute)},
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: oaGroupID, Present: true, Status: personalZaloApproved, FirstSeenAt: now.Add(-time.Minute)},
	}
	if err := database.Create(&approvals).Error; err != nil {
		t.Fatal(err)
	}
	var posts, notices atomic.Int64
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "account", TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID, ZaloUID: accountID, Status: "connected",
			}}})
		case "/api/v1/accounts/account/orders/receipt":
			posts.Add(1)
			var payload map[string]string
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["groupId"] != approvedGroupID || payload["caption"] != "Xác nhận đơn" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/accounts/account/orders/notice":
			notices.Add(1)
			var payload map[string]string
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["groupId"] != approvedGroupID ||
				payload["text"] != "Dạ đơn hàng DH0001 của anh/chị đang được giao ạ." || payload["channelId"] != channelID {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	sender := &personalZaloOrderDraftSender{cfg: &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}, database: database}
	recipients, err := sender.Recipients(t.Context(), tenantID, "S084", now)
	if err != nil || len(recipients) != 1 || recipients[0].GroupID != approvedGroupID || !recipients[0].CustomerDelivery {
		t.Fatalf("recipients = %+v, error = %v", recipients, err)
	}
	recipient := recipients[0]
	if err := sender.SendPage(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("a", 64), "receipt.png", []byte{1}, "Xác nhận đơn"); err != nil || posts.Load() != 1 {
		t.Fatalf("send = %v, posts = %d", err, posts.Load())
	}
	// A delivery list notice goes to the same group as plain text.
	notice := " Dạ đơn hàng DH0001 của anh/chị đang được giao ạ. "
	if err := sender.SendNotice(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("c", 64), notice); err != nil || notices.Load() != 1 {
		t.Fatalf("notice = %v, notices = %d", err, notices.Load())
	}
	owner := models.ZaloCustomer{ID: "new-owner", TenantID: tenantID, Name: "Shop owner", Status: crmowners.Approved}
	if err := database.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := crmowners.Set(t.Context(), database, tenantID, groups[0].ID, []string{owner.ID}, ""); err != nil {
		t.Fatal(err)
	}
	err = sender.SendNotice(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("e", 64), "Old notice with prices")
	if !errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) || notices.Load() != 1 {
		t.Fatalf("notice from a previously priced checkpoint = %v, gateway posts = %d", err, notices.Load())
	}
	err = sender.SendPage(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("f", 64), "receipt.png", []byte{1}, "Xác nhận đơn")
	if !errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) || posts.Load() != 1 {
		t.Fatalf("receipt from a previously priced checkpoint = %v, gateway posts = %d", err, posts.Load())
	}
	recipients, err = sender.Recipients(t.Context(), tenantID, "S084", now)
	if err != nil || len(recipients) != 1 || !recipients[0].HidePrices {
		t.Fatalf("rediscovered recipients = %+v, error = %v", recipients, err)
	}
	recipient = recipients[0]
	if err := database.Model(&approvals[0]).Update("status", personalZaloRejected).Error; err != nil {
		t.Fatal(err)
	}
	err = sender.SendPage(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("b", 64), "receipt.png", []byte{1}, "Xác nhận đơn")
	if !errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) || posts.Load() != 1 {
		t.Fatalf("revoked receipt send = %v, posts = %d", err, posts.Load())
	}
	err = sender.SendNotice(t.Context(), tenantID, "S084", now, recipient, strings.Repeat("d", 64), notice)
	if !errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) || notices.Load() != 1 {
		t.Fatalf("revoked notice send = %v, notices = %d", err, notices.Load())
	}
}
