package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestZaloHarnessParityMySQL(t *testing.T) {
	tenant, _, _ := setupSePayMySQL(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	add := func(v any) { t.Helper(); must(db.DB.Create(v).Error) }
	oa := models.Channel{ID: pkg.NewUUID(), Name: "OA", ChannelType: "zalo_oa", TenantID: tenant, ExternalID: "88701", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fake")}
	p := models.Channel{ID: pkg.NewUUID(), Name: "Personal", ChannelType: "personal_zalo_import", TenantID: tenant, ExternalID: "88702", IsActive: true, PersonalZaloAutoReplyEnabled: true, Metadata: `{"personal_zalo_alert_confirmed_groups":["88704"],"personal_zalo_notification_groups":["88704"]}`, CredentialsEncrypted: []byte("fake")}
	manager, staff := pkg.NewUUID(), pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", p.ID).Delete(&models.PersonalZaloThreadApproval{})
		for _, row := range []any{&models.ZaloWhitelist{}, &models.UserTenant{}, &models.CRMGroup{}, &models.Channel{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Where("id IN ?", []string{manager, staff}).Delete(&models.User{})
	})
	add(&oa)
	add(&p)
	group := models.CRMGroup{ID: pkg.NewUUID(), Name: "Customer", ChannelID: oa.ID, ZaloGroupID: "88703", CustomerCode: "KH-TEST", TenantID: tenant}
	add(&group)
	add(&models.PersonalZaloThreadApproval{ChannelID: p.ID, AccountExternalID: p.ExternalID, ThreadType: "group", ThreadID: "88704", Present: true, Status: "approved", FirstSeenAt: time.Now()})
	add(&models.CRMGroup{ID: pkg.NewUUID(), Name: "Customer personal", ChannelID: p.ID, ZaloGroupID: "88704", CustomerCode: "KH-TEST", TenantID: tenant})
	create := func(id, group string) int {
		body := fmt.Sprintf(`{"name":"Test incoming","job_type":"sepay_transfer_notify","schedule_type":"event","output_schedule":"instant","rules_config":{"directions":["in"]},"outputs":[{"type":"zalo","channel_id":%q,"group_id":%q}]}`, id, group)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "owner")
		c.Request = httptest.NewRequest("POST", "/jobs", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		CreateJob(c)
		return w.Code
	}
	t.Run("SePay_customer_group", func(t *testing.T) {
		codeOA := create(oa.ID, group.ID)
		codePersonal := create(p.ID, "88704")
		_, _, _, err := engine.ResolveZaloStaffRecipientChannel(ctx, tenant, engine.ZaloStaffRecipient{Kind: "group", ID: group.ID})
		if err == nil || codeOA != 400 || codePersonal != 400 {
			t.Error("customer group accepted for incoming bank alerts")
		}
	})
	t.Run("knowledge_preview", func(t *testing.T) {
		var names []string
		must(knowledgePreviewChannelsQuery(ctx, tenant).Pluck("name", &names).Error)
		if len(names) != 2 {
			t.Error("missing active channel")
		}
	})
	for id, role := range map[string]string{manager: "admin", staff: "member"} {
		add(&models.User{ID: id, Name: role, Email: id + "@example.test"})
		add(&models.UserTenant{UserID: id, TenantID: tenant, Role: role})
	}
	employee := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, Name: "Staff", UserID: staff, ChannelID: p.ID, ZaloUserID: "88705", Status: "active"}
	add(&employee)
	approval := models.PersonalZaloThreadApproval{ChannelID: p.ID, AccountExternalID: p.ExternalID, ThreadType: "user", ThreadID: "88705", Present: true, Status: "approved", FirstSeenAt: time.Now()}
	add(&approval)
	t.Run("assignee_picker", func(t *testing.T) {
		web, err := casework.ListAssignableManagedStaff(ctx, tenant, manager)
		must(err)
		direct, err := casework.ListAssignableManagedStaffForChannel(ctx, tenant, manager, p.ID)
		must(err)
		if len(web) != 1 || len(direct) != 1 || web[0].UserID != staff {
			t.Error("personal-only employee missing on web")
		}
	})
	t.Run("personal_work_group", func(t *testing.T) {
		var team models.CRMGroup
		must(db.DB.Where("tenant_id=? AND channel_id=?", tenant, p.ID).Take(&team).Error)
		must(db.DB.Model(&team).Update("customer_code", "").Error)
		add(&models.CRMGroupEmployee{GroupID: team.ID, ZaloWhitelistID: employee.ID})
		t.Cleanup(func() { db.DB.Where("group_id=?", team.ID).Delete(&models.CRMGroupEmployee{}) })
		choices, err := casework.ListManagedWorkDeliveryGroups(ctx, tenant, manager)
		must(err)
		if len(choices) != 1 || choices[0].ID != team.ID {
			t.Fatalf("missing confirmed team: %v", choices)
		}
		dest, err := casework.ManagedWorkGroupDestination(ctx, tenant, team.ID, manager, staff, employee.ID)
		must(err)
		if dest.MentionUserID != employee.ZaloUserID || dest.Channel.ID != p.ID || len(dest.ExpectedMemberUserIDs) != 1 {
			t.Fatal("wrong personal roster")
		}
		if notifications.OutputChannelType(ctx, tenant, notifications.OutputConfig{Type: "zalo", ChannelID: p.ID}) != "personal_zalo_import" {
			t.Fatal("wrong transport")
		}
		target, _, err := engine.ResolveInternalAlertGroup(ctx, oa, team.ID, "", "", nil)
		must(err)
		if target.ID != p.ID {
			t.Fatal("cross-account alert lost its channel")
		}
		var sent atomic.Int32
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.Method + " " + req.URL.Path {
			case "GET /api/v1/accounts":
				fmt.Fprintf(w, `{"accounts":[{"id":"bound","tenantId":%q,"channelId":%q,"accountExternalId":"88702","zaloUid":"88702","status":"connected"}]}`, tenant, p.ID)
			case "POST /api/v1/accounts/bound/orders/notice":
				var payload struct{ ChannelID, GroupID, AccountExternalID string }
				if json.NewDecoder(req.Body).Decode(&payload) != nil || payload.ChannelID != p.ID || payload.GroupID != "88704" || payload.AccountExternalID != p.ExternalID {
					t.Error("wrong account or group for OA fallback")
				}
				sent.Add(1)
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("unexpected request %s", req.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer gateway.Close()
		t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
		t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("t", 32))
		t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
		t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
		t.Setenv("DB_PASSWORD", "fixture")
		source := oa
		source.Metadata = fmt.Sprintf(`{"handover_alert_group_id":%q}`, team.ID)
		alert := engine.HandoverAlert{TenantID: tenant, Channel: source, ZaloUserID: "811", DedupeKey: pkg.NewUUID()}
		if !engine.NotifyHandover(ctx, nil, alert) || sent.Load() != 1 {
			t.Error("OA handover failed to reach personal group")
		}
		must(db.DB.Where("channel_id=? AND thread_type=?", p.ID, "group").Model(&models.PersonalZaloThreadApproval{}).Update("present", false).Error)
		alert.DedupeKey = pkg.NewUUID()
		if engine.NotifyHandover(ctx, nil, alert) || sent.Load() != 1 {
			t.Error("handover sent after group removal")
		}
		if _, err := casework.ManagedWorkGroupDestination(ctx, tenant, team.ID, manager, staff, employee.ID); err == nil {
			t.Error("absent group remained eligible")
		}
	})
	t.Run("revoked_staff", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{"personal_zalo_handover_staff_id": employee.ID})
		p.Metadata = string(raw)
		approved, err := (&ownerNoticeSender{}).staffDestination(ctx, []models.Channel{p})
		must(err)
		must(db.DB.Model(&approval).Update("present", false).Error)
		_, err = casework.ResolveManagedWorkDeliveryTarget(ctx, tenant, p.ID, staff)
		_, _, _, alertErr := engine.ResolveZaloStaffRecipientChannel(ctx, tenant, engine.ZaloStaffRecipient{Kind: "staff", ID: employee.ID})
		_, fallbackErr := (&ownerNoticeSender{}).staffDestination(ctx, []models.Channel{p})
		must(db.DB.Model(&approval).Updates(map[string]any{"present": true, "status": "rejected"}).Error)
		var sent atomic.Int32
		t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("t", 32))
		mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /api/v1/accounts":
				fmt.Fprintf(w, `{"accounts":[{"id":"fixture","tenantId":"%s","channelId":"%s","accountExternalId":"88702","zaloUid":"88702","status":"connected"}]}`, tenant, p.ID)
			case "POST /api/v1/accounts/fixture/orders/notice":
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["userId"] != "88705" {
					t.Errorf("bad fixture: %v", err)
				}
				sent.Add(1)
				w.WriteHeader(204)
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
				w.WriteHeader(404)
			}
		}))
		defer mock.Close()
		sender := ownerNoticeSender{cfg: &config.Config{PersonalZaloGatewayBaseURL: mock.URL}}
		target, resolveErr := sender.staffDestination(ctx, []models.Channel{p})

		if resolveErr == nil {
			_ = sender.sendToStaff(ctx, target, "mock", cloudifyorders.OwnerNotice{TenantID: tenant, DeliveryID: "mock-id"})
		}
		if sender.sendToStaff(ctx, approved, "mock", cloudifyorders.OwnerNotice{TenantID: tenant, DeliveryID: "queued"}) == nil || sent.Load() != 0 || resolveErr == nil || err == nil || alertErr == nil || fallbackErr == nil {
			t.Error("staff route still resolved without current approval")
		}
	})
	t.Run("Job_target", func(t *testing.T) {
		raw, _ := json.Marshal([]notifications.OutputConfig{{Type: "zalo", ChannelID: oa.ID, GroupID: group.ID}})
		if notifications.ValidateZaloOutputs(ctx, tenant, string(raw)) == nil {
			t.Error("accepted customer group")
		}
		must(db.DB.Model(&group).Update("customer_code", "").Error)
		must(notifications.ValidateZaloOutputs(ctx, tenant, string(raw)))
		add(&models.CRMGroup{ID: pkg.NewUUID(), Name: "Alias", ChannelID: p.ID, ZaloGroupID: group.ZaloGroupID, CustomerCode: "C", TenantID: tenant})
		if notifications.ValidateZaloOutputs(ctx, tenant, string(raw)) == nil {
			t.Error("accepted customer alias")
		}
	})
}
