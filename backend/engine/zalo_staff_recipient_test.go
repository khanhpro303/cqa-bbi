package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestZaloStaffRecipientSelection(t *testing.T) {
	for _, tt := range []struct {
		name       string
		raw        string
		kind       string
		id         string
		configured bool
		invalid    bool
	}{
		{name: "missing"},
		{name: "inherit", raw: "null"},
		{name: "disabled", raw: `{"kind":"none"}`, kind: "none", configured: true},
		{name: "group", raw: `{"kind":"group","id":" group-id "}`, kind: "group", id: "group-id", configured: true},
		{name: "staff", raw: `{"kind":"staff","id":"staff-id"}`, kind: "staff", id: "staff-id", configured: true},
		{name: "empty object", raw: `{}`, configured: true, invalid: true},
		{name: "wrong type", raw: `"group"`, configured: true, invalid: true},
		{name: "unknown kind", raw: `{"kind":"customer","id":"customer-id"}`, configured: true, invalid: true},
		{name: "missing staff ID", raw: `{"kind":"staff"}`, configured: true, invalid: true},
		{name: "disabled with ID", raw: `{"kind":"none","id":"staff-id"}`, configured: true, invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recipient, configured, err := ParseZaloStaffRecipient(json.RawMessage(tt.raw))
			if configured != tt.configured || (err != nil) != tt.invalid || recipient.Kind != tt.kind || recipient.ID != tt.id {
				t.Fatalf("recipient = %+v, configured = %v, err = %v", recipient, configured, err)
			}
		})
	}
}

func TestZaloStaffRecipientEventIsolation(t *testing.T) {
	metadata := `{"personal_zalo_handover_staff_id":"BB",
		"staff_request_zalo_recipient":{"kind":"staff","id":"support"},
		"ai_failure_zalo_recipient":{"kind":"staff","id":"ops"},
		"chat_memory_issue_zalo_recipient":{"kind":"group","id":"quality"}}`
	for key, want := range map[string]ZaloStaffRecipient{
		MetaStaffRequestZaloRecipient: {Kind: "staff", ID: "support"},
		MetaAIFailureZaloRecipient:    {Kind: "staff", ID: "ops"},
		MetaSessionIssueZaloRecipient: {Kind: "group", ID: "quality"},
	} {
		if got, configured := ReadZaloStaffRecipient(metadata, key); !configured || got != want {
			t.Errorf("%s = %+v, configured = %v, want %+v", key, got, configured, want)
		}
	}
	bad, configured := ReadZaloStaffRecipient(`{"ai_failure_zalo_recipient":{"kind":"group"}}`, MetaAIFailureZaloRecipient)
	if !configured || bad.Kind != "none" {
		t.Fatal("an invalid explicit recipient must not send to the legacy recipient")
	}
}

type fakeZaloStaffRequestSender struct {
	fakeAIFailureSender
}

func (s *fakeZaloStaffRequestSender) SendTrackedGroupMessage(ctx context.Context, groupID, text string) (string, error) {
	return "receipt", s.SendGroupMessage(ctx, groupID, text)
}

func TestMySQLIndependentZaloAlertRecipients(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	ctx := t.Context()
	savedRedis, savedSender, savedDestination := db.RedisClient, aiFailureSenderFor, aiFailureDestinationFor
	db.RedisClient = nil
	resetAIFailureLocal()
	sender := &fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}}
	var senderOA string
	aiFailureSenderFor = func(oa models.Channel) (aiFailureSender, error) {
		senderOA = oa.ID
		return sender, nil
	}
	var mails []string
	aiFailureDestinationFor = func(_ context.Context, _ string, _ notifications.OutputConfig) (notifications.Destination, error) {
		return notifications.Destination{Notifier: fakeAIFailureNotifier{sent: &mails}, Recipient: "ops@example.test"}, nil
	}
	t.Cleanup(func() {
		db.RedisClient, aiFailureSenderFor, aiFailureDestinationFor = savedRedis, savedSender, savedDestination
		resetAIFailureLocal()
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.NotificationLog{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	now := time.Now()
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "oa-" + tenant, IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	targetOA := oa
	targetOA.ID, targetOA.ExternalID, targetOA.Metadata = pkg.NewUUID(), "oa-notifications-"+tenant, "{}"
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal", ChannelType: "personal_zalo_import", ExternalID: "pz-" + tenant, IsActive: true, CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	support := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: targetOA.ID, ZaloUserID: "support", Name: "Support", Status: "active", CreatedAt: now, UpdatedAt: now}
	ops := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: targetOA.ID, ZaloUserID: "ops", Name: "Ops", Status: "active", CreatedAt: now, UpdatedAt: now}
	quality := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: targetOA.ID, Name: "Quality", ZaloGroupID: "quality", CreatedAt: now, UpdatedAt: now}
	legacy := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, Name: "Legacy", ZaloGroupID: "legacy", CreatedAt: now, UpdatedAt: now}
	metadata, err := json.Marshal(map[string]any{
		"handover_alert_group_id":     legacy.ID,
		MetaStaffRequestZaloRecipient: ZaloStaffRecipient{Kind: "staff", ID: support.ID},
		MetaAIFailureZaloRecipient:    ZaloStaffRecipient{Kind: "staff", ID: ops.ID},
		MetaSessionIssueZaloRecipient: ZaloStaffRecipient{Kind: "group", ID: quality.ID},
		MetaAIFailureOutputs:          []notifications.OutputConfig{{Type: "email", RouteID: "saved-email"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	oa.Metadata, personal.Metadata = string(metadata), string(metadata)
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: tenant, Settings: "{}"}, &oa, &targetOA, &personal, &support, &ops, &quality, &legacy} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	for _, channel := range []models.Channel{oa, personal} {
		if !deliverAIFailureAlert(ctx, AIFailure{TenantID: tenant, ChannelID: channel.ID, Task: AIFailureBotTask, Err: errors.New("failed"), Urgent: true}) ||
			!strings.Contains(sender.dms["ops"], channel.Name) || senderOA != targetOA.ID {
			t.Fatalf("%s AI failure did not reach ops: %+v", channel.ChannelType, sender.dms)
		}
		alert := SessionIssueAlert{TenantID: tenant, Channel: channel, SessionID: "session", Issues: []SessionIssue{{Type: "delivery", Severity: "high"}}}
		if channel.ChannelType == "zalo_oa" {
			if !NotifySessionIssues(ctx, sender, alert) {
				t.Fatal("OA summary warning was not sent")
			}
		} else if !NotifyPersonalSessionIssues(ctx, alert) {
			t.Fatal("personal summary warning was not sent")
		}
		if !strings.Contains(sender.groups["quality"], "Phiên chatbot") || senderOA != targetOA.ID {
			t.Fatalf("%s summary alert did not reach quality: %+v", channel.ChannelType, sender.groups)
		}
		selection, configured := ReadZaloStaffRecipient(channel.Metadata, MetaStaffRequestZaloRecipient)
		staffOA, staffID, isGroup, err := ResolveZaloStaffRecipient(ctx, tenant, selection)
		if !configured || err != nil || staffOA.ID != targetOA.ID || staffID != "support" || isGroup {
			t.Fatalf("%s staff request resolved to %q (%v): %v", channel.ChannelType, staffID, isGroup, err)
		}
	}
	if len(sender.groups) != 1 || len(sender.dms) != 1 || len(mails) != 2 {
		t.Fatalf("unexpected deliveries: groups=%v dms=%v mails=%d", sender.groups, sender.dms, len(mails))
	}
	if err := db.DB.Model(&oa).Update("metadata", `{"handover_alert_group_id":"`+legacy.ID+
		`","ai_failure_zalo_recipient":{"kind":"none"},"ai_failure_alert_outputs":[{"type":"email","route_id":"saved-email"}]}`).Error; err != nil {
		t.Fatal(err)
	}
	if !deliverAIFailureAlert(ctx, AIFailure{TenantID: tenant, ChannelID: oa.ID, Task: PromptIntentClassifier, Err: errors.New("failed"), Urgent: true}) ||
		len(sender.groups) != 1 || len(sender.dms) != 1 || len(mails) != 3 {
		t.Fatal("turning off Zalo for failures must leave email enabled and skip the default Zalo group")
	}

	t.Run("staff request delivery", func(t *testing.T) {
		db.RedisClient = unansweredHandoverTestRedis(t)
		defer func() { db.RedisClient = nil }()
		savedFactory := zaloStaffRequestSenderFor
		defer func() { zaloStaffRequestSenderFor = savedFactory }()
		requestSender := &fakeZaloStaffRequestSender{
			fakeAIFailureSender{groups: map[string]string{}, dms: map[string]string{}},
		}
		zaloStaffRequestSenderFor = func(oa models.Channel) (unansweredHandoverSender, error) {
			if oa.ID != targetOA.ID {
				t.Fatalf("staff request sent through OA %s, want %s", oa.ID, targetOA.ID)
			}
			return requestSender, nil
		}
		customerRequest := HandoverAlert{
			TenantID: tenant, Channel: oa, ZaloUserID: "customer",
			Message: "Cho em gặp nhân viên",
		}
		selection := ZaloStaffRecipient{Kind: "staff", ID: support.ID}
		if !NotifyZaloStaffRequest(t.Context(), customerRequest, selection, "", "request-turn") ||
			!strings.Contains(requestSender.dms["support"], customerRequest.Message) {
			t.Fatalf("customer request was not delivered to support: %+v", requestSender.dms)
		}
		if NotifyZaloStaffRequest(t.Context(), customerRequest, ZaloStaffRecipient{Kind: "none"}, "", "disabled-turn") ||
			len(requestSender.dms) != 1 || len(requestSender.groups) != 0 {
			t.Fatal("a disabled request sent a message")
		}
	})

	t.Run("rejects duplicate physical group aliases", func(t *testing.T) {
		duplicate := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID,
			Name: "Customer alias", ZaloGroupID: quality.ZaloGroupID, CustomerCode: "CUSTOMER-1"}
		if err := db.DB.Create(&duplicate).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Unscoped().Delete(&duplicate) })
		if _, _, _, err := ResolveZaloStaffRecipientChannel(ctx, tenant,
			ZaloStaffRecipient{Kind: "group", ID: quality.ID}); err == nil {
			t.Fatal("duplicate raw Zalo group ID must not be used for a configured fallback")
		}
	})
}
