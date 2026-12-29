package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// ERP-looking guest questions are not caught by keywords before the agent:
// the guest prompt decides and answers with GuestVerificationMarker.
func TestGuestKnowledgeLeavesERPQuestionsToTheAgent(t *testing.T) {
	for _, text := range []string{"FF901 giá?", "Còn size L không?", "Xem công nợ"} {
		t.Run(text, func(t *testing.T) {
			_, err := RunGuestKnowledgeWithMemory(context.Background(), nil, LangflowConfig{}, "", "", "", text, "", "", "", GuestKnowledgeRules{Knowledge: true})
			if !errors.Is(err, ErrGuestKnowledgeNotConfigured) {
				t.Fatalf("got %v, want the agent path", err)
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
		{"Đơn nào sắp giao?", GuestKnowledgeUnavailableReply},
	} {
		t.Run(tc.text, func(t *testing.T) {
			result, err := RunGuestKnowledgeWithMemory(context.Background(), nil, LangflowConfig{}, "", "", "", tc.text, "", "", "", GuestKnowledgeRules{})
			if err != nil || result.Text != tc.want {
				t.Fatalf("got %q, %v, want %q", result.Text, err, tc.want)
			}
		})
	}
}

func TestInternbotGuestDraftWithoutFlowNeedsStaff(t *testing.T) {
	const text = "Kiểm tra đơn hàng giúp em ạ"
	rules := GuestKnowledgeRules{Knowledge: true}
	draft, err := RunPersonalZaloGuest(t.Context(), nil, LangflowConfig{}, "", "", "", text, "", "", "", "", false, true, rules)
	if err != nil || draft.Text != HumanReviewMarker {
		t.Fatalf("guest draft without a flow got %q, %v", draft.Text, err)
	}
	if _, err := RunPersonalZaloGuest(t.Context(), nil, LangflowConfig{}, "", "", "", text, "", "", "", "", false, false, rules); !errors.Is(err, ErrGuestKnowledgeNotConfigured) {
		t.Fatalf("ordinary guest turn got %v, want the agent path", err)
	}
}

func TestGuestComplaintOnlyPromptDoesNotRequireDocumentSearch(t *testing.T) {
	prompt := GuestComplaintOnlyPrompt("")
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
			_, err := RunGuestKnowledgeWithMemory(context.Background(), nil, flow, "site-key", "tenant", "scope", "Chính sách đổi trả?", "", "", "", GuestKnowledgeRules{Knowledge: true})
			if !errors.Is(err, ErrGuestKnowledgeNotConfigured) {
				t.Fatalf("got %v, want guest configuration error", err)
			}
		})
	}
}
