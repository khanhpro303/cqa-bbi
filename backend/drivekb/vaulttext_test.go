package drivekb

import (
	"errors"
	"strings"
	"testing"
)

func refusalCode(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	if err != nil {
		return "error: " + err.Error()
	}
	return ""
}

func TestEditTextKeepsEveryOtherByte(t *testing.T) {
	// A decomposed "ế", CRLF, a BOM and no final newline must all survive.
	original := "\ufeff---\r\ntags: [quyen/noi-bo]\r\n---\r\nKe\u0302\u0301t quả A\r\nGiá B"
	got, err := editText(original, []Edit{{Find: "Kết quả A\nGiá B", Replace: "Kết quả A\nGiá C"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := "\ufeff---\r\ntags: [quyen/noi-bo]\r\n---\r\nKết quả A\r\nGiá C"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	got, err = editText(original, []Edit{{Find: "Giá B", Replace: "Giá C"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(original, "Giá B", "Giá C", 1); got != want {
		t.Fatalf("an untouched letter changed: %q", got)
	}
}

func TestEditTextRefuses(t *testing.T) {
	for _, c := range []struct {
		name  string
		edits []Edit
		want  string
	}{
		{"missing", []Edit{{Find: "không có", Replace: "x"}}, "edit_not_found"},
		{"twice", []Edit{{Find: "một", Replace: "x"}}, "edit_not_unique"},
		{"empty", []Edit{{Find: " ", Replace: "x"}}, "edit_empty"},
		{"overlap", []Edit{{Find: "một hai", Replace: "x"}, {Find: "hai ba", Replace: "y"}}, "edits_overlap"},
	} {
		if _, err := editText("một hai ba một", c.edits); refusalCode(err) != c.want {
			t.Errorf("%s: got %q, want %q", c.name, refusalCode(err), c.want)
		}
	}
}

const tableOfContents = "---\ntype: index\n---\n# Mục lục\n\n## Kho\n### 001-Kho A\n- [[Quy trình nhập]] — cách nhập\n- [[Quy trình xuất]] — cách xuất\n\n### 002-Kho B\n- *(Chưa có tài liệu)*\n\n### 003-Bảng\n| Tên | Mô tả |\n|---|---|\n| [[A]] | b |\n\n```\n### 004-Mẫu\n```\n"

func TestAddUnder(t *testing.T) {
	line := "- [[Mới]] — mô tả"
	got, err := addUnder(tableOfContents, "001-kho  a", line, "Mới")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(tableOfContents, "cách xuất\n", "cách xuất\n"+line+"\n", 1); got != want {
		t.Fatalf("got %q", got)
	}
	again, err := addUnder(got, "001-Kho A", "- [[Mới]] — mô tả khác", "Mới")
	if err != nil || again != got {
		t.Fatalf("the same note was added twice: %v %q", err, again)
	}
	got, err = addUnder(tableOfContents, "002-Kho B", line, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(tableOfContents, "- *(Chưa có tài liệu)*", line, 1); got != want {
		t.Fatalf("the placeholder stayed: %q", got)
	}
	for heading, want := range map[string]string{
		"009-Không có": "heading_not_found", "003-Bảng": "section_is_a_table", "004-Mẫu": "heading_not_found",
	} {
		if _, err := addUnder(tableOfContents, heading, line, ""); refusalCode(err) != want {
			t.Errorf("%s: got %q, want %q", heading, refusalCode(err), want)
		}
	}
	if _, err := addUnder("## A\n## a\n", "A", line, ""); refusalCode(err) != "heading_not_unique" {
		t.Errorf("two headings of one name: %v", err)
	}
	if got, err := addUnder("## A", "A", line, ""); err != nil || got != "## A\n"+line {
		t.Errorf("a heading without a list: %q %v", got, err)
	}
	if got, err := addUnder("## A\r\n- [[B]]\r\n  thêm\r\n\r\n## C\r\n", "A", line, ""); err != nil || got != "## A\r\n- [[B]]\r\n  thêm\r\n"+line+"\r\n\r\n## C\r\n" {
		t.Errorf("CRLF and an indented line: %q %v", got, err)
	}
}

func TestAddLog(t *testing.T) {
	const line = "- 2026-01-03: [CQA] thêm — [[Mới]]"
	head := "---\ntype: log\n---\n> [!note]\n> `- 2026-01-03: mẫu`\n\n"
	for _, c := range []struct{ name, text, want string }{
		{"new day at the end", head + "## 2026-01-01\n- a\n\n## 2026-01-02\n- b\n", head + "## 2026-01-01\n- a\n\n## 2026-01-02\n- b\n\n## 2026-01-03\n" + line + "\n"},
		{"same day", head + "## 2026-01-02\n- b\n\n## 2026-01-03\n- c\n", head + "## 2026-01-02\n- b\n\n## 2026-01-03\n- c\n" + line + "\n"},
		{"newest first", head + "## 2026-01-02\n- b\n\n## 2026-01-01\n- a\n", head + "## 2026-01-03\n" + line + "\n\n## 2026-01-02\n- b\n\n## 2026-01-01\n- a\n"},
		{"no day yet", head, strings.TrimRight(head, "\n") + "\n\n## 2026-01-03\n" + line + "\n"},
		{"already there", head + "## 2026-01-03\n" + line + "\n", head + "## 2026-01-03\n" + line + "\n"},
	} {
		if got := addLog(c.text, "2026-01-03", line); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestTouchUpdated(t *testing.T) {
	if got := touchUpdated("---\r\nupdated: 2025-01-01\r\n---\r\nupdated: giữ\r\n", "2026-01-03"); got != "---\r\nupdated: 2026-01-03\r\n---\r\nupdated: giữ\r\n" {
		t.Errorf("got %q", got)
	}
	if got := touchUpdated("updated: giữ\n", "2026-01-03"); got != "updated: giữ\n" {
		t.Errorf("a note without front matter changed: %q", got)
	}
}

func TestLinesForHidesWhatTheReaderMayNotKnow(t *testing.T) {
	text := "---\ntype: index\n---\n## A\n- [[Mở]] — mô tả\n- [[Kín]] — lương\n- [[Mở|tên khác]] và [[Kín#mục]]\n- Lương quý 3 đã chốt\n- [[Mở]] xem [tệp](Kin.md)\n- [[Mở]], mã `[[Kín]]`\n- [[Mở]] kèm ![[Kín.pdf]]\n### [[Kín]]\n### [[Mở]]\n- *(Chưa có tài liệu)*\n"
	kept, hidden := linesFor(text, func(target string) bool { return noteKey(target) == "mở" })
	if want := "## A\n- [[Mở]] — mô tả\n### [[Mở]]\n- *(Chưa có tài liệu)*"; kept != want || hidden != 7 {
		t.Fatalf("kept %q, hidden %d", kept, hidden)
	}
}

func TestLinksOfAText(t *testing.T) {
	got := noteLinks("---\nup: \"[[Đầu]]\"\n---\n[[A]] [[b/A.md|x]] ![[anh.png]] `[[mã]]` [[A]]\n```\n[[khối]]\n```\n| [[Bảng\\|tên]] |\n")
	if want := "A,b/A.md,Bảng"; strings.Join(got, ",") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, ","), want)
	}
	if noteKey("b/Quy Trình  A.md") != "quy trình a" {
		t.Errorf("noteKey: %q", noteKey("b/Quy Trình  A.md"))
	}
}

func TestLineDiff(t *testing.T) {
	for _, c := range []struct{ before, after, want string }{
		{"a\nb\nc\nd\ne", "a\nB\nc\nd\nE", "- b\n+ B\n…\n- e\n+ E"},
		{"a\r\nb", "a\r\nx\r\nb", "+ x"},
		{"a", "a", ""},
		{"a\nb", "a", "- b"},
	} {
		if got := lineDiff(c.before, c.after); got != c.want {
			t.Errorf("%q to %q: got %q, want %q", c.before, c.after, got, c.want)
		}
	}
}
