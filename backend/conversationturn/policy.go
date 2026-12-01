// Package conversationturn defines when to assemble related incoming text
// before a chatbot processes it. Each channel owns delivery and storage.
package conversationturn

import (
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

const (
	ShortWait        = 20 * time.Second
	ContinuationWait = 3*time.Minute + 30*time.Second
	MaxWait          = 7 * time.Minute
	MaxAge           = 8 * time.Minute
	MaxMessages      = 15
	MaxTextBytes     = 6000
)

var humanRequest = regexp.MustCompile(`(?:^|[^\pL\pN])(?:gặp|nói chuyện với|kết nối với|chuyển(?: tiếp)?(?: cho| sang| tới)?|nhờ|gọi) (?:em |mình |tôi |anh |chị )?(?:đến |cho |với )?(?:nhân viên|người hỗ trợ|tư vấn viên)(?:$|[^\pL\pN])`)

// HumanRequested detects an explicit request for a person. Channels keep
// their own permissions and decide what can actually be handed off.
func HumanRequested(text string) bool {
	normalized := strings.Join(strings.Fields(strings.ToLower(norm.NFC.String(text))), " ")
	return strings.Trim(normalized, " .!?") == "nhân viên" || humanRequest.MatchString(normalized)
}

// Wait is the quiet period for an eligible turn. An explicit human request
// ends the wait. An ongoing turn or an unfinished introduction gets longer.
func Wait(text string, continuing bool) time.Duration {
	if HumanRequested(text) {
		return 0
	}
	text = strings.TrimSpace(text)
	if continuing || strings.HasSuffix(text, ":") || strings.HasSuffix(text, "...") || strings.HasSuffix(text, "…") {
		return ContinuationWait
	}
	return ShortWait
}
