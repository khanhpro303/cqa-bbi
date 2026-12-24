package fileread

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/knowledge"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Bounds of a page. The runtime cuts a tool's answer at 40,000 characters.
const (
	pageRunes    = 16000
	maxPageBytes = 60000
	maxLineRunes = 1000
	maxCellRunes = 1000
	maxColumns   = 60
	headRows     = 10
	headRunes    = 2000
	maxPDFPages  = "500"
	maxPDFText   = 8 << 20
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
		if text, err = pdfText(data); err == nil {
			err = p.lines(text)
		}
	case ".docx", ".html":
		var text string
		if text, err = knowledge.ExtractText(name, data); err == nil {
			err = p.lines(text)
		}
	default:
		err = ErrType
	}
	switch {
	case err != nil:
		return Page{}, err
	case p.page.Partial && len(p.page.Rows) == 0:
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
	return string(out), nil
}

// fold is text as Find compares it. The same Vietnamese letter may be written
// as one character or as a letter and its marks.
func fold(s string) string { return strings.ToLower(norm.NFC.String(strings.TrimSpace(s))) }

// pager takes a file's rows in order and keeps the page asked for.
type pager struct {
	q        Query
	find     string
	deadline time.Time
	page     Page
	matched  int
	head     [][]string
	headSize int
	size     int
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
	cells = cells[:min(len(cells), maxColumns)]
	for len(cells) > 0 && strings.TrimSpace(cells[len(cells)-1]) == "" {
		cells = cells[:len(cells)-1]
	}
	if len(cells) == 0 {
		return true
	}
	p.page.Total++
	if table && len(p.head) < headRows && p.headSize < headRunes {
		row := numbered(n, cells, 100)
		p.head = append(p.head, row)
		p.headSize += sizeOf(row)
	}
	if p.find != "" && !slices.ContainsFunc(cells, func(c string) bool { return strings.Contains(fold(c), p.find) }) {
		return true
	}
	p.matched++
	if n < p.q.From || p.page.Next > 0 {
		return true
	}
	row := numbered(n, cells, maxCellRunes)
	if sizeOf(row) > pageRunes { // a page holds at least one row
		row = numbered(n, cells, pageRunes/len(cells))
	}
	size, raw := sizeOf(row), bytesOf(row)
	if len(p.page.Rows) > 0 && (p.size+size > pageRunes || p.bytes+raw > maxPageBytes) {
		p.page.Next = n
		return true
	}
	p.size, p.bytes = p.size+size, p.bytes+raw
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
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = separator(text)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = true
	for n := 1; ; n++ {
		cells, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return ErrBroken
		}
		if !p.add(n, cells, true) {
			return nil
		}
	}
}

// separator is the one that splits most of the first lines into the same
// number of columns.
func separator(text string) rune {
	best, score := ',', 0
	for _, sep := range []rune{',', ';', '\t', '|'} {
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
			if s := lines*1000 + min(n, 999); s > score {
				best, score = sep, s
			}
		}
	}
	return best
}

// pdfText is a PDF's text laid out as on its pages, so that what stands in a
// column stays in it. pdftotext (poppler-utils) runs under the limits of this
// child.
func pdfText(data []byte) (string, error) {
	cmd := exec.CommandContext(context.Background(), "pdftotext", "-layout", "-q", "-l", maxPDFPages, "-enc", "UTF-8", "-", "-")
	cmd.Stdin = bytes.NewReader(data)
	stdout := bounded{max: maxPDFText}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(err, exec.ErrNotFound):
			return "", ErrNoPDF
		case !errors.As(err, &exit):
			return "", err
		case !exit.Exited():
			return "", ErrHeavy
		case bytes.Contains(data, []byte("/Encrypt")):
			return "", ErrLocked
		}
		return "", ErrBroken
	}
	text := strings.ToValidUTF8(stdout.String(), "")
	if strings.TrimSpace(text) == "" {
		return "", ErrNoText
	}
	var b strings.Builder
	for i, page := range strings.Split(strings.TrimSuffix(text, "\f"), "\f") {
		fmt.Fprintf(&b, "[trang %d]\n%s\n", i+1, page)
	}
	return b.String(), nil
}
