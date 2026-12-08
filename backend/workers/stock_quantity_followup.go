package workers

import (
	"regexp"
	"strings"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/engine"
)

var stockQuantityAnswer = regexp.MustCompile(`^(?:dạ[, ]+)?(?:(?:anh|chị|em|mình|tôi) )?(?:cần )?[1-9][0-9]*(?: ?(?:cái|chiếc|con|bộ|đôi|pcs))?(?: (?:ạ|nhé|nha|em))?[.!?]*$`)

func isStockQuantityReply(message string) bool {
	return stockQuantityAnswer.MatchString(strings.ToLower(strings.Join(strings.Fields(message), " ")))
}

func followsStockQuantityQuestion(recent []chatmemory.RecentTurn) bool {
	if len(recent) == 0 {
		return false
	}
	last := recent[len(recent)-1]
	return last.Speaker == "Bot" &&
		strings.Contains(strings.ToLower(last.Text), strings.ToLower(engine.PublicStockQuantityQuestion))
}
