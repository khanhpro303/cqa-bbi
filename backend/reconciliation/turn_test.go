package reconciliation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func TestReconciliationToolInputOnlySelectsPeriodAndAuthorizedCode(t *testing.T) {
	parsed, err := ParseToolInput(map[string]json.RawMessage{"period": json.RawMessage(`"2026-08"`),
		"customer_code": json.RawMessage(`"qa72"`)})
	if err != nil || parsed != (ToolInput{Year: 2026, Month: 8, Code: "QA72"}) {
		t.Fatalf("unexpected tool input: %#v, %v", parsed, err)
	}
	for _, raw := range []string{
		`{}`, `{"period":"0000-01"}`, `{"period":"2026-13"}`, `{"period":8}`,
		`{"period":"2026-08","recipient":"outside"}`, `{"period":"2026-08","customer_code":"QA72*"}`,
	} {
		var args map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseToolInput(args); err == nil {
			t.Errorf("unexpectedly accepted %s", raw)
		}
	}
}

func TestReconciliationReceiptBindsTargetAcrossModes(t *testing.T) {
	grant := turnGrant{Target: Target{TenantID: "tenant", ChannelID: "channel",
		AccountExternalID: "account", SenderID: "customer", GroupID: "group", Mode: ModeChatbot},
		MessageID: "123"}
	k := grant.key()
	grant.Target.Mode = ModeInternbot
	if grant.key() != k {
		t.Fatal("switching modes reset the receipt for the same inbound request")
	}
	grant.Target.GroupID = ""
	if grant.key() == k {
		t.Fatal("request keys were shared between a direct chat and a group")
	}
	grant.Target.GroupID = "group"
	grant.Target.TenantID = "other-tenant"
	if grant.key() == k {
		t.Fatal("request keys were shared across tenants")
	}
}

type reconciliationReadFixture map[string]string

func (f reconciliationReadFixture) DialHook(next redis.DialHook) redis.DialHook { return next }
func (f reconciliationReadFixture) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (f reconciliationReadFixture) ProcessHook(_ redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		get, ok := cmd.(*redis.StringCmd)
		if !ok || cmd.Name() != "get" {
			return fmt.Errorf("unexpected Redis command %s", cmd.Name())
		}
		value, ok := f[cmd.Args()[1].(string)]
		if !ok {
			return redis.Nil
		}
		get.SetVal(value)
		return nil
	}
}

func TestReconciliationPersonalPreflightChecksExactLiveGrantAndRevocation(t *testing.T) {
	const channelMetadata = `{"chatbot_mode":"chatbot","sync_scope":"all"}`
	target := Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200", Mode: ModeChatbot}
	const customerCode = "QA72"
	grant := turnGrant{Target: target, MessageID: "300",
		CustomerID: "customer", ChannelPolicy: sha256.Sum256([]byte(channelMetadata))}
	grantID := uuid.NewString()
	encoded, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZALO_RECONCILIATION_TENANT_ID", target.TenantID)
	t.Setenv("ZALO_RECONCILIATION_MODES", ModeChatbot)
	t.Setenv("ZALO_RECONCILIATION_DRIVE_ROOT_ID", "folder")
	t.Setenv("ZALO_RECONCILIATION_PERIOD_CELL", "A1")
	t.Setenv("ZALO_RECONCILIATION_CUSTOMER_CELL", "A2")
	t.Setenv("ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE", "/unused-in-this-test")

	store := reconciliationReadFixture{grantKey(grantID): string(encoded), grant.key(): "processing",
		grantKey(grantID) + ":delivery": customerCode}
	client := redis.NewClient(&redis.Options{Addr: "test-network-unused"})
	client.AddHook(store)
	previousDB, previousRedis := db.DB, db.RedisClient
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = client.Close()
	})
	db.RedisClient = client
	managed := true
	verifiedAt := time.Now()
	db.DB = reconciliationAccessFixture(t, func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *models.Channel:
			*row = models.Channel{ID: target.ChannelID, TenantID: target.TenantID, ExternalID: target.AccountExternalID,
				ChannelType: "personal_zalo_import", IsActive: true, PersonalZaloAutoReplyEnabled: true, Metadata: channelMetadata}
		case *models.AppSetting:
			*row = models.AppSetting{TenantID: target.TenantID, SettingKey: agentswitch.SettingKey, ValuePlain: "true"}
		case *models.PersonalZaloThreadApproval:
			*row = models.PersonalZaloThreadApproval{ChannelID: target.ChannelID, AccountExternalID: target.AccountExternalID,
				ThreadType: "user", ThreadID: target.SenderID, Status: "approved", Present: true}
		case *models.PersonalZaloIdentityLink:
			*row = models.PersonalZaloIdentityLink{TenantID: target.TenantID, ChannelID: target.ChannelID,
				AccountExternalID: target.AccountExternalID, SenderID: &target.SenderID, Kind: "customer",
				TargetID: grant.CustomerID, VerifiedAt: &verifiedAt}
		case *[]models.ZaloCustomer:
			if !managed {
				return
			}
			*row = []models.ZaloCustomer{{ID: grant.CustomerID, TenantID: target.TenantID, Status: "approved",
				CustomerCode: customerCode, NeedsManagement: true}}
		case *[]string:
			// This fixture uses a legacy customer code stored on the approved row.
		default:
			t.Fatalf("unexpected read: %s", tx.Statement.SQL.String())
		}
	})
	permission := &engine.GroupPermissionContext{TenantID: target.TenantID, AgentType: "public",
		ChannelID: target.ChannelID, ZaloUserID: target.SenderID, AgentKey: "existing-agent", ReconciliationTurnID: grantID, AgentTools: []string{ToolName}}
	if !AvailableForTurn(t.Context(), permission, ToolName) || !ValidatePersonalDelivery(t.Context(), grantID, target, grant.MessageID) {
		t.Fatal("valid exact delivery proof failed")
	}
	groupGrant := grant
	groupGrant.Target.GroupID = "group"
	groupEncoded, err := json.Marshal(groupGrant)
	if err != nil {
		t.Fatal(err)
	}
	store[grantKey(grantID)] = string(groupEncoded)
	groupTarget := target
	groupTarget.GroupID = "group"
	if AvailableForTurn(t.Context(), permission, ToolName) || ValidatePersonalDelivery(t.Context(), grantID, groupTarget, grant.MessageID) {
		t.Fatal("stored group grant exposed a financial tool or delivery after group access was disabled")
	}
	store[grantKey(grantID)] = string(encoded)
	other := target
	other.GroupID = "unrelated"
	if ValidatePersonalDelivery(t.Context(), grantID, other, grant.MessageID) ||
		ValidatePersonalDelivery(t.Context(), grantID, target, "different message") {
		t.Fatal("delivery proof escaped its message or thread")
	}
	store[grant.key()] = "sent"
	if ValidatePersonalDelivery(t.Context(), grantID, target, grant.MessageID) {
		t.Fatal("completed proof accepted for another send")
	}
	store[grant.key()] = "processing"
	managed = false
	if ValidatePersonalDelivery(t.Context(), grantID, target, grant.MessageID) {
		t.Fatal("revoked customer remained eligible")
	}
	delete(store, grantKey(grantID))
	if AvailableForTurn(t.Context(), permission, ToolName) {
		t.Fatal("expired grant still lists reconciliation tool")
	}
}
