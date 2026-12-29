package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// fakeConversations answers with what it was asked for. A file_id is the ID of
// the conversation the file is in.
type fakeConversations struct{ asked []string }

func (c *fakeConversations) Read(_ context.Context, _ models.AgentTask, action string, args map[string]json.RawMessage) Result {
	c.asked = append(c.asked, action+" "+strings.Trim(string(args["conversation_id"]), `"`))
	return Result{Text: "{}"}
}

func (c *fakeConversations) File(_ context.Context, _ models.AgentTask, id string) (ConversationFile, error) {
	return ConversationFile{ConversationID: id, Name: "bang-gia.csv", Data: []byte("Mã,Giá\nFF901,900\n")}, nil
}

// conversation is one of the workspace, with a customer nobody may be told of
// by the task itself.
func (f fixture) conversation(t *testing.T) string {
	t.Helper()
	if err := f.store.DB.AutoMigrate(&models.Channel{}, &models.Conversation{}); err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: uuid.NewString(), TenantID: f.tenant, ChannelType: "facebook", Name: "Fanpage", ExternalID: uuid.NewString(), CredentialsEncrypted: []byte("x"), Metadata: "{}"}
	c := models.Conversation{ID: uuid.NewString(), TenantID: f.tenant, ChannelID: channel.ID, ExternalConversationID: uuid.NewString(), CustomerName: "Khách bí mật", Metadata: "{}"}
	t.Cleanup(func() {
		f.store.DB.Where("id = ?", c.ID).Delete(&models.Conversation{})
		f.store.DB.Where("id = ?", channel.ID).Delete(&models.Channel{})
	})
	for _, row := range []any{&channel, &c} {
		if err := f.store.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	return c.ID
}

// tick gives an agent more tools.
func (f fixture) tick(t *testing.T, a agents.Agent, tools ...string) {
	t.Helper()
	var row models.AIAgent
	a.Tools = append(slices.Clone(a.Tools), tools...)
	a.ApplyTo(&row)
	if err := f.store.DB.Model(&models.AIAgent{}).Where("id = ?", a.ID).Update("tools", row.Tools).Error; err != nil {
		t.Fatal(err)
	}
}

// A task about a conversation opens that one to an agent without the tools for
// all of them, and to the colleague it gives a part to; nothing else.
func TestTaskAboutAConversationMySQL(t *testing.T) {
	f := mysqlFixture(t)
	about, other := f.conversation(t), f.conversation(t)
	reads := &fakeConversations{}
	box := Toolbox{Store: f.store, Conversations: reads}
	limits := DefaultLimits()
	limits.MaxDepth, limits.MaxChildren, limits.MaxTree = 2, 5, 9
	root, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: f.lead.ID, Goal: "Trả lời khách", ConversationID: about}, f.user, limits)
	if err != nil {
		t.Fatal(err)
	}
	if DataVisible(root, func(string, string) bool { return false }) || !DataVisible(root, func(p, a string) bool { return p == models.PermMessages && a == "r" }) {
		t.Errorf("work about a customer's conversation is open to all: %q", root.DataPermissions)
	}
	var brief string
	exec := func(ctx context.Context, turn Turn) (Outcome, error) {
		brief = turn.Input
		if !slices.Contains(turn.Agent.Tools, agents.ToolReadConversations) || !slices.Contains(turn.Agent.Tools, agents.ToolProposeReply) {
			t.Errorf("tools = %v", turn.Agent.Tools)
		}
		call := func(tool string, a map[string]any) Result {
			return box.Call(ctx, Caller{TenantID: f.tenant, TaskID: turn.Task.ID, AgentKey: turn.Agent.Key}, tool, args(a))
		}
		for name, c := range map[string]struct {
			tool string
			args map[string]any
			ok   bool
		}{
			"its conversation":           {agents.ToolReadConversations, map[string]any{"action": "read"}, true},
			"its conversation by ID":     {agents.ToolReadConversations, map[string]any{"action": "read", "conversation_id": about}, true},
			"another":                    {agents.ToolReadConversations, map[string]any{"action": "read", "conversation_id": other}, false},
			"all":                        {agents.ToolReadConversations, map[string]any{"action": "list"}, false},
			"a search":                   {agents.ToolReadConversations, map[string]any{"action": "search", "query": "giá"}, false},
			"its file":                   {agents.ToolReadConversations, map[string]any{"action": "file", "file_id": about}, true},
			"a file of another":          {agents.ToolReadConversations, map[string]any{"action": "file", "file_id": other}, false},
			"nothing it knows":           {agents.ToolReadConversations, map[string]any{"action": "delete"}, false},
			"a part about another":       {agents.ToolDelegateTask, map[string]any{"agent": f.helper.Key, "goal": "Xem", "conversation_id": other}, false},
			"a part about the same":      {agents.ToolDelegateTask, map[string]any{"agent": f.helper.Key, "goal": "Tra giá"}, true},
			"a part about a made-up one": {agents.ToolDelegateTask, map[string]any{"agent": f.helper.Key, "goal": "Tra nợ", "conversation_id": uuid.NewString()}, false},
		} {
			if got := call(c.tool, c.args); got.IsError == c.ok {
				t.Errorf("%s = %+v", name, got)
			}
		}
		return Outcome{Text: "xong"}, nil
	}
	if err := (Runner{Store: f.store, Exec: exec}).Run(t.Context(), f.tenant, root.ID); err != nil {
		t.Fatal(err)
	}
	if len(reads.asked) != 2 || reads.asked[0] != "read "+about || reads.asked[1] != "read "+about {
		t.Errorf("read %v", reads.asked)
	}
	if !strings.Contains(brief, about) || !strings.Contains(brief, "chỉ mở được hội thoại này") || strings.Contains(brief, "bí mật") {
		t.Errorf("brief = %s", brief)
	}
	var part models.AgentTask
	if err := f.store.DB.Where("root_id = ? AND id <> ?", root.ID, root.ID).Take(&part).Error; err != nil || part.ConversationID != about {
		t.Errorf("part = %+v, %v", part, err)
	}
}

// An agent with the tool ticked works over all conversations, and may give a
// colleague a part about each: the same goal about two is no loop.
func TestTickedAgentPassesConversationsOnMySQL(t *testing.T) {
	f := mysqlFixture(t)
	f.tick(t, f.lead, agents.ToolReadConversations)
	one, two := f.conversation(t), f.conversation(t)
	box := Toolbox{Store: f.store, Conversations: &fakeConversations{}}
	limits := DefaultLimits()
	limits.MaxDepth, limits.MaxChildren, limits.MaxTree = 2, 5, 9
	root := f.root(t, "Trả lời các khách đang chờ", limits)
	exec := func(ctx context.Context, turn Turn) (Outcome, error) {
		call := func(tool string, a map[string]any) Result {
			return box.Call(ctx, Caller{TenantID: f.tenant, TaskID: turn.Task.ID, AgentKey: turn.Agent.Key}, tool, args(a))
		}
		if slices.Contains(turn.Agent.Tools, agents.ToolProposeReply) {
			t.Error("propose_reply came without being ticked")
		}
		for name, a := range map[string]map[string]any{"list": {"action": "list"}, "search": {"action": "search", "query": "giá"}, "read": {"action": "read", "conversation_id": two}, "file": {"action": "file", "file_id": one}} {
			if got := call(agents.ToolReadConversations, a); got.IsError {
				t.Errorf("%s = %+v", name, got)
			}
		}
		if got := call(agents.ToolReadConversations, map[string]any{"action": "read"}); !got.IsError {
			t.Errorf("a read of none = %+v", got)
		}
		for i, id := range []string{one, two, one} {
			got := call(agents.ToolDelegateTask, map[string]any{"agent": f.helper.Key, "goal": "Tra nợ khách này", "conversation_id": id})
			if got.IsError != (i == 2) {
				t.Errorf("part %d = %+v", i, got)
			}
		}
		return Outcome{Text: "xong"}, nil
	}
	if err := (Runner{Store: f.store, Exec: exec}).Run(t.Context(), f.tenant, root.ID); err != nil {
		t.Fatal(err)
	}
}

func TestReplies(t *testing.T) {
	about := models.AgentTask{ConversationID: "c1"}
	many := make([]map[string]any, MaxReplies+1)
	for i := range many {
		many[i] = map[string]any{"conversation_id": string(rune('a' + i)), "text": "Dạ"}
	}
	for name, c := range map[string]struct {
		task    models.AgentTask
		replies any
		want    int
	}{
		"to its own":       {about, []any{map[string]any{"text": " Dạ còn ạ "}}, 1},
		"a file alone":     {about, []any{map[string]any{"file_ids": []string{"f"}}}, 1},
		"to several":       {models.AgentTask{}, many[:MaxReplies], MaxReplies},
		"to too many":      {models.AgentTask{}, many, 0},
		"to nobody":        {models.AgentTask{}, []any{map[string]any{"text": "Dạ"}}, 0},
		"nothing":          {about, []any{map[string]any{"text": "  "}}, 0},
		"none":             {about, []any{}, 0},
		"twice to one":     {about, []any{map[string]any{"text": "a"}, map[string]any{"text": "b", "conversation_id": "c1"}}, 0},
		"no list":          {about, "Dạ", 0},
		"to another, also": {about, []any{map[string]any{"text": "a"}, map[string]any{"text": "b", "conversation_id": "c2"}}, 2},
	} {
		got, err := Replies(c.task, args(map[string]any{"replies": c.replies}))
		if len(got) != c.want || (err == nil) != (c.want > 0) || err != nil && !errors.As(err, new(ProposalRefused)) {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
		if name == "to its own" && (got[0].ConversationID != "c1" || got[0].Text != "Dạ còn ạ") {
			t.Errorf("reply = %+v", got[0])
		}
	}
}

// The hash of a goal without a conversation is what it was before tasks had
// one: work under way is not given twice after an update.
func TestGoalHashStays(t *testing.T) {
	if goalHash("a", "Lấy công nợ", "") != goalHash("a", " lấy  CÔNG nợ", "") || goalHash("a", "Lấy công nợ", "") == goalHash("a", "Lấy công nợ", "c1") ||
		goalHash("a", "Lấy công nợ", "c1") == goalHash("a", "Lấy công nợ", "c2") {
		t.Error("goalHash")
	}
	if got := goalHash("a", "x", ""); got != "8b86bced10290476e3cbf7ec75ec99dc5afd02120997525be1c62db47aa5c524" {
		t.Errorf("goalHash = %s", got)
	}
}
