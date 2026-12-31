package agents

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type idleRuntime struct{}

func (idleRuntime) Run(context.Context, RunInput) (RunResult, error) { return RunResult{}, nil }

// withNativeRuntime installs a native runtime and a server configuration of
// which the test sets the shared Langflow connection.
func withNativeRuntime(t *testing.T, flowURL, flowID string) {
	t.Helper()
	previous, had := RuntimeFor(RuntimeNative)
	RegisterRuntime(RuntimeNative, idleRuntime{})
	t.Cleanup(func() {
		RegisterRuntime(RuntimeNative, nil)
		if had {
			RegisterRuntime(RuntimeNative, previous)
		}
	})
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "test")
	t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")
	t.Setenv("LANGFLOW_API_URL", flowURL)
	t.Setenv("LANGFLOW_FLOW_ID", flowID)
	t.Setenv("LANGFLOW_PUBLIC_FLOW_ID", "")
	t.Setenv("LANGFLOW_API_KEY", "shared-langflow-key")
}

func setSetting(t *testing.T, tenantID, key, value string) {
	t.Helper()
	must(t, db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).Delete(&models.AppSetting{}).Error)
	must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error)
}

// A new agent starts on the company's default model where that can answer, and
// on Langflow only where nothing else can.
func TestRuntimeForNewAgentMySQL(t *testing.T) {
	connectTestMySQL(t)
	langflow := NewAgentRuntime{Runtime: RuntimeLangflow}
	openai := NewAgentRuntime{Runtime: RuntimeNative, Provider: "openai", Model: "gpt-5-mini"}
	for _, tc := range []struct {
		name, flowURL, flowID string
		settings              map[string]string
		noNative, badKey      bool
		want                  NewAgentRuntime
	}{
		{name: "key of the default provider", flowURL: "http://langflow", flowID: "f",
			settings: map[string]string{"ai_provider": "openai", "ai_model": "gpt-5-mini", "ai_api_key_openai": "k"}, want: openai},
		{name: "key of another provider only", flowURL: "http://langflow", flowID: "f",
			settings: map[string]string{"ai_provider": "openai", "ai_model": "gpt-5-mini", "ai_api_key_gemini": "k"}, want: langflow},
		{name: "no key, a flow", flowURL: "http://langflow", flowID: "f",
			settings: map[string]string{"ai_provider": "openai", "ai_model": "gpt-5-mini"}, want: langflow},
		{name: "no key, no flow", settings: map[string]string{"ai_provider": "openai", "ai_model": "gpt-5-mini"}, want: openai},
		{name: "a default the agent editor would refuse", settings: map[string]string{"ai_provider": "9router", "ai_api_key_9router": "k"}, want: langflow},
		{name: "a key that cannot be read", flowURL: "http://langflow", flowID: "f", badKey: true,
			settings: map[string]string{"ai_provider": "openai", "ai_model": "gpt-5-mini"}, want: langflow},
		{name: "no native runtime", settings: map[string]string{"ai_provider": "openai", "ai_api_key_openai": "k"}, noNative: true, want: langflow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withNativeRuntime(t, tc.flowURL, tc.flowID)
			if tc.noNative {
				RegisterRuntime(RuntimeNative, nil)
			}
			tenantID, _ := seedTenant(t, "", "")
			for key, value := range tc.settings {
				setSetting(t, tenantID, key, value)
			}
			if tc.badKey {
				must(t, db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenantID, SettingKey: "ai_api_key_openai", ValueEncrypted: []byte("not a ciphertext")}).Error)
			}
			got := RuntimeForNewAgent(tenantID)
			got.flows = false // read by startOn only
			if got != tc.want {
				t.Errorf("new agent starts on %+v, want %+v", got, tc.want)
			}
		})
	}
}

func agentByKey(t *testing.T, tenantID, key string) Agent {
	t.Helper()
	var row models.AIAgent
	must(t, db.DB.Where("tenant_id = ? AND `key` = ?", tenantID, key).Take(&row).Error)
	return FromModel(row)
}

func TestFirstAgentsStartNativeMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	withNativeRuntime(t, "http://langflow", "shared-flow")
	useOpenAI := func(tenantID string) {
		setSetting(t, tenantID, "ai_provider", "openai")
		setSetting(t, tenantID, "ai_model", "gpt-5-mini")
		setSetting(t, tenantID, "ai_api_key_openai", "k")
	}
	isNative := func(a Agent) bool {
		return a.Runtime == RuntimeNative && a.Provider == "openai" && a.Model == "gpt-5-mini"
	}

	// The company's prompt is kept; the agent without one gets a first prompt.
	fresh, _ := seedTenant(t, "Prompt khách", "")
	useOpenAI(fresh)
	must(t, SetEnabled(ctx, fresh, "admin", true))
	if a := agentByKey(t, fresh, LegacyCustomerAgentKey); !isNative(a) || a.SystemPrompt != "Prompt khách" {
		t.Errorf("customer agent = %s %s/%s %q", a.Runtime, a.Provider, a.Model, a.SystemPrompt)
	}
	if a := agentByKey(t, fresh, LegacyStaffAgentKey); !isNative(a) || a.SystemPrompt != firstStaffPrompt {
		t.Errorf("staff agent = %s %s/%s %q", a.Runtime, a.Provider, a.Model, a.SystemPrompt)
	}

	// An agent that exists keeps its runtime, however often the switch turns.
	must(t, db.DB.Model(&models.AIAgent{}).Where("tenant_id = ? AND `key` = ?", fresh, LegacyStaffAgentKey).
		Updates(map[string]any{"runtime": RuntimeLangflow, "provider": "", "model": ""}).Error)
	must(t, SetEnabled(ctx, fresh, "admin", false))
	must(t, SetEnabled(ctx, fresh, "admin", true))
	if a := agentByKey(t, fresh, LegacyStaffAgentKey); a.Runtime != RuntimeLangflow {
		t.Errorf("turning on again moved an existing agent to %s", a.Runtime)
	}

	// The company's own flow writes the prompt its agent has not: it stays.
	ownFlow, _ := seedTenant(t, "", "Prompt nội bộ")
	useOpenAI(ownFlow)
	setSetting(t, ownFlow, "ai_engine_langflow_public_flow_id", "own-public-flow")
	setSetting(t, ownFlow, "ai_engine_langflow_flow_id", "own-staff-flow")
	must(t, SetEnabled(ctx, ownFlow, "admin", true))
	if a := agentByKey(t, ownFlow, LegacyCustomerAgentKey); a.Runtime != RuntimeLangflow || a.SystemPrompt != "" {
		t.Errorf("customer agent of a flow with its own prompt = %s %q", a.Runtime, a.SystemPrompt)
	}
	if a := agentByKey(t, ownFlow, LegacyStaffAgentKey); !isNative(a) || a.SystemPrompt != "Prompt nội bộ" {
		t.Errorf("staff agent with a prompt = %s %q", a.Runtime, a.SystemPrompt)
	}

	// A flow left behind by a server that is gone cannot answer.
	t.Setenv("LANGFLOW_API_URL", "")
	noServer, _ := seedTenant(t, "", "")
	useOpenAI(noServer)
	setSetting(t, noServer, "ai_engine_langflow_public_flow_id", "old-public-flow")
	must(t, SetEnabled(ctx, noServer, "admin", true))
	if a := agentByKey(t, noServer, LegacyCustomerAgentKey); !isNative(a) || a.SystemPrompt != firstCustomerPrompt {
		t.Errorf("customer agent without a Langflow server = %s %q", a.Runtime, a.SystemPrompt)
	}
	t.Setenv("LANGFLOW_API_URL", "http://langflow")

	// A bot that was answering on Langflow becomes agents on Langflow.
	oldBot, _ := seedTenant(t, "Prompt khách", "Prompt nội bộ")
	useOpenAI(oldBot)
	setSetting(t, oldBot, agentswitch.SettingKey, "true")
	reset := func() {
		must(t, db.DB.Where(&models.DataMigration{Key: singleSwitchMigrationKey}).Delete(&models.DataMigration{}).Error)
	}
	reset()
	t.Cleanup(reset)
	must(t, MigrateSingleSwitch(ctx))
	for _, key := range []string{LegacyCustomerAgentKey, LegacyStaffAgentKey} {
		if a := agentByKey(t, oldBot, key); a.Runtime != RuntimeLangflow {
			t.Errorf("the move to one switch put %s on %s", key, a.Runtime)
		}
	}
}
