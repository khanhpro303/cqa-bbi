package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agentsession"
)

func TestAgentRunMetaLabelsTheTurn(t *testing.T) {
	token, err := SignPermissionToken(GroupPermissionContext{
		TenantID: "t1", AgentType: "public", ZaloUserID: "khach-1", ChannelID: "ch-1", CustomerCode: "KH1",
		AgentKey: "kho", ComplaintTurnID: "turn-9",
		Groups: []GroupPermission{{GroupID: "g-1", GroupName: "Đại lý cấp 1"}},
	}, "01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithAIUsageScope(context.Background(), AIUsageScope{SenderName: "Anh Minh", SenderExternalID: "other"})
	meta := AgentRunMeta(ctx, token, agentsession.Meta{Runtime: agentsession.RuntimeLangflow, AgentKey: "set-by-runtime"})
	if meta.ChannelID != "ch-1" || meta.RequesterID != "khach-1" || meta.RequesterName != "Anh Minh" || meta.CustomerCode != "KH1" ||
		meta.TurnID != "turn-9" || meta.GroupID != "g-1" || meta.GroupName != "Đại lý cấp 1" || meta.Tier != "public" ||
		meta.AgentKey != "set-by-runtime" || meta.Source != "" {
		t.Fatalf("meta = %+v", meta)
	}

	// DryRun also marks real knowledge-only chats: only the console's own
	// context mark makes a run a console run.
	staff := PermissionRunMeta(&GroupPermissionContext{DryRun: true, ZaloGroupID: "zg", Groups: []GroupPermission{{GroupID: "private_bot"}}}, agentsession.Meta{})
	if staff.Source != "" || staff.GroupID != "" || staff.ZaloGroupID != "zg" {
		t.Fatalf("dry-run meta = %+v", staff)
	}
	console := AgentRunMeta(agentsession.WithSource(context.Background(), agentsession.SourceConsole), token, agentsession.Meta{})
	if console.Source != agentsession.SourceConsole {
		t.Fatalf("console meta = %+v", console)
	}
	// What the person wrote and the work's own name come with the turn.
	asked := AgentRunMeta(agentsession.WithAsk(context.Background(), " FF800 còn không? ", "Tồn FF800"), token, agentsession.Meta{Brief: "<tin_nhom>"})
	if asked.Ask != "FF800 còn không?" || asked.Title != "Tồn FF800" || asked.Brief != "<tin_nhom>" || meta.Ask != "" || meta.Title != "" {
		t.Fatalf("asked meta = %+v", asked)
	}
	// Two turns signed alike in the same second stay two sessions.
	again, err := SignPermissionToken(GroupPermissionContext{TenantID: "t1", AgentType: "public"}, "01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	same, err := SignPermissionToken(GroupPermissionContext{TenantID: "t1", AgentType: "public"}, "01234567890123456789012345678901")
	if err != nil || again == same || agentsession.TokenKey(again) == agentsession.TokenKey(same) {
		t.Fatalf("identical scopes share a token: %v", err)
	}
	if got := AgentRunMeta(context.Background(), "not-a-token", agentsession.Meta{FlowID: "f"}); got.FlowID != "f" || got.ChannelID != "" {
		t.Fatalf("bad token meta = %+v", got)
	}
}

// The run gets the setup and the agent its turn was planned with, and the tools
// it was signed with; a run of another agent under the same turn gets none.
func TestAgentRunMetaTakesTheTurnSetup(t *testing.T) {
	token, err := SignPermissionToken(GroupPermissionContext{TenantID: "t1", AgentKey: "kho", AgentTools: []string{"inventory_by_sku"}},
		"01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	ctx := agentsession.WithSetup(context.Background(), "a1", "kho", func(tools []string) string { return "bản 1: " + strings.Join(tools, ",") })
	if got := AgentRunMeta(ctx, token, agentsession.Meta{}); got.Setup != "bản 1: inventory_by_sku" || got.AgentID != "a1" {
		t.Errorf("setup = %q of agent %q", got.Setup, got.AgentID)
	}
	if got := AgentRunMeta(ctx, token, agentsession.Meta{AgentKey: "ke-toan"}).AgentID; got != "" {
		t.Errorf("another agent's run is of agent %q", got)
	}
	for name, got := range map[string]agentsession.Meta{
		"another agent":   AgentRunMeta(ctx, token, agentsession.Meta{AgentKey: "ke-toan"}),
		"an unsigned run": AgentRunMeta(ctx, "", agentsession.Meta{AgentKey: "kho"}),
		"no setup said":   AgentRunMeta(context.Background(), token, agentsession.Meta{}),
	} {
		if got.Setup != "" {
			t.Errorf("%s: setup %q", name, got.Setup)
		}
	}
}
