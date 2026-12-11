package workers

import (
	"regexp"
	"strings"

	"github.com/vietbui/chat-quality-agent/chatmemory"
)

// A request to default to today's results has no business keywords of its
// own. Require an exact short preference and the sender's own order context.
func isCurrentOrderFollowup(message string, recent []chatmemory.RecentTurn) bool {
	if !isCurrentOrderPreference(normalizedOrderFollowupText(message)) {
		return false
	}
	for i := len(recent) - 1; i >= 0; i-- {
		turn := recent[i]
		if turn.Speaker == "Khách" && strings.Contains(strings.ToLower(turn.Text), "đơn hàng") {
			return true
		}
	}
	return false
}

func normalizedOrderFollowupText(message string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(message), " ")), ".!?")
}

func isCurrentOrderPreference(text string) bool {
	switch text {
	case "luôn mặc định trả lời kết quả của hiện tại", "mặc định trả lời kết quả hiện tại",
		"mặc định xem hôm nay", "luôn mặc định xem hôm nay", "mặc định xem kết quả hôm nay":
		return true
	default:
		return false
	}
}

var orderPeriodAnswer = regexp.MustCompile(`^(?:xem thêm |xem )?([357]) ngày(?: gần đây| qua)?(?: ạ| nhé)?$`)

func orderFollowupDays(message string) int {
	if match := orderPeriodAnswer.FindStringSubmatch(normalizedOrderFollowupText(message)); len(match) > 0 {
		return int(match[1][0] - '0')
	}
	return 0
}

var lookupPeriodAnswer = regexp.MustCompile(`^(?:hôm nay|hôm qua|tháng (?:này|trước|[0-9]{1,2})|quý (?:này|trước|[1-4])|[0-9]{1,2} ngày(?: gần đây| qua)?)$`)

func isExpectedLookupFollowup(message string) bool {
	return isDisambiguationReply(message) || orderFollowupDays(message) > 0 ||
		lookupPeriodAnswer.MatchString(normalizedOrderFollowupText(message))
}
