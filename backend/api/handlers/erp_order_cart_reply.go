package handlers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

func cartReplyMatches(model string, fields ...string) bool {
	return model == "" || slices.Contains(engine.CartModelCodes(strings.Join(fields, " ")), model)
}

func cartReplyProblem(model, target string) cartOutcome {
	return cartOutcome{problem: fmt.Sprintf(
		"Khách đang trả lời về mã %s. Giữ nguyên mục %q. Dùng tên/mã đúng của món khách đang trả lời và chỉ dùng pending_id thuộc món đó.",
		model, target,
	)}
}

func cartLineReplyMatches(model string, line orderactions.CartLine) bool {
	return cartReplyMatches(model, line.Name, line.Line, line.SKU, line.Color)
}

func cartProductReplyMatches(model string, p models.CachedProduct) bool {
	return cartReplyMatches(model, p.TEN, p.TEN_DONG_BO_WEB, p.MA, p.MA_CHA, p.THUOC_TINH_1)
}
