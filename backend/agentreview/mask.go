package agentreview

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	maskedPerson = "[khách]"
	maskedNumber = "[số]"
	// minCode: shorter codes would hide ordinary words.
	minCode = 3
)

// longNumber matches phone, account and identity numbers: nine digits or
// more however they are spaced, and a phone number (0xx or 84 first) also with
// brackets, slashes or wider gaps. A date is not one: it has no two digits
// after the 0.
var longNumber = regexp.MustCompile(`(?:\+?84` + phoneGap + `\d|\(?0\d{2})(?:` + phoneGap + `\d){6,}|\+?\d(?:[ .\-]?\d){8,}`)

const phoneGap = `[ \x{A0}().\-–/]{0,3}`

// addressed are the words people put before a name. A name that is also an
// ordinary word ("Anh", "Hàng") is a name only after one of them, or before
// "ơi".
const addressed = `(?i:anh|chị|em|cô|chú|bác|dì|ông|bà|bạn|cháu|thầy|a|c|đại lý|shop|nhóm)\s+`

// masker hides who a chat is with: the names and codes its runs are
// labelled with, and every long number. Rules are for every customer, so
// the AI does not need them, and a rule that still carries one is refused.
// Names of other people inside the messages are not known here, and an
// ordinary word used as a name without a form of address is left alone.
type masker struct{ secrets []*regexp.Regexp }

func newMasker(runs []Run) masker {
	patterns := map[string]string{} // name or code -> pattern
	code := func(s string) {
		if s = strings.TrimSpace(s); utf8.RuneCountInString(s) >= minCode {
			patterns[s] = `(?i)` + regexp.QuoteMeta(s)
		}
	}
	instructions := instructionText(runs)
	name := func(s string) {
		words := strings.Fields(s)
		if len(words) == 0 || utf8.RuneCountInString(s) < 2 {
			return
		}
		s = strings.Join(words, " ")
		written := quoteWords(words)
		if len(words) == 1 {
			// In lower case one word ("lan", "an") is ordinary Vietnamese.
			first, size := utf8.DecodeRuneInString(s)
			written = regexp.QuoteMeta(string(unicode.ToUpper(first))+strings.ToLower(s[size:])) + `|` + regexp.QuoteMeta(strings.ToUpper(s))
			if s != strings.ToLower(s) {
				written += `|` + regexp.QuoteMeta(s)
			}
		}
		switch ordinary := regexp.MustCompile(regexp.QuoteMeta(strings.ToLower(s))); {
		case len(findWords(instructions, ordinary)) > 0:
			patterns[s] = addressed + `(` + written + `)|(` + written + `)\s+(?i:ơi)`
		case len(words) > 1:
			patterns[s] = `(?i)` + written
		default:
			patterns[s] = written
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

// instructionText is what agents are told, by the app and by the runs'
// setups. A name found there in lower case is an ordinary word: hiding it
// everywhere would blank out "anh/chị" for a customer called Anh.
func instructionText(runs []Run) string {
	var b strings.Builder
	for _, p := range engine.TaskPrompts() {
		if p.Kind != engine.TaskKindTool { // about a tool, not how to talk to people
			b.WriteString(p.Instructions + "\n")
		}
	}
	var seen []*Setup
	var past []*agents.Setup
	for _, run := range runs {
		if run.AtRun != nil && !slices.Contains(past, run.AtRun) {
			past = append(past, run.AtRun)
			for _, p := range run.AtRun.Parts() {
				b.WriteString(p.Text + "\n")
			}
		}
		if run.Setup == nil || slices.Contains(seen, run.Setup) {
			continue
		}
		seen = append(seen, run.Setup)
		for _, p := range run.Setup.Parts {
			b.WriteString(p.Text + "\n")
		}
	}
	return b.String()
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
		var b strings.Builder
		at := 0
		for _, loc := range findWords(text, s) {
			b.WriteString(text[at:loc[0]])
			b.WriteString(maskedPerson)
			at = loc[1]
		}
		b.WriteString(text[at:])
		text = b.String()
	}
	return longNumber.ReplaceAllString(text, maskedNumber)
}

// clip is mask, then the first n characters. Only the start of a long text is
// masked: eight times n, so that a name or number cut there is never kept.
func (m masker) clip(text string, n int) string { return clip(m.mask(clip(text, 8*n)), n) }

// findWords returns where pattern matches and is not part of a longer word:
// its group when it has one, else the whole match. (regexp's \b only knows
// ASCII letters.)
func findWords(text string, pattern *regexp.Regexp) [][2]int {
	var out [][2]int
	for _, loc := range pattern.FindAllStringSubmatchIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:loc[0]])
		after, _ := utf8.DecodeRuneInString(text[loc[1]:])
		if wordRune(before) || wordRune(after) {
			continue
		}
		found := [2]int{loc[0], loc[1]}
		for i := 2; i < len(loc); i += 2 {
			if loc[i] >= 0 {
				found = [2]int{loc[i], loc[i+1]}
			}
		}
		out = append(out, found)
	}
	return out
}

func wordRune(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
}
