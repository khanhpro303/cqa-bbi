package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/legalrag"
)

// search_law looks up Vietnamese law in the company's own store (package
// legalrag). One tool, served here, for everywhere staff ask: the in-app chat,
// their own Zalo chats with a staff agent it is ticked on, and given tasks. The
// law is public, so nobody needs a right for it, but customers and groups do not
// have it: the bot gives them no legal advice in the company's name.

// lawTurn reports whether the turn is signed for a member of staff who may look
// up the law.
func lawTurn(tenantID, agentType string, turn mcpTurn) bool {
	p := turn.permissions
	if turn.invalid || p == nil || !legalrag.Configured() {
		return false
	}
	if p.NoChat() {
		return p.TenantID == tenantID && agentType == agents.TierPrivate && p.AgentType == agents.TierPrivate && p.ToolAllowed(agents.ToolSearchLaw)
	}
	return staffChatTurn(tenantID, agentType, p, agents.ToolSearchLaw)
}

func lawMCPTool() erpMCPTool {
	text := func(description string, max int) gin.H {
		return gin.H{"type": "string", "description": description, "maxLength": max}
	}
	return worded(toolWords(engine.PromptToolSearchLaw, nil), erpMCPTool{
		Name: agents.ToolSearchLaw,
		InputSchema: gin.H{
			"type": "object",
			"properties": gin.H{
				"query":    text("Điều cần tra, viết thành câu đủ ý bằng thuật ngữ pháp luật, ví dụ: thuế suất thuế giá trị gia tăng của mũ bảo hiểm.", legalrag.MaxQuery),
				"document": text("Số hiệu đầy đủ của một văn bản, ví dụ 48/2024/QH15. Có thì chỉ tìm trong văn bản đó.", legalrag.MaxDocument),
				"article":  text("Số điều cần đọc, ví dụ 9. Chỉ dùng cùng document.", legalrag.MaxNumber),
				"clause":   text("Số khoản cần đọc, ví dụ 2. Chỉ dùng cùng document.", legalrag.MaxNumber),
			},
			"required":             []string{"query"},
			"additionalProperties": false,
		},
	})
}

func visibleLawMCPTools(tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if !lawTurn(tenantID, agentType, turn) {
		return nil
	}
	return []erpMCPTool{lawMCPTool()}
}

// handleLawTool answers search_law.
func handleLawTool(ctx context.Context, tenantID, agentType string, turn mcpTurn, args map[string]json.RawMessage) gin.H {
	answer := func(body any, failed bool) gin.H {
		encoded, _ := json.Marshal(body)
		return erpMCPResult(encoded, failed)
	}
	if !lawTurn(tenantID, agentType, turn) {
		return answer(gin.H{"error": "tool_not_allowed", "message": "Công cụ này chỉ dùng khi nhân viên hỏi riêng hoặc giao việc."}, true)
	}
	var q legalrag.Query
	for name, value := range args {
		field := map[string]*string{"query": &q.Text, "document": &q.Document, "article": &q.Article, "clause": &q.Clause}[name]
		if field == nil {
			return answer(gin.H{"error": "invalid_arguments", "message": "Chỉ nhận query, document, article, clause."}, true)
		}
		// A model may write an article as a number.
		var number json.Number
		if json.Unmarshal(value, field) != nil {
			if json.Unmarshal(value, &number) != nil {
				return answer(gin.H{"error": "invalid_arguments", "message": name + " phải là chữ."}, true)
			}
			*field = number.String()
		}
	}
	if q.Document == "" && (q.Article != "" || q.Clause != "") {
		return answer(gin.H{"error": "invalid_arguments", "message": "article và clause chỉ dùng cùng document là số hiệu văn bản. Chưa biết số hiệu thì tìm bằng query trước."}, true)
	}
	found, err := legalrag.Search(ctx, q)
	switch {
	case errors.Is(err, legalrag.ErrArguments):
		return answer(gin.H{"error": "invalid_arguments", "message": "Cần query, tối đa 1000 ký tự; document tối đa 300, article và clause tối đa 30."}, true)
	case err != nil:
		log.Printf("[law] tenant %s: %v", tenantID, err)
		return answer(gin.H{"error": "law_unavailable", "message": "Kho pháp luật chưa trả lời được lúc này. Nói rõ là chưa tra được, đừng trả lời bằng trí nhớ."}, true)
	case len(found.Passages) == 0:
		return answer(gin.H{"doan": []string{}, "kho": found.Store, "kho_cu": found.Stale,
			"message": "Không tìm thấy đoạn nào. Thử lại với từ ngữ khác hoặc bỏ document; vẫn không có thì nói kho chưa có."}, false)
	}
	return answer(found, false)
}
