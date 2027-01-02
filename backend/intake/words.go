package intake

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Vietnamese letters arrive composed or not, depending on the keyboard that
// typed them, so words are compared in one form.
func fold(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }

// Words splits a setting that lists words or phrases between ";".
func Words(list string) []string {
	var words []string
	for _, word := range strings.Split(list, ";") {
		if word = strings.TrimSpace(word); word != "" {
			words = append(words, word)
		}
	}
	return words
}

// HasKeyword reports whether a setting names any keyword.
func HasKeyword(keywords string) bool { return len(Words(keywords)) > 0 }

// Is reports whether text is one of the keywords and nothing else.
func Is(text, keywords string) bool {
	text = norm.NFC.String(strings.TrimSpace(text))
	for _, keyword := range Words(keywords) {
		if strings.EqualFold(text, norm.NFC.String(keyword)) {
			return true
		}
	}
	return false
}

// StartsWith reports whether text opens with one of the keywords as whole
// words: "chào bull ơi, còn size L không" does with "chào bull", "chào bullet"
// does not.
func StartsWith(text, keywords string) bool {
	text = fold(text)
	for _, keyword := range Words(keywords) {
		if keyword = fold(keyword); strings.HasPrefix(text, keyword) && !wordAt(text, len(keyword)) {
			return true
		}
	}
	return false
}

// defaultBotNames is used by a channel that sets no bot names.
var defaultBotNames = []string{"bot"}

// BotNames returns the names a channel's people call the bot by.
func BotNames(configured string) []string {
	if names := Words(configured); len(names) > 0 {
		return names
	}
	return defaultBotNames
}

// CallsBot reports whether text holds one of the bot's names as a whole word
// or phrase: "Bull ơi", "@bot", "nhờ bot tra giúp", but not "robot".
func CallsBot(text, configured string) bool {
	text = fold(text)
	for _, name := range BotNames(configured) {
		if containsWords(text, fold(name)) {
			return true
		}
	}
	return false
}

func containsWords(text, phrase string) bool {
	for offset := 0; phrase != "" && offset <= len(text)-len(phrase); {
		index := strings.Index(text[offset:], phrase)
		if index < 0 {
			return false
		}
		start := offset + index
		if !wordBefore(text, start) && !wordAt(text, start+len(phrase)) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		offset = start + size
	}
	return false
}

func wordBefore(text string, index int) bool {
	r, size := utf8.DecodeLastRuneInString(text[:index])
	return size > 0 && wordRune(r)
}

func wordAt(text string, index int) bool {
	r, size := utf8.DecodeRuneInString(text[index:])
	return size > 0 && wordRune(r)
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r)
}
