package drivekb

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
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

// The new line comes after all that belongs to what is there.
func TestAddUnderSplitsNothing(t *testing.T) {
	const line = "- [[Mới]]"
	for name, c := range map[string]struct{ text, want string }{
		"second paragraph of an item":     {"## A\n- [[B]]\n\n  thêm\n\n## C\n", "## A\n- [[B]]\n\n  thêm\n" + line + "\n\n## C\n"},
		"an item goes on unindented":      {"## A\n- [[B]] mô tả\nviết tiếp\n\nĐoạn khác.\n", "## A\n- [[B]] mô tả\nviết tiếp\n" + line + "\n\nĐoạn khác.\n"},
		"code in an item":                 {"## A\n- [[B]]\n  ```\n\n| a |\n  ```\n## C", "## A\n- [[B]]\n  ```\n\n| a |\n  ```\n" + line + "\n## C"},
		"code in an item that never ends": {"## A\n- [[B]]\n  ```\n  a", "## A\n- [[B]]\n" + line + "\n  ```\n  a"},
		"code after the list":             {"## A\n- [[B]]\n```\n  a\n```\n", "## A\n- [[B]]\n" + line + "\n```\n  a\n```\n"},
		"a quote after the list":          {"## A\n- [[B]]\n> a\n", "## A\n- [[B]]\n" + line + "\n> a\n"},
		"only paragraphs":                 {"## A\r\nMột.\r\n\r\nHai.\r\n\r\n### B\r\n", "## A\r\nMột.\r\n\r\nHai.\r\n\r\n" + line + "\r\n\r\n### B\r\n"},
		"a ruler ends the section":        {"## A\nMột.\n\n---\n\n## B", "## A\nMột.\n\n" + line + "\n\n---\n\n## B"},
		"a ruler in an empty section":     {"## A\n\n---\n## B", "## A\n" + line + "\n\n---\n## B"},
		"code that never ends":            {"## A\nMột.\n```\na\n", "## A\nMột.\n\n" + line + "\n```\na\n"},
		"text after the placeholder":      {"## A\n*(Chưa có)*\nMột.\n", "## A\n" + line + "\nMột.\n"},
	} {
		if got, err := addUnder(c.text, "A", line, "Mới"); err != nil || got != c.want {
			t.Errorf("%s:\n got %q %v\nwant %q", name, got, err, c.want)
		}
	}
}

// What a comment holds is not part of the note, and only that.
func TestCommentsAreNotText(t *testing.T) {
	const line = "- [[Mới]]"
	for name, c := range map[string]struct{ text, want string }{
		"HTML":              {"<!--\n## A\n- [[Mới]]\n-->\n## A\n- [[B]]\n", "<!--\n## A\n- [[Mới]]\n-->\n## A\n- [[B]]\n" + line + "\n"},
		"Obsidian":          {"%%\n## A\n%%\n## A\n- [[B]]\n", "%%\n## A\n%%\n## A\n- [[B]]\n" + line + "\n"},
		"on one line":       {"<!-- mẫu -->\n%% mẫu %%\n## A\n- [[B]]", "<!-- mẫu -->\n%% mẫu %%\n## A\n- [[B]]\n" + line},
		"code in a comment": {"<!--\n```\n-->\n## A\n- [[B]]", "<!--\n```\n-->\n## A\n- [[B]]\n" + line},
		"a comment in code": {"```\n<!--\n```\n## A\n- [[B]]", "```\n<!--\n```\n## A\n- [[B]]\n" + line},
		"code in a line":    {"```lệnh```\n## A\n- [[B]]", "```lệnh```\n## A\n- [[B]]\n" + line},
		"a sample list":     {"## A\n<!--\n- [[Mẫu]]\n-->\n- [[B]]\n", "## A\n<!--\n- [[Mẫu]]\n-->\n- [[B]]\n" + line + "\n"},
		"BOM":               {"\ufeff## A\n- [[B]]\n", "\ufeff## A\n- [[B]]\n" + line + "\n"},
	} {
		if got, err := addUnder(c.text, "A", line, "Mới"); err != nil || got != c.want {
			t.Errorf("%s:\n got %q %v\nwant %q", name, got, err, c.want)
		}
	}
	// Links are looked at there too, so that a comment is no way round the check.
	if got := noteLinks("<!--\n[[A]]\n-->\n%%\n[[B]]\n%%\n```x```\n[[C]]"); strings.Join(got, ",") != "A,B,C" {
		t.Errorf("links: %q", got)
	}
}

func TestTakesLines(t *testing.T) {
	const table = "| Tên | Mô tả |\n|---|---|\n| [[A]] | b |\n"
	for text, want := range map[string]bool{
		"":                                    false,
		"Chỉ có chữ.\n":                       false,
		table:                                 false,
		"# Mục lục\n\n## Kho\n" + table:       false,
		"# Mục lục\n" + table:                 false,
		"```\n## Kho\n```\n<!--\n## Kho\n-->": false,
		"## Kho\n- a\n## Kho\n":               false,
		"# Mục lục\n" + table + "\n## Cách dùng\nĐọc bảng trên.\n": false,
		"# Mục lục\n\n## Kho\n" + table + "\n## Mới\n":             true,
		"# Mục lục\n- [[B]]\n\n## Kho\n" + table:                   true,
		"# Mục lục\n- *(Chưa có tài liệu)*\n## Kho\n" + table:      true,
		"---\ntype: index\n---\n## Kho\n":                          true,
	} {
		if got := takesLines(text); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if _, err := addUnder("## A\n", "", "- x", ""); refusalCode(err) != "no_list" {
		t.Errorf("a line without a place: %v", err)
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
		{"a sample in a comment", "<!--\n## 2027-01-01\n- mẫu\n-->\n## 2026-01-02\n- b\n", "<!--\n## 2027-01-01\n- mẫu\n-->\n## 2026-01-02\n- b\n\n## 2026-01-03\n" + line + "\n"},
		{"already there, in code that never ends", "```\n\n## 2026-01-03\n" + line + "\n", "```\n\n## 2026-01-03\n" + line + "\n"},
		{"a ruler after each day", "## 2026-01-03\n- c\n\n---\n\n## 2026-01-02\n- b\n", "## 2026-01-03\n- c\n" + line + "\n\n---\n\n## 2026-01-02\n- b\n"},
		{"BOM", "\ufeff## 2026-01-02\n- b\n\n## 2026-01-01\n- a", "\ufeff## 2026-01-03\n" + line + "\n\n## 2026-01-02\n- b\n\n## 2026-01-01\n- a"},
	} {
		if got := addLog(c.text, "2026-01-03", line); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	// macOS spells file names in another way, and Obsidian may spell them back.
	decomposed := norm.NFD.String(line)
	for _, kept := range []string{line, decomposed} {
		text := "## 2026-01-03\n" + kept + "\n"
		if got := addLog(text, "2026-01-03", decomposed); got != text {
			t.Errorf("logged twice: %q", got)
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
	for text, want := range map[string]string{
		"---\nupdated:\n---\n":                         "---\nupdated: 2026-01-03\n---\n",
		"---\nupdated:\n\ntype: x\n---\n":              "---\nupdated: 2026-01-03\n\ntype: x\n---\n",
		"---\nupdated:\n  2025-01-01\n---\n":           "---\nupdated:\n  2025-01-01\n---\n",
		"---\nupdated: |\n\n  2025-01-01\nb: x\n---\n": "---\nupdated: |\n\n  2025-01-01\nb: x\n---\n",
		"---\nupdated:\n- 2025-01-01\n---\n":           "---\nupdated:\n- 2025-01-01\n---\n",
	} {
		if got := touchUpdated(text, "2026-01-03"); got != want {
			t.Errorf("%q became %q", text, got)
		}
	}
}

func TestLinesForHidesWhatTheReaderMayNotKnow(t *testing.T) {
	text := "---\ntype: index\n---\n## A\n- [[Mở]] — mô tả\n- [[Kín]] — lương\n- [[Mở|tên khác]] và [[Kín#mục]]\n- Lương quý 3 đã chốt\n- [[Mở]] xem [tệp](Kin.md)\n- [[Mở]], mã `[[Kín]]`\n- [[Mở]] kèm ![[Kín.pdf]]\n### [[Kín]]\n### [[Mở]]\n- *(Chưa có tài liệu)*\n"
	kept, hidden := linesFor(text, func(target string) bool { return noteKey(target) == "mở" })
	if want := "## A\n- [[Mở]] — mô tả\n### [[Mở]]\n- *(Chưa có tài liệu)*"; kept != want || hidden != 7 {
		t.Fatalf("kept %q, hidden %d", kept, hidden)
	}
	kept, hidden = linesFor("\ufeff# Mục lục\n<!--\n## Kín\nLương quý 3\n- [[Kín]]\n-->\n%%\n## Sắp nghỉ\n%%\n## A\n- [[Mở]]\n", func(target string) bool { return noteKey(target) == "mở" })
	if want := "# Mục lục\n## A\n- [[Mở]]"; kept != want || hidden != 8 {
		t.Fatalf("with comments: kept %q, hidden %d", kept, hidden)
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
	const front = "---\ntags:\n  - quyen/noi-bo\naliases:\n  - a\nupdated: 1\n---\n"
	long := strings.Repeat("dài ", 40)
	for name, c := range map[string]struct{ before, after, want string }{
		"no heading":       {"a\nb\nc\nd\ne", "a\nB\nc\nd\nE", "Sau dòng “a”:\n- b\n+ B\n…\nSau dòng “d”:\n- e\n+ E"},
		"CRLF":             {"a\r\nb", "a\r\nx\r\nb", "Sau dòng “a”:\n+ x"},
		"nothing":          {"a", "a", ""},
		"the end":          {"a\nb", "a", "Sau dòng “a”:\n- b"},
		"the start":        {"b", "- a\nb", "Ở đầu ghi chú:\n+ - a"},
		"after a blank":    {"- a\n\n", "- a\n\n- b\n", "Sau dòng “- a”:\n+ - b"},
		"a long line":      {long, long + "\nx", "Sau dòng “" + long[:len(strings.Repeat("dài ", 20))] + "…”:\n+ x"},
		"one place, twice": {"## A\na\nb\nc", "## A\nA\nb\nC", "Dưới tiêu đề “A”:\n- a\n+ A\n…\n- c\n+ C"},
		"two places":       {"## A\na\n## B\nb", "## A\nx\na\n## B\nb\ny", "Dưới tiêu đề “A”:\n+ x\n…\nDưới tiêu đề “B”:\n+ y"},
		"a new name":       {"## A\na\n## B\nb\nc", "## A\na\n## C\nb\nC", "Dưới tiêu đề “A”:\n- ## B\n+ ## C\n…\nDưới tiêu đề “C”:\n- c\n+ C"},
		"a heading goes":   {"## A\na\n## B\nb\nc", "## A\na\nb\nC", "Dưới tiêu đề “A”:\n- ## B\n…\n- c\n+ C"},
		"code and comment": {"## A\n```\n## B\n```\n<!--\n## C\n-->\nx", "## A\n```\n## B\n```\n<!--\n## C\n-->\ny", "Dưới tiêu đề “A”:\n- x\n+ y"},
		"properties":       {front + "## A\na", strings.Replace(front, "1", "2", 1) + "## A\nb", "Thuộc tính ở đầu ghi chú:\n- updated: 1\n+ updated: 2\n…\nDưới tiêu đề “A”:\n- a\n+ b"},
		"under a property": {front, strings.Replace(front, "  - a\n", "  - a\n  - b\n", 1), "Trong thuộc tính “aliases”:\n+   - b"},
		"right below them": {front + "a", front + "b", "Ở đầu ghi chú:\n- a\n+ b"},
		"same words":       {"# X\n## A\n### C\na\n## B\n### C\nb", "# X\n## A\n### C\na\n## B\n### C\nB", "Dưới tiêu đề “X › B › C”:\n- b\n+ B"},
		"same path":        {"## A\na\n## A\nb", "## A\na\n## A\nB", "Dưới tiêu đề “A (mục thứ 2 cùng tên)”:\n- b\n+ B"},
	} {
		if got := lineDiff(c.before, c.after); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	// Two versions that are too much to compare still say where they part.
	before, after := strings.Repeat("a\n", 2100), strings.Repeat("b\n", 2100)
	if got := lineDiff("## A\n"+before, "## A\n"+after); !strings.HasPrefix(got, "Dưới tiêu đề “A”:\n- a\n") || strings.Count(got, "Dưới") != 1 {
		t.Errorf("a large change starts with %q", got[:60])
	}
}

// The same words under another heading are another change.
func TestLineDiffTellsWhereALineGoes(t *testing.T) {
	const rules = "## Được phép\n- Đổi trong 7 ngày\n\n## Cấm\n- Đổi hàng đã dùng\n"
	seen := map[string]bool{}
	for _, heading := range []string{"Được phép", "Cấm"} {
		text, err := addUnder(rules, heading, "- Đổi hàng khuyến mãi", "")
		if err != nil {
			t.Fatal(err)
		}
		got := lineDiff(rules, text)
		if want := "Dưới tiêu đề “" + heading + "”:\n+ - Đổi hàng khuyến mãi"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		seen[got] = true
	}
	if len(seen) != 2 {
		t.Error("both read the same")
	}
}

func TestEditTextRefusesWhatNobodySees(t *testing.T) {
	const original = "Giá\u200b nhập\nBảo hành 12 tháng 👩\u200d🔧\n"
	for _, hidden := range []string{"\u202e", "\u2066", "\u200b", "\u2060", "\ufeff", "\U000e0041", "\u200e", "\u200f", "\u061c", "\u00ad", "\u180e", "\u200c", "\ufe01", "\U000e0101", "\u3164", "\u2028", "\r", "\x1b"} {
		_, err := editText(original, []Edit{{"Bảo hành 12", "Bảo hành " + hidden + "24"}})
		var r *Refusal
		if !errors.As(err, &r) || r.Code != "hidden_character" || !strings.Contains(r.Message, "“Bảo hành 24”") || !strings.HasPrefix(r.Message, "edits[0].replace ") || strings.Contains(r.Message, hidden) {
			t.Errorf("%+q: %v %+v", hidden, err, r)
		}
	}
	for name, e := range map[string]Edit{
		"what is there stays":  {"Giá\u200b nhập", "Giá\u200b nhập kho"},
		"what is there may go": {"Giá\u200b nhập", "Giá nhập"},
		"an edit beside it":    {"nhập", "xuất"},
		"emoji":                {"tháng", "tháng ❤️ ✔\ufe0e 👨\u200d👩\u200d👧"},
		"tabs and lines":       {"tháng", "tháng\r\n\t- một\n"},
	} {
		if _, err := editText(original, []Edit{e}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One more of what is there, or the same one moved to another place.
	for _, edits := range [][]Edit{{{"Giá\u200b nhập", "Giá\u200b\u200b nhập"}}, {{"Giá\u200b nhập", "Giá nhập"}, {"12", "1\u200b2"}}} {
		if _, err := editText(original, edits); refusalCode(err) != "hidden_character" {
			t.Errorf("%+q: %v", edits, err)
		}
	}
}
