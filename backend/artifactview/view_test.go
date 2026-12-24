package artifactview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/sandbox"
	"github.com/xuri/excelize/v2"
)

// PreviewFile works in children of this test binary.
func TestMain(m *testing.M) {
	sandbox.Serve()
	os.Exit(m.Run())
}

func TestKindOf(t *testing.T) {
	for _, c := range []struct{ name, typ, want string }{
		{"a.md", "text/markdown; charset=utf-8", KindMarkdown},
		{"a.bin", "text/markdown", KindMarkdown},
		{"a.csv", "text/csv; charset=utf-8", KindTable},
		{"a.xlsx", xlsxType, KindTable},
		{"a.html", "text/html; charset=utf-8", KindHTML},
		{"a.json", "application/octet-stream", KindCode},
		{"a.png", "image/png", KindImage},
		{"a.txt", "text/plain; charset=utf-8", KindText},
		{"a.zip", "application/zip", KindBinary},
		{"YCSC101339.PDF", "", KindPDF},
		{"a.docx", "", KindDocx},
		{"a", docxType, KindDocx},
		{"a.doc", "application/msword", KindBinary},
		{"a", "", KindBinary},
	} {
		if got := KindOf(c.name, c.typ); got != c.want {
			t.Errorf("KindOf(%q, %q) = %s, want %s", c.name, c.typ, got, c.want)
		}
	}
}

func TestPreviewCSVDropsTheBOMAndPadsRows(t *testing.T) {
	v := Preview("cong-no.csv", "text/csv; charset=utf-8", []byte("\uFEFFKhách,Nợ\nA,1000\nB\n"))
	if v.Kind != KindTable || len(v.Tables) != 1 || v.Truncated {
		t.Fatalf("view = %+v", v)
	}
	tb := v.Tables[0]
	if strings.Join(tb.Columns, "|") != "Khách|Nợ" || tb.TotalRows != 2 || strings.Join(tb.Rows[1], "|") != "B|" {
		t.Fatalf("table = %+v", tb)
	}
}

func TestPreviewCSVCutsLongTables(t *testing.T) {
	var b strings.Builder
	b.WriteString("n\n")
	for i := range MaxRows + 5 {
		fmt.Fprintf(&b, "%d\n", i)
	}
	v := Preview("dai.csv", "text/csv", []byte(b.String()))
	if !v.Truncated || len(v.Tables[0].Rows) != MaxRows || v.Tables[0].TotalRows != MaxRows+5 {
		t.Fatalf("rows = %d, total = %d, truncated = %t", len(v.Tables[0].Rows), v.Tables[0].TotalRows, v.Truncated)
	}
}

func TestPreviewXLSXReadsEverySheet(t *testing.T) {
	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]any{"Khách", "Nợ"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]any{"A", 1000})
	_, _ = f.NewSheet("Tổng")
	_ = f.SetSheetRow("Tổng", "A1", &[]any{"Tổng"})
	_ = f.SetSheetRow("Tổng", "A2", &[]any{1000})
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	v := Preview("doi-soat.xlsx", xlsxType, buf.Bytes())
	if v.Kind != KindTable || len(v.Tables) != 2 || v.Tables[0].Name != "Sheet1" || v.Tables[1].Name != "Tổng" {
		t.Fatalf("view = %+v", v)
	}
	if strings.Join(v.Tables[0].Rows[0], "|") != "A|1000" || v.Tables[0].TotalRows != 1 {
		t.Fatalf("sheet = %+v", v.Tables[0])
	}
}

func TestPreviewFallsBackWhenATableDoesNotParse(t *testing.T) {
	if v := Preview("hong.xlsx", xlsxType, []byte{0x50, 0x4b, 0xff, 0x00}); v.Kind != KindBinary || len(v.Tables) != 0 {
		t.Fatalf("broken xlsx = %+v", v)
	}
	if v := Preview("x.csv", "text/csv", []byte("a,\"b\nc")); v.Kind != KindTable && v.Kind != KindText {
		t.Fatalf("odd csv = %+v", v)
	}
}

func TestPreviewTextKinds(t *testing.T) {
	if v := Preview("bao-cao.md", "text/markdown", []byte("# Báo cáo\n- a")); v.Kind != KindMarkdown || v.Text != "# Báo cáo\n- a" {
		t.Fatalf("markdown = %+v", v)
	}
	if v := Preview("x.html", "text/html", []byte("<h1>x</h1>")); v.Kind != KindHTML || v.Text != "<h1>x</h1>" {
		t.Fatalf("html = %+v", v)
	}
	if v := Preview("x.json", "application/json", []byte(`{"a":1}`)); v.Kind != KindCode || v.Language != "json" || v.Text != "{\n  \"a\": 1\n}" {
		t.Fatalf("json = %+v", v)
	}
	if v := Preview("x.png", "image/png", []byte{1, 2}); v.Kind != KindImage || v.Text != "" || v.Size != 2 {
		t.Fatalf("image = %+v", v)
	}
	long := Preview("x.txt", "text/plain", []byte(strings.Repeat("a", MaxTextBytes+1)))
	if !long.Truncated || len(long.Text) != MaxTextBytes {
		t.Fatalf("long text kept %d bytes, truncated %t", len(long.Text), long.Truncated)
	}
	if v := Preview("x.txt", "text/plain", []byte{'a', 0xff}); v.Text != "a\uFFFD" {
		t.Fatalf("invalid utf-8 = %q", v.Text)
	}
}

func zipOf(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPreviewOfficeFilesStayWithinTheirBounds(t *testing.T) {
	if v := Preview("hop-dong.docx", "", zipOf(t, map[string][]byte{"word/document.xml": []byte("<w/>")})); v.Kind != KindDocx {
		t.Fatalf("docx = %+v", v)
	}
	if v := Preview("hong.docx", "", []byte("not a zip")); v.Kind != KindBinary {
		t.Fatalf("broken docx = %+v", v)
	}
	bomb := zipOf(t, map[string][]byte{"word/document.xml": make([]byte, maxArchiveBytes+1)})
	for _, name := range []string{"bomb.docx", "bomb.xlsx"} {
		if v := Preview(name, "", bomb); v.Kind != KindBinary {
			t.Fatalf("%s = %+v", name, v)
		}
	}
}

func TestPreviewReadsUTF16Text(t *testing.T) {
	var data bytes.Buffer
	_ = binary.Write(&data, binary.LittleEndian, append([]uint16{0xFEFF}, utf16.Encode([]rune("Khách trả hàng"))...))
	if v := Preview("ghi-chu.txt", "", data.Bytes()); v.Text != "Khách trả hàng" {
		t.Fatalf("text = %q", v.Text)
	}
}

type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the file was read")
	return 0, errors.New("read")
}

func TestPreviewFileReadsOnlyWhatAPreviewNeeds(t *testing.T) {
	for _, c := range []struct {
		name  string
		size  int64
		kind  string
		large bool
	}{
		{"a.pdf", 10, KindPDF, false},
		{"a.png", 10, KindImage, false},
		{"a.zip", MaxFileBytes + 1, KindBinary, false},
		{"a.pdf", MaxFileBytes + 1, KindBinary, true},
		{"a.txt", MaxFileBytes + 1, KindBinary, true},
	} {
		v, err := PreviewFile(t.Context(), c.name, "", c.size, unread{t})
		if err != nil || v.Kind != c.kind || v.TooLarge != c.large || int64(v.Size) != c.size {
			t.Errorf("%s (%d bytes) = %+v, %v", c.name, c.size, v, err)
		}
	}
	if v, err := PreviewFile(t.Context(), "a.txt", "", 3, strings.NewReader("abc")); err != nil || v.Text != "abc" {
		t.Fatalf("text = %+v, %v", v, err)
	}
}

func TestPreviewDocxBoundsItsMarkupWhateverItIsNamed(t *testing.T) {
	markup := append([]byte("<w>"), bytes.Repeat([]byte("a"), maxDocxXML)...)
	for _, name := range []string{"word/document.xml", "word/media/image1.png"} {
		if v := Preview("a.docx", "", zipOf(t, map[string][]byte{name: markup})); v.Kind != KindBinary {
			t.Errorf("markup in %s = %s", name, v.Kind)
		}
	}
	picture := append([]byte{0x89, 'P', 'N', 'G'}, make([]byte, maxDocxXML)...)
	if v := Preview("a.docx", "", zipOf(t, map[string][]byte{"word/document.xml": []byte("<w/>"), "word/media/image1.png": picture})); v.Kind != KindDocx {
		t.Errorf("a large picture = %s", v.Kind)
	}
}

func TestPreviewRefusesAnArchiveWithFalseSizes(t *testing.T) {
	data := zipOf(t, map[string][]byte{"word/document.xml": append([]byte("<w>"), make([]byte, 1<<20)...)})
	// The central directory entry declares 10 bytes.
	entry := bytes.LastIndex(data, []byte("PK\x01\x02"))
	binary.LittleEndian.PutUint32(data[entry+24:], 10)
	if v := Preview("a.docx", "", data); v.Kind != KindBinary {
		t.Fatalf("view = %+v", v)
	}
}

// A workbook keeps a text once however many cells show it: a small file whose
// table is far larger than the file.
func TestPreviewXLSXBoundsTheTextItRepeats(t *testing.T) {
	f := excelize.NewFile()
	row := make([]any, MaxColumns)
	for i := range row {
		row[i] = strings.Repeat("a", maxCellRunes)
	}
	const rows = 300
	for n := 1; n <= rows; n++ {
		_ = f.SetSheetRow("Sheet1", fmt.Sprintf("A%d", n), &row)
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	v := Preview("lap.xlsx", "", buf.Bytes())
	if v.Kind != KindTable || !v.Truncated || v.Tables[0].TotalRows != rows-1 {
		t.Fatalf("kind %s, truncated %v", v.Kind, v.Truncated)
	}
	size := 0
	for _, r := range v.Tables[0].Rows {
		for _, c := range r {
			size += len(c)
		}
	}
	if size < maxTableBytes/2 || size > maxTableBytes+MaxColumns*maxCellRunes {
		t.Fatalf("a file of %d bytes shows %d bytes of text", buf.Len(), size)
	}
}

func TestPreviewXLSXKeepsWideRowsWithinTheColumnCut(t *testing.T) {
	f := excelize.NewFile()
	row := make([]any, MaxColumns+40)
	for i := range row {
		row[i] = i
	}
	_ = f.SetSheetRow("Sheet1", "A1", &row)
	_ = f.SetSheetRow("Sheet1", "A2", &row)
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	v := Preview("rong.xlsx", "", buf.Bytes())
	if v.Kind != KindTable || !v.Truncated || len(v.Tables[0].Columns) != MaxColumns || len(v.Tables[0].Rows[0]) != MaxColumns {
		t.Fatalf("view = %+v", v)
	}
}

// A few kilobytes that would take gigabytes are a download, and the next file
// is shown as ever.
func TestPreviewFileEndsHostileFiles(t *testing.T) {
	nested := strings.Repeat("[", 9000) + strings.TrimSuffix(strings.Repeat("1,", 60000), ",") + strings.Repeat("]", 9000)
	f := excelize.NewFile()
	row := make([]any, 16384)
	for i := range row {
		row[i] = strings.Repeat("a", 32767)
	}
	if err := f.SetSheetRow("Sheet1", "A1", &row); err != nil {
		t.Fatal(err)
	}
	wide, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"a.json": []byte(nested), "a.xlsx": wide.Bytes()} {
		if v, err := PreviewFile(t.Context(), name, "", int64(len(data)), bytes.NewReader(data)); err != nil || v.Kind != KindBinary || v.Size != len(data) {
			t.Errorf("%s of %d bytes = %s, %v", name, len(data), v.Kind, err)
		}
	}
	v, err := PreviewFile(t.Context(), "a.csv", "", 8, strings.NewReader("A,B\n1,2\n"))
	if err != nil || v.Kind != KindTable || v.Tables[0].Rows[0][1] != "2" {
		t.Errorf("the next file = %+v, %v", v, err)
	}
}

func TestPreviewFileGivesUpItsTurnWithTheRequest(t *testing.T) {
	for range cap(previews) {
		previews <- struct{}{}
	}
	defer func() {
		for range cap(previews) {
			<-previews
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := PreviewFile(ctx, "a.txt", "", 1, unread{t}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
