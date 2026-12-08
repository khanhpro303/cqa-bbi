package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestStockQuantityFollowup(t *testing.T) {
	for _, message := range []string{"5 cái", "5", "Dạ, em cần 12 chiếc ạ.", "10pcs"} {
		if !isStockQuantityReply(message) {
			t.Errorf("did not identify stock quantity answer %q", message)
		}
	}
	for _, message := range []string{"0 cái", "5 ngày gần đây", "size 50", "5 triệu", "LS2 FF901", "lấy 5 cái"} {
		if isStockQuantityReply(message) {
			t.Errorf("treated unrelated or purchase message as a stock quantity answer: %q", message)
		}
	}

	question := chatmemory.RecentTurn{Speaker: "Bot", Text: engine.PublicStockQuantityQuestion}
	if !followsStockQuantityQuestion([]chatmemory.RecentTurn{{Speaker: "Khách", Text: "FF901 đen size L còn nhiêu cái?"}, question}) {
		t.Fatal("did not recognize the latest bot question")
	}
	if followsStockQuantityQuestion([]chatmemory.RecentTurn{question, {Speaker: "Bot", Text: "Chọn một dòng theo số trong danh sách."}}) {
		t.Fatal("used the older stock question after the bot asked for a menu selection")
	}
	if followsStockQuantityQuestion([]chatmemory.RecentTurn{{Speaker: "Khách", Text: question.Text}}) {
		t.Fatal("treated customer text as a bot question")
	}
}
