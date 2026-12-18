package artifactview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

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
