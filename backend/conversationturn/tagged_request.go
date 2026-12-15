package conversationturn

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

var taggedHumanRequest = regexp.MustCompile(`(?:^|[.!?,;]\s*|(?:ơi|(?:cho|giúp) (?:em|tôi|mình|anh|chị)(?: được)?|xin|cần|muốn) )(?:gặp|nói chuyện với|kết nối với|chuyển(?: tiếp)? (?:cho|sang|tới)|gọi(?: giúp)?) (?:anh |chị |bạn |em )?(?:nhân viên |người hỗ trợ |tư vấn viên )?(?:\[@[0-9]+\]|@[\pL\pN])`)

// TaggedHumanRequested recognizes a request to speak to the person in a
// native tag. Call it only for messages carrying native Zalo mentions.
func TaggedHumanRequested(text string) bool {
	normalized := strings.Join(strings.Fields(strings.ToLower(norm.NFC.String(text))), " ")
	return taggedHumanRequest.MatchString(normalized)
}
