package channels

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	zaloFence     = regexp.MustCompile("^[ \t]*```+[ \t]*[\\w+-]*[ \t\r]*$")
	zaloRule      = regexp.MustCompile(`^[ \t]*(?:-{3,}|\*{3,})[ \t\r]*$`)
	zaloHeading   = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+`)
	zaloBullet    = regexp.MustCompile(`^([ \t]*)\*[ \t]+`)
	zaloDelimiter = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t\r]*$`)
	zaloLink      = regexp.MustCompile(`!?\[([^\[\]\n]+)\]\((https?://[^\s()]+(?:\([^\s()]*\)[^\s()]*)*)(?:[ \t]+"[^"\n]*")?\)`)
	zaloCode      = regexp.MustCompile("`([^`\n]+)`")
)

// ZaloPlainText takes the Markdown marks out of what a model wrote. Zalo shows
// them as typed, so "**còn hàng**" reaches the customer with its stars. A link
// becomes its words and address, a table its rows.
//
// It is for the words of a model only. An order to confirm, an email or note
// draft and what staff typed go out as they are. When in doubt a character
// stays: "30*40*50cm", "S001_1" and "****1234" are not marks.
func ZaloPlainText(text string) string {
	if !strings.ContainsAny(text, "*_`#[|-") {
		return text
	}
	plain := zaloPlainLines(text)
	plain = zaloLink.ReplaceAllStringFunc(plain, zaloLinkWords)
	plain = zaloCode.ReplaceAllString(plain, "$1")
	plain = dropZaloEmphasis(dropZaloEmphasis(plain, '*'), '_')
	if strings.TrimSpace(plain) == "" {
		return text // never turn an answer into silence
	}
	return plain
}

// zaloPlainLines takes out the marks that a line starts with or is made of.
func zaloPlainLines(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inTable, afterRule := false, false
	for i, line := range lines {
		blank := strings.TrimSpace(line) == ""
		if afterRule && blank {
			continue // the rule already left its gap
		}
		afterRule = false
		isRow := strings.Contains(line, "|")
		if isRow && !inTable && i+1 < len(lines) && strings.Contains(lines[i+1], "|") && zaloDelimiter.MatchString(lines[i+1]) {
			inTable = true
			out = append(out, zaloTableRow(line))
			continue
		}
		inTable = inTable && isRow
		switch {
		case inTable && zaloDelimiter.MatchString(line), zaloFence.MatchString(line):
		case inTable:
			out = append(out, zaloTableRow(line))
		case zaloRule.MatchString(line):
			if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "")
			}
			afterRule = true
		default:
			line = zaloHeading.ReplaceAllString(line, "")
			out = append(out, zaloBullet.ReplaceAllString(line, "$1- "))
		}
	}
	return strings.Join(out, "\n")
}

func zaloTableRow(line string) string {
	line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "|"), "|")
	cells := strings.Split(line, "|")
	for i, cell := range cells {
		cells[i] = strings.TrimSpace(cell)
	}
	return strings.Join(cells, " | ")
}

func zaloLinkWords(link string) string {
	found := zaloLink.FindStringSubmatch(link)
	words, address := strings.TrimRight(found[1], ": "), found[2]
	if words == "" || words == address {
		return address
	}
	return words + ": " + address
}

// emphasisRun is a run of one mark: text[start:end].
type emphasisRun struct {
	start, end    int
	opens, closes bool
}

// dropZaloEmphasis takes out the pairs of mark that make a paragraph's words
// bold or italic. A run of four or more is a masked number or a blank to fill.
func dropZaloEmphasis(text string, mark byte) string {
	var drop []emphasisRun
	open := map[int]emphasisRun{} // by length
	for i := 0; i < len(text); {
		if text[i] == '\n' {
			// Only bold goes over a line break, and never over a blank line.
			bold, ok := open[2]
			clear(open)
			if ok && mark == '*' && !strings.HasPrefix(text[i+1:], "\n") {
				open[2] = bold
			}
			i++
			continue
		}
		if text[i] != mark {
			i++
			continue
		}
		run := readEmphasisRun(text, i, mark)
		i = run.end
		size := run.end - run.start
		if size > 3 {
			continue
		}
		bold, inBold := open[2]
		italic, inItalic := open[1]
		if opener, ok := open[size]; ok && run.closes {
			drop = append(drop, opener, run)
			delete(open, size)
		} else if size == 3 && run.closes && inBold && inItalic { // "**bold *italic***"
			drop = append(drop, bold, italic, run)
			clear(open)
		} else if run.opens {
			open[size] = run
		}
	}
	if len(drop) == 0 {
		return text
	}
	gone := make(map[int]int, len(drop))
	for _, run := range drop {
		gone[run.start] = run.end
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		if end, ok := gone[i]; ok {
			i = end
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// readEmphasisRun reads the run at start. A mark needs the edge of a word on
// its outside, so that "ng***@gmail.com" and "Ng**n" stay whole. The end of bold
// is taken more freely, as models write "**Size:**L" and "**Giá: **500k".
func readEmphasisRun(text string, start int, mark byte) emphasisRun {
	end := start
	for end < len(text) && text[end] == mark {
		end++
	}
	before, after := ' ', ' '
	if start > 0 {
		before, _ = utf8.DecodeLastRuneInString(text[:start])
	}
	if end < len(text) {
		after, _ = utf8.DecodeRuneInString(text[end:])
	}
	run := emphasisRun{start: start, end: end}
	if mark == '*' && end-start == 2 {
		label := strings.HasSuffix(strings.TrimRight(text[:start], " "), ":")
		run.opens = !unicode.IsLetter(before) && !unicode.IsDigit(before) && !unicode.IsSpace(after)
		run.closes = (!unicode.IsSpace(before) || label) && (!unicode.IsDigit(before) || !unicode.IsDigit(after))
		return run
	}
	run.opens = (unicode.IsSpace(before) || strings.ContainsRune(`("'“‘*_`, before)) && isZaloWord(after)
	run.closes = !unicode.IsSpace(before) && (unicode.IsSpace(after) || strings.ContainsRune(`)"'”’*_.,;:!?…`, after))
	return run
}

func isZaloWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(`"'“‘`, r)
}
