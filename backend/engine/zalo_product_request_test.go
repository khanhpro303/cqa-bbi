package engine

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestZaloProductRequestPrompts(t *testing.T) {
	shared := ZaloReplyGuide("", false, true)
	for _, want := range []string{ZaloProductRequestPrefix, "tạo mã bán riêng", "tách phụ kiện", "thu mua", "hàng tương đương"} {
		if !strings.Contains(shared, want) {
			t.Errorf("shared Zalo guide omitted %q", want)
		}
	}
	for _, key := range []string{PromptUnansweredHandover, PromptPZHandover, PromptPZInternbotDraft, PromptPZInternbotStaffDraft} {
		prompt := TaskPromptText("", key)
		if !strings.Contains(prompt, HumanReviewMarker) || !strings.Contains(prompt, ZaloProductRequestPrefix) {
			t.Errorf("%s omitted the product request output format", key)
		}
	}
}

func TestZaloProductRequestReplyUsesOnlySavedReceipt(t *testing.T) {
	const reply = "Dạ, em đã ghi nhận nhu cầu ạ."
	code := "T123456789012"
	if got := ZaloProductRequestReply(reply, models.CustomerCase{WorkRef: "legacy-ref", ReceiptCode: &code}); got != reply {
		t.Fatalf("unsaved work changed the reply: %q", got)
	}
	saved := models.CustomerCase{ID: "saved", ReceiptCode: &code}
	if got := ZaloProductRequestReply(reply, saved); got != reply+"\nMã tiếp nhận #"+code+"." {
		t.Fatalf("saved receipt was not rendered: %q", got)
	}
	if got := ZaloProductRequestReply("", saved); got != "" {
		t.Fatalf("a quiet turn became a reply: %q", got)
	}
}
