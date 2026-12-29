package workers

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/engine"
)

// TurnRules decides the rules a customer chat turn adds after the agent's
// prompt and the turn's context blocks (chat memory, group, cart, sales
// mission, complaints). The Zalo OA worker, the test consoles and the agent
// prompt preview all add them with AddTurnRules, so what the preview and the
// consoles show is what a real turn reads.
type TurnRules struct {
	TenantID string
	Plan     agents.Plan
	// ERP is the signed scope when the turn may look ERP data up (lookup
	// rules for the tools and resources it grants); nil: none.
	ERP *engine.GroupPermissionContext
	// Promotion is the B2B promotion guidance of the turn; nil: none.
	Promotion *engine.PromotionTurnGuidance
	// ProductAdvice adds the product advice rule; Advice is the catalog
	// notes found for the message (may be empty).
	ProductAdvice bool
	Advice        string
	// KnowledgeImages adds the document image rule.
	KnowledgeImages bool
	// AllowQuiet: the bot may stay quiet (group chats); see engine.ZaloReplyGuide.
	AllowQuiet bool
	// PersonalZalo adds the section rules of the personal Zalo section.
	PersonalZalo bool
	// ReplyContext follows the reply guide (recent chat, turn context).
	ReplyContext string
	// Memory is the staff member's long-term memory block
	// (agentmemory.PromptBlock); "" on other turns.
	Memory string
	// Assistants is the block on the staff member's personal assistants
	// (agenttask.AssistantsPrompt); "" on other turns.
	Assistants string
	// OnReplyGuide, when set, gets the reply guide blocks as read for this
	// turn, for its setup (agents.Plan.Setup).
	OnReplyGuide func([]agents.PromptPart)
}

// AddTurnRules adds r's rules to input and prompt (see engine.AddZaloReplyGuide
// for where they go when the flow keeps its own prompt). record, when set,
// gets each block added, in order.
func AddTurnRules(input, prompt string, r TurnRules, record func(agents.PromptPart)) (string, string) {
	step := func(part agents.PromptPart, apply func()) {
		beforeInput, beforePrompt := input, prompt
		apply()
		if record == nil {
			return
		}
		added := strings.TrimPrefix(prompt, beforePrompt)
		if prompt == beforePrompt {
			added = strings.TrimPrefix(input, beforeInput)
		}
		if part.Text = strings.TrimSpace(added); part.Text != "" {
			record(part)
		}
	}
	// An agent that reads its guides on demand gets the ERP, product advice
	// and order rules from read_agent_playbook (agents.Plan.Guides), and the
	// B2B promotion rules from the lookup_b2b_promotions tool description.
	onDemand := r.Plan.GuidesOnDemand()
	if r.ERP != nil && !onDemand {
		lookup := ""
		if r.Promotion != nil {
			lookup = r.Promotion.Lookup
		}
		step(agents.PromptPart{Key: "erp_lookup", Title: "Tra cứu ERP (theo công cụ và quyền của khách)", Source: "tool"}, func() {
			input, prompt = engine.AddERPLookupInstructions(input, prompt, r.ERP, false, lookup)
		})
	}
	if r.ProductAdvice {
		if !onDemand {
			step(ruleStep(engine.PromptProductAdvice), func() {
				input, prompt = engine.AddProductAdviceInstruction(r.TenantID, input, prompt)
			})
		}
		if advice := strings.TrimSpace(r.Advice); advice != "" {
			step(agents.PromptPart{Key: "product_advice_context", Title: "Ghi chú sản phẩm tìm được cho tin nhắn", Source: "context"}, func() {
				if prompt != "" {
					prompt += "\n\n" + advice
				} else {
					input += "\n\n" + advice
				}
			})
		}
	}
	if r.KnowledgeImages {
		step(ruleStep(engine.PromptKnowledgeImages), func() {
			input, prompt = engine.AddKnowledgeImageInstruction(r.TenantID, input, prompt)
		})
	}
	parts := r.Plan.ReplyGuideParts(r.TenantID, r.AllowQuiet, r.PersonalZalo)
	input, prompt = engine.AddZaloReplyGuide(input, prompt, agents.JoinReplyGuide(parts)+r.ReplyContext)
	if r.OnReplyGuide != nil {
		r.OnReplyGuide(parts)
	}
	if record != nil {
		for _, part := range parts {
			record(part)
		}
	}
	staffBlock := func(key, title, text string) {
		if text = strings.TrimSpace(text); text == "" {
			return
		}
		step(agents.PromptPart{Key: key, Title: title, Source: "context"}, func() {
			if prompt != "" {
				prompt += "\n\n" + text
			} else {
				input = text + "\n\n" + input
			}
		})
	}
	staffBlock("agent_memory", "Trí nhớ dài hạn (điều người dùng đã dạy)", r.Memory)
	staffBlock("my_assistants", "Trợ lý riêng của người đang chat", r.Assistants)
	if r.Promotion != nil {
		step(agents.PromptPart{Key: "b2b_promotion_fallback", Title: "Khi chưa tra được khuyến mãi B2B", Source: "shared"}, func() {
			input, prompt = r.Promotion.AddFallback(r.TenantID, input, prompt)
		})
	}
	return input, prompt
}

func ruleStep(key string) agents.PromptPart {
	p, _ := engine.LookupTaskPrompt(key)
	source, tools := agents.TaskPromptScope(key)
	return agents.PromptPart{Key: key, Title: p.Title, Source: source, Tools: tools}
}

// ProductAdviceNotes is the catalog notes a Zalo OA turn adds for message
// (recent: the chat so far, for a follow-up like "mẫu đó còn màu nào").
func ProductAdviceNotes(ctx context.Context, perm *engine.GroupPermissionContext, message string, recent []chatmemory.RecentTurn) (string, error) {
	advice, err := productAdviceForTurn(ctx, perm, message, func() []chatmemory.RecentTurn { return recent })
	notes, _ := productAdviceContext(advice, false)
	return notes, err
}
