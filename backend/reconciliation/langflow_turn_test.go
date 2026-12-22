package reconciliation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

type flowRedisFixture struct {
	reconciliationReadFixture
	mu sync.Mutex
}

func (f *flowRedisFixture) ProcessHook(_ redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		args := cmd.Args()
		switch cmd.Name() {
		case "get":
			return f.reconciliationReadFixture.ProcessHook(nil)(ctx, cmd)
		case "set":
			key := args[1].(string)
			once, isSetNX := cmd.(*redis.BoolCmd)
			if isSetNX && f.reconciliationReadFixture[key] != "" {
				once.SetVal(false)
				return nil
			}
			switch value := args[2].(type) {
			case []byte:
				f.reconciliationReadFixture[key] = string(value)
			case string:
				f.reconciliationReadFixture[key] = value
			default:
				return fmt.Errorf("unexpected fixture value type %T", value)
			}
			if isSetNX {
				once.SetVal(true)
			} else {
				cmd.(*redis.StatusCmd).SetVal("OK")
			}
		case "evalsha":
			cmd.(*redis.Cmd).SetVal(int64(1))
		case "del":
			for _, arg := range args[1:] {
				delete(f.reconciliationReadFixture, arg.(string))
			}
		default:
			return fmt.Errorf("unsupported command %s", cmd.Name())
		}
		return nil
	}
}

func TestExistingAgentReconciliationSkillBindsReceiptAndRendersNumericSummary(t *testing.T) {
	t.Setenv("ZALO_RECONCILIATION_TENANT_ID", "tenant")
	t.Setenv("ZALO_RECONCILIATION_MODES", ModeOA)
	t.Setenv("ZALO_RECONCILIATION_DRIVE_ROOT_ID", "test-folder")
	t.Setenv("ZALO_RECONCILIATION_PERIOD_CELL", "A1")
	t.Setenv("ZALO_RECONCILIATION_CUSTOMER_CELL", "A2")
	t.Setenv("ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE", "/not-needed-by-mock")
	target := Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200", Mode: ModeOA}
	oldDB, oldRedis := db.DB, db.RedisClient
	client := redis.NewClient(&redis.Options{Addr: "not-used"})
	fixture := &flowRedisFixture{reconciliationReadFixture: reconciliationReadFixture{}}
	client.AddHook(fixture)
	db.RedisClient = client
	t.Cleanup(func() {
		db.DB, db.RedisClient = oldDB, oldRedis
		_ = client.Close()
	})
	managed := true
	db.DB = reconciliationAccessFixture(t, func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *models.Channel:
			*row = models.Channel{ID: target.ChannelID, TenantID: target.TenantID, ExternalID: target.AccountExternalID,
				ChannelType: "zalo_oa", IsActive: true, AutoReplyEnabled: true}
		case *models.AppSetting:
			*row = models.AppSetting{TenantID: target.TenantID, SettingKey: agentswitch.SettingKey, ValuePlain: "true"}
		case *[]models.AppSetting:
			prompt, _ := engine.LookupTaskPrompt(engine.PromptReconciliationSkill)
			if !slices.Contains(tx.Statement.Vars, any(prompt.SettingKey())) {
				t.Fatalf("unexpected task prompt read: %s", tx.Statement.SQL.String())
			}
		case *[]models.ZaloCustomer:
			*row = []models.ZaloCustomer{{ID: "customer", ZaloUserID: target.SenderID, TenantID: target.TenantID,
				Status: "approved", CustomerCode: "QA72", NeedsManagement: managed}}
		case *[]string:
		default:
			t.Fatalf("unexpected read: %s", tx.Statement.SQL.String())
		}
	})
	p := engine.GroupPermissionContext{AgentKey: "support-agent", AgentType: "public", TenantID: target.TenantID,
		ChannelID: target.ChannelID, ZaloUserID: target.SenderID, TurnID: "other-mcp-grant",
		AgentTools: []string{SummaryToolName, "search_knowledge"}}
	ctx := t.Context()
	id := BeginSkill(ctx, target, "test-message", time.Now(), &p)
	if id == "" || p.AgentKey != "support-agent" || p.TurnID != "other-mcp-grant" || !p.ToolAllowed("search_knowledge") {
		t.Fatal("reconciliation should supplement the selected agent without changing its scope")
	}
	if !AvailableForTurn(ctx, &p, SummaryToolName) || AvailableForTurn(ctx, &p, ToolName) {
		t.Fatal("signed allowlist must limit the skill")
	}
	other := p
	other.ZaloUserID = "wrong-user"
	if AvailableForTurn(ctx, &other, SummaryToolName) {
		t.Fatal("grant escaped its sender")
	}
	if !strings.Contains(SkillGuide(ctx, id), SummaryToolName) || FinishSkill(ctx, nil, id).Handled {
		t.Fatal("a turn with no tool result must continue its ordinary path")
	}
	fixture.reconciliationReadFixture[grantKey(id)+":summary"] = "QA72"
	fixture.reconciliationReadFixture[grantKey(id)+":summary-display"] =
		`{"period":"2026-08","fields":[{"label":"Doanh số thuần","value":1234567,"unit":"VND"},{"label":"Tổng cashback","value":12345.67,"unit":"VND"}]}`
	result := FinishSkill(ctx, nil, id)
	if !result.Handled || !strings.Contains(result.Reply, "1.234.567 VND") || !strings.Contains(result.Reply, "12.345,67 VND") {
		t.Fatalf("unexpected verified response: %#v", result)
	}
	managed = false
	if result := FinishSkill(ctx, nil, id); !result.Handled || result.Reply != "" {
		t.Fatal("revoked access must suppress the prepared response")
	}
	EndSkill(ctx, id)
	if AvailableForTurn(ctx, &p, SummaryToolName) {
		t.Fatal("grant survived completion")
	}
}
