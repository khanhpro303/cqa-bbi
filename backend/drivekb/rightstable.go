package drivekb

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// The rights table of the app, copied into the table that MEMORY.md has for
// people: tag, who reads it, what it is for. The copy goes one way. Nothing
// in MEMORY.md ever opens a note.

const (
	// MaxPurposeRunes bounds KnowledgeAccessTag.Purpose.
	MaxPurposeRunes = 300

	rightsColumns = 3
	// How the titles of the three columns start.
	rightsTagTitle     = "tag trong ghi chú"
	rightsReadersTitle = "ai được đọc"
	rightsPurposeTitle = "dùng cho"

	readersInternal = "Mọi nhân viên"
	readersExternal = "Khách hàng và nhân viên"
	readersNobody   = "Không ai"
	readersUnknown  = "Không ai (chưa khai trong app)"
)

// ErrPurpose is a purpose that cannot stand in the table.
var ErrPurpose = errors.New("the purpose of an access tag cannot be used")

// CleanPurpose is a purpose as it is kept: one line that people can see all of.
func CleanPurpose(text string) (string, error) {
	text = strings.Join(strings.Fields(seen(norm.NFC.String(strings.ToValidUTF8(text, "")))), " ")
	// A comment would hide the rest of the table in Obsidian.
	if utf8.RuneCountInString(text) > MaxPurposeRunes || strings.Contains(text, "%%") || strings.Contains(text, "<!--") {
		return "", ErrPurpose
	}
	return text, nil
}

var tableRuler = regexp.MustCompile(`^\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?$`)

// copyRights puts rights into the table of access tags in text, and changes
// nothing else. removed are tags that were deleted in the app: they leave the
// table, while a line that people wrote for a tag the app does not know stays,
// and says that it opens nothing.
// purposes are the words the table has for tags whose purpose was never set.
func copyRights(text string, rights []models.KnowledgeAccessTag, removed []string) (out string, purposes map[string]string, err error) {
	lines := mdLines(text)
	first, last, err := rightsTableIn(lines)
	if err != nil {
		return "", nil, err
	}
	spell := departmentSpelling(text)
	purposes = map[string]string{}
	// cell is what the table has. It stays when it says what the app says: people
	// may have written it with other escapes.
	rowOf := func(right models.KnowledgeAccessTag, cell string) string {
		if right.Purpose != nil {
			if said, err := CleanPurpose(unescapeCell(cell)); err != nil || said != *right.Purpose {
				cell = escapeCell(*right.Purpose)
			}
		}
		return tableRow(right.Tag, readersCell(right, spell), cell)
	}
	var rows []string
	var listed []string
	pendingAt := -1
	for _, line := range lines[first+2 : last+1] {
		cells := cellsOf(line.text)
		if len(cells) > rightsColumns {
			return "", nil, errTableShape
		}
		cells = append(cells, make([]string, rightsColumns-len(cells))...)
		tag, ok := accessTagIn(cells[0])
		if !ok {
			rows = append(rows, line.text)
			continue
		}
		at := slices.IndexFunc(rights, func(right models.KnowledgeAccessTag) bool { return right.Tag == tag })
		row := ""
		switch {
		case at >= 0 && slices.Contains(listed, tag):
			// The app has one purpose for a tag. That of a second line stays.
			row = tableRow(tag, readersCell(rights[at], spell), cells[2])
		case at >= 0:
			row = rowOf(rights[at], cells[2])
			if purpose, err := CleanPurpose(unescapeCell(cells[2])); err == nil && purpose != "" && rights[at].Purpose == nil {
				purposes[tag] = purpose
			}
		case tag == PendingTag:
			row = tableRow(tag, readersNobody, cells[2])
		case slices.Contains(removed, tag):
			continue
		default:
			row = tableRow(tag, readersUnknown, cells[2])
		}
		if slices.Equal(cellsOf(row), cells) {
			row = line.text // as it was typed
		}
		if tag == PendingTag {
			pendingAt = len(rows)
		}
		rows, listed = append(rows, row), append(listed, tag)
	}
	var added []string
	for _, right := range rights {
		if !slices.Contains(listed, right.Tag) {
			added = append(added, rowOf(right, ""))
		}
	}
	if pendingAt < 0 {
		pendingAt = len(rows)
	}
	rows = slices.Insert(rows, pendingAt, added...)
	block := append([]string{lines[first].text, lines[first+1].text}, rows...)
	return text[:lines[first].start] + strings.Join(block, lineBreak(text)) + text[lines[last].end:], purposes, nil
}

var (
	errNoTable     = refuseNote("no_table", "%s chưa có bảng tag quyền.", vaultMemory)
	errTwoTables   = refuseNote("table_not_unique", "%s có hai bảng tag quyền, không biết ghi vào bảng nào.", vaultMemory)
	errTableShape  = refuseNote("table_shape", "Bảng tag quyền trong %s phải có đúng 3 cột: Tag trong ghi chú, Ai được đọc, Dùng cho.", vaultMemory)
	errTableBroken = refuseNote("table_broken", "Bảng tag quyền trong %s bị ngắt giữa chừng: có dòng tag nằm ngoài bảng.", vaultMemory)
	accessTagShown = strings.NewReplacer("`", "", "*", "", "#", "", `\`, "")
)

// rightsTableIn finds the one table of access tags: first is the line of its
// titles, the ruler comes next, last is the end.
func rightsTableIn(lines []mdLine) (first, last int, err error) {
	first = -1
	inTable := func(i int) bool {
		l := lines[i]
		return !l.front && !l.fenced && !l.comment && strings.HasPrefix(strings.TrimSpace(l.text), "|")
	}
	for i := 0; i < len(lines); i++ {
		if !inTable(i) {
			continue
		}
		start := i
		for i+1 < len(lines) && inTable(i+1) {
			i++
		}
		if i == start || !tableRuler.MatchString(strings.TrimSpace(lines[start+1].text)) || !ofAccessTags(lines[start:i+1]) {
			continue
		}
		if first >= 0 {
			return 0, 0, errTwoTables
		}
		first, last = start, i
	}
	if first < 0 {
		return 0, 0, errNoTable
	}
	titles := cellsOf(lines[first].text)
	if len(titles) != rightsColumns || len(cellsOf(lines[first+1].text)) != rightsColumns ||
		!strings.HasPrefix(headingKey(titles[1]), rightsReadersTitle) || !strings.HasPrefix(headingKey(titles[2]), rightsPurposeTitle) {
		return 0, 0, errTableShape
	}
	// A line without its first bar, or after an empty line, would keep readers
	// that the app no longer gives.
	for i, l := range lines {
		if (i < first || i > last) && !l.front && !l.fenced && !l.comment && ofAccessTag(l) {
			return 0, 0, errTableBroken
		}
	}
	return first, last, nil
}

func ofAccessTags(table []mdLine) bool {
	if titles := cellsOf(table[0].text); len(titles) > 0 && headingKey(titles[0]) == rightsTagTitle {
		return true
	}
	return slices.ContainsFunc(table[2:], ofAccessTag)
}

// ofAccessTag tells a line of a table that is about an access tag.
func ofAccessTag(line mdLine) bool {
	cells := cellsOf(line.text)
	if len(cells) < 2 {
		return false
	}
	_, ok := accessTagIn(cells[0])
	return ok
}

// cellsOf splits a line of a table. The cells keep their escapes.
func cellsOf(line string) []string {
	line = strings.TrimPrefix(strings.TrimSpace(line), "|")
	var cells []string
	start := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, strings.TrimSpace(line[start:i]))
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(line[start:]); rest != "" {
		cells = append(cells, rest)
	}
	return cells
}

func accessTagIn(cell string) (string, bool) {
	name, ok := cutAccessPrefix(knowledge.NormalizeTag(accessTagShown.Replace(cell)))
	tags, err := knowledge.NormalizeTags([]string{name})
	return name, ok && err == nil && len(tags) == 1
}

func tableRow(tag, readers, purpose string) string {
	return "| `" + AccessTagPrefix + tag + "` | " + readers + " | " + purpose + " |"
}

// escapeCell keeps a bar in text from ending the cell, and a backslash at the
// end from taking the bar after it.
func escapeCell(text string) string {
	return strings.NewReplacer(`\`, `\\`, "|", `\|`).Replace(text)
}

var escapedMark = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")

// unescapeCell is a cell as Markdown shows it.
func unescapeCell(cell string) string { return escapedMark.ReplaceAllString(cell, "$1") }

// readersCell also keeps the name of a department from opening a comment.
func readersCell(right models.KnowledgeAccessTag, spell func([]string) []string) string {
	return strings.NewReplacer("%", `\%`, "<", `\<`).Replace(escapeCell(readersOf(right, spell)))
}

func readersOf(right models.KnowledgeAccessTag, spell func([]string) []string) string {
	switch right.Audience {
	case models.AccessInternal:
		return readersInternal
	case models.AccessExternal:
		return readersExternal
	}
	return strings.Join(spell(right.Departments), ", ")
}

// departmentSpelling writes departments the way the list at the top of text
// does, in that order. The rights table keeps them in lower case.
func departmentSpelling(text string) func([]string) []string {
	var known []string
	if front, _, closed := splitFrontMatter([]byte(text)); closed && front != nil {
		known = parseTags(front).Departments
	}
	return func(departments []string) []string {
		out, left := []string{}, slices.Clone(departments)
		for _, name := range known {
			if at := slices.Index(left, knowledge.NormalizeTag(name)); at >= 0 {
				out, left = append(out, name), slices.Delete(left, at, at+1)
			}
		}
		for _, name := range left {
			letter, size := utf8.DecodeRuneInString(name)
			out = append(out, strings.ToUpper(string(letter))+name[size:])
		}
		return out
	}
}
