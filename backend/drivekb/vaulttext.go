package drivekb

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// The words of the vault: changing a part of a note, and adding a line to the
// vault's own files, without touching any other byte.

// Refusal is why a note cannot be read, drafted or saved, in words for the
// person. Anything else that goes wrong is an ordinary error.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Code }

func refuseNote(code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Edit replaces one part of a note.
type Edit struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// textView is a text as a model reads and writes it: each letter in one
// spelling (NFC), lines ending in "\n". at is where each letter of it starts in
// the original, -1 inside a letter, and one more for the end.
type textView struct {
	text string
	at   []int
}

func viewOf(original string) textView {
	var text strings.Builder
	at := make([]int, 0, len(original)+1)
	var letters norm.Iter
	letters.InitString(norm.NFC, original)
	lineEnd := -1 // of a "\r" whose "\n" comes next
	for !letters.Done() {
		start := letters.Pos()
		letter := letters.Next()
		if string(letter) == "\r" && strings.HasPrefix(original[start:], "\r\n") {
			lineEnd = start
			continue
		}
		if lineEnd >= 0 {
			start, lineEnd = lineEnd, -1
		}
		text.Write(letter)
		for i := range letter {
			if i > 0 {
				start = -1
			}
			at = append(at, start)
		}
	}
	return textView{text: text.String(), at: append(at, len(original))}
}

// plainText is s in one spelling, with "\n" at the end of lines.
func plainText(s string) string {
	return norm.NFC.String(strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n"), "\x00", ""))
}

// lineBreak is how the lines of text end.
func lineBreak(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// editText makes every edit in original. Each part to replace must be there
// exactly once, so an edit never lands somewhere the person was not shown.
func editText(original string, edits []Edit) (string, error) {
	type change struct {
		from, to int
		text     string
	}
	view, end := viewOf(original), lineBreak(original)
	changes := make([]change, 0, len(edits))
	for i, e := range edits {
		find := plainText(e.Find)
		if strings.TrimSpace(find) == "" {
			return "", refuseNote("edit_empty", "edits[%d].find đang trống: ghi nguyên văn đoạn cần thay.", i)
		}
		first := strings.Index(view.text, find)
		if first < 0 {
			return "", refuseNote("edit_not_found", "edits[%d].find không có trong ghi chú. Đọc lại ghi chú bằng note_id rồi chép nguyên văn đoạn cần thay.", i)
		}
		if strings.Contains(view.text[first+1:], find) {
			return "", refuseNote("edit_not_unique", "edits[%d].find xuất hiện nhiều lần. Chép thêm chữ xung quanh để chỉ còn một chỗ.", i)
		}
		from, to := view.at[first], view.at[first+len(find)]
		if from < 0 || to < 0 {
			return "", refuseNote("edit_not_found", "edits[%d].find bắt đầu hoặc kết thúc giữa một chữ. Chép trọn chữ.", i)
		}
		replace := plainText(e.Replace)
		if err := refuseUnseen(fmt.Sprintf("edits[%d].replace", i), find, replace); err != nil {
			return "", err
		}
		changes = append(changes, change{from, to, strings.ReplaceAll(replace, "\n", end)})
	}
	slices.SortFunc(changes, func(a, b change) int { return a.from - b.from })
	var out strings.Builder
	done := 0
	for _, c := range changes {
		if c.from < done {
			return "", refuseNote("edits_overlap", "Hai chỗ sửa chồng lên nhau. Gộp chúng thành một.")
		}
		out.WriteString(original[done:c.from])
		out.WriteString(c.text)
		done = c.to
	}
	out.WriteString(original[done:])
	return out.String(), nil
}

// unseen reports whether r shows as nothing, or turns around what stands next
// to it. Emoji need two of these, the joiner and the choice of their look.
func unseen(r rune) bool {
	switch r {
	case '\n', '\t', '\u200d', '\ufe0e', '\ufe0f':
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// seen is s without what nobody sees in it.
func seen(s string) string {
	return strings.Map(func(r rune) rune {
		if unseen(r) {
			return -1
		}
		return r
	}, s)
}

// refuseUnseen refuses new text that has more unseen characters than was, the
// text it takes the place of: the person agrees to what they can see. field is
// where the bot wrote it.
func refuseUnseen(field, was, text string) error {
	had := map[rune]int{}
	for _, r := range was {
		if unseen(r) {
			had[r]++
		}
	}
	var codes []string
	first := -1
	for i, r := range text {
		if !unseen(r) {
			continue
		}
		if had[r]--; had[r] >= 0 {
			continue
		}
		if first < 0 {
			first = i
		}
		if code := fmt.Sprintf("U+%04X", r); !slices.Contains(codes, code) && len(codes) < 5 {
			codes = append(codes, code)
		}
	}
	if first < 0 {
		return nil
	}
	before, after := []rune(seen(text[:first])), []rune(seen(text[first:]))
	near := string(before[max(0, len(before)-20):]) + string(after[:min(len(after), 20)])
	return refuseNote("hidden_character", "%s có ký tự ẩn người dùng không nhìn thấy (%s), chỗ đầu tiên ở “%s”. Viết lại phần này, bỏ hết ký tự ẩn.",
		field, strings.Join(codes, ", "), strings.Join(strings.Fields(near), " "))
}

// mdLine is a line of a note, without what ends it.
type mdLine struct {
	start, end int
	text       string
	// level is 1 to 6 for a heading, whose words are title.
	level int
	title string
	// front is a line of the front matter, fenced one of a code block, comment
	// one that Obsidian does not show: none is text of the note.
	front, fenced, comment bool
	// open says that the code block or comment goes on after this line.
	open bool
}

func mdLines(text string) []mdLine {
	var out []mdLine
	fence, ending, front := "", "", false
	start := 0
	if strings.HasPrefix(text, "\ufeff") {
		start = len("\ufeff") // not part of the first line
	}
	for start <= len(text) {
		end := len(text)
		if i := strings.IndexByte(text[start:], '\n'); i >= 0 {
			end = start + i
		}
		line := mdLine{start: start, end: end, text: text[start:end]}
		next := end + 1
		if strings.HasSuffix(line.text, "\r") {
			line.end--
			line.text = line.text[:len(line.text)-1]
		}
		mark, rest := strings.TrimRight(line.text, " \t"), line.text
		if m := commentLine.FindStringSubmatch(line.text); m != nil && !front && fence == "" && ending == "" {
			ending, rest = commentEnds[m[1]], m[2]
		}
		switch {
		case len(out) == 0 && mark == "---":
			front, line.front = true, true
		case front:
			line.front = true
			front = mark != "---" && mark != "..."
		case ending != "":
			_, after, closed := strings.Cut(rest, ending)
			if line.comment = strings.TrimSpace(after) == ""; closed {
				ending = ""
			}
		default:
			line.fenced = fence != ""
			if m := fenceLine.FindStringSubmatch(line.text); m != nil {
				info := line.text[len(m[0]):]
				switch {
				case fence == "" && m[1][0] == '`' && strings.Contains(info, "`"): // code within the line
				case fence == "":
					fence, line.fenced = m[1], true
				case strings.HasPrefix(m[1], fence) && strings.TrimSpace(info) == "":
					fence = ""
				}
			}
			if m := headingLine.FindStringSubmatch(line.text); m != nil && !line.fenced {
				line.level, line.title = len(m[1]), m[2]
			}
		}
		line.open = fence != "" || ending != ""
		out = append(out, line)
		start = next
	}
	return out
}

var (
	listItem = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\S`)
	// placeholder is how the vault marks a section without notes.
	placeholder = regexp.MustCompile(`^\s*(?:[-*+]\s+)?[*_]\((?i:chưa có)[^)]*\)[*_]\s*$`)
	dayTitle    = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\b`)
	updatedLine = regexp.MustCompile(`^updated\s*:`)
	// valueBelow is a line that goes on with the property above it.
	valueBelow = regexp.MustCompile(`^(?:[ \t]+\S|-[ \t])`)
	property   = regexp.MustCompile(`^([^\s#:-][^:]*):(?:\s|$)`)
	// commentLine starts a comment: of HTML, or of Obsidian.
	commentLine = regexp.MustCompile(`^\s*(<!--|%%)(.*)$`)
	commentEnds = map[string]string{"<!--": "-->", "%%": "%%"}
	ruler       = regexp.MustCompile(`^ {0,3}(?:-{3,}|\*{3,}|_{3,})\s*$`)
)

// headingKey compares headings by their words.
func headingKey(title string) string {
	title = strings.NewReplacer("`", "", "*", "", "#", "").Replace(norm.NFC.String(title))
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// listSpot is where a section takes one more line of its list.
type listSpot struct {
	// last is where the list ends, the heading itself without one. empty is the
	// placeholder that a first line takes the place of, end the last line of
	// the section's text.
	last, empty, end int
	// table: a table is there. listed: the list has the note already.
	table, listed bool
}

// isRuler reports whether line i is a line drawn between two sections, and not
// the mark of a title right above it.
func isRuler(lines []mdLine, i int) bool {
	return !lines[i].fenced && !lines[i].comment && ruler.MatchString(lines[i].text) &&
		(i == 0 || lines[i-1].level > 0 || strings.TrimSpace(lines[i-1].text) == "")
}

func spotUnder(lines []mdLine, at int, name string) listSpot {
	spot := listSpot{last: at, empty: -1, end: at}
	blank := func(i int) bool { return strings.TrimSpace(lines[i].text) == "" }
	// apart: other text stands between the list and this line. inside: this line
	// is in a code block or comment that belongs to an item.
	apart, inside := false, false
	for i := at + 1; i < len(lines) && lines[i].level == 0; i++ {
		l := lines[i]
		if !blank(i) && !l.open && !isRuler(lines, i) {
			spot.end = i
		}
		mine := false // part of the list
		if !l.fenced && !l.comment {
			switch {
			case strings.HasPrefix(strings.TrimSpace(l.text), "|"):
				spot.table = true
			case placeholder.MatchString(l.text):
				mine, spot.empty = true, i
			case listItem.MatchString(l.text):
				mine = true
				if links := linkedNotes(l.text); len(links) > 0 && noteKey(links[0]) == noteKey(name) {
					spot.listed = true
				}
			case spot.last > at && spot.last == i-1 && spot.last != spot.empty:
				// The words of an item may go on without an indent.
				mine = !blank(i) && !ruler.MatchString(l.text) && !strings.HasPrefix(l.text, ">")
			}
		}
		// What is indented belongs to the item above it, also after a blank line.
		under := spot.last > at && !apart && !blank(i) && strings.TrimLeft(l.text, " \t") != l.text
		switch {
		case (inside || under) && l.open:
			inside = true // the list ends before it should it never end
		case mine || inside || under:
			spot.last, apart, inside = i, false, false
		case !blank(i):
			apart = true
		}
	}
	return spot
}

// addUnder adds line, which is about the note called name, at the end of the
// list under heading, or after the section's text when it has no list. Nothing
// changes when the list has the note already.
func addUnder(text, heading, line, name string) (string, error) {
	if headingKey(heading) == "" {
		return "", refuseNote("no_list", "File không có mục nào để tự thêm dòng.")
	}
	lines, at := mdLines(text), -1
	for i, l := range lines {
		if l.level == 0 || headingKey(l.title) != headingKey(heading) {
			continue
		}
		if at >= 0 {
			return "", refuseNote("heading_not_unique", "Có hai mục tên %q, không biết ghi vào mục nào.", heading)
		}
		at = i
	}
	if at < 0 {
		return "", refuseNote("heading_not_found", "Không có mục tên %q.", heading)
	}
	spot, nl := spotUnder(lines, at, name), lineBreak(text)
	switch {
	case spot.listed:
		return text, nil
	case spot.table:
		return "", refuseNote("section_is_a_table", "Mục %q là một bảng, chưa tự thêm dòng vào bảng được.", heading)
	case spot.last == spot.empty:
		return text[:lines[spot.last].start] + line + text[lines[spot.last].end:], nil
	case spot.last == at && spot.end > at:
		// Right under the heading it would take the text for its own.
		end := lines[spot.end].end
		return text[:end] + nl + nl + line + text[end:], nil
	}
	end := lines[spot.last].end
	return text[:end] + nl + line + text[end:], nil
}

// takesLines reports whether addUnder finds a section meant for a list: one
// that has a list, or that is empty and not only the title of those below it.
func takesLines(text string) bool {
	lines := mdLines(text)
	var headings []int
	named := map[string]int{}
	for i, l := range lines {
		if l.level > 0 {
			headings = append(headings, i)
			named[headingKey(l.title)]++
		}
	}
	for n, at := range headings {
		spot := spotUnder(lines, at, "")
		above := n+1 < len(headings) && lines[headings[n+1]].level > lines[at].level
		if named[headingKey(lines[at].title)] == 1 && headingKey(lines[at].title) != "" && !spot.table && (spot.last > at || (!above && spot.end == at)) {
			return true
		}
	}
	return false
}

// addLog adds line under the heading of day, which it makes when missing: after
// the other days, or before them where the newest comes first.
func addLog(text, day, line string) string {
	lines, nl := mdLines(text), lineBreak(text)
	var days []int
	for i, l := range lines {
		// The name of a file may spell its letters another way than its link
		// here. Code is looked at too: a block that never ends takes in all
		// that comes after it, and this line with it.
		if norm.NFC.String(strings.TrimSpace(l.text)) == norm.NFC.String(line) {
			return text
		}
		if l.level > 0 && dayTitle.MatchString(l.title) {
			days = append(days, i)
		}
	}
	dayOf := func(i int) string { return dayTitle.FindString(lines[i].title) }
	// lastOf is the last line with text under a heading, or up to the ruler
	// that ends its section.
	lastOf := func(i int, ruled bool) mdLine {
		last := i
		for j := i + 1; j < len(lines) && (lines[j].level == 0 || lines[j].level > lines[i].level); j++ {
			if strings.TrimSpace(lines[j].text) != "" && !lines[j].open && (ruled || !isRuler(lines, j)) {
				last = j
			}
		}
		return lines[last]
	}
	for _, i := range slices.Backward(days) {
		if dayOf(i) == day {
			end := lastOf(i, false).end
			return text[:end] + nl + line + text[end:]
		}
	}
	if len(days) == 0 {
		return strings.TrimRight(text, " \t\r\n") + nl + nl + "## " + day + nl + line + nl
	}
	first, last := days[0], days[len(days)-1]
	heading := strings.Repeat("#", lines[first].level) + " " + day
	if dayOf(first) > dayOf(last) {
		start := lines[first].start
		return text[:start] + heading + nl + line + nl + nl + text[start:]
	}
	end := lastOf(last, true).end
	return text[:end] + nl + nl + heading + nl + line + text[end:]
}

// touchUpdated sets the date the front matter gives as the last change; a note
// without one, or with its value on the lines below, stays as it is.
func touchUpdated(text, day string) string {
	lines := mdLines(text)
	for i, l := range lines {
		if !l.front {
			break
		}
		if !updatedLine.MatchString(l.text) {
			continue
		}
		for i++; i < len(lines) && strings.TrimSpace(lines[i].text) == ""; i++ {
		}
		if i < len(lines) && lines[i].front && valueBelow.MatchString(lines[i].text) {
			break
		}
		return text[:l.start] + "updated: " + day + text[l.end:]
	}
	return text
}

var (
	wikiLink   = regexp.MustCompile(`\[\[([^\[\]\n]+)\]\]`)
	inlineCode = regexp.MustCompile("`[^`\n]*`")
	otherLink  = regexp.MustCompile(`\]\(([^)]*)`)
	attachment = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|svg|bmp|pdf|mp[34]|m4a|wav|webm|canvas|base|docx?|xlsx?|pptx?|csv|zip)$`)
)

// linkedNotes lists the notes a line links to.
func linkedNotes(line string) []string {
	var out []string
	for _, m := range wikiLink.FindAllStringSubmatch(inlineCode.ReplaceAllString(line, ""), -1) {
		if target := linkTarget(m[1]); target != "" && !attachment.MatchString(target) {
			out = append(out, target)
		}
	}
	return out
}

// linkTarget is the note in what stands between [[ and ]].
func linkTarget(link string) string {
	if i := strings.IndexAny(link, "|#^"); i >= 0 {
		link = link[:i]
	}
	return strings.TrimSpace(strings.TrimSuffix(link, `\`))
}

// noteLinks lists the notes that the text of a note links to, each once.
func noteLinks(text string) []string {
	var out []string
	for _, l := range mdLines(text) {
		if l.front || l.fenced {
			continue
		}
		for _, target := range linkedNotes(l.text) {
			if !slices.Contains(out, target) {
				out = append(out, target)
			}
		}
	}
	return out
}

// linesFor keeps of a table of contents what one reader may know: the headings
// and the lines whose links all lead to notes they may read. A line without a
// link may speak of any note, so it goes too, but not a heading.
func linesFor(text string, readable func(target string) bool) (kept string, hidden int) {
	var out []string
	for _, l := range mdLines(text) {
		blank := strings.TrimSpace(l.text) == ""
		switch {
		case l.front || (blank && (len(out) == 0 || out[len(out)-1] == "")):
			continue
		case blank || placeholder.MatchString(l.text):
			out = append(out, l.text)
			continue
		}
		// Here a link in code or to an attachment gives a name away as well.
		links := wikiLink.FindAllStringSubmatch(l.text, -1)
		open := l.level > 0 || len(links) > 0
		for _, m := range links {
			open = open && readable(linkTarget(m[1]))
		}
		for _, m := range otherLink.FindAllStringSubmatch(l.text, -1) {
			open = open && strings.HasPrefix(m[1], "http")
		}
		if open {
			out = append(out, l.text)
		} else {
			hidden++
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n")), hidden
}

// noteKey is a note's name as Obsidian tells notes apart: without its folder
// and ending, in any case.
func noteKey(name string) string {
	name = name[strings.LastIndexByte(name, '/')+1:]
	name = strings.ToLower(strings.Join(strings.Fields(norm.NFC.String(name)), " "))
	return strings.TrimSpace(strings.TrimSuffix(name, ".md"))
}

// secretText finds what must never be in a shared library. It knows only keys
// that look like nothing else; the bot is told to refuse the others.
var secretText = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----|\bAKIA[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_-]{35}\b|\bgh[pousr]_[0-9A-Za-z]{36}\b|\bsk-[0-9A-Za-z_-]{32,}|\bxox[abprs]-[0-9A-Za-z-]{20,}`)

// maxDiffCells bounds the work of comparing two versions of a note.
const maxDiffCells = 4 << 20

// headingNames names every heading of a note, by its line: by its words, with
// the headings above it when others have the same words, and by its turn when
// that does not tell them apart either.
func headingNames(lines []mdLine) map[int]string {
	same := map[string]int{}
	for _, l := range lines {
		if l.level > 0 {
			same[headingKey(l.title)]++
		}
	}
	names, taken := map[int]string{}, map[string]int{}
	var above []mdLine
	for i, l := range lines {
		if l.level == 0 {
			continue
		}
		for len(above) > 0 && above[len(above)-1].level >= l.level {
			above = above[:len(above)-1]
		}
		above = append(above, l)
		from := len(above) - 1
		if same[headingKey(l.title)] > 1 {
			from = 0
		}
		var titles []string
		for _, h := range above[from:] {
			titles = append(titles, brief(h.title))
		}
		name := strings.Join(titles, " › ")
		if taken[name]++; taken[name] > 1 {
			name = fmt.Sprintf("%s (mục thứ %d cùng tên)", name, taken[name])
		}
		names[i] = name
	}
	return names
}

// brief is the start of a line, enough to know it by.
func brief(line string) string {
	const most = 80
	line = strings.TrimSpace(seen(line))
	if short := truncateRunes(line, most); short != line {
		return short + "…"
	}
	return line
}

// placeOf says in words where a change at line at of a note is, and by which
// line: the heading above it, without one the line above it. changed is the
// first line of the change.
func placeOf(lines []mdLine, names map[int]string, at int, changed string) (int, string) {
	if at < len(lines) && lines[at].front {
		// A property says itself what it is, an item of one does not.
		for i := at - 1; i > 0 && !property.MatchString(changed); i-- {
			if m := property.FindStringSubmatch(lines[i].text); m != nil {
				return i, "Trong thuộc tính “" + brief(m[1]) + "”:"
			}
		}
		return 0, "Thuộc tính ở đầu ghi chú:"
	}
	after := -1
	for i := at - 1; i >= 0 && !lines[i].front; i-- {
		if lines[i].level > 0 {
			return i, "Dưới tiêu đề “" + names[i] + "”:"
		}
		if after < 0 && strings.TrimSpace(seen(lines[i].text)) != "" {
			after = i
		}
	}
	if after < 0 {
		return after, "Ở đầu ghi chú:"
	}
	return after, "Sau dòng “" + brief(lines[after].text) + "”:"
}

// lineDiff shows what differs between two versions, line by line: "- " was
// taken out, "+ " put in, "…" stands for lines that stay. Every other line says
// where the changes below it are, once for all that are in one place.
func lineDiff(before, after string) string {
	after = plainText(after)
	a, b := strings.Split(plainText(before), "\n"), strings.Split(after, "\n")
	top := 0
	for top < len(a) && top < len(b) && a[top] == b[top] {
		top++
	}
	tail := 0
	for tail < len(a)-top && tail < len(b)-top && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	old, now := a[top:len(a)-tail], b[top:len(b)-tail]
	var out []string
	lines := mdLines(after)
	names, changing, place := headingNames(lines), false, -2
	// change shows a line that is taken out or put in before now[j].
	change := func(sign, line string, j int) {
		if !changing {
			if at, words := placeOf(lines, names, top+j, line); at != place {
				out, place = append(out, words), at
			}
			changing = true
		}
		out = append(out, sign+line)
	}
	if len(old)*len(now) > maxDiffCells {
		for _, l := range old {
			change("- ", l, 0)
		}
		for j, l := range now {
			change("+ ", l, j)
		}
		return strings.Join(out, "\n")
	}
	// same[i][j] is the most lines that old[i:] and now[j:] have in common.
	same := make([][]int32, len(old)+1)
	for i := range same {
		same[i] = make([]int32, len(now)+1)
	}
	for i := len(old) - 1; i >= 0; i-- {
		for j := len(now) - 1; j >= 0; j-- {
			if old[i] == now[j] {
				same[i][j] = same[i+1][j+1] + 1
			} else {
				same[i][j] = max(same[i+1][j], same[i][j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(old) || j < len(now); {
		switch {
		case i < len(old) && j < len(now) && old[i] == now[j]:
			if changing {
				out = append(out, "…")
			}
			changing = false
			i, j = i+1, j+1
		case j == len(now) || (i < len(old) && same[i+1][j] >= same[i][j+1]):
			change("- ", old[i], j)
			i++
		default:
			change("+ ", now[j], j)
			j++
		}
	}
	return strings.TrimSuffix(strings.Join(out, "\n"), "\n…")
}
