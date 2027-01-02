package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Long-term memory MCP tools (package agentmemory). They are a default
// capability of every verified staff turn (agents.Selection.ApplyTo): the
// staff member's identity is in the signed token, never in an argument.

func agentMemoryMCPTools() []erpMCPTool {
	stringList := func(description string) map[string]any {
		return gin.H{"type": "array", "items": gin.H{"type": "string"}, "description": description}
	}
	return []erpMCPTool{
		worded(toolWords(engine.PromptToolRemember, nil), erpMCPTool{
			Name: agents.ToolRemember,
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"content": gin.H{"type": "string", "maxLength": agentmemory.MaxContentRunes,
						"description": "Điều cần nhớ, viết lại thành một câu rõ ràng, đủ ai, việc gì, điều kiện. Ví dụ: Chị Thuần (S084) không muốn bị nhắc công nợ lúc 09:00 sáng."},
					"source_text":    gin.H{"type": "string", "description": "Lời người dùng khi dạy, chép ngắn gọn."},
					"customer_codes": stringList("Mã khách hàng ghi nhớ nói về, ví dụ [\"S084\"]."),
					"customer_hints": stringList("Khi chưa chắc mã khách: tên hoặc cách gọi khách trong lời dạy, bỏ danh xưng (anh, chị, cô...), hoặc số điện thoại, ví dụ [\"Thuần\", \"Shop Thuần\"]."),
					"topics":         stringList("Mã chủ đề hướng dẫn nghiệp vụ ghi nhớ bổ sung, ví dụ [\"cong-no\"]."),
					"scope":          gin.H{"type": "string", "enum": []string{models.AgentMemoryPersonal, models.AgentMemoryCompany}},
					"guards_actions": gin.H{"type": "boolean", "description": "true khi ghi nhớ hạn chế việc hệ thống tự động gửi tin, nhắc nợ, chào hàng, đối soát."},
					"replaces":       stringList("Mã các ghi nhớ cũ (8 ký tự trong ngoặc vuông) mà ghi nhớ này thay thế. Tham số nào không truyền thì ghi nhớ mới giữ như ghi nhớ cũ."),
				},
				"required": []string{"content"}, "additionalProperties": false,
			},
		}),
		worded(toolWords(engine.PromptToolRecallMemory, nil), erpMCPTool{
			Name: agents.ToolRecallMemory,
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"query":         gin.H{"type": "string", "description": "Từ khóa trong nội dung ghi nhớ."},
					"customer_code": gin.H{"type": "string", "description": "Chỉ ghi nhớ về mã khách này."},
					"topic":         gin.H{"type": "string", "description": "Chỉ ghi nhớ của mã chủ đề này."},
				},
				"additionalProperties": false,
			},
		}),
		worded(toolWords(engine.PromptToolForgetMemory, nil), erpMCPTool{
			Name: agents.ToolForgetMemory,
			InputSchema: gin.H{
				"type":                 "object",
				"properties":           gin.H{"memory_id": gin.H{"type": "string"}},
				"required":             []string{"memory_id"},
				"additionalProperties": false,
			},
		}),
	}
}

// visibleAgentMemoryMCPTools are the memory tools a turn lists: a verified
// staff turn whose grant has them. Discovery without a token (Langflow, on
// the staff tier) sees their schema; a call still needs the staff turn.
func visibleAgentMemoryMCPTools(agentType string, preview bool, turn mcpTurn) []erpMCPTool {
	if turn.invalid || agentType != agents.TierPrivate {
		return nil
	}
	p := turn.permissions
	if p == nil {
		if preview {
			return nil
		}
		return agentMemoryMCPTools()
	}
	if _, _, ok := p.MemoryOwner(); !ok || p.AgentTaskID != "" {
		return nil
	}
	return slices.DeleteFunc(agentMemoryMCPTools(), func(tool erpMCPTool) bool { return !p.ToolAllowed(tool.Name) })
}

func handleAgentMemoryTool(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, name string,
	args map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if p == nil || p.TenantID != tenantID || !p.ToolAllowed(name) || p.AgentTaskID != "" {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	viewer, ok, err := agentmemory.ViewerForTurn(ctx, p)
	if err != nil {
		// Not a refusal: the person may use memory, it is just unreadable now.
		log.Printf("[agent-memory] viewer for tenant %s: %v", tenantID, err)
		return result(gin.H{"error": "memory_unavailable", "message": "Chưa đọc được trí nhớ lúc này. Vui lòng thử lại sau."}, true)
	}
	if !ok {
		return result(gin.H{"error": "no_staff_identity",
			"message": "Chỉ nhân viên đã xác thực chat 1:1 với trợ lý mới dùng được trí nhớ dài hạn."}, true)
	}
	switch name {
	case agents.ToolRemember:
		var in struct {
			Content       string   `json:"content"`
			SourceText    string   `json:"source_text"`
			CustomerCodes []string `json:"customer_codes"`
			Topics        []string `json:"topics"`
			Scope         string   `json:"scope"`
			GuardsActions *bool    `json:"guards_actions"`
			Replaces      []string `json:"replaces"`
			CustomerHints []string `json:"customer_hints"`
		}
		if !decodeToolArgs(args, &in) {
			return result(gin.H{"error": "invalid_arguments"}, true)
		}
		note := agentmemory.Note{
			Content: in.Content, SourceText: in.SourceText, CustomerCodes: in.CustomerCodes, Topics: in.Topics,
			Scope: in.Scope, GuardsActions: in.GuardsActions != nil && *in.GuardsActions, GuardsUnsaid: in.GuardsActions == nil,
			Replaces: in.Replaces, Origin: models.AgentMemoryOriginAI, Channel: memoryChannel(p),
		}
		// Not sure of the customer: look up the names the AI heard, before
		// it asks the person.
		var candidates []memoryCustomer
		lookup := len(agentmemory.NormalizeCodes(in.CustomerCodes)) == 0 && len(in.CustomerHints) > 0
		if lookup {
			// Saved without a customer until one is picked: neither what is no
			// code nor the replaced memory's customer is the one now meant.
			note.CustomerCodes = []string{}
			var err error
			if candidates, err = findMemoryCustomers(ctx, p, viewer, in.CustomerHints); err != nil {
				log.Printf("[agent-memory] tenant %s: customer lookup: %v", tenantID, err)
			}
		}
		if onlyTrying(p) {
			// A test turn shows what would be kept and keeps nothing.
			note, _, err := agentmemory.WithReplaced(ctx, viewer, note)
			if err != nil {
				return result(memoryError(err), true)
			}
			scope := note.Scope
			if scope == "" {
				scope = models.AgentMemoryPersonal
			}
			if scope == models.AgentMemoryCompany && !viewer.Manager {
				return result(memoryError(agentmemory.ErrCompanyScope), true)
			}
			return result(gin.H{"saved": false, "dry_run": true, "would_save": gin.H{
				"content": strings.TrimSpace(note.Content), "scope": scope, "customer_codes": agentmemory.NormalizeCodes(note.CustomerCodes),
				"topics": note.Topics, "guards_actions": note.GuardsActions,
			}, "customer_candidates": candidates, "message": "Đang chạy thử: ghi nhớ chưa được lưu. Báo người dùng em sẽ nhớ điều này khi chạy thật."}, false)
		}
		saved, err := agentmemory.Remember(ctx, viewer, note)
		if err != nil {
			return result(memoryError(err), true)
		}
		body := gin.H{"saved": !saved.Existing || saved.Extended, "already_known": saved.Existing && !saved.Extended, "memory": memoryBrief(saved.Memory)}
		if lookup {
			body["customer_candidates"] = candidates
			body["next"] = memoryCustomerNext(saved.Memory, candidates)
		}
		if len(saved.Replaced) > 0 {
			body["replaced"] = memoryLines(saved.Replaced)
		}
		if agentmemory.DropsCompanyRule(saved.Memory.Scope, saved.Replaced) {
			body["company_note"] = companyRuleDropped
		}
		if len(saved.IgnoredTopics) > 0 {
			body["ignored_topics"] = saved.IgnoredTopics
		}
		if len(saved.IgnoredCodes) > 0 {
			body["ignored_customer_codes"] = saved.IgnoredCodes
			body["ignored_note"] = "Ghi nhớ chưa gắn được các mã này. Nói rõ với người dùng, đừng báo là đã nhớ cho các khách đó."
		}
		if note := memoryGuardNote(ctx, viewer, saved.Memory); note != "" {
			body["guard_note"] = note
		}
		if len(saved.Related) > 0 {
			body["related"] = memoryLines(saved.Related)
			body["check"] = "Xem các ghi nhớ liên quan: nếu ghi nhớ cũ mâu thuẫn hoặc đã bị thay, hỏi người dùng rồi gọi forget_memory hoặc remember với replaces."
		}
		return result(body, false)
	case agents.ToolRecallMemory:
		var in struct {
			Query        string `json:"query"`
			CustomerCode string `json:"customer_code"`
			Topic        string `json:"topic"`
		}
		if !decodeToolArgs(args, &in) {
			return result(gin.H{"error": "invalid_arguments"}, true)
		}
		list, total, err := agentmemory.Recall(ctx, viewer, agentmemory.Query{Text: in.Query, CustomerCodes: []string{in.CustomerCode}, Topic: in.Topic})
		if err != nil {
			log.Printf("[agentmemory] recall tenant=%s: %v", tenantID, err)
			return result(gin.H{"error": "memory_unavailable"}, true)
		}
		return result(gin.H{"memories": memoryLines(list), "total": total}, false)
	case agents.ToolForgetMemory:
		var in struct {
			MemoryID string `json:"memory_id"`
		}
		if !decodeToolArgs(args, &in) || strings.TrimSpace(in.MemoryID) == "" {
			return result(gin.H{"error": "invalid_arguments", "field": "memory_id"}, true)
		}
		if onlyTrying(p) {
			return result(gin.H{"forgotten": false, "dry_run": true, "message": "Đang chạy thử: ghi nhớ chưa bị bỏ."}, false)
		}
		m, err := agentmemory.Forget(ctx, viewer, in.MemoryID)
		if err != nil {
			return result(memoryError(err), true)
		}
		return result(gin.H{"forgotten": true, "memory": agentmemory.Line(m)}, false)
	}
	return result(gin.H{"error": "unknown_tool"}, true)
}

// onlyTrying: the turn changes nothing for good. Simulate of an Internbot that
// answers staff in their own chat (MemoryStaff) is about the orders and
// complaints of its draft: what they teach it is kept.
func onlyTrying(p *engine.GroupPermissionContext) bool {
	return p.DryRun || (p.Simulate && p.MemoryStaff == nil)
}

func decodeToolArgs(args map[string]json.RawMessage, out any) bool {
	data, err := json.Marshal(args)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, out) == nil
}

func memoryChannel(p *engine.GroupPermissionContext) string {
	switch {
	case p.DryRun, p.AppChatTurnID != "":
		return "app"
	case p.PersonalZalo:
		return "personal_zalo"
	default:
		return "zalo_oa"
	}
}

// memoryCustomerNext tells the AI what to do with the customers the lookup
// found for a memory saved without a code: pick one from the chat, ask only
// when it still cannot tell, and attach the code by replacing the memory.
func memoryCustomerNext(m models.AgentMemory, candidates []memoryCustomer) string {
	attach := "gọi lại remember với customer_codes là mã đúng, replaces=[\"" + agentmemory.ShortID(m.ID) + "\"] và giữ nguyên các trường khác"
	if len(candidates) == 0 {
		return "Đã lưu ghi nhớ nhưng chưa gắn được mã khách: không có khách nào khớp. Nếu em có công cụ tra khách thì tra thêm; " +
			"nếu vẫn không thấy thì hỏi người dùng mã khách, rồi " + attach + "."
	}
	return "Đã lưu ghi nhớ nhưng chưa gắn mã khách. Chọn khách đúng trong customer_candidates theo ngữ cảnh cuộc chat " +
		"(ưu tiên looked_after_by_you, tên khớp sát), rồi " + attach + ". Chỉ hỏi lại người dùng khi vẫn không chắc: " +
		"nêu 2-3 lựa chọn dạng mã · tên. Không gắn mã chỉ vì đoán."
}

// companyRuleDropped goes with a personal memory that replaces a company one.
const companyRuleDropped = "Ghi nhớ bị thay là của toàn công ty: từ giờ không ai khác còn được áp dụng nó, bản mới chỉ dành cho người đang chat. " +
	"Nói rõ điều này; nếu họ muốn cả công ty theo bản mới thì gọi lại remember với scope=company và replaces là ghi nhớ vừa lưu."

// memoryGuardNote is what the AI tells the person when their personal memory
// limits automatic actions that the action guard will still let go: it reads
// personal memories only of the staff who look after the customer. "" when
// there is nothing to tell.
func memoryGuardNote(ctx context.Context, v agentmemory.Viewer, m models.AgentMemory) string {
	gap, codes, err := agentmemory.GuardGap(ctx, v, m)
	if err != nil {
		log.Printf("[agent-memory] tenant %s: does the guard read memory %s: %v", v.TenantID, m.ID, err)
		return ""
	}
	if !gap {
		return ""
	}
	whom := "khách nào"
	if len(codes) > 0 {
		whom = strings.Join(codes, ", ")
	}
	note := "Đã nhớ, nhưng chưa chặn được tin hệ thống tự gửi: ghi nhớ cá nhân chỉ chặn tin gửi cho khách mà chính người dạy phụ trách trong CRM, " +
		"và người dùng không phụ trách " + whom + ". Nói rõ điều này. "
	if v.Manager {
		return note + "Hỏi họ có áp dụng cho cả công ty không; họ đồng ý thì gọi lại remember với scope=company và replaces=[\"" + agentmemory.ShortID(m.ID) + "\"]."
	}
	return note + "Muốn chặn được thì nhờ người phụ trách khách dạy, hoặc nhờ người có quyền Cấu hình AI (ghi) lưu cho toàn công ty."
}

func memoryBrief(m models.AgentMemory) gin.H {
	return gin.H{
		"id": agentmemory.ShortID(m.ID), "scope": agentmemory.ScopeLabel(m.Scope), "content": m.Content,
		"customer_codes": m.CustomerCodes, "topics": m.Topics, "guards_actions": m.GuardsActions,
	}
}

func memoryLines(list []models.AgentMemory) []string {
	out := make([]string, 0, len(list))
	for _, m := range list {
		out = append(out, agentmemory.Line(m))
	}
	return out
}

func memoryError(err error) gin.H {
	switch {
	case errors.Is(err, agentmemory.ErrCompanyScope):
		return gin.H{"error": "company_scope_requires_admin",
			"message": "Chỉ chủ tài khoản hoặc người có quyền Cấu hình AI (ghi) mới dạy được ghi nhớ toàn công ty. Có thể lưu ở phạm vi cá nhân nếu người dùng đồng ý."}
	case errors.Is(err, agentmemory.ErrInvalid):
		return gin.H{"error": "invalid_memory", "message": "Nội dung ghi nhớ trống hoặc quá dài (tối đa 600 ký tự)."}
	case errors.Is(err, agentmemory.ErrInvalidCodes):
		return gin.H{"error": "invalid_customer_codes",
			"message": "Chưa lưu: customer_codes không có mã khách hợp lệ. Truyền customer_hints (tên hoặc số điện thoại khách) để hệ thống tra mã, hoặc hỏi người dùng mã khách."}
	case errors.Is(err, agentmemory.ErrNotFound):
		return gin.H{"error": "memory_not_found", "message": "Không tìm thấy đúng một ghi nhớ với mã này."}
	case errors.Is(err, agentmemory.ErrForbidden):
		return gin.H{"error": "forbidden", "message": "Người dùng không được sửa ghi nhớ này."}
	case errors.Is(err, agentmemory.ErrTooMany):
		return gin.H{"error": "too_many_memories", "message": "Đã đủ số ghi nhớ tối đa; bỏ bớt ghi nhớ cũ trước."}
	}
	log.Printf("[agentmemory] tool: %v", err)
	return gin.H{"error": "memory_unavailable"}
}

// withJITMemories adds to a tool result what the AI was taught about the
// customers the call names, once per memory per turn: a memory about a
// customer reaches the AI in whatever work touches that customer.
func withJITMemories(ctx context.Context, permissionToken string, p *engine.GroupPermissionContext, tool string,
	args map[string]json.RawMessage, result gin.H) gin.H {
	content, _ := result["content"].([]gin.H)
	var text strings.Builder
	for _, part := range content {
		if s, ok := part["text"].(string); ok {
			text.WriteString(s)
			text.WriteString("\n")
		}
	}
	addendum := jitMemories(ctx, permissionToken, p, tool, args, text.String())
	if addendum == "" {
		return result
	}
	out := gin.H{}
	for k, v := range result {
		out[k] = v
	}
	out["content"] = append(slices.Clone(content), gin.H{"type": "text", "text": addendum})
	return out
}

// jitMemories is the block of withJITMemories for a tool call and the text of
// its result, "" when there is none. The in-app chat, which serves some tools
// itself, adds it too.
func jitMemories(ctx context.Context, permissionToken string, p *engine.GroupPermissionContext, tool string,
	args map[string]json.RawMessage, text string) string {
	if p == nil {
		return ""
	}
	// app_read counts over every customer, a chart shows numbers already read,
	// a note, a web page or a law quotes any number: one in them is nobody's code.
	if _, _, ok := p.MemoryOwner(); !ok || agents.IsMemoryTool(tool) || agents.IsSecondBrainTool(tool) || tool == agents.ToolAppRead ||
		tool == agents.ToolDrawChart || tool == agents.ToolSearchWeb || tool == agents.ToolSearchLaw || (tool == agents.ToolSearchDrive && p.AgentTaskID == "") {
		return ""
	}
	var fresh []models.AgentMemory
	more := 0
	for _, m := range agentmemory.ForToolCall(ctx, p, args, text) {
		key := "memory:" + m.ID
		if len(fresh) == agentmemory.MaxAttached {
			if !guideDeliveries.has(permissionToken, key) {
				more++
			}
		} else if guideDeliveries.mark(permissionToken, key) {
			fresh = append(fresh, m)
		}
	}
	return agentmemory.ToolAddendum(fresh, more)
}

// withTopicMemories adds a guide's topic memories to its text.
func withTopicMemories(ctx context.Context, p *engine.GroupPermissionContext, topic, text string) string {
	addendum := agentmemory.GuideAddendum(agentmemory.TopicMemories(ctx, p, topic))
	if addendum == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return addendum
	}
	return text + "\n\n" + addendum
}
