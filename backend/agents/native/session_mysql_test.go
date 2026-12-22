package native

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// A native turn is one agent session: its reasoning note, the calls the
// runtime answers itself (a refusal) and the answer. Calls that reach the
// MCP server are recorded there, not twice.
func TestNativeTurnRecordsItsSessionMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN is required")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSessionLink{}, &models.AgentSetup{}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	agentsession.Enable(ctx, database)

	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("Em tra công nợ trước.", 1000, call("c1", "lookup_debt", `{"search":"tháng này"}`), call("c2", "lookup_order", `{}`)),
		reply("Dạ, công nợ là 0đ ạ.", 1500),
	}}
	tools := &fakeTools{listed: catalog}
	agent := debtAgent()
	agent.TenantID, agent.ID = "t1", uuid.NewString()
	permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{TenantID: "t1", AgentKey: agent.Key, AgentTools: agent.Tools},
		"01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}}
	if _, err := newRuntime(model, tools).Run(agents.WithSetup(context.Background(), plan.Setup(agents.TierPublic, false, false, nil)), agents.RunInput{
		Agent: agent, Tier: agents.TierPublic, SessionID: "conv-1", SenderID: "khach-1", Input: "nợ bao nhiêu",
		AgentToken: "agent-public", PermissionToken: permission,
	}); err != nil {
		t.Fatal(err)
	}

	provider := agentsession.Recorded{DB: database}
	var events []agentsession.EventView
	var session *agentsession.Session
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		rows, _ := provider.List(context.Background(), agentsession.Viewer{TenantID: "t1"}, agentsession.Query{AgentID: agent.ID, Limit: 50})
		for _, row := range rows {
			s, e, err := provider.Get(context.Background(), agentsession.Viewer{TenantID: "t1"}, row.ID)
			if err == nil && s.Status == agentsession.StatusSucceeded && s.Agent.ID == agent.ID {
				session, events = s, e
			}
		}
		if session != nil {
			break
		}
	}
	if session == nil {
		t.Fatal("native turn not recorded")
	}
	if session.Runtime != agentsession.RuntimeNative || session.Requester == nil || session.Requester.ID != "khach-1" ||
		session.Agent.Model != "openai/gpt-5-mini-2025" || session.Usage == nil || session.Usage.InputTokens != 2500 || session.Answer != "Dạ, công nợ là 0đ ạ." {
		t.Fatalf("session = %+v", session)
	}
	kept, err := agentsession.Setups(context.Background(), database, "t1", []string{session.Agent.Setup})
	if body := kept[session.Agent.Setup]; err != nil || !strings.Contains(body, agent.ID) {
		t.Errorf("setup %q = %q %v", session.Agent.Setup, body, err)
	}
	var got []string
	for _, e := range events {
		got = append(got, e.Kind+":"+e.Tool+":"+e.Status)
	}
	// lookup_debt went to the MCP server (recorded there); lookup_order is
	// not the agent's tool and the runtime refused it itself.
	if want := "request::,thinking::,tool:lookup_order:blocked,answer::"; strings.Join(got, ",") != want {
		t.Fatalf("events = %s\nwant     %s", strings.Join(got, ","), want)
	}
}

func TestNativeSePayTurnSuppressesRecording(t *testing.T) {
	model := &scriptedModel{replies: []ai.ToolChatResponse{reply("Dạ, đã tra xong.", 10)}}
	runtime := newRuntime(model, &fakeTools{listed: catalog})
	resolve := runtime.Models
	runtime.Models = func(ctx context.Context, tenantID, provider, modelID string) (Model, error) {
		if !agentsession.RecordingSuppressed(ctx) {
			t.Error("the SePay turn did not suppress in-process tool recording")
		}
		return resolve(ctx, tenantID, provider, modelID)
	}
	agent := debtAgent()
	agent.Audience = agents.AudienceStaff
	agent.Options.SePayLookup = true
	res, err := runtime.Run(context.Background(), agents.RunInput{
		Agent: agent, Tier: agents.TierPrivate, Input: "Tra cứu giao dịch", AgentToken: "fixture",
	})
	if err != nil || res.Text != "Dạ, đã tra xong." {
		t.Fatalf("SePay turn = %+v, %v", res, err)
	}
}
