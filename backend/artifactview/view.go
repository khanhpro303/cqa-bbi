// Package artifactview turns a file (an agent's artifact, an attachment of a
// message) into what the app's artifact panel shows: one normalized preview
// per kind, so every store that keeps files answers the panel the same way
// and the panel needs one renderer per kind, not per store.
package artifactview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/sandbox"
	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/unicode"
)

// Kinds of preview.
const (
	KindMarkdown = "markdown"
	KindText     = "text"
	KindCode     = "code"
	KindTable    = "table"
	KindHTML     = "html"
	KindImage    = "image"
	// KindPDF and KindDocx: the panel draws the file itself.
	KindPDF  = "pdf"
	KindDocx = "docx"
	// KindBinary: the panel offers the download only.
	KindBinary = "binary"
)

// Bounds of a preview: the panel shows a preview; the download is whole.
const (
	MaxTextBytes = 512 << 10
	MaxRows      = 1000
	MaxColumns   = 60
	MaxSheets    = 10
	maxCellRunes = 2000
	// MaxFileBytes is the largest file with a preview.
	MaxFileBytes = 20 << 20
	// An Office file is a zip: how far it may unpack.
	maxArchiveBytes = 64 << 20
	maxArchiveFiles = 2048
	// maxDocxXML bounds the markup of a Word file, which the browser lays out
	// on the page's own thread.
	maxDocxXML = 3 << 20
	// maxSheetXML bounds the markup of a workbook.
	maxSheetXML = 32 << 20
	// maxTableBytes bounds the text of a workbook's cells: they may share one
	// long string, which the archive holds once and the answer repeats.
	maxTableBytes = 16 << 20
	// maxSheetTime ends the count of a workbook's rows.
	maxSheetTime = 3 * time.Second
	// previewTimeout and maxAnswerBytes bound a preview in the sandbox.
	previewTimeout = 10 * time.Second
	maxAnswerBytes = 32 << 20
	// work names a preview in the sandbox.
	work = "preview-file"
)

// previews bounds the files PreviewFile parses at once: a person hovers over
// many, and each takes a child process.
var previews = make(chan struct{}, 2)

// Table is a sheet (xlsx) or the table of a csv.
type Table struct {
	Name    string     `json:"name,omitempty"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	// TotalRows counts the data rows, those the preview cut included.
	TotalRows int `json:"total_rows"`
}

// View is a preview of an artifact.
type View struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	// Language names a code view's syntax (json).
	Language string `json:"language,omitempty"`
	// Text is the content of markdown, text, code and html views.
	Text   string  `json:"text,omitempty"`
	Tables []Table `json:"tables,omitempty"`
	// Truncated: the preview leaves part of the file out.
	Truncated bool `json:"truncated,omitempty"`
	// TooLarge: the file is over MaxFileBytes, so it is a download only.
	TooLarge bool `json:"too_large,omitempty"`
}

const (
	xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

// KindOf names the preview kind of a file from its content type, or its
// extension when the type is generic.
func KindOf(name, contentType string) string {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		media = ""
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case media == "text/markdown" || ext == ".md" || ext == ".markdown":
		return KindMarkdown
	case media == "text/csv" || ext == ".csv":
		return KindTable
	case media == xlsxType || ext == ".xlsx":
		return KindTable
	case media == docxType || ext == ".docx":
		return KindDocx
	case media == "application/pdf" || ext == ".pdf":
		return KindPDF
	case media == "text/html" || ext == ".html" || ext == ".htm":
		return KindHTML
	case media == "application/json" || ext == ".json":
		return KindCode
	case strings.HasPrefix(media, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp":
		return KindImage
	case strings.HasPrefix(media, "text/") || ext == ".txt" || ext == ".log":
		return KindText
	default:
		return KindBinary
	}
}

// file is what a preview in the sandbox is told of its data.
type file struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
}

func init() {
	sandbox.Register(work, func(head, data []byte) (any, error) {
		var f file
		if err := json.Unmarshal(head, &f); err != nil {
			return nil, err
		}
		return Preview(f.Name, f.ContentType, data), nil
	})
}

// PreviewFile previews a file of size bytes, reading it only when its preview
// needs the content. It waits its turn until ctx ends. The file may come from
// anyone, so it is parsed in the sandbox; one too heavy for it is a download
// only.
func PreviewFile(ctx context.Context, name, contentType string, size int64, r io.Reader) (View, error) {
	v := View{Kind: KindOf(name, contentType), Name: name, ContentType: contentType, Size: int(size)}
	switch {
	case v.Kind == KindBinary:
		return v, nil
	case size > MaxFileBytes:
		v.Kind, v.TooLarge = KindBinary, true
		return v, nil
	case v.Kind == KindPDF || v.Kind == KindImage:
		return v, nil
	}
	select {
	case previews <- struct{}{}:
		defer func() { <-previews }()
	case <-ctx.Done():
		return View{}, ctx.Err()
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes))
	if err != nil {
		return View{}, err
	}
	var out View
	err = sandbox.Run(ctx, work, sandbox.Bounds{Timeout: previewTimeout, Answer: maxAnswerBytes}, file{name, contentType}, data, &out)
	if errors.Is(err, sandbox.ErrEnded) {
		v.Kind = KindBinary
		return v, nil
	}
	return out, err
}

// Preview reads data as the panel shows it. A file that does not parse as
// its kind falls back to text when it is text, else to a download.
func Preview(name, contentType string, data []byte) View {
	v := View{Kind: KindOf(name, contentType), Name: name, ContentType: contentType, Size: len(data)}
	switch v.Kind {
	case KindTable:
		var err error
		if strings.EqualFold(path.Ext(name), ".xlsx") || strings.HasPrefix(contentType, xlsxType) {
			v.Tables, v.Truncated, err = sheets(data)
		} else {
			v.Tables, v.Truncated, err = csvTable(data)
		}
		if err != nil {
			v.Tables = nil
			v.Kind = KindText
			if !utf8.Valid(data) && !strings.HasPrefix(contentType, "text/") {
				v.Kind = KindBinary
				return v
			}
			v.Text, v.Truncated = text(data)
		}
	case KindCode:
		v.Language = "json"
		v.Text, v.Truncated = text(data)
		if !v.Truncated {
			var pretty bytes.Buffer
			if json.Indent(&pretty, bytes.TrimPrefix(data, []byte("\uFEFF")), "", "  ") == nil {
				v.Text, v.Truncated = text(pretty.Bytes())
			}
		}
	case KindMarkdown, KindText, KindHTML:
		v.Text, v.Truncated = text(data)
	case KindDocx:
		if checkArchive(data, maxDocxXML) != nil {
			v.Kind = KindBinary
		}
	}
	return v
}

// checkArchive refuses an Office file that is no zip or unpacks beyond the
// preview's bounds, maxXML of it markup. It unpacks every entry, because the
// sizes a zip declares may be false and other readers do not check them.
func checkArchive(data []byte, maxXML int64) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	if len(zr.File) > maxArchiveFiles {
		return errors.New("artifactview: too many files in the archive")
	}
	left := int64(maxArchiveBytes)
	for _, f := range zr.File {
		size, xml, err := unpackedSize(f, left)
		if err != nil {
			return err
		}
		left -= size
		if xml {
			maxXML -= size
		}
		if left < 0 || maxXML < 0 {
			return errors.New("artifactview: the archive unpacks too large")
		}
	}
	return nil
}

// unpackedSize reads an entry, to just past limit, for its true size and
// whether it is markup: by its content, since any part may have any name.
func unpackedSize(f *zip.File, limit int64) (size int64, xml bool, err error) {
	r, err := f.Open()
	if err != nil {
		return 0, false, err
	}
	defer r.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(r, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, false, err
	}
	start := bytes.TrimSpace(bytes.TrimPrefix(head[:n], []byte("\uFEFF")))
	rest, err := io.Copy(io.Discard, io.LimitReader(r, max(limit-int64(n)+1, 0)))
	return int64(n) + rest, len(start) == 0 || start[0] == '<', err
}

// decode is data without a BOM, and as UTF-8 when its BOM says UTF-16 (what
// Notepad and Excel call "Unicode").
func decode(data []byte) []byte {
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}) {
		if out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data); err == nil {
			return out
		}
	}
	return bytes.TrimPrefix(data, []byte("\uFEFF"))
}

// text is data as valid UTF-8, without a BOM, cut to MaxTextBytes.
func text(data []byte) (string, bool) {
	data = decode(data)
	cut := len(data) > MaxTextBytes
	if cut {
		data = data[:MaxTextBytes]
	}
	return strings.ToValidUTF8(string(data), "\uFFFD"), cut
}

func cell(s string) string {
	if utf8.RuneCountInString(s) > maxCellRunes {
		return string([]rune(s)[:maxCellRunes-1]) + "…"
	}
	return s
}

// table makes a Table of records: the first is the header.
func table(name string, records [][]string) (Table, bool) {
	t := Table{Name: name, Columns: []string{}, Rows: [][]string{}}
	if len(records) == 0 {
		return t, false
	}
	width := 0
	for _, r := range records {
		width = max(width, len(r))
	}
	cut := width > MaxColumns
	width = min(width, MaxColumns)
	row := func(r []string) []string {
		out := make([]string, width)
		for i := 0; i < width && i < len(r); i++ {
			out[i] = cell(r[i])
		}
		return out
	}
	t.Columns = row(records[0])
	data := records[1:]
	t.TotalRows = len(data)
	if len(data) > MaxRows {
		data, cut = data[:MaxRows], true
	}
	for _, r := range data {
		t.Rows = append(t.Rows, row(r))
	}
	return t, cut
}

func csvTable(data []byte) ([]Table, bool, error) {
	r := csv.NewReader(bytes.NewReader(decode(data)))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var records [][]string
	total := 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
		total++
		if len(records) <= MaxRows { // the header and MaxRows rows
			records = append(records, rec)
		}
	}
	t, cut := table("", records)
	if total > len(records) {
		t.TotalRows, cut = total-1, true
	}
	return []Table{t}, cut, nil
}

func sheets(data []byte) ([]Table, bool, error) {
	if err := checkArchive(data, maxSheetXML); err != nil {
		return nil, false, err
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	names := f.GetSheetList()
	cut := len(names) > MaxSheets
	if cut {
		names = names[:MaxSheets]
	}
	out := make([]Table, 0, len(names))
	left := maxTableBytes
	deadline := time.Now().Add(maxSheetTime)
	for _, name := range names {
		if time.Now().After(deadline) {
			cut = true
			break
		}
		rows, err := f.Rows(name)
		if err != nil {
			return nil, false, err
		}
		var records [][]string
		total := 0
		for rows.Next() {
			if time.Now().After(deadline) {
				cut = true
				break
			}
			total++
			if len(records) > MaxRows || left < 0 { // the header and MaxRows rows
				continue
			}
			cols, err := rows.Columns()
			if err != nil {
				rows.Close()
				return nil, false, err
			}
			// One column past the cut tells table that there were more.
			record := slices.Clone(cols[:min(len(cols), MaxColumns+1)])
			for i, c := range record {
				record[i] = cell(c)
				left -= len(record[i])
			}
			records = append(records, record)
		}
		rows.Close()
		t, more := table(name, records)
		if total > len(records) {
			t.TotalRows = total - 1
			more = true
		}
		cut = cut || more
		out = append(out, t)
	}
	return out, cut, nil
}
