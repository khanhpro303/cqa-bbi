package workers

import (
	"regexp"
	"strings"
)

func normalizedOrderFollowupText(message string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(message), " ")), ".!?")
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
