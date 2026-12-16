package workers

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestSelectSystemPrompt(t *testing.T) {
	const (
		publicPrompt   = "PUBLIC_OWN_SCOPE"
		internalPrompt = "INTERNAL_ALL_SCOPE"
	)

	tests := []struct {
		name           string
		agentType      string
		publicPrompt   string
		internalPrompt string
		want           string
	}{
		{
			name:           "private agent uses internal prompt",
			agentType:      "private",
			publicPrompt:   publicPrompt,
			internalPrompt: internalPrompt,
			want:           internalPrompt,
		},
		{
			name:           "public agent uses public prompt",
			agentType:      "public",
			publicPrompt:   publicPrompt,
			internalPrompt: internalPrompt,
			want:           publicPrompt,
		},
		{
			name:           "private with empty internal returns empty (falls back to flow global, NOT public)",
			agentType:      "private",
			publicPrompt:   publicPrompt,
			internalPrompt: "",
			want:           "",
		},
		{
			name:           "public with empty public returns empty",
			agentType:      "public",
			publicPrompt:   "",
			internalPrompt: internalPrompt,
			want:           "",
		},
		{
			name:           "unknown agent type defaults to public prompt",
			agentType:      "",
			publicPrompt:   publicPrompt,
			internalPrompt: internalPrompt,
			want:           publicPrompt,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := selectSystemPrompt(tt.agentType, tt.publicPrompt, tt.internalPrompt)
			if got != tt.want {
				t.Fatalf("selectSystemPrompt(%q, %q, %q) = %q, want %q",
					tt.agentType, tt.publicPrompt, tt.internalPrompt, got, tt.want)
			}
		})
	}
}

func TestNormalizeLangflowReply(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"No relevant supporting sources were found for that request.", botEmptyAnswerMessage},
		{"  NO RELEVANT SUPPORTING SOURCES WERE FOUND FOR THAT REQUEST\n", botEmptyAnswerMessage},
		{"Dạ mẫu này hiện hết hàng ạ.", "Dạ mẫu này hiện hết hàng ạ."},
		{"[RICH_MESSAGE_SENT]", "[RICH_MESSAGE_SENT]"},
		{"Here is the quote: No relevant supporting sources were found for that request.", "Here is the quote: No relevant supporting sources were found for that request."},
	} {
		if got := normalizeLangflowReply(tc.input); got != tc.want {
			t.Errorf("normalizeLangflowReply(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestPublicLineStockReply(t *testing.T) {
	inStock := publicLineStockReply("Bulldog TORII", 25)
	if !strings.Contains(inStock, "còn hàng") || strings.Contains(inStock, "25") {
		t.Errorf("public in-stock reply leaked count or missed status: %q", inStock)
	}
	outOfStock := publicLineStockReply("Bulldog TORII", 0)
	if !strings.Contains(outOfStock, "hết hàng") || strings.Contains(outOfStock, "0") {
		t.Errorf("public out-of-stock reply leaked count or missed status: %q", outOfStock)
	}
}

func TestPublicStockStatusInstructionRequiresStatusOnly(t *testing.T) {
	for _, want := range []string{"còn hàng", "hết hàng", "TUYỆT ĐỐI KHÔNG nêu số lượng tồn kho cụ thể"} {
		if !strings.Contains(engine.TaskPromptText("", engine.PromptPublicStockRules), want) {
			t.Errorf("public stock rules missing %q", want)
		}
	}
}

func TestTurnRulesKnowledgeGrounding(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tools   []string
		enabled bool
		want    bool
	}{
		{name: "customer or staff with document access", tools: []string{"search_knowledge"}, enabled: true, want: true},
		{name: "agent without document access", tools: []string{"search_products"}, enabled: true},
		{name: "handover turn", tools: []string{"search_knowledge"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{Tools: tc.tools}}}
			var parts []agents.PromptPart
			_, prompt := AddTurnRules("Hỏi điều kiện đổi trả?", "Prompt trợ lý", TurnRules{
				Plan: plan, KnowledgeGrounding: tc.enabled,
			}, func(part agents.PromptPart) {
				if part.Key == engine.PromptKnowledgeGrounding {
					parts = append(parts, part)
				}
			})
			wantCount := 0
			if tc.want {
				wantCount = 1
			}
			if count := strings.Count(prompt, engine.KnowledgeGroundingPrompt); count != wantCount || len(parts) != wantCount {
				t.Fatalf("knowledge guide occurrences in prompt = %d, preview parts = %d, want %d each", count, len(parts), wantCount)
			}
			if tc.want && (parts[0].Source != "tool" || len(parts[0].Tools) != 1 || parts[0].Tools[0] != "search_knowledge") {
				t.Fatalf("unexpected knowledge guide metadata: %+v", parts[0])
			}
		})
	}
}
