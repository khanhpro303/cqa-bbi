package fileread

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/sandbox"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Bounds of a page. The runtime cuts a tool's answer at 40,000 characters,
// and rows lost there are lost in silence: what the rows, the head and the
// sheets take as JSON stays below that together.
const (
	pageRunes    = 16000
	maxPageJSON  = 28000
	maxHeadJSON  = 6000
	maxSheets    = 80
	maxPageBytes = 60000
	maxLineRunes = 1000
	maxCellRunes = 1000
	maxColumns   = 200
	headRows     = 10
	headRunes    = 2000
	maxPDFPages  = 500
	maxPDFText   = 8 << 20
	maxDocxXML   = 64 << 20 // what knowledge.ExtractText reads
)

// parse reads a page of a file. It runs in the child process.
func parse(name string, data []byte, q Query, deadline time.Time) (Page, error) {
	p := &pager{q: q, deadline: deadline, find: fold(q.Find)}
	var err error
	switch Extension(name) {
	case ".xlsx":
		err = readWorkbook(data, p)
	case ".csv":
		err = readCSV(data, p)
	case ".txt", ".md":
		var text string
		if text, err = decode(data); err == nil {
			err = p.lines(text)
		}
	case ".pdf":
		var text string
		if text, p.page.Partial, err = pdfText(data); err == nil {
			err = p.lines(text)
		}
	case ".docx", ".html":
		if Extension(name) == ".html" && !preformatted.Match(data) {
			// Line ends in the source are no more than spaces on the page: the
			// cells of a row stay on its line.
			data = spaces.ReplaceAll(data, []byte(" "))
		}
		if Extension(name) == ".docx" {
			data = unmergeCells(data)
		}
		var text string
		if text, err = knowledge.ExtractText(name, data); err == nil {
			err = p.lines(text)
		}
	default:
		err = ErrType
	}
	switch {
	case errors.Is(err, knowledge.ErrNoText):
		return Page{}, ErrNoText
	case errors.Is(err, knowledge.ErrTooLong):
		return Page{}, ErrHeavy
	case err != nil:
		return Page{}, err
	case p.page.Next > 0 && len(p.page.Rows) == 0:
		return Page{}, ErrHeavy // the page asked for is past what a read reaches
	}
	return p.done(), nil
}

// decode is text as UTF-8: a byte order mark says when it is UTF-16 (what
// Excel and Notepad call "Unicode").
func decode(data []byte) (string, error) {
	out, _, err := transform.Bytes(unicode.BOMOverride(transform.Nop), data)
	if err != nil || !utf8.Valid(out) || bytes.IndexByte(out, 0) >= 0 {
		return "", ErrEncoding
	}
	if text := string(out); strings.Contains(text, "\n") {
		return text, nil
	}
	return strings.ReplaceAll(string(out), "\r", "\n"), nil // lines as old Macs end them
}

var (
	preformatted = regexp.MustCompile(`(?i)<pre\b`)
	spaces       = regexp.MustCompile(`\s+`)
)

// fold is text as Find compares it. The same Vietnamese letter may be written
// as one character or as a letter and its marks, and a space as several.
func fold(s string) string {
	return strings.ToLower(norm.NFC.String(strings.Join(strings.Fields(s), " ")))
}

// pager takes a file's rows in order and keeps the page asked for.
type pager struct {
	q        Query
	find     string
	deadline time.Time
	page     Page
	matched  int
	head     [][]string
	headSize int
	headJSON int
	size     int
	json     int
	bytes    int
}

// add takes row n; false when the read should stop.
func (p *pager) add(n int, cells []string, table bool) bool {
	if time.Now().After(p.deadline) {
		p.page.Partial = true
		if p.page.Next == 0 {
			p.page.Next = n
		}
		return false
	}
	for len(cells) > 0 && strings.TrimSpace(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	if len(cells) == 0 {
		return true
	}
	found := p.find == "" || slices.ContainsFunc(cells, func(c string) bool { return strings.Contains(fold(c), p.find) })
	if more := len(cells) - maxColumns; more > 0 {
		cells = append(slices.Clone(cells[:maxColumns]), fmt.Sprintf("… còn %d cột", more))
	}
	p.page.Total++
	if table && len(p.head) < headRows && p.headSize < headRunes {
		row := numbered(n, cells, 100)
		for limit := 50; limit > 5 && p.headJSON+jsonOf(row) > maxHeadJSON; limit /= 2 {
			row = numbered(n, cells, limit)
		}
		if p.headJSON+jsonOf(row) > maxHeadJSON {
			p.headSize = headRunes // full: no later row stands in for this one
		} else {
			p.head = append(p.head, row)
			p.headSize, p.headJSON = p.headSize+sizeOf(row), p.headJSON+jsonOf(row)
		}
	}
	if !found {
		return true
	}
	p.matched++
	if n < p.q.From || p.page.Next > 0 {
		return true
	}
	limit := maxCellRunes
	row := numbered(n, cells, limit)
	for limit > 1 && (sizeOf(row) > pageRunes || jsonOf(row) > maxPageJSON) { // a page holds at least one row
		limit /= 2
		row = numbered(n, cells, limit)
	}
	size, encoded, raw := sizeOf(row), jsonOf(row), bytesOf(row)
	if len(p.page.Rows) > 0 && (p.size+size > pageRunes || p.json+encoded > maxPageJSON || p.bytes+raw > maxPageBytes) {
		p.page.Next = n
		return true
	}
	p.size, p.json, p.bytes = p.size+size, p.json+encoded, p.bytes+raw
	p.page.Rows = append(p.page.Rows, row)
	return true
}

func (p *pager) done() Page {
	if p.find != "" {
		p.page.Matched = &p.matched
	}
	if p.page.Rows == nil {
		p.page.Rows = [][]string{}
	}
	// The page shows the top itself when it starts there.
	if len(p.head) > 0 && (len(p.page.Rows) == 0 || p.page.Rows[0][0] != p.head[0][0] || p.find != "") {
		p.page.Head = p.head
	}
	return p.page
}

// lines pages a text; a long line is cut into several.
func (p *pager) lines(text string) error {
	if strings.TrimSpace(text) == "" {
		return ErrNoText
	}
	n := 0
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, " \t\r\n")
		for first := true; first || line != ""; first = false {
			n++
			part := line
			if utf8.RuneCountInString(line) > maxLineRunes {
				part = string([]rune(line[:min(len(line), maxLineRunes*utf8.UTFMax)])[:maxLineRunes])
			}
			line = line[len(part):]
			if !p.add(n, []string{part}, false) {
				return nil
			}
		}
	}
	return nil
}

func numbered(n int, cells []string, limit int) []string {
	row := make([]string, 0, len(cells)+1)
	row = append(row, strconv.Itoa(n))
	for _, c := range cells {
		if utf8.RuneCountInString(c) > limit {
			c = string([]rune(c)[:limit]) + "…"
		}
		row = append(row, c)
	}
	return row
}

// sizeOf is about what a row costs the model: a run of spaces, as between the
// columns of a PDF, counts as one.
func sizeOf(row []string) (n int) {
	for _, c := range row {
		n += 3
		space := false
		for _, r := range c {
			if r != ' ' || !space {
				n++
			}
			space = r == ' '
		}
	}
	return n
}

// jsonOf is the characters a row takes in the answer.
func jsonOf(row []string) int {
	b, _ := json.Marshal(row) // strings always encode
	return utf8.RuneCount(b) + 1
}

func bytesOf(row []string) (n int) {
	for _, c := range row {
		n += len(c) + 3
	}
	return n
}

// readCSV pages a csv, whatever separates its columns: Excel writes ";" where
// the comma is the decimal mark.
func readCSV(data []byte, p *pager) error {
	text, err := decode(data)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return ErrNoText
	}
	sep := separator(text)
	if !wellQuoted(text, sep) {
		// One stray quote (32" màn hình) would take the rows after it into a
		// single cell: each line is a row then.
		n := 0
		for line := range strings.Lines(text) {
			if n++; !p.add(n, splitLine(line, sep), true) {
				break
			}
		}
		return nil
	}
	r := csvReader(text, sep)
	for n := 1; ; n++ {
		cells, err := r.Read()
		if err != nil {
			return nil // the end: wellQuoted read it all
		}
		if !p.add(n, cells, true) {
			return nil
		}
	}
}

func csvReader(text string, sep rune) *csv.Reader {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.ReuseRecord = sep, -1, true
	return r
}

// wellQuoted reports whether every quote of a csv is where its rules put it.
func wellQuoted(text string, sep rune) bool {
	r := csvReader(text, sep)
	for {
		if _, err := r.Read(); err != nil {
			return err == io.EOF
		}
	}
}

// splitLine is a line of a csv whose quotes cannot be trusted. A line that
// follows the rules is still read by them.
func splitLine(line string, sep rune) []string {
	line = strings.TrimRight(line, "\r\n")
	if cells, err := csvReader(line, sep).Read(); err == nil {
		return cells
	}
	cells := strings.Split(line, string(sep))
	for i, c := range cells {
		if len(c) > 1 && c[0] == '"' && c[len(c)-1] == '"' {
			cells[i] = c[1 : len(c)-1]
		}
	}
	return cells
}

// separator is the one that splits most of the first lines into the same
// number of columns. One that splits them all so comes before a comma that
// stands only between digits, as the decimal mark: "1,50;2,50".
func separator(text string) rune {
	best, score := ',', 0
	first := strings.SplitN(text, "\n", 31)
	decimal := !notDecimal.MatchString(strings.Join(first[:min(len(first), 30)], "\n"))
	for _, sep := range []rune{';', '\t', '|', ','} {
		counts, seen := map[int]int{}, 0
		for line := range strings.Lines(text) {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if seen++; seen > 30 {
				break
			}
			n, quoted := 0, false
			for _, c := range line {
				switch {
				case c == '"':
					quoted = !quoted
				case c == sep && !quoted:
					n++
				}
			}
			if n > 0 {
				counts[n]++
			}
		}
		for n, lines := range counts {
			if decimal && lines == min(seen, 30) {
				return sep
			}
			if s := lines*1000 + min(n, 999); s > score {
				best, score = sep, s
			}
		}
	}
	return best
}

// unmergeCells is a docx whose merged cells are followed by the empty ones they
// cover, so that what comes after them stays in its column. A file it cannot
// read stays as it is, for ExtractText to refuse.
func unmergeCells(data []byte) []byte {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return data
	}
	part, err := z.Open("word/document.xml")
	if err != nil {
		return data
	}
	defer part.Close()
	info, err := part.Stat()
	if err != nil || info.Size() > maxDocxXML {
		return data
	}
	xml := make([]byte, info.Size())
	if _, err := io.ReadFull(part, xml); err != nil || !bytes.Contains(xml, []byte("<w:gridSpan")) {
		return data
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	doc, err := w.Create("word/document.xml") // packed: the text itself is large
	if err != nil {
		return data
	}
	var spans []int // of the cells that are open: a cell may hold a table
	done, at := 0, 0
	for {
		m := tableCell.FindSubmatchIndex(xml[at:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += at
			}
		}
		at = m[1]
		switch tag := xml[m[0]:m[1]]; {
		case bytes.HasPrefix(tag, []byte("<w:tc")):
			spans = append(spans, 1)
		case len(spans) == 0:
		case m[2] >= 0:
			if last := &spans[len(spans)-1]; *last == 1 { // a later one is what a tracked change replaced
				*last, _ = strconv.Atoi(string(xml[m[2]:m[3]]))
			}
		default:
			_, _ = doc.Write(xml[done:m[1]])
			done = m[1]
			for range min(spans[len(spans)-1], maxColumns) - 1 {
				_, _ = io.WriteString(doc, "<w:tc/>")
			}
			spans = spans[:len(spans)-1]
		}
	}
	_, _ = doc.Write(xml[done:])
	if w.Close() != nil {
		return data
	}
	return out.Bytes()
}

var tableCell = regexp.MustCompile(`<w:tc(?:\s[^>]*)?>|</w:tc>|<w:gridSpan\s[^>]*w:val="(\d+)"`)

var notDecimal = regexp.MustCompile(`(?m)(^|\D),|,(\D|$)`)

// pdfText is a PDF's text laid out as on its pages, so that what stands in a
// column stays in it; cut says that it is only the beginning. pdftotext
// (poppler-utils) runs under the limits of this child.
func pdfText(data []byte) (text string, cut bool, err error) {
	out, err := poppler(context.Background(), data, maxPDFText, "pdftotext", "-layout", "-q", "-l", strconv.Itoa(maxPDFPages+1), "-enc", "UTF-8", "-", "-")
	if err != nil {
		return "", false, err
	}
	text = strings.ToValidUTF8(string(out), "")
	if strings.TrimSpace(text) == "" {
		return "", false, ErrNoText
	}
	pages := strings.Split(strings.TrimSuffix(text, "\f"), "\f")
	cut = len(out) == maxPDFText || len(pages) > maxPDFPages
	var b strings.Builder
	for i, page := range pages[:min(len(pages), maxPDFPages)] {
		if strings.TrimSpace(page) == "" {
			fmt.Fprintf(&b, "[trang %d: không có chữ, có thể là ảnh]\n", i+1)
			continue
		}
		fmt.Fprintf(&b, "[trang %d]\n%s\n", i+1, page)
	}
	return b.String(), cut, nil
}

// poppler has a program of poppler-utils read a PDF, for the first most bytes
// of its answer.
func poppler(ctx context.Context, data []byte, most int, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin = bytes.NewReader(data)
	stdout := sandbox.Buffer{Max: most}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return nil, ErrNoPDF
		case ctx.Err() != nil:
			return nil, ErrHeavy
		case !errors.As(err, &exit):
			return nil, err
		case !exit.Exited():
			return nil, ErrHeavy
		case bytes.Contains(data, []byte("/Encrypt")):
			return nil, ErrLocked
		}
		return nil, ErrBroken
	}
	return stdout.Bytes(), nil
}
