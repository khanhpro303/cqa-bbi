package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

const (
	GuestKnowledgeVerificationReply = "Dạ, để tra giá, tồn kho, đơn hàng hoặc công nợ, anh/chị cần xác thực tài khoản Zalo. Anh/chị vui lòng liên hệ nhân viên để được cấp mã xác thực ạ."
	GuestKnowledgeUnavailableReply  = "Dạ, hiện em chưa tra được tài liệu tư vấn. Anh/chị vui lòng thử lại sau hoặc liên hệ nhân viên hỗ trợ ạ."
)

var ErrGuestKnowledgeNotConfigured = errors.New("public knowledge flow is not configured")

// Match common direct ERP questions before Langflow runs. Indirect questions and
// follow-ups are handled by the guest prompt, with the same knowledge-only grant.
var (
	guestERPLookup = regexp.MustCompile(`\b(?:` +
		`(?:tra|xem|hoi|xin) gia|gia bao nhieu|bao nhieu tien|gia$` +
		`|ton bao nhieu|so luong ton|con (?:hang|size|mau|san hang)` +
		`|(?:tra|xem|kiem tra) don|don (?:hang )?(?:cua|hom nay|den dau|toi dau|sap giao)|don nao sap giao` +
		`|(?:tra|xem|kiem tra) cong no|cong no cua|no bao nhieu)\b`)
	guestERPTopic = regexp.MustCompile(`\b(?:bao gia|don gia|gia (?:ban|si|le)|ton kho|het hang|trang thai don|cong no)\b`)
	guestPolicy   = regexp.MustCompile(`\b(?:chinh sach|quy trinh|quy dinh|nghia la gi)\b`)
)

func guestKnowledgeRequiresVerification(text string) bool {
	normalized := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		if r == 'đ' {
			return 'd'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, norm.NFD.String(strings.ToLower(text)))
	text = strings.Join(strings.Fields(normalized), " ")
	return guestERPLookup.MatchString(text) || (guestERPTopic.MatchString(text) && !guestPolicy.MatchString(text))
}

// RunGuestKnowledge calls the tenant's public flow with an MCP credential that
// exposes only public documents. It supplies no ERP grant or customer identity.
func RunGuestKnowledge(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, scope, text string) (LangflowResult, error) {
	return RunGuestKnowledgeWithScope(ctx, client, flow, key, tenantID, scope, text, "", "", GuestKnowledgeRules{Knowledge: true, ProductAdvice: true})
}

// GuestKnowledgeRules selects the guest prompts the answering agent can use.
type GuestKnowledgeRules struct {
	Knowledge     bool
	ProductAdvice bool
}

// RunGuestKnowledgeWithScope adds a specialist's signed scope and prompt to a public guest turn.
func RunGuestKnowledgeWithScope(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, scope, text, permission, prompt string, rules GuestKnowledgeRules) (LangflowResult, error) {
	return RunGuestKnowledgeWithMemory(ctx, client, flow, key, tenantID, scope, text, permission, prompt, "", rules)
}

// RunGuestKnowledgeWithMemory is RunGuestKnowledgeWithScope for a Zalo OA
// guest whose own 1:1 chat has memory (chatmemory PromptContext), added to
// the prompt as for a personal Zalo guest; "" adds nothing.
func RunGuestKnowledgeWithMemory(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, scope, text, permission, prompt, memory string, rules GuestKnowledgeRules) (LangflowResult, error) {
	return runOAGuestKnowledge(ctx, client, flow, key, tenantID, guestKnowledgeSessionID(tenantID, scope), text, permission, prompt, memory, rules)
}

// PreviewOAGuestKnowledge uses the OA guest rules in an isolated test session.
func PreviewOAGuestKnowledge(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, sessionID, text, permission, prompt string, rules GuestKnowledgeRules) (LangflowResult, error) {
	return runOAGuestKnowledge(ctx, client, flow, key, tenantID, sessionID, text, permission, prompt, "", rules)
}

func runOAGuestKnowledge(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, sessionID, text, permission, prompt, memory string, rules GuestKnowledgeRules) (LangflowResult, error) {
	if rules.Knowledge {
		prompt = WithKnowledgeGrounding(prompt)
	}
	return runGuestKnowledgeWithMemory(ctx, client, flow, key, tenantID, sessionID, text, permission, "", PromptKnowledgeImages, prompt, memory, false, false, rules)
}

func guestKnowledgeSessionID(tenantID, scope string) string {
	if scope == "" {
		return ""
	}
	return fmt.Sprintf("zalo-guest-%x", sha256.Sum256([]byte(tenantID+"\x00"+scope)))
}

// RunPersonalZaloGuestKnowledge uses the public knowledge grant and the
// Personal Zalo attachment policy. The optional complaint permission is
// scoped to the current turn.
//
// memory is what earlier sessions taught about this chat (chatmemory
// PromptContext), added to the prompt; "" adds nothing.
func RunPersonalZaloGuestKnowledge(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, scope, text, permission, guide, memory, handoverGuide string, complaints bool, rules GuestKnowledgeRules) (LangflowResult, error) {
	return runGuestKnowledgeWithMemory(ctx, client, flow, key, tenantID, guestKnowledgeSessionID(tenantID, scope), text, permission, guide, PromptPZKnowledgeImages, handoverGuide, memory, complaints, false, rules)
}

// RunPersonalZaloGuestDraft uses the guest knowledge grant with the tenant's
// public writing instructions. complaints adds the complaint guide; the
// permission then carries a simulated complaint grant (Internbot), so no
// record is changed.
func RunPersonalZaloGuestDraft(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, scope, text, permission, publicPrompt, guide string, complaints bool, rules GuestKnowledgeRules) (LangflowResult, error) {
	// Let a staff draft consider the actual conversation before deciding that it needs human help.
	// The same guest token still prevents access to ERP.
	return runGuestKnowledgeWithMemory(ctx, client, flow, key, tenantID, guestKnowledgeSessionID(tenantID, scope), text, permission, guide, PromptPZKnowledgeImages, publicPrompt, "", complaints, true, rules)
}

func guestKnowledgePrompt(tenantID string, rules GuestKnowledgeRules) string {
	if !rules.Knowledge {
		// Only a complaint turn can reach Langflow without document access.
		return "Bạn là trợ lý ghi nhận khiếu nại. Trả lời bằng tiếng Việt. Chỉ dùng công cụ complaint_record theo hướng dẫn dưới đây. " +
			"Nếu khách chỉ muốn tra giá, tồn kho, đơn hàng hay công nợ, chỉ trả " + GuestVerificationMarker + " trên một dòng. " +
			"Nếu khách cần tư vấn ngoài phạm vi khiếu nại, chỉ trả câu sau: " + GuestKnowledgeUnavailableReply
	}
	prompt := TaskPromptText(tenantID, PromptGuestKnowledge)
	if rules.ProductAdvice {
		prompt += "\n\n" + TaskPromptText(tenantID, PromptProductAdvice)
	}
	return prompt
}

func runGuestKnowledgeWithMemory(ctx context.Context, client FlowRunner, flow LangflowConfig, key, tenantID, session, text, permission, guide, imagePromptKey, publicPrompt, memory string, complaints, draft bool, rules GuestKnowledgeRules) (LangflowResult, error) {
	if !complaints && !draft && guestKnowledgeRequiresVerification(text) {
		return LangflowResult{Text: GuestKnowledgeVerificationReply}, nil
	}
	unavailable := GuestKnowledgeUnavailableReply
	if draft {
		unavailable = HumanReviewMarker
	}
	if !rules.Knowledge && !complaints {
		return LangflowResult{Text: unavailable}, nil
	}
	// A native agent answers without the tenant's Langflow flow.
	if !(RunsWithoutLangflow(client) || GuestKnowledgeConfigured(flow)) || key == "" || tenantID == "" || session == "" {
		if draft {
			return LangflowResult{Text: unavailable}, nil
		}
		return LangflowResult{}, ErrGuestKnowledgeNotConfigured
	}
	token, err := SignKnowledgePreviewToken(key, tenantID, "public")
	if err != nil {
		return LangflowResult{}, err
	}
	prompt := guestKnowledgePrompt(tenantID, rules)
	if publicPrompt = strings.TrimSpace(publicPrompt); publicPrompt != "" {
		if imagePromptKey == PromptPZKnowledgeImages {
			prompt += "\n\n" + TaskPromptText(tenantID, PromptPZGuestChannelLead) + "\n" + publicPrompt
		} else {
			prompt += "\n\n" + publicPrompt
		}
	}
	if complaints {
		prompt += "\n\n" + TaskPromptText(tenantID, PromptPZGuestComplaint) + "\n\n" + guide
	}
	if memory = strings.TrimSpace(memory); memory != "" {
		prompt += "\n\n" + memory
	}
	input := text
	if rules.Knowledge {
		input, prompt = addKnowledgeImageInstruction(input, prompt, TaskPromptText(tenantID, imagePromptKey))
		input, prompt = (PromotionTurnGuidance{MissingDealerCode: true}).AddFallback(input, prompt)
	}
	result, err := client.RunFlowWithCustomerUsage(ctx, session, session, input,
		flow.APIURL, flow.APIKey, flow.PublicFlowID, "", permission, token, prompt)
	if err != nil {
		return LangflowResult{}, err
	}
	reply := strings.TrimSpace(result.Text)
	switch {
	case draft && (strings.Contains(result.Text, GuestVerificationMarker) ||
		reply == GuestKnowledgeVerificationReply || reply == GuestKnowledgeUnavailableReply):
		result.Text = HumanReviewMarker
	case strings.Contains(result.Text, GuestVerificationMarker):
		result.Text = GuestKnowledgeVerificationReply
	case reply == "", strings.Contains(result.Text, "[RICH_MESSAGE_SENT]"):
		result.Text = unavailable
	}
	return result, nil
}

// GuestKnowledgeConfigured reports whether the tenant set up its own public
// flow and API key, which unverified guests are answered from. Without them a
// guest gets GuestKnowledgeUnavailableReply.
func GuestKnowledgeConfigured(flow LangflowConfig) bool {
	return flow.APIURL != "" && flow.APIKey != "" && flow.PublicFlowID != "" && !sameGuestFlowID(flow.FlowID, flow.PublicFlowID) &&
		flow.PublicFlowIDSource == LangflowSourceTenant && flow.APIKeySource == LangflowSourceTenant
}

func sameGuestFlowID(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if strings.EqualFold(a, b) {
		return true
	}
	aID, aErr := uuid.Parse(a)
	bID, bErr := uuid.Parse(b)
	return aErr == nil && bErr == nil && aID == bID
}
