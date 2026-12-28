package drivekb

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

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
		changes = append(changes, change{from, to, strings.ReplaceAll(plainText(e.Replace), "\n", end)})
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

// mdLine is a line of a note, without what ends it.
type mdLine struct {
	start, end int
	text       string
	// level is 1 to 6 for a heading, whose words are title.
	level int
	title string
	// front is a line of the front matter, fenced one of a code block: neither
	// is text of the note.
	front, fenced bool
}

func mdLines(text string) []mdLine {
	var out []mdLine
	fence, front := "", false
	for start := 0; start <= len(text); {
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
		mark := strings.TrimRight(strings.TrimPrefix(line.text, "\ufeff"), " \t")
		switch {
		case start == 0 && mark == "---":
			front, line.front = true, true
		case front:
			line.front = true
			front = mark != "---" && mark != "..."
		default:
			line.fenced = fence != ""
			if m := fenceLine.FindStringSubmatch(line.text); m != nil {
				line.fenced = true
				if fence == "" {
					fence = m[1]
				} else if strings.HasPrefix(m[1], fence) {
					fence = ""
				}
			}
			if m := headingLine.FindStringSubmatch(line.text); m != nil && !line.fenced {
				line.level, line.title = len(m[1]), m[2]
			}
		}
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
)

// headingKey compares headings by their words.
func headingKey(title string) string {
	title = strings.NewReplacer("`", "", "*", "", "#", "").Replace(norm.NFC.String(title))
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// addUnder adds line, which is about the note called name, at the end of the
// list under heading. Nothing changes when the list has the note already.
func addUnder(text, heading, line, name string) (string, error) {
	lines, at := mdLines(text), -1
	for i, l := range lines {
		if l.front || l.fenced {
			continue
		}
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
	last, empty := at, -1
	for i := at + 1; i < len(lines) && lines[i].level == 0; i++ {
		l := lines[i]
		if links := linkedNotes(l.text); !l.fenced && listItem.MatchString(l.text) && len(links) > 0 && noteKey(links[0]) == noteKey(name) {
			return text, nil
		}
		switch {
		case l.fenced:
		case strings.HasPrefix(strings.TrimSpace(l.text), "|"):
			return "", refuseNote("section_is_a_table", "Mục %q là một bảng, chưa tự thêm dòng vào bảng được.", heading)
		case placeholder.MatchString(l.text):
			last, empty = i, i
		case listItem.MatchString(l.text), last > at && l.text != "" && strings.TrimLeft(l.text, " \t") != l.text && last == i-1:
			last = i // an item, or what is indented under it
		}
	}
	end := lines[last].end
	if last == empty {
		return text[:lines[last].start] + line + text[end:], nil
	}
	return text[:end] + lineBreak(text) + line + text[end:], nil
}

// addLog adds line under the heading of day, which it makes when missing: after
// the other days, or before them where the newest comes first.
func addLog(text, day, line string) string {
	lines, nl := mdLines(text), lineBreak(text)
	var days []int
	for i, l := range lines {
		if !l.front && !l.fenced && norm.NFC.String(strings.TrimSpace(l.text)) == line {
			return text
		}
		if l.level > 0 && dayTitle.MatchString(l.title) {
			days = append(days, i)
		}
	}
	dayOf := func(i int) string { return dayTitle.FindString(lines[i].title) }
	// lastOf is the last line with text under a heading.
	lastOf := func(i int) mdLine {
		last := i
		for j := i + 1; j < len(lines) && (lines[j].level == 0 || lines[j].level > lines[i].level); j++ {
			if strings.TrimSpace(lines[j].text) != "" {
				last = j
			}
		}
		return lines[last]
	}
	for _, i := range slices.Backward(days) {
		if dayOf(i) == day {
			end := lastOf(i).end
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
	end := lastOf(last).end
	return text[:end] + nl + nl + heading + nl + line + text[end:]
}

// touchUpdated sets the date the front matter gives as the last change; a note
// without one stays as it is.
func touchUpdated(text, day string) string {
	for _, l := range mdLines(text) {
		if !l.front {
			break
		}
		if updatedLine.MatchString(l.text) {
			return text[:l.start] + "updated: " + day + text[l.end:]
		}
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

// lineDiff shows what differs between two versions, line by line: "- " was
// taken out, "+ " put in, "…" stands for lines that stay.
func lineDiff(before, after string) string {
	a, b := strings.Split(plainText(before), "\n"), strings.Split(plainText(after), "\n")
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
	if len(old)*len(now) > maxDiffCells {
		for _, l := range old {
			out = append(out, "- "+l)
		}
		for _, l := range now {
			out = append(out, "+ "+l)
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
			if len(out) > 0 && out[len(out)-1] != "…" {
				out = append(out, "…")
			}
			i, j = i+1, j+1
		case j == len(now) || (i < len(old) && same[i+1][j] >= same[i][j+1]):
			out = append(out, "- "+old[i])
			i++
		default:
			out = append(out, "+ "+now[j])
			j++
		}
	}
	return strings.TrimSuffix(strings.Join(out, "\n"), "\n…")
}
