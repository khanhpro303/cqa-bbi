package native

import (
	"context"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

type sepayTestTokens struct {
	connected        bool
	status, accessed []string
}

func (s *sepayTestTokens) Status(_ context.Context, tenantID string) (sepay.Status, error) {
	s.status = append(s.status, tenantID)
	return sepay.Status{Connected: s.connected}, nil
}

func (s *sepayTestTokens) AccessToken(_ context.Context, tenantID string) (string, error) {
	s.accessed = append(s.accessed, tenantID)
	return "", sepay.ErrReconnect
}

func TestSePayToolsOnlyForVerifiedStaffInbox(t *testing.T) {
	const key = "fixture-signing-key"
	const lookup = "sepay_list_transactions"
	for _, tc := range []struct {
		name      string
		deny      bool
		edit      func(*agents.RunInput, *engine.GroupPermissionContext)
		wrongKey  bool
		collected bool
		revoked   bool
	}{
		{name: "OA staff"},
		{name: "capability off", deny: true, edit: func(in *agents.RunInput, _ *engine.GroupPermissionContext) {
			in.Agent.Options.SePayLookup = false
		}},
		{name: "customer agent", deny: true, edit: func(in *agents.RunInput, _ *engine.GroupPermissionContext) {
			in.Agent.Audience = agents.AudienceCustomer
		}},
		{name: "mixed agent", deny: true, edit: func(in *agents.RunInput, _ *engine.GroupPermissionContext) {
			in.Agent.Audience = agents.AudienceAll
		}},
		{name: "Langflow agent", deny: true, edit: func(in *agents.RunInput, _ *engine.GroupPermissionContext) {
			in.Agent.Runtime = agents.RuntimeLangflow
		}},
		{name: "OA collected staff", collected: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) {
			p.VerifiedZaloOAInbox, p.InternalWorkTurnID = false, ""
		}},
		{name: "OA collected wrong channel", deny: true, collected: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) {
			p.VerifiedZaloOAInbox, p.InternalWorkTurnID, p.ChannelID = false, "", "other"
		}},
		{name: "revoked workspace member", deny: true, revoked: true},
		{name: "personal staff", edit: func(in *agents.RunInput, p *engine.GroupPermissionContext) {
			p.VerifiedZaloOAInbox, p.PersonalZalo, p.PersonalZaloSessionID = false, true, "verified-session"
			in.SessionID, in.SenderID = "verified-session", "verified-session"
		}},
		{name: "personal session from another turn", deny: true, edit: func(in *agents.RunInput, p *engine.GroupPermissionContext) {
			p.VerifiedZaloOAInbox, p.PersonalZalo, p.PersonalZaloSessionID = false, true, "verified-session"
			in.SessionID, in.SenderID = "other-session", "other-session"
		}},
		{name: "public tier", deny: true, edit: func(in *agents.RunInput, _ *engine.GroupPermissionContext) {
			in.Tier = agents.TierPublic
		}},
		{name: "public scope", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) {
			p.AgentType = agents.TierPublic
		}},
		{name: "group", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.GroupChat = true }},
		{name: "preview", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.DryRun = true }},
		{name: "Internbot draft", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.Simulate = true }},
		{name: "no inbox", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) {
			p.VerifiedZaloOAInbox = false
		}},
		{name: "other employee", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.ZaloUserID = "other" }},
		{name: "other tenant", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.TenantID = "other" }},
		{name: "other agent", deny: true, edit: func(_ *agents.RunInput, p *engine.GroupPermissionContext) { p.AgentKey = "other" }},
		{name: "forged signature", deny: true, wrongKey: true},
		{name: "disconnected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &scriptedModel{replies: []ai.ToolChatResponse{
				reply("", 3, call("lookup", lookup, `{"payment_code":"DH1"}`), call("write", "sepay_replay_webhook", `{}`)),
				reply("Đã thử tra cứu", 5),
			}}
			erp := &fakeTools{listed: catalog}
			runtime := newRuntime(model, erp)
			tokens := &sepayTestTokens{connected: tc.name != "disconnected"}
			runtime.sepay, runtime.sepayKey = sepay.Client{Tokens: tokens}, key
			runtime.sepayStaff = func(context.Context, engine.GroupPermissionContext) bool { return !tc.revoked }
			agent := debtAgent()
			agent.Audience = agents.AudienceStaff
			agent.Options.SePayLookup = true
			in := agents.RunInput{Agent: agent, Tier: agents.TierPrivate, SenderID: "staff", Input: "Đã nhận tiền đơn DH1 chưa?", AgentToken: "erp"}
			permission := engine.GroupPermissionContext{
				TenantID: agent.TenantID, AgentKey: agent.Key, AgentType: in.Tier, ChannelID: "channel", ZaloUserID: in.SenderID,
				VerifiedZaloOAInbox: true, InternalWorkTurnID: "message",
			}
			if tc.edit != nil {
				tc.edit(&in, &permission)
			}
			signingKey := key
			if tc.wrongKey {
				signingKey = "untrusted"
			}
			var err error
			in.PermissionToken, err = engine.SignPermissionToken(permission, signingKey)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			if tc.collected {
				ctx = sepay.WithVerifiedOAInbox(ctx, agent.TenantID, "channel", in.SenderID)
			}
			if _, err := runtime.Run(ctx, in); err != nil {
				t.Fatal(err)
			}
			wantTool := !tc.deny && tokens.connected
			var offered bool
			for _, tool := range model.requests[0].Tools {
				offered = offered || tool.Name == lookup
				if tool.Name == "sepay_replay_webhook" {
					t.Fatal("webhook replay was offered")
				}
			}
			if offered != wantTool || (len(tokens.accessed) != 0) != wantTool || (len(tokens.status) == 0) != tc.deny || len(erp.calls) != 0 {
				t.Fatalf("offered %v, status %v, token access %v, ERP calls %v", offered, tokens.status, tokens.accessed, erp.calls)
			}
			messages := model.requests[1].Messages
			if write := messages[len(messages)-1]; !write.IsError || !strings.Contains(write.Text, "tool_not_allowed") {
				t.Fatalf("webhook replay result: %+v", write)
			}
			if wantTool && (tokens.accessed[0] != agent.TenantID || !strings.Contains(messages[len(messages)-2].Text, "kết nối lại SePay") ||
				!strings.Contains(model.requests[0].System, "số dư tài khoản hiện tại")) {
				t.Fatal("native lookup did not use the scoped SePay client and guidance")
			}
		})
	}
}

func TestSePayTurnContinuesERPReadsButRefusesWrites(t *testing.T) {
	const key = "fixture-signing-key"
	model := &scriptedModel{replies: []ai.ToolChatResponse{
		reply("", 3, call("lookup", "sepay_list_transactions", `{"payment_code":"DH1"}`)),
		reply("", 3, call("write", agents.ToolInternalWorkProgress, `{}`), call("read", "lookup_debt", `{}`)),
		reply("Đã thử tra cứu", 5),
	}}
	erp := &fakeTools{listed: []ai.ToolSpec{{Name: agents.ToolInternalWorkProgress}, {Name: "lookup_debt"}}}
	runtime := newRuntime(model, erp)
	runtime.sepay = sepay.Client{Tokens: &sepayTestTokens{connected: true}}
	runtime.sepayKey = key
	runtime.sepayStaff = func(context.Context, engine.GroupPermissionContext) bool { return true }
	agent := debtAgent()
	agent.Audience = agents.AudienceStaff
	agent.Options.SePayLookup = true
	agent.Tools = []string{agents.ToolInternalWorkProgress, "lookup_debt"}
	in := agents.RunInput{Agent: agent, Tier: agents.TierPrivate, SenderID: "staff", Input: "Tra giao dịch DH1", AgentToken: "erp"}
	var err error
	in.PermissionToken, err = engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: agent.TenantID, AgentKey: agent.Key, AgentType: in.Tier, ChannelID: "channel", ZaloUserID: in.SenderID,
		VerifiedZaloOAInbox: true, InternalWorkTurnID: "message",
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Run(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if len(erp.calls) != 1 || erp.calls[0] != "lookup_debt {}" {
		t.Fatalf("ERP calls = %v", erp.calls)
	}
	messages := model.requests[2].Messages
	if write := messages[len(messages)-2]; !write.IsError || !strings.Contains(write.Text, "sepay_read_only") {
		t.Fatalf("ERP write result = %+v", write)
	}
}
