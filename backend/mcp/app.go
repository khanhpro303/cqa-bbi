package mcp

import (
	"context"
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The in-app chat (handlers.AppChatAPI) reads the app with these same tools.
// The person is signed in to the app, so the grant that opens a workspace to
// outside AIs is not asked for; what each tool needs still is, live, on every
// call.

// notInApp are the tools the in-app chat leaves out, and why. Every other tool
// must say what it needs (a test checks): the chat offers it to whoever holds
// that.
var notInApp = map[string]string{
	"cqa_list_tenants":          "The chat is about the company the person has open.",
	"cqa_get_tenant":            "It counts channels and jobs without asking for the right to see them.",
	"cqa_list_internal_work":    "internal_work_find answers it.",
	"cqa_list_work_suggestions": "app_find module=work_suggestions answers it, with what the person can do about them.",
	"cqa_list_activity":         "app_find module=activity_logs answers it.",
	"cqa_list_chat_sessions":    "app_find module=chat_sessions answers it.",
}

// appRunning keeps the chat from waiting behind outside AIs, or they behind it;
// taskRunning keeps both from waiting behind the agents that work on tasks.
var appRunning, taskRunning = make(chan struct{}, 4), make(chan struct{}, 2)

// AppTools lists the tools of the in-app chat for what a member may do, as the
// company words them. The gateway keeps the words of the table below: a person
// it serves may ask about several companies in one conversation.
func AppTools(member models.UserTenant, texts engine.ToolTexts) []ai.ToolSpec {
	by := caller{Role: member.Role, Permissions: member.Permissions}
	var out []ai.ToolSpec
	for _, t := range tools {
		if _, left := notInApp[t.name]; left || !by.canAll(t.needs) {
			continue
		}
		properties, required := map[string]any{}, append([]string{}, t.required...)
		for _, p := range t.params {
			properties[p.name] = gin.H{"type": p.kind, "description": p.description}
		}
		out = append(out, ai.ToolSpec{Name: t.name, Description: texts.Text(engine.ToolTextKey(t.name), nil),
			Parameters: map[string]any{"type": "object", "properties": properties, "required": required}})
	}
	return out
}

func (by caller) canAll(grants []string) bool {
	for _, grant := range grants {
		if !by.can(grant) {
			return false
		}
	}
	return true
}

// IsAppTool reports whether name is a tool of AppTools for some member.
func IsAppTool(name string) bool {
	_, known := findTool(name)
	_, left := notInApp[name]
	return known && !left
}

// CallAppTool runs one of AppTools for a member of the company they have open;
// the arguments cannot name another one.
func CallAppTool(ctx context.Context, tenantID, userID, name string, raw json.RawMessage) (text string, failed bool) {
	return callAppTool(ctx, appRunning, caller{UserID: userID, TenantID: tenantID}, name, raw)
}

// CallTaskTool is CallAppTool for an agent on a task: it reads what the member
// who gave the task may.
func CallTaskTool(ctx context.Context, tenantID, userID, name string, raw json.RawMessage) (text string, failed bool) {
	return callAppTool(ctx, taskRunning, caller{UserID: userID, TenantID: tenantID}, name, raw)
}

// CallLookTool is CallAppTool for the AI that looks through the app by itself
// (package worksuggest): it reads what the member may, and of the chats only
// those with customers (db.Reach).
func CallLookTool(ctx context.Context, tenantID, userID, name string, raw json.RawMessage) (text string, failed bool) {
	reach, err := db.LoadReach(db.DB.WithContext(ctx), tenantID)
	if err != nil {
		_, refused := explain(name, err)
		return string(refused), true
	}
	return callAppTool(ctx, taskRunning, caller{UserID: userID, TenantID: tenantID, reach: reach}, name, raw)
}

// AppToolPage is a tool of AppTools by the name of its page, where that is after
// the company in the address, and whether it tells what customers wrote.
func AppToolPage(name string) (title, page string, customers bool) {
	t, _ := findTool(name)
	return t.title, t.page, t.customers
}

func callAppTool(ctx context.Context, slots chan struct{}, by caller, name string, raw json.RawMessage) (text string, failed bool) {
	t, _ := findTool(name)
	if !IsAppTool(name) {
		return "Unknown tool: " + name, true
	}
	var args arguments
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return "Invalid arguments", true
	}
	out, err := runToolIn(ctx, slots, "", t, by, args)
	if _, refused := explain(t.name, err); err != nil {
		return string(refused), true
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "The data could not be read right now. Try again later.", true
	}
	return string(encoded), false
}
