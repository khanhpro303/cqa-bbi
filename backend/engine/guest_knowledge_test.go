package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGuestKnowledgeVerificationBypassesLangflow(t *testing.T) {
	for _, text := range []string{"FF901 giá?", "BAO GIA FF901", "Còn size L không?", "Đơn nào sắp giao?", "Xem công nợ"} {
		t.Run(text, func(t *testing.T) {
			result, err := RunGuestKnowledge(context.Background(), nil, LangflowConfig{}, "", "", "", text)
			if err != nil || result.Text != GuestKnowledgeVerificationReply {
				t.Fatalf("got %q, %v", result.Text, err)
			}
		})
	}
	for _, text := range []string{"Hướng dẫn đổi size?", "Chính sách báo giá thế nào?", "Chính sách xử lý đơn hết hàng thế nào?", "Các trạng thái đơn hàng nghĩa là gì?"} {
		t.Run(text, func(t *testing.T) {
			if guestKnowledgeRequiresVerification(text) {
				t.Fatal("general advice should go to the public knowledge flow")
			}
		})
	}
}

func TestGuestKnowledgeWithoutAnEligibleAgentBypassesLangflow(t *testing.T) {
	for _, tc := range []struct {
		text string
		want string
	}{
		{"Hướng dẫn đổi size?", GuestKnowledgeUnavailableReply},
		{"Đơn nào sắp giao?", GuestKnowledgeVerificationReply},
	} {
		t.Run(tc.text, func(t *testing.T) {
			result, err := RunGuestKnowledgeWithScope(context.Background(), nil, LangflowConfig{}, "", "", "", tc.text, "", "", GuestKnowledgeRules{})
			if err != nil || result.Text != tc.want {
				t.Fatalf("got %q, %v, want %q", result.Text, err, tc.want)
			}
		})
	}
}

func TestInternbotGuestTrackingDraftWithoutFlowNeedsStaff(t *testing.T) {
	const text = "Chị ơi cho em xin mã vận đơn của đơn DH01 ạ"
	rules := GuestKnowledgeRules{Knowledge: true}
	draft, err := RunPersonalZaloGuestDraft(t.Context(), nil, LangflowConfig{}, "", "", "", text, "", "", "", false, rules)
	if err != nil || draft.Text != InternbotTrackingReviewMarker {
		t.Fatalf("tracking draft without a flow got %q, %v", draft.Text, err)
	}
	reply, err := RunPersonalZaloGuestKnowledge(t.Context(), nil, LangflowConfig{}, "", "", "", text, "", "", "", false, rules)
	if err != nil || reply.Text != GuestKnowledgeVerificationReply {
		t.Fatalf("ordinary guest turn got %q, %v", reply.Text, err)
	}
}

func TestGuestComplaintOnlyPromptDoesNotRequireDocumentSearch(t *testing.T) {
	prompt := guestKnowledgePrompt("", GuestKnowledgeRules{})
	if !strings.Contains(prompt, "complaint_record") || !strings.Contains(prompt, GuestVerificationMarker) ||
		!strings.Contains(prompt, GuestKnowledgeUnavailableReply) || strings.Contains(prompt, "search_knowledge") {
		t.Fatalf("complaint-only prompt = %q", prompt)
	}
}

func TestGuestKnowledgeRejectsSharedOrPrivateFlowConfiguration(t *testing.T) {
	const publicID = "37593e48-052f-4be3-abcc-94a21465b3aa"
	good := LangflowConfig{
		APIURL: "https://langflow.example", APIKey: "tenant-key",
		APIKeySource: LangflowSourceTenant, PublicFlowIDSource: LangflowSourceTenant,
		FlowID: "private", PublicFlowID: publicID,
	}
	for name, change := range map[string]func(*LangflowConfig){
		"private fallback":  func(flow *LangflowConfig) { flow.PublicFlowID = "" },
		"shared API key":    func(flow *LangflowConfig) { flow.APIKeySource = LangflowSourceEnv },
		"shared flow":       func(flow *LangflowConfig) { flow.PublicFlowIDSource = LangflowSourceEnv },
		"same private flow": func(flow *LangflowConfig) { flow.FlowID = "{37593E48-052F-4BE3-ABCC-94A21465B3AA}" },
	} {
		t.Run(name, func(t *testing.T) {
			flow := good
			change(&flow)
			_, err := RunGuestKnowledge(context.Background(), nil, flow, "site-key", "tenant", "scope", "Chính sách đổi trả?")
			if !errors.Is(err, ErrGuestKnowledgeNotConfigured) {
				t.Fatalf("got %v, want guest configuration error", err)
			}
		})
	}
}
