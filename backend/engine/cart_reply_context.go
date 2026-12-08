package engine

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const CartReplyWindow = 5 * time.Minute

var cartReplyCode = regexp.MustCompile("^[A-Z]{1,8}[0-9]{2,8}[A-Z]?$")
var cartReplyDetail = regexp.MustCompile("^(?:(?:mau|size|co) .+|(?:lay |doi |them )?[0-9]{1,4}(?: ?(?:c|cai|chiec|bo|doi))?|(?:den|trang|do|xanh(?: .+)?|hong|vang|bac|trong|clear|tinted|xs|s|m|l|xl|xxl|xxxl))(?: a| nha| nhe)?$")
var cartProductQuestion = regexp.MustCompile("(?:^| )(?:mau|size|co|so luong|bao nhieu|may cai|loai)(?: |$)")
var cartQuestionWord = regexp.MustCompile("(?:^| )(?:nao|gi|bao nhieu|may cai)(?: |$)")

// CartModelCodes finds standalone model codes, excluding common brand names.
func CartModelCodes(text string) []string {
	var codes []string
	seen := make(map[string]bool)
	for _, word := range strings.FieldsFunc(strings.ToUpper(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if word != "LS2" && cartReplyCode.MatchString(word) && !seen[word] {
			codes = append(codes, word)
			seen[word] = true
		}
	}
	return codes
}

func cartReplyWords(text string) string {
	folded := strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == 'đ':
			return 'd'
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return r
		default:
			return ' '
		}
	}, norm.NFD.String(strings.ToLower(text)))
	return strings.Join(strings.Fields(folded), " ")
}

// CartReplyNeedsProduct identifies short, standalone answers that can inherit
// a product from a linked message. It leaves complete requests to the agent.
func CartReplyNeedsProduct(text string) bool {
	return len(text) <= 100 && !strings.ContainsAny(text, "\r\n,;") &&
		len(CartModelCodes(text)) == 0 && cartReplyDetail.MatchString(cartReplyWords(text))
}

// CartReplyModel only binds a single explicit model in the message being
// answered. An explicit reply takes precedence, even if its source is missing.
func CartReplyModel(text string, quote *ZaloReply, staffQuestion string) string {
	if !CartReplyNeedsProduct(text) {
		return ""
	}
	source := staffQuestion
	if quote != nil {
		source = quote.Text
	} else {
		words := cartReplyWords(staffQuestion)
		if !cartProductQuestion.MatchString(words) || (!strings.Contains(staffQuestion, "?") && !cartQuestionWord.MatchString(words)) {
			return ""
		}
	}
	if codes := CartModelCodes(source); len(codes) == 1 {
		return codes[0]
	}
	return ""
}
