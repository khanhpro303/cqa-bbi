package fileread

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// style is how a column writes numbers and dates, which one cell may leave
// open: 1.234 is a thousand or a decimal, 03/04 is in March or in April. The
// zero style leaves both open.
type style struct {
	decimal rune   // '.', ',' or 0
	dates   string // "dmy", "mdy" or ""
}

type verdict int

const (
	isNot  verdict = iota // no number (or no date)
	isOpen                // one of two: the style would tell
	isSo
)

// maxDigits of a number: more is no figure of a table.
const maxDigits = 40

var (
	units = map[string]string{
		"đ": "vnd", "₫": "vnd", "vnd": "vnd", "vnđ": "vnd", "đồng": "vnd", "$": "usd", "usd": "usd", "us$": "usd", "€": "eur", "eur": "eur", "%": "%",
	}
	numberParts = regexp.MustCompile(`^([^\d.,()+−-]*)([+−-]?)([^\d.,()+−-]*)(\d[\d., ]*|[.,]\d+)(?:[eE]([+-]?\d{1,2}))?([^\d.,()]*)$`)
)

// number reads a cell as an amount and its unit ("vnd", "%", ...; "" when it
// names none). proves is the decimal sign the cell shows its column to use.
func (s style) number(cell string) (value *big.Rat, unit string, v verdict, proves rune) {
	text := strings.ToLower(strings.TrimSpace(strings.NewReplacer("\u00a0", " ", "\u202f", " ", "\u2009", " ").Replace(cell)))
	negative := false
	if inner, ok := strings.CutPrefix(text, "("); ok {
		if inner, ok = strings.CutSuffix(inner, ")"); ok {
			text, negative = strings.TrimSpace(inner), true
		}
	}
	m := numberParts.FindStringSubmatch(text)
	if m == nil {
		return nil, "", isNot, 0
	}
	for _, word := range []string{m[1], m[3], m[6]} {
		if word = strings.TrimSpace(word); word == "" {
			continue
		}
		known, ok := units[word]
		if !ok || unit != "" {
			return nil, "", isNot, 0
		}
		unit = known
	}
	if m[2] == "-" || m[2] == "−" {
		negative = !negative
	}
	digits, v, proves := s.digits(strings.TrimSpace(m[4]))
	if v != isSo {
		return nil, unit, v, proves
	}
	if m[5] != "" {
		digits += "e" + m[5]
	}
	value, ok := new(big.Rat).SetString(digits)
	if !ok {
		return nil, "", isNot, 0
	}
	if negative {
		value.Neg(value)
	}
	return value, unit, isSo, proves
}

// digits is a number without its thousands separators, with a decimal point.
func (s style) digits(text string) (plain string, v verdict, proves rune) {
	if len(text) > maxDigits {
		return "", isNot, 0
	}
	if strings.Contains(text, " ") { // 1 500 000,5
		whole, rest := text, ""
		if i := strings.IndexAny(text, ".,"); i >= 0 {
			whole, rest = text[:i], text[i:]
		}
		if !grouped(whole, " ") || strings.Contains(rest, " ") {
			return "", isNot, 0
		}
		text = strings.ReplaceAll(whole, " ", "") + rest
		if rest != "" { // the space parts the thousands, so this is the decimal
			if strings.Count(rest, rest[:1]) > 1 || strings.ContainsAny(rest[1:], ".,") || s.decimal != 0 && rune(rest[0]) != s.decimal {
				return "", isNot, 0
			}
			return strings.Replace(text, ",", ".", 1), isSo, rune(rest[0])
		}
	}
	dots, commas := strings.Count(text, "."), strings.Count(text, ",")
	if dots+commas == 0 {
		if len(text) > 1 && text[0] == '0' {
			return "", isNot, 0 // a code: 0901234567
		}
		return text, isSo, 0
	}
	decimal := s.decimal
	if decimal == 0 {
		switch {
		case dots > 0 && commas > 0:
			decimal = rune(text[strings.LastIndexAny(text, ".,")])
		case dots > 1:
			decimal = ','
		case commas > 1:
			decimal = '.'
		default:
			sign := rune(text[strings.IndexAny(text, ".,")])
			whole, part, _ := strings.Cut(text, string(sign))
			if len(part) == 3 && grouped(text, string(sign)) && whole != "0" {
				return "", isOpen, 0
			}
			decimal = sign
		}
		proves = decimal
	}
	thousands := "."
	if decimal == '.' {
		thousands = ","
	}
	whole, part, has := strings.Cut(text, string(decimal))
	if strings.ContainsAny(part, ".,") || has && part == "" || strings.Contains(whole, thousands) && !grouped(whole, thousands) {
		return "", isNot, 0
	}
	whole = strings.ReplaceAll(whole, thousands, "")
	if len(whole) > 1 && whole[0] == '0' {
		return "", isNot, 0
	}
	if whole == "" {
		whole = "0"
	}
	if has {
		whole += "." + part
	}
	return whole, isSo, proves
}

// grouped reports whether sep parts text into thousands: 1.234.567.
func grouped(text, sep string) bool {
	parts := strings.Split(text, sep)
	for i, part := range parts {
		if len(part) != 3 && (i > 0 || len(part) == 0 || len(part) > 3) || strings.Trim(part, "0123456789") != "" {
			return len(parts) == 1 && strings.Trim(part, "0123456789") == ""
		}
	}
	return true
}

var (
	yearFirst = regexp.MustCompile(`^(\d{4})[-/.](\d{1,2})(?:[-/.](\d{1,2}))?(?:[ T]+(\d{1,2}):(\d{2})(?::(\d{2}))?.*)?$`)
	yearLast  = regexp.MustCompile(`^(\d{1,2})[-/.](\d{1,2})[-/.](\d{4}|\d{2})(?:,?\s+(\d{1,2}):(\d{2})(?::(\d{2}))?.*)?$`)
)

// date reads a cell as a day and time; proves is the order of day and month
// the cell shows its column to use.
func (s style) date(cell string) (at time.Time, v verdict, proves string) {
	text := strings.TrimSpace(cell)
	n := func(part string) int { v, _ := strconv.Atoi(part); return v }
	var year, month, day int
	var clock []string
	if m := yearFirst.FindStringSubmatch(text); m != nil {
		year, month, day, clock = n(m[1]), n(m[2]), n(m[3]), m[4:]
		if m[3] == "" {
			day = 1
		}
	} else if m := yearLast.FindStringSubmatch(text); m != nil {
		day, month, year, clock = n(m[1]), n(m[2]), n(m[3]), m[4:]
		if len(m[3]) == 2 {
			year += 2000
		}
		order := s.dates
		switch {
		case order != "":
		case day == month:
			order = "dmy"
		case day > 12:
			order, proves = "dmy", "dmy"
		case month > 12:
			order, proves = "mdy", "mdy"
		default:
			return at, isOpen, ""
		}
		if order == "mdy" {
			day, month = month, day
		}
	} else {
		return at, isNot, ""
	}
	at = time.Date(year, time.Month(month), day, n(clock[0]), n(clock[1]), n(clock[2]), 0, time.UTC)
	if year < 1900 || at.Year() != year || int(at.Month()) != month || at.Day() != day {
		return at, isNot, ""
	}
	return at, isSo, proves
}

// written is an amount as an exact decimal, or rounded to 10 places.
func written(v *big.Rat) string {
	if v.IsInt() {
		return v.Num().String()
	}
	return strings.TrimRight(strings.TrimRight(v.FloatString(10), "0"), ".")
}
