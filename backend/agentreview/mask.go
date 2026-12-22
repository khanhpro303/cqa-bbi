package agentreview

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maskedPerson = "[khách]"
	maskedNumber = "[số]"
	// minCode: shorter codes would hide ordinary words.
	minCode = 3
)

// longNumber matches phone, account and identity numbers, however they are
// spaced: nine digits or more.
var longNumber = regexp.MustCompile(`\+?\d(?:[ .\-]?\d){8,}`)

// masker hides who a chat is with: the names and codes its runs are
// labelled with, and every long number. Rules are for every customer, so
// the AI does not need them, and a rule that still carries one is refused.
// Names of other people inside the messages are not known here.
type masker struct{ secrets []*regexp.Regexp }

func newMasker(runs []Run) masker {
	patterns := map[string]string{} // name or code -> pattern
	code := func(s string) {
		if s = strings.TrimSpace(s); utf8.RuneCountInString(s) >= minCode {
			patterns[s] = `(?i)` + regexp.QuoteMeta(s)
		}
	}
	name := func(s string) {
		words := strings.Fields(s)
		switch {
		case len(words) > 1:
			patterns[strings.Join(words, " ")] = `(?i)` + quoteWords(words)
		case len(words) == 1 && utf8.RuneCountInString(words[0]) > 1:
			// In lower case one word ("lan", "an") is ordinary Vietnamese.
			w := words[0]
			first, size := utf8.DecodeRuneInString(w)
			patterns[w] = `(?:` + regexp.QuoteMeta(string(unicode.ToUpper(first))+strings.ToLower(w[size:])) + `|` + regexp.QuoteMeta(strings.ToUpper(w)) + `)`
			if w != strings.ToLower(w) {
				patterns[w] += `|` + regexp.QuoteMeta(w)
			}
		}
	}
	for _, run := range runs {
		s := run.Session
		code(s.CustomerCode)
		code(s.ZaloGroupID)
		if s.Requester != nil {
			code(s.Requester.ID)
			name(s.Requester.Name)
			// "Nguyễn Thị Lan" is called "chị Lan" in the chat.
			if words := strings.Fields(s.Requester.Name); len(words) > 1 {
				name(words[len(words)-1])
			}
		}
		if s.Group != nil {
			name(s.Group.Name)
		}
	}
	// Longest first: a full name goes before the short name inside it.
	words := slices.Collect(maps.Keys(patterns))
	slices.SortFunc(words, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	var m masker
	for _, w := range words {
		m.secrets = append(m.secrets, regexp.MustCompile(patterns[w]))
	}
	return m
}

// quoteWords matches words however they are spaced.
func quoteWords(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	return strings.Join(quoted, `\s+`)
}

func (m masker) mask(text string) string {
	for _, s := range m.secrets {
		text = replaceWords(text, s, maskedPerson)
	}
	return longNumber.ReplaceAllString(text, maskedNumber)
}

// replaceWords replaces the matches that are not part of a longer word.
// (regexp's \b only knows ASCII letters.)
func replaceWords(text string, pattern *regexp.Regexp, with string) string {
	var b strings.Builder
	at := 0
	for _, loc := range pattern.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:loc[0]])
		after, _ := utf8.DecodeRuneInString(text[loc[1]:])
		if wordRune(before) || wordRune(after) {
			continue
		}
		b.WriteString(text[at:loc[0]])
		b.WriteString(with)
		at = loc[1]
	}
	b.WriteString(text[at:])
	return b.String()
}

func wordRune(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}
