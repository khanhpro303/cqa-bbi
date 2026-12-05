package salesmissions

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// priceToken matches a number written the ways Vietnamese sellers write
// prices: 1500000, 1.500.000, 1,500,000, 1500k, 1.500k, 1,5 triệu, 1tr5,
// 1tr500, 1.5tr, 1 củ 5.
var numberSeparator = regexp.MustCompile(`[.,]`)

var priceToken = regexp.MustCompile(`(\d+(?:[.,]\d+)*)\s*(?:(triệu|trieu|tr|củ|cu)(?:\s?(\d{1,3}))?|(k|nghìn|ngàn|nghin|ngan))?`)

// PriceCandidates reads every number in text as the prices it could mean,
// in đồng. A bare number may be written in thousands ("1500" for 1.500.000
// in a chat about 1.500k) or millions ("1,5"), so it yields all three.
func PriceCandidates(text string) []float64 {
	text = strings.ToLower(text)
	var out []float64
	for _, m := range priceToken.FindAllStringSubmatch(text, -1) {
		n, ok := parseNumber(m[1])
		if !ok {
			continue
		}
		million, tail, thousand := m[2], m[3], m[4]
		switch {
		case million != "":
			v := n * 1e6
			if tail != "" {
				if d, err := strconv.Atoi(tail); err == nil {
					v += float64(d) / math.Pow10(len(tail)) * 1e6
				}
			}
			out = append(out, v)
		case thousand != "":
			out = append(out, n*1000)
		default:
			out = append(out, n, n*1000)
			if n < 1000 {
				out = append(out, n*1e6)
			}
		}
	}
	return out
}

// MentionsPrice reports whether text writes price in any common form.
func MentionsPrice(text string, price float64) bool {
	if price <= 0 || strings.TrimSpace(text) == "" {
		return false
	}
	for _, v := range PriceCandidates(text) {
		if math.Abs(v-price) < 0.5 {
			return true
		}
	}
	return false
}

// parseNumber reads 1.500.000, 1,500,000, 1,5 and 1.5. A separator followed
// by exactly three digits groups thousands; any other separator is the
// decimal point.
func parseNumber(s string) (float64, bool) {
	parts := numberSeparator.Split(s, -1)
	if len(parts) == 1 {
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
	whole := parts[0]
	frac := ""
	for i, p := range parts[1:] {
		last := i == len(parts)-2
		if len(p) == 3 && !(last && len(parts) == 2 && len(whole) > 3) {
			whole += p
			continue
		}
		if !last {
			return 0, false
		}
		frac = p
	}
	v, err := strconv.ParseFloat(whole, 64)
	if err != nil {
		return 0, false
	}
	if frac != "" {
		f, err := strconv.ParseFloat("0."+frac, 64)
		if err != nil {
			return 0, false
		}
		v += f
	}
	return v, true
}
