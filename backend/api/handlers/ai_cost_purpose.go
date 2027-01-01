package handlers

import (
	"cmp"
	"slices"
	"sync"

	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// What the cost logs say a call was spent on. A row of ai_usage_logs names
// its AI task; the rows that name none are told apart by who they served.
const (
	// aiCostBotReply is a reply turn of the bot to a customer or a group.
	aiCostBotReply = "bot_reply"
	// aiCostBotReplyStaff is a reply turn in a staff member's own chat; in a
	// group the log does not tell staff from customers.
	aiCostBotReplyStaff = "bot_reply_staff"
	// aiCostUntagged is background work logged before tasks were recorded.
	aiCostUntagged = "untagged"
)

// aiCostAreaOther is where a task no list knows ends up.
const aiCostAreaOther = "other"

// aiCostAreas names the top level of the spend: a handful of kinds of work,
// however many tasks there are.
var aiCostAreas = map[string]string{
	"reply":          "Bot trả lời",
	"conversation":   "Xử lý tin nhắn",
	"assistant":      "Trợ lý và agent",
	"analysis":       "Phân tích",
	"complaint":      "Khiếu nại",
	"internal_work":  "Việc nội bộ",
	"sales":          "Bán hàng",
	"crm":            "CRM",
	"erp":            "ERP",
	"reconciliation": "Đối soát",
	"knowledge":      "Kho tri thức",
	"report":         "Báo cáo",
	aiCostAreaOther:  "Chưa phân loại",
}

// aiCostPurpose is one thing AI money goes to.
type aiCostPurpose struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Area  string `json:"area"`
}

// aiCostPurposes is every purpose the app knows by name. It follows the lists
// the app already keeps: a task reads as on the Model tác vụ tab, else as its
// prompt is titled, and belongs where they put it. A new task needs nothing
// here.
var aiCostPurposes = sync.OnceValue(func() map[string]aiCostPurpose {
	optionAreas := map[string]string{"Phân tích": "analysis", "ERP": "erp", "Kho tri thức": "knowledge", "Báo cáo": "report",
		"CRM": "crm", "Đối soát": "reconciliation", "Bán hàng": "sales"}
	promptAreas := map[string]string{"complaints": "complaint", "internal_work": "internal_work", "erp": "erp", "crm": "crm", "knowledge": "knowledge",
		"reports": "report", "reconciliation": "reconciliation", "sales": "sales",
		"chatbot": "conversation", "personal_zalo": "conversation", "chat_memory": "conversation", "alerts": "conversation"}

	all := map[string]aiCostPurpose{}
	for _, prompt := range engine.TaskPrompts() {
		// Words for a message or a tool are part of other calls, not one.
		if prompt.Kind != engine.TaskKindMessage && prompt.Group != engine.GroupBotTools {
			all[prompt.Key] = aiCostPurpose{prompt.Key, prompt.Title, promptAreas[prompt.Group]}
		}
	}
	for _, option := range engine.AITaskModelOptions() {
		// "Chatbot" on that tab holds many kinds of work; the prompt says which.
		area := cmp.Or(optionAreas[option.Group], all[option.Key].Area)
		if option.Group == "Chatbot" {
			area = cmp.Or(area, "conversation")
		}
		all[option.Key] = aiCostPurpose{option.Key, option.Label, area}
	}
	// Spend that is no task of either list.
	for _, p := range []aiCostPurpose{
		{aiCostBotReply, "Bot trả lời khách, nhóm chat", "reply"},
		{aiCostBotReplyStaff, "Bot trả lời nhân viên", "reply"},
		{aiCostUntagged, "Tác vụ chạy nền (dữ liệu cũ)", aiCostAreaOther},
		{agentTaskCostTask, "Việc giao cho agent", "assistant"},
		{"order_cart_checkout_intent", "Đọc ý chốt đơn trong giỏ hàng", "erp"},
		{salesAssignmentAITask, "Bán hàng: nhận chỉ thị qua Zalo", "sales"},
	} {
		all[p.Key] = p
	}
	for key, area := range map[string]string{
		engine.PromptCasualReply: "reply",
		engine.AITaskAppChat:     "assistant", engine.PromptAppChatTitle: "assistant", engine.PromptAssistantFileReader: "assistant",
		engine.PromptAgentRunReview: "assistant", engine.PromptAgentGuideToolMapper: "assistant", engine.PromptAgentSessionTitle: "assistant",
	} {
		p := all[key]
		p.Area = area
		all[key] = p
	}
	for key, p := range all {
		if aiCostAreas[p.Area] == "" {
			p.Area = aiCostAreaOther
			all[key] = p
		}
	}
	return all
})

// aiCostPurposeKey is the purpose of one call. aiCostPurposeSQL says the same
// in SQL.
func aiCostPurposeKey(source, agentType, task string) string {
	switch {
	case task != "":
		return task
	case source != "chatbot":
		return aiCostUntagged
	case agentType == "private":
		return aiCostBotReplyStaff
	}
	return aiCostBotReply
}

// aiCostPurposeSQL is true for the calls of these purposes; the keys are its
// one argument.
func aiCostPurposeSQL(keys []string) string {
	sql := "COALESCE(task, '') IN ?"
	for key, calls := range map[string]string{
		aiCostUntagged:      "COALESCE(source, '') <> 'chatbot'",
		aiCostBotReplyStaff: "COALESCE(source, '') = 'chatbot' AND COALESCE(agent_type, '') = 'private'",
		aiCostBotReply:      "COALESCE(source, '') = 'chatbot' AND COALESCE(agent_type, '') <> 'private'",
	} {
		if slices.Contains(keys, key) {
			sql += " OR (COALESCE(task, '') = '' AND " + calls + ")"
		}
	}
	return "(" + sql + ")"
}

// whereAICostArea keeps the calls of one kind of work. What no list knows is
// in the last one: all that is in none of the others.
func whereAICostArea(q *gorm.DB, area string) *gorm.DB {
	var in, elsewhere []string
	for key, p := range aiCostPurposes() {
		if p.Area == area {
			in = append(in, key)
		} else {
			elsewhere = append(elsewhere, key)
		}
	}
	if area == aiCostAreaOther {
		return q.Where("NOT "+aiCostPurposeSQL(elsewhere), elsewhere)
	}
	return q.Where(aiCostPurposeSQL(in), in)
}

// aiCostPurposeOf names a purpose; one no list knows keeps its key as name.
func aiCostPurposeOf(key string) aiCostPurpose {
	if p, ok := aiCostPurposes()[key]; ok {
		return p
	}
	return aiCostPurpose{key, key, aiCostAreaOther}
}
