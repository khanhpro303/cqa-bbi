package fileread

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/sandbox"
	"github.com/xuri/excelize/v2"
	"golang.org/x/text/unicode/norm"
)

// A read runs in a child of this test binary.
func TestMain(m *testing.M) {
	sandbox.Serve()
	os.Exit(m.Run())
}

func read(t *testing.T, name string, data []byte, q Query) Page {
	t.Helper()
	p, err := Read(t.Context(), name, data, q)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return p
}

func workbook(t *testing.T, fill func(f *excelize.File)) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	fill(f)
	var b bytes.Buffer
	if err := f.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func needPDF(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext (poppler-utils) is not installed")
	}
}

// One day and one amount read the same however their cells are formatted.
func TestCellsLeaveNothingToGuess(t *testing.T) {
	day := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	cells := []struct {
		format string
		value  any
		want   string
	}{
		{"d/m/yyyy", day, "2026-03-04"},
		{"m/d/yyyy", day, "2026-03-04"},
		{"dd-mm-yy", day, "2026-03-04"},
		{"dd/mm/yyyy hh:mm", day.Add(8*time.Hour + 30*time.Minute), "2026-03-04 08:30"},
		{"hh:mm", 0.5, "12:00"},
		{"#,##0", 1500, "1500"},
		{"#,##0", 1234567.6, "1234567.6"},
		{`#,##0 "đ"`, -1500000, "-1500000"},
		{"0%", 0.125, "12.5%"},
		{"0.00", 1, "1"},
		{"0.00", 12.5, "12.5"},
		{"0000000000", 901234567, "0901234567"},
		{";;;", 42, "42"},
		{`[=1]"Nam";[=2]"Nữ"`, 1, "Nam"},
		{"General", 8936012345678, "8936012345678"},
		{"General", "0901234567", "0901234567"},
	}
	data := workbook(t, func(f *excelize.File) {
		for i, c := range cells {
			style, err := f.NewStyle(&excelize.Style{CustomNumFmt: &c.format})
			if err != nil {
				t.Fatal(err)
			}
			at := fmt.Sprintf("A%d", i+1)
			_ = f.SetCellValue("Sheet1", at, c.value)
			_ = f.SetCellStyle("Sheet1", at, at, style)
		}
		_ = f.SetCellValue("Sheet1", fmt.Sprintf("A%d", len(cells)+1), true)
	})
	p := read(t, "a.xlsx", data, Query{})
	if len(p.Rows) != len(cells)+1 {
		t.Fatalf("rows = %q", p.Rows)
	}
	for i, c := range cells {
		if got := p.Rows[i][1]; got != c.want {
			t.Errorf("%v as %s = %q, want %q", c.value, c.format, got, c.want)
		}
	}
	if got := p.Rows[len(cells)][1]; got != "TRUE" {
		t.Errorf("a true cell = %q", got)
	}
}

// Pages follow each other to the end, each row once, whatever they hold.
func TestPagesCoverTheSheet(t *testing.T) {
	const rows = 1200
	data := workbook(t, func(f *excelize.File) {
		_ = f.SetSheetRow("Sheet1", "A1", &[]any{"BẢNG KÊ"})
		_ = f.SetSheetRow("Sheet1", "A4", &[]any{"Mã", "Khách", "Tiền"})
		for i := range rows {
			_ = f.SetSheetRow("Sheet1", fmt.Sprintf("A%d", i+5), &[]any{fmt.Sprintf("DH%04d", i), "Nguyễn Văn Bưởi", i * 1000})
		}
		// A row wider than a page.
		_ = f.SetSheetRow("Sheet1", fmt.Sprintf("A%d", rows+5), &[]any{strings.Repeat("a", 30000), strings.Repeat("b", 30000)})
		_, _ = f.NewSheet("Tổng")
		_ = f.SetSheetRow("Tổng", "A1", &[]any{"Tổng", 9})
	})
	q, seen, pages := Query{}, 0, 0
	for {
		p := read(t, "a.xlsx", data, q)
		pages++
		if p.Total != rows+3 || p.Matched != nil || !slices.Equal(p.Sheets, []string{"Sheet1", "Tổng"}) {
			t.Fatalf("page %d: total %d, matched %v, sheets %v", pages, p.Total, p.Matched, p.Sheets)
		}
		if top := q.From == 0; top != (p.Head == nil) || !top && p.Head[1][1] != "Mã" {
			t.Fatalf("page %d from %d: head %q", pages, q.From, p.Head)
		}
		seen += len(p.Rows)
		if p.Next == 0 {
			break
		}
		if p.Next <= q.From || pages > 50 {
			t.Fatalf("page %d starts at %d, the next at %d", pages, q.From, p.Next)
		}
		q.From = p.Next
	}
	if seen != rows+3 || pages < 3 {
		t.Fatalf("read %d rows in %d pages", seen, pages)
	}

	p := read(t, "a.xlsx", data, Query{Find: "dh1199"})
	if len(p.Rows) != 1 || p.Rows[0][0] != "1204" || p.Rows[0][3] != "1199000" || *p.Matched != 1 || p.Head[1][1] != "Mã" {
		t.Errorf("found %q, matched %v, head %q", p.Rows, p.Matched, p.Head)
	}
	if p = read(t, "a.xlsx", data, Query{Sheet: "tổng"}); len(p.Rows) != 1 || p.Rows[0][2] != "9" || p.Sheet != "Tổng" {
		t.Errorf("sheet Tổng = %+v", p)
	}
	if _, err := Read(t.Context(), "a.xlsx", data, Query{Sheet: "Không có"}); !errors.Is(err, errSheet) || strings.Contains(err.Error(), "Tổng") {
		t.Errorf("an unknown sheet: %v", err)
	}
}

// The runtime cuts a tool's answer at 40,000 characters: a page, as JSON, is
// shorter whatever it is made of, so no row goes missing between two pages.
func TestPagesFitTheAnswer(t *testing.T) {
	for name, line := range map[string]string{
		"short.txt": "1", "tags.txt": strings.Repeat("<", 90), "spaces.txt": "a" + strings.Repeat(" ", 120) + "b",
		"cells.csv": strings.Repeat("1,", 40) + "2", "tags.csv": strings.Repeat("<&>,", 59) + "x",
		"long.csv": strings.Repeat(strings.Repeat("<", 1200)+",", 59) + "x",
	} {
		data, next, want := []byte(strings.Repeat(line+"\n", min(3000, 2<<20/len(line)))), 1, 1
		for page := 0; next > 0 && page < 3; page++ {
			p := read(t, name, data, Query{From: next})
			b, err := json.Marshal(p)
			if n := utf8.RuneCount(b); err != nil || n > 38000 {
				t.Errorf("%s from %d: an answer of %d characters, %v", name, next, n, err)
			}
			for _, row := range p.Rows {
				if row[0] != strconv.Itoa(want) {
					t.Fatalf("%s: row %s where %d was due", name, row[0], want)
				}
				want++
			}
			next = p.Next
		}
	}
}

// A csv is split the way it was meant, also when it breaks the rules.
func TestCSVRows(t *testing.T) {
	for name, c := range map[string]struct {
		data string
		want []string
	}{
		"a stray quote":         {"Mã,Tên,Tiền\nA,\"32\" màn hình,1500\nB,\"Quần, áo\",2500\n", []string{"1|Mã|Tên|Tiền", "2|A|\"32\" màn hình|1500", "3|B|Quần, áo|2500"}},
		"a quote never closed":  {"Mã,Tên\nA,\"Áo\nB,Quần\n", []string{"1|Mã|Tên", "2|A|\"Áo", "3|B|Quần"}},
		"a cell of two lines":   {"Mã,Tên\nA,\"Áo\nđỏ\"\nB,Quần\n", []string{"1|Mã|Tên", "2|A|Áo\nđỏ", "3|B|Quần"}},
		"decimal commas":        {"DH1;1,5\nDH2;2,5\n", []string{"1|DH1|1,5", "2|DH2|2,5"}},
		"semicolons in a cell":  {"Mã,Tên,Màu; Size,Giá\nA1,Áo,Đỏ; M,150000\n", []string{"1|Mã|Tên|Màu; Size|Giá", "2|A1|Áo|Đỏ; M|150000"}},
		"no header":             {"1,50;2,50\n3,25;4,75\n", []string{"1|1,50|2,50", "2|3,25|4,75"}},
		"lines of an old Mac":   {"Mã;Tiền\rDH1;5\rDH2;6", []string{"1|Mã|Tiền", "2|DH1|5", "3|DH2|6"}},
		"commas, and a comment": {"Mã,Ghi chú\nA,một; hai\nB,ba\n", []string{"1|Mã|Ghi chú", "2|A|một; hai", "3|B|ba"}},
	} {
		var got []string
		for _, row := range read(t, "a.csv", []byte(c.data), Query{}).Rows {
			got = append(got, strings.Join(row, "|"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s = %q, want %q", name, got, c.want)
		}
	}
}

// What a read leaves out, it says; and it looks for text in all of the file.
func TestNothingIsLeftOutInSilence(t *testing.T) {
	data := workbook(t, func(f *excelize.File) {
		wide := make([]any, 231)
		for i := range wide {
			wide[i] = fmt.Sprintf("C%d", i+1)
		}
		wide[230] = "Tổng  công" // a non-breaking space
		_ = f.SetSheetRow("Sheet1", "A1", &wide)
		_ = f.SetSheetName("Sheet1", "Tháng 1 ")
		_, _ = f.NewSheet("Tháng 1")
		_ = f.SetCellValue("Tháng 1", "A1", "đúng sheet")
		_, _ = f.NewSheet("Hiện")
		f.SetActiveSheet(2)
		_ = f.SetSheetVisible("Tháng 1 ", false)
	})
	p := read(t, "a.xlsx", data, Query{Sheet: "tháng 1 ", Find: "tổng công"})
	if p.Matched == nil || *p.Matched != 1 || len(p.Rows) != 1 || p.Rows[0][len(p.Rows[0])-1] != "… còn 31 cột" {
		t.Errorf("a wide row = %+v", p)
	}
	if p = read(t, "a.xlsx", data, Query{Sheet: "Tháng 1"}); len(p.Rows) != 1 || p.Rows[0][1] != "đúng sheet" {
		t.Errorf("the sheet named exactly so = %+v", p)
	}
	if p = read(t, "a.xlsx", data, Query{}); p.Sheet != "Tháng 1" {
		t.Errorf("the first sheet people see = %q", p.Sheet)
	}
	table := "<table>\n<tr>\n  <td>DH1</td>\n  <td></td>\n  <td>500</td>\n</tr>\n</table>"
	if p = read(t, "a.html", []byte(table), Query{}); len(p.Rows) != 1 || p.Rows[0][1] != "DH1 | | 500" {
		t.Errorf("a table row = %q", p.Rows)
	}
}

// A program that writes formulas saves no results: their cells are no zeros.
func TestFormulasWithoutResults(t *testing.T) {
	for cell, want := range map[string]bool{
		`<c r="B4"><f>SUM(B2:B3)</f></c>`:                    true,
		`<c r="B4"><f>SUM(B2:B3)</f><v></v></c>`:             true,
		`<c r="B4" s="1"><f>SUM(B2:B3)</f><v /></c>`:         true,
		`<c r="B4"><f>SUM(B2:B3)</f><v>300</v></c>`:          false,
		`<c r="B4" t="str"><f>IF(A1="","",1)</f><v></v></c>`: false,
		`<c r="B4" t="str"><f>SUM(B2:B3)</f></c>`:            true,
		`<c r="B4"><v></v></c>`:                              false,
	} {
		if got := uncalculated([]byte(`<row><c r="A4" t="str"><f>A1</f><v>x</v></c>` + cell + `</row>`)); got != want {
			t.Errorf("%s = %v", cell, got)
		}
	}
	data := workbook(t, func(f *excelize.File) {
		_ = f.SetSheetRow("Sheet1", "A1", &[]any{100, 200})
		_ = f.SetCellFormula("Sheet1", "C1", "SUM(A1:B1)")
	})
	if p := read(t, "a.xlsx", data, Query{}); !p.Uncalculated {
		t.Errorf("a sum that was never worked out = %+v", p)
	}
}

func docx(t *testing.T, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`))
	if err = errors.Join(err, z.Close()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The amount of a total stays under the column it is the total of.
func TestDocxMergedCellsKeepTheColumns(t *testing.T) {
	cell := func(props, text string) string {
		return `<w:tc><w:tcPr>` + props + `</w:tcPr><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:tc>`
	}
	row := func(cells ...string) string { return `<w:tr>` + strings.Join(cells, "") + `</w:tr>` }
	data := docx(t, `<w:tbl>`+
		row(cell("", "Mục"), cell("", "Nợ"), cell("", "Có"))+
		row(cell(`<w:tcW w:w="1"/><w:gridSpan w:val="2"/>`, "Tổng"), cell("", "1500"))+
		row(cell(`<w:gridSpan w:val="3"/>`, "Ghi chú"))+`</w:tbl>`)
	var got []string
	for _, r := range read(t, "a.docx", data, Query{}).Rows {
		got = append(got, r[1])
	}
	if want := []string{"Mục | Nợ | Có", "Tổng | | 1500", "Ghi chú | |"}; !slices.Equal(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

func TestTextFiles(t *testing.T) {
	utf16 := []byte{0xFF, 0xFE}
	for _, r := range "Mã;Tiền\nDH1;1500,5\n" {
		utf16 = append(utf16, byte(r), byte(r>>8))
	}
	for name, data := range map[string][]byte{
		"utf16.csv":     utf16,
		"semicolon.csv": []byte("\uFEFFMã;Tiền\nDH1;1500,5\n"),
		"tab.csv":       []byte("Mã\tTiền\nDH1\t1500,5\n"),
	} {
		p := read(t, name, data, Query{})
		if len(p.Rows) != 2 || !slices.Equal(p.Rows[0], []string{"1", "Mã", "Tiền"}) || !slices.Equal(p.Rows[1], []string{"2", "DH1", "1500,5"}) {
			t.Errorf("%s = %q", name, p.Rows)
		}
	}
	if p := read(t, "comma.csv", []byte("a,\"b, c\"\n1,\"2,5\"\n"), Query{}); p.Rows[1][2] != "2,5" {
		t.Errorf("a quoted comma: %q", p.Rows)
	}
	// The same words, written with separate marks.
	text := norm.NFD.String("Dòng một\n\nCông nợ của Nguyễn Văn Bưởi\n")
	if p := read(t, "a.txt", []byte(text), Query{Find: "NGUYỄN văn bưởi"}); len(p.Rows) != 1 || p.Rows[0][0] != "3" {
		t.Errorf("found %q", p.Rows)
	}
	// One long line is several, none of it lost.
	long := strings.Repeat("ắ", 50000)
	q, got := Query{}, ""
	for {
		p := read(t, "long.md", []byte(long), q)
		for _, row := range p.Rows {
			got += row[1]
		}
		if p.Next == 0 {
			break
		}
		q.From = p.Next
	}
	if got != long {
		t.Errorf("read %d of %d bytes of a long line", len(got), len(long))
	}
}

func TestRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want *Refusal
	}{
		"a.exe":      {[]byte("MZ"), ErrType},
		"a.txt":      {[]byte("  \n"), ErrNoText},
		"latin.csv":  {[]byte("M\xe3,Ti\xean\n"), ErrEncoding},
		"binary.txt": {[]byte("a\x00b"), ErrEncoding},
		"a.xlsx":     {[]byte("not a workbook"), ErrBroken},
		"old.xlsx":   {[]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1}, ErrLocked},
		"a.docx":     {[]byte("PK"), ErrBroken},
		"photo.docx": {docx(t, `<w:p><w:r><w:drawing/></w:r></w:p>`), ErrNoText},
	} {
		if _, err := Read(t.Context(), name, c.data, Query{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A small workbook that unpacks to gigabytes ends its own read only.
func TestABombEndsItsOwnRead(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	part := func(name, content string) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	const main = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	part("[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`)
	part("_rels/.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`)
	part("xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns="`+main+`" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	part("xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`)
	part("xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet xmlns="`+main+`"><sheetData><row r="1"><c r="A1" s="1"><v>1</v></c></row></sheetData></worksheet>`)
	part("xl/styles.xml", `<?xml version="1.0"?><styleSheet xmlns="`+main+`"><cellXfs>`+strings.Repeat("<xf/>", 12<<20)+`</cellXfs></styleSheet>`)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Len() > 1<<20 {
		t.Fatalf("the bomb is %d bytes", b.Len())
	}
	if _, err := Read(t.Context(), "bomb.xlsx", b.Bytes(), Query{}); !errors.Is(err, ErrHeavy) {
		t.Fatalf("a workbook that unpacks to gigabytes: %v", err)
	}
	if p := read(t, "a.txt", []byte("còn đọc được"), Query{}); len(p.Rows) != 1 {
		t.Fatalf("the next read = %+v", p)
	}
}

// makePDF is a one-page PDF that draws ops.
func makePDF(ops string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, body := range []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(ops), ops),
		"<</Type/Font/Subtype/Type1/BaseFont/Courier>>",
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj%s endobj\n", i+1, body)
	}
	at := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, at)
	return b.Bytes()
}

// A statement's debit and credit are told apart by their column alone.
func TestPDFKeepsItsColumns(t *testing.T) {
	needPDF(t)
	var ops strings.Builder
	ops.WriteString("BT /F1 10 Tf ")
	for _, w := range []struct {
		x, y int
		s    string
	}{{50, 800, "Date"}, {200, 800, "Debit"}, {400, 800, "Credit"}, {50, 780, "04/03"}, {400, 780, "1,500,000"}, {50, 760, "05/03"}, {200, 760, "20,000"}} {
		fmt.Fprintf(&ops, "1 0 0 1 %d %d Tm (%s) Tj ", w.x, w.y, w.s)
	}
	ops.WriteString("ET")
	p := read(t, "a.pdf", makePDF(ops.String()), Query{})
	var lines []string
	for _, row := range p.Rows {
		lines = append(lines, row[1])
	}
	if len(lines) != 4 || lines[0] != "[trang 1]" {
		t.Fatalf("lines = %q", lines)
	}
	debit, credit := strings.Index(lines[1], "Debit"), strings.Index(lines[1], "Credit")
	if strings.Index(lines[2], "1,500,000") < credit-2 || strings.Index(lines[3], "20,000") > debit+2 {
		t.Errorf("columns moved: %q", lines)
	}
	if _, err := Read(t.Context(), "scan.pdf", makePDF(""), Query{}); !errors.Is(err, ErrNoText) {
		t.Errorf("a page without text: %v", err)
	}
}

// fakePDF puts a script in the place of pdftotext.
func fakePDF(t *testing.T, script string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "fileread")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := errors.Join(os.Chmod(dir, 0o755), os.WriteFile(filepath.Join(dir, "pdftotext"), []byte("#!/bin/sh\n"+script), 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestPDFSaysWhatItLacks(t *testing.T) {
	fakePDF(t, `cat >/dev/null; printf 'mot\n\f\f'; i=0; while [ $i -lt 499 ]; do printf 'trang\n\f'; i=$((i+1)); done`)
	p := read(t, "a.pdf", []byte("%PDF"), Query{})
	if len(p.Rows) < 3 || p.Rows[2][1] != "[trang 2: không có chữ, có thể là ảnh]" || !p.Partial {
		t.Errorf("a page of a scan in a long file: partial %v, %q", p.Partial, p.Rows[:min(4, len(p.Rows))])
	}
	if p = read(t, "a.pdf", []byte("%PDF"), Query{Find: "không có chuỗi này"}); !p.Partial || len(p.Rows) != 0 {
		t.Errorf("nothing found in the part that was read = %+v", p)
	}
	if p = read(t, "a.pdf", []byte("%PDF"), Query{Find: "[trang 501"}); len(p.Rows) != 0 {
		t.Errorf("a page past the last one read = %q", p.Rows)
	}
}

// Whatever takes over a parser is no one: root's files are not its to read.
func TestReadsRunAsNobody(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can become someone else")
	}
	fakePDF(t, "cat >/dev/null; id -u; id -g; id -G; cat /etc/shadow || echo closed")
	var lines []string
	for _, row := range read(t, "a.pdf", []byte("%PDF"), Query{}).Rows {
		lines = append(lines, row[1])
	}
	if want := []string{"[trang 1]", "65534", "65534", "65534", "closed"}; !slices.Equal(lines, want) {
		t.Errorf("a child is %q, want %q", lines, want)
	}
}

// Each of these ends, or never ends, a Go program that opens it.
func TestHostilePDFs(t *testing.T) {
	needPDF(t)
	pad := strings.Repeat(" ", 100)
	for name, data := range map[string]string{
		"an object stream inside itself": "%PDF-1.5\n3 0 obj\n<</Type/XRef/Size 4/W[1 4 1]/Root 1 0 R/Length 24>>\nstream\n" +
			"\x00\x00\x00\x00\x00\x00\x02\x00\x00\x00\x02\x00\x02\x00\x00\x00\x02\x00\x01\x00\x00\x00\x09\x00\nendstream\nendobj\n" + pad + "\nstartxref\n9\n%%EOF\n",
		"two billion objects":   "%PDF-1.5\n3 0 obj\n<</Type/XRef/Size 2000000000/W[1 4 1]/Index[0 1]/Root 1 0 R/Length 6>>\nstream\nabcdef\nendstream\nendobj\n" + pad + "\nstartxref\n9\n%%EOF\n",
		"a table before itself": "%PDF-1.4\nxref\n0 1\n0000000000 65535 f \ntrailer\n<</Size 1/Root 1 0 R/Prev 9>>\n" + pad + "\nstartxref\n9\n%%EOF\n",
	} {
		at := time.Now()
		if _, err := Read(t.Context(), "a.pdf", []byte(data), Query{}); err == nil || time.Since(at) > readTimeout {
			t.Errorf("%s: %v after %v", name, err, time.Since(at))
		}
	}
}
