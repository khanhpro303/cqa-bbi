package workers

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/engine"
)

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
