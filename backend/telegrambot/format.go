package telegrambot

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	// messageUnits is below the 4096 UTF-16 units Telegram allows a message.
	messageUnits = 3900
	// A rich message takes 32,768 characters, 500 blocks and tables of 20
	// columns; what is over goes as plain messages.
	richChars   = 30000
	richBlocks  = 400
	richColumns = 20
	// narrowTable is what fits beside each other on a phone.
	narrowTable = 34
)

// Text is an answer ready for Telegram.
type Text struct {
	// Rich is the whole as the HTML of one rich message, set when the answer
	// has a table and fits: only there Telegram draws one.
	Rich string
	// Plain is the same as the HTML of ordinary messages, in order.
	Plain []string
}

// Render turns Markdown into what Telegram shows. link says where the target of
// a link leads, "" to leave the words alone. Nothing of the text reaches
// Telegram as a tag, and no picture is embedded: Telegram would fetch it.
func Render(markdown string, link func(target string) string) Text {
	blocks := parse(markdown)
	r := renderer{link: link}
	text := Text{Plain: r.plain(blocks)}
	table, fits := false, len(blocks) <= richBlocks
	for _, b := range blocks {
		if b.kind == blockTable {
			table = true
			fits = fits && len(b.rows[0]) <= richColumns && len(b.rows) <= richBlocks
		}
	}
	if table && fits {
		if rich := r.rich(blocks); utf8.RuneCountInString(rich) <= richChars {
			text.Rich = rich
		}
	}
	return text
}

// Escape makes text safe between tags.
func Escape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

// Pack puts pieces of HTML into as few messages as they fit in, sep between
// them. A piece alone is never cut: see SplitText.
func Pack(pieces []string, sep string) []string {
	var out []string
	for _, piece := range pieces {
		if last := len(out) - 1; last >= 0 && units(out[last])+units(sep)+units(piece) <= messageUnits {
			out[last] += sep + piece
		} else {
			out = append(out, piece)
		}
	}
	return out
}

// units is how much of a message HTML takes: its tags do not count.
func units(piece string) int {
	return len(utf16.Encode([]rune(html.UnescapeString(tag.ReplaceAllString(piece, "")))))
}

// Words is a message without its tags, as short as Telegram takes it.
func Words(piece string) string {
	words := SplitText(html.UnescapeString(tag.ReplaceAllString(piece, "")), 4096)
	if len(words) == 0 {
		return "…"
	}
	return words[0]
}

var tag = regexp.MustCompile(`<[^<>]*>`)

// SplitText cuts text to pieces of at most n UTF-16 units, at line ends or
// spaces where there are any.
func SplitText(text string, n int) []string {
	var out []string
	runes := []rune(text)
	for len(runes) > 0 {
		end, size, line, space := 0, 0, 0, 0
		for end < len(runes) {
			size += max(utf16.RuneLen(runes[end]), 1)
			if size > n {
				break
			}
			switch end++; runes[end-1] {
			case '\n':
				line = end
			case ' ':
				space = end
			}
		}
		if end < len(runes) {
			if line > end/2 {
				end = line
			} else if space > end/2 {
				end = space
			}
		}
		if piece := strings.TrimRight(string(runes[:end]), " \n"); piece != "" {
			out = append(out, piece)
		}
		runes = runes[end:]
	}
	return out
}

type blockKind int

const (
	blockText blockKind = iota
	blockHeading
	blockItem
	blockQuote
	blockCode
	blockTable
	blockRule
)

type block struct {
	kind blockKind
	text string // lines of Markdown; of a code block, the code
	// mark is the number of an item, "" for a bullet; depth how far it is in.
	mark  string
	depth int
	rows  [][]string // the first is the head
}

var (
	heading   = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t]*#*[ \t]*$`)
	item      = regexp.MustCompile(`^([ \t]*)(?:[-*+]|(\d{1,9})[.)])[ \t]+(.*)$`)
	rule      = regexp.MustCompile(`^ {0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	fence     = regexp.MustCompile("^[ \t]*(```+|~~~+)")
	delimiter = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	lineBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
)

func parse(markdown string) []block {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	var out []block
	open := false // the last block takes further lines
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if mark := fence.FindStringSubmatch(line); mark != nil {
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), mark[1]); i++ {
				code = append(code, lines[i])
			}
			out, open = append(out, block{kind: blockCode, text: strings.Join(code, "\n")}), false
			continue
		}
		if strings.TrimSpace(line) == "" {
			open = false
			continue
		}
		if strings.Contains(line, "|") && i+1 < len(lines) && strings.Contains(lines[i+1], "|") && delimiter.MatchString(lines[i+1]) {
			head := cells(line)
			if table := (block{kind: blockTable, rows: [][]string{head}}); len(head) == len(cells(lines[i+1])) {
				for i += 2; i < len(lines) && strings.Contains(lines[i], "|"); i++ {
					row := make([]string, len(head))
					copy(row, cells(lines[i]))
					table.rows = append(table.rows, row)
				}
				i--
				out, open = append(out, table), false
				continue
			}
		}
		if rule.MatchString(line) {
			out, open = append(out, block{kind: blockRule}), false
			continue
		}
		if found := heading.FindStringSubmatch(line); found != nil {
			out, open = append(out, block{kind: blockHeading, text: found[1]}), false
			continue
		}
		if found := item.FindStringSubmatch(line); found != nil {
			depth := len(strings.ReplaceAll(found[1], "\t", "    ")) / 2
			out, open = append(out, block{kind: blockItem, text: found[3], mark: found[2], depth: min(depth, 4)}), true
			continue
		}
		if quoted, ok := strings.CutPrefix(strings.TrimLeft(line, " "), ">"); ok {
			quoted = strings.TrimPrefix(quoted, " ")
			if last := len(out) - 1; open && out[last].kind == blockQuote {
				out[last].text += "\n" + quoted
			} else {
				out, open = append(out, block{kind: blockQuote, text: quoted}), true
			}
			continue
		}
		if last := len(out) - 1; open {
			out[last].text += "\n" + strings.TrimSpace(line)
		} else {
			out, open = append(out, block{kind: blockText, text: strings.TrimSpace(line)}), true
		}
	}
	return out
}

// cells reads a row of a table; "\|" is a bar in a cell.
func cells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	var out []string
	var cell strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteByte('|')
			i++
		case line[i] == '|':
			out = append(out, strings.TrimSpace(cell.String()))
			cell.Reset()
		default:
			cell.WriteByte(line[i])
		}
	}
	return append(out, strings.TrimSpace(cell.String()))
}

type renderer struct{ link func(string) string }

// plain renders for ordinary messages, which know bold, italic, code, quotes
// and links only.
func (r renderer) plain(blocks []block) []string {
	var messages []string
	var part []string // of one message
	flush := func() {
		if len(part) > 0 {
			messages = append(messages, strings.Join(part, ""))
			part = nil
		}
	}
	size, before := 0, blockRule
	add := func(kind blockKind, piece string) {
		sep := "\n\n"
		if kind == blockItem && before == blockItem {
			sep = "\n"
		}
		if n := units(piece); size > 0 && size+len(sep)+n > messageUnits {
			flush()
			size = 0
		}
		if size > 0 {
			piece = sep + piece
		}
		part, size, before = append(part, piece), size+units(piece), kind
	}
	for _, b := range blocks {
		switch b.kind {
		case blockRule:
			continue
		case blockTable:
			for _, piece := range r.plainTable(b.rows) {
				add(blockTable, piece)
			}
			continue
		}
		for i, text := range SplitText(b.text, messageUnits-200) {
			switch b.kind {
			case blockHeading:
				add(b.kind, "<b>"+r.inline(plainOf(text))+"</b>")
			case blockCode:
				add(b.kind, "<pre>"+Escape(text)+"</pre>")
			case blockQuote:
				add(b.kind, "<blockquote>"+r.inline(text)+"</blockquote>")
			case blockItem:
				mark := "•"
				if b.mark != "" {
					mark = b.mark + "."
				}
				if i > 0 {
					mark = ""
				}
				add(b.kind, strings.Repeat("\u00a0\u00a0\u00a0", b.depth)+strings.TrimSpace(mark+" "+r.inline(text)))
			default:
				add(b.kind, r.inline(text))
			}
		}
	}
	flush()
	return messages
}

// plainOf drops the marks of bold: a heading is bold already.
func plainOf(text string) string { return strings.NewReplacer("**", "", "__", "").Replace(text) }

// plainTable is a table for a message that cannot draw one: aligned when it is
// narrow, else each row by the names of its columns.
func (r renderer) plainTable(rows [][]string) []string {
	widths := make([]int, len(rows[0]))
	total := 2 * (len(widths) - 1)
	for i := range widths {
		for _, row := range rows {
			widths[i] = max(widths[i], utf8.RuneCountInString(r.words(row[i])))
		}
		total += widths[i]
	}
	if total <= narrowTable {
		lines := make([]string, len(rows))
		for n, row := range rows {
			var b strings.Builder
			for i, cell := range row {
				words := r.words(cell)
				b.WriteString(words)
				if i+1 < len(row) {
					b.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(words)+2))
				}
			}
			lines[n] = strings.TrimRight(b.String(), " ")
		}
		var out []string
		for _, text := range SplitText(strings.Join(lines, "\n"), messageUnits-200) {
			out = append(out, "<pre>"+Escape(text)+"</pre>")
		}
		return out
	}
	head := rows[0]
	var out []string
	for _, row := range rows[1:] {
		var lines []string
		for i, cell := range row {
			switch {
			case cell == "":
			case len(lines) == 0:
				lines = append(lines, "<b>"+r.inline(plainOf(cell))+"</b>")
			default:
				lines = append(lines, r.inline(head[i])+": "+r.inline(cell))
			}
		}
		// A row that alone fills a message is one nobody reads there.
		if piece := strings.Join(lines, "\n"); units(piece) <= messageUnits {
			out = append(out, piece)
		} else {
			out = append(out, Escape(SplitText(html.UnescapeString(tag.ReplaceAllString(piece, "")), messageUnits)[0]))
		}
	}
	if len(out) == 0 {
		return []string{"<b>" + Escape(r.words(strings.Join(head, ", "))) + "</b>"}
	}
	return Pack(out, "\n\n")
}

// words is a piece of Markdown without its marks.
func (r renderer) words(text string) string {
	return html.UnescapeString(tag.ReplaceAllString(renderer{}.inline(text), ""))
}

// rich renders for one rich message.
func (r renderer) rich(blocks []block) string {
	var b strings.Builder
	var lists []string // the closing tags of the lists open here
	closeLists := func(to int) {
		for len(lists) > to {
			b.WriteString(lists[len(lists)-1])
			lists = lists[:len(lists)-1]
		}
	}
	for _, block := range blocks {
		if block.kind != blockItem {
			closeLists(0)
		}
		switch block.kind {
		case blockRule:
			b.WriteString("<hr/>")
		case blockHeading:
			b.WriteString("<h4>" + r.inline(plainOf(block.text)) + "</h4>")
		case blockCode:
			b.WriteString("<pre>" + Escape(block.text) + "</pre>")
		case blockQuote:
			b.WriteString("<blockquote>" + strings.ReplaceAll(r.inline(block.text), "\n", "<br/>") + "</blockquote>")
		case blockItem:
			depth := min(block.depth, len(lists)) // one level in at a time
			open, end := "<ul>", "</li></ul>"
			if block.mark != "" {
				open, end = fmt.Sprintf(`<ol start="%s">`, block.mark), "</li></ol>"
			}
			closeLists(depth + 1)
			if len(lists) == depth+1 && lists[depth] == end {
				b.WriteString("</li><li>")
			} else {
				closeLists(depth)
				b.WriteString(open + "<li>")
				lists = append(lists, end)
			}
			b.WriteString(strings.ReplaceAll(r.inline(block.text), "\n", " "))
		case blockTable:
			b.WriteString("<table bordered striped>")
			for i, row := range block.rows {
				b.WriteString("<tr>")
				cellTag := "td"
				if i == 0 {
					cellTag = "th"
				}
				for _, cell := range row {
					b.WriteString("<" + cellTag + ">" + strings.ReplaceAll(r.inline(cell), "\n", " ") + "</" + cellTag + ">")
				}
				b.WriteString("</tr>")
			}
			b.WriteString("</table>")
		default:
			// Line by line, so that no mark reaches over the end of a paragraph.
			for line := range strings.SplitSeq(lineBreak.ReplaceAllString(block.text, "\n"), "\n") {
				b.WriteString("<p>" + r.inline(line) + "</p>")
			}
		}
	}
	closeLists(0)
	return b.String()
}

// inline renders bold, italic, strike, code and links; anything else is text.
// Tags are always closed in order, whatever the marks do.
func (r renderer) inline(text string) string {
	return r.span(lineBreak.ReplaceAllString(text, "\n"), 0)
}

func (r renderer) span(text string, depth int) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		rest := text[i:]
		if depth < 6 {
			if n, piece := r.mark(text, i, depth); n > 0 {
				b.WriteString(piece)
				i += n
				continue
			}
		}
		if rest[0] == '\\' && len(rest) > 1 && strings.IndexByte("\\`*_{}[]()#+-.!|~>$", rest[1]) >= 0 {
			b.WriteString(Escape(rest[1:2]))
			i += 2
			continue
		}
		_, size := utf8.DecodeRuneInString(rest)
		b.WriteString(Escape(rest[:size]))
		i += size
	}
	return b.String()
}

// mark renders the marked piece that starts at i; n is its length, 0 for none.
func (r renderer) mark(text string, i, depth int) (n int, piece string) {
	rest := text[i:]
	switch rest[0] {
	case '`':
		ticks := len(rest) - len(strings.TrimLeft(rest, "`"))
		if end := strings.Index(rest[ticks:], rest[:ticks]); end > 0 {
			return end + 2*ticks, "<code>" + Escape(strings.TrimSpace(rest[ticks:ticks+end])) + "</code>"
		}
		return 0, ""
	case '!':
		if len(rest) > 1 && rest[1] == '[' { // a picture: its words
			if n, words, _ := linkAt(rest[1:]); n > 0 {
				return n + 1, r.span(words, depth+1)
			}
		}
		return 0, ""
	case '[':
		n, words, target := linkAt(rest)
		if n == 0 {
			return 0, ""
		}
		inner := r.span(words, depth+1)
		if r.link == nil || strings.Contains(inner, "<a ") {
			return n, inner
		}
		where := r.link(target)
		if where == "" {
			return n, inner
		}
		// The words of a link can say anything: show where it leads.
		host := ""
		if to, err := url.Parse(where); err == nil && to.Host != "" && target == where && !strings.Contains(words, to.Host) {
			host = " (" + Escape(to.Host) + ")"
		}
		return n, `<a href="` + Escape(where) + `">` + inner + "</a>" + host
	case '*', '_', '~':
		for _, m := range [...]struct{ mark, tag string }{{"**", "b"}, {"__", "b"}, {"~~", "s"}, {"*", "i"}, {"_", "i"}} {
			if !strings.HasPrefix(rest, m.mark) {
				continue
			}
			if m.mark[0] == '_' && i > 0 && wordAt(text[:i], true) { // snake_case
				return 0, ""
			}
			if end := closing(rest, m.mark); end > 0 {
				return end + len(m.mark), "<" + m.tag + ">" + r.span(rest[len(m.mark):end], depth+1) + "</" + m.tag + ">"
			}
		}
	}
	return 0, ""
}

// closing is where mark ends the piece that it starts, 0 when it does not.
func closing(text, mark string) int {
	n := len(mark)
	if len(text) <= n || text[n] == ' ' || text[n] == '\n' || text[n] == mark[0] {
		return 0
	}
	for at := n + 1; at+n <= len(text); at++ {
		if text[at] == '\\' {
			at++
			continue
		}
		if text[at] == '`' { // not inside code
			if end := strings.IndexByte(text[at+1:], '`'); end >= 0 {
				at += end + 1
				continue
			}
		}
		if !strings.HasPrefix(text[at:], mark) || text[at-1] == ' ' || text[at-1] == '\n' {
			continue
		}
		if n == 1 && at+1 < len(text) && text[at+1] == mark[0] { // of a pair
			at++
			continue
		}
		if mark[0] == '_' && wordAt(text[at+n:], false) {
			continue
		}
		return at
	}
	return 0
}

// wordAt reports whether text ends, or starts, within a word.
func wordAt(text string, end bool) bool {
	var r rune
	if end {
		r, _ = utf8.DecodeLastRuneInString(text)
	} else {
		r, _ = utf8.DecodeRuneInString(text)
	}
	return r != utf8.RuneError && (r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r > 127)
}

// linkAt reads "[words](target)" at the start of text.
func linkAt(text string) (n int, words, target string) {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			if depth--; depth > 0 {
				continue
			}
			if i+1 >= len(text) || text[i+1] != '(' {
				return 0, "", ""
			}
			parens := 0
			for j := i + 1; j < len(text) && text[j] != '\n'; j++ {
				switch text[j] {
				case '(':
					parens++
				case ')':
					if parens--; parens == 0 {
						target, _, _ = strings.Cut(strings.TrimSpace(text[i+2:j]), " ")
						return j + 1, text[1:i], strings.Trim(target, "<>")
					}
				}
			}
			return 0, "", ""
		}
	}
	return 0, "", ""
}
