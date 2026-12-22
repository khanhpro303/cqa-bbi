package agentreview

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maskedPerson = "[khách]"
	maskedNumber = "[số]"
	// minSecret: shorter names and codes would hide ordinary words.
	minSecret = 3
)

// longNumber matches phone, account and identity numbers, however they are
// spaced: nine digits or more.
var longNumber = regexp.MustCompile(`\+?\d(?:[ .\-]?\d){8,}`)

// masker hides who a chat is with: the names and codes its runs are
// labelled with, and every long number. Rules are for every customer, so
// the AI does not need them, and a rule that still carries one is refused.
type masker struct{ secrets []*regexp.Regexp }

func newMasker(runs []Run) masker {
	var words []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if utf8.RuneCountInString(s) >= minSecret && !slices.Contains(words, s) {
			words = append(words, s)
		}
	}
	for _, run := range runs {
		s := run.Session
		add(s.CustomerCode)
		add(s.ZaloGroupID)
		if s.Requester != nil {
			add(s.Requester.Name)
			add(s.Requester.ID)
		}
		if s.Group != nil {
			add(s.Group.Name)
		}
	}
	// Longest first: a full name goes before the short name inside it.
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	var m masker
	for _, w := range words {
		pattern := regexp.QuoteMeta(w)
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsDigit(r) }) {
			// One plain word ("Lan") is matched as written: in lower case
			// it is often an ordinary word.
			pattern = `(?i)` + pattern
		}
		m.secrets = append(m.secrets, regexp.MustCompile(pattern))
	}
	return m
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
