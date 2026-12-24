package drivekb

import (
	"reflect"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestParseNoteTags(t *testing.T) {
	for name, tc := range map[string]struct {
		in     string
		access []string
		topics []string
		err    string
	}{
		"list":              {"---\ntitle: Giá nhập\ntags:\n  - quyen/Mua-Hang\n  - bbi-hr\n---\nNội dung", []string{"mua-hang"}, []string{"bbi-hr"}, ""},
		"inline":            {"---\ntags: [quyen/noi-bo, \"#quyen/kho-van\"]\n---\n", []string{"kho-van", "noi-bo"}, nil, ""},
		"string":            {"---\r\ntags: quyen/noi-bo, luong\r\n---\r\nx", []string{"noi-bo"}, []string{"luong"}, ""},
		"accented prefix":   {"---\ntags: [quyền/mua hàng]\n---\n", []string{"mua hàng"}, nil, ""},
		"topic never opens": {"---\ntags: [noi-bo, nguon/noi-bo]\n---\n", nil, []string{"noi-bo", "nguon/noi-bo"}, ""},
		"body tag ignored":  {"# Ghi chú\n#quyen/noi-bo\n", nil, nil, ""},
		"no tags":           {"---\ntitle: x\ntags:\n---\n", nil, nil, ""},
		// Anything doubtful opens nothing, even next to a valid tag.
		"nested":   {"---\ntags: [quyen/noi-bo, quyen/kho/van]\n---\n", nil, nil, tagErrAccessTag},
		"empty":    {"---\ntags: [quyen/noi-bo, quyen/]\n---\n", nil, nil, tagErrAccessTag},
		"bad yaml": {"---\ntags: [quyen/noi-bo\n---\nx", nil, nil, tagErrFrontMatter},
		"unclosed": {"---\ntags: [quyen/noi-bo]\nx", nil, nil, tagErrFrontMatter},
	} {
		t.Run(name, func(t *testing.T) {
			n := parseNote([]byte(tc.in))
			if n.Err != tc.err || len(n.Access) != len(tc.access) || (len(tc.access) > 0 && !reflect.DeepEqual(n.Access, tc.access)) || !reflect.DeepEqual(n.Topics, tc.topics) {
				t.Fatalf("got access=%v topics=%v err=%q", n.Access, n.Topics, n.Err)
			}
		})
	}
}

func TestParseDepartments(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"list":            {"phong-ban:\n  - Sales\n  - Tài chính Kế toán & Nhân sự\n  - \"Thu mua & XNK\"", []string{"Sales", "Tài chính Kế toán & Nhân sự", "Thu mua & XNK"}},
		"inline":          {"phong-ban: [Sales, Marketing]", []string{"Sales", "Marketing"}},
		"one spelling":    {"phong-ban:\n  - Kho  va\u0323\u0302n\n  - kho vận\n  - SALES", []string{"Kho vận", "SALES"}},
		"skips non-names": {"phong-ban:\n  - Kho: vận hành\n  -\n  - 12\n  - " + strings.Repeat("x", 121) + "\n  - Sales", []string{"Sales"}},
		"not a list":      {"phong-ban: Sales", nil},
		"none":            {"title: x", nil},
		"bad tag":         {"tags: [quyen/a/b]\nphong-ban: [Sales]", []string{"Sales"}},
		"bad yaml":        {"phong-ban: [Sales", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := parseTags([]byte(tc.in + "\n")).Departments; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseNoteDropsHiddenText(t *testing.T) {
	n := parseNote([]byte("---\ntags: x\n---\nCông khai %%ghi chú riêng%% tiếp\n<!-- nháp -->\n\n\n\nHết"))
	if strings.Contains(n.Body, "riêng") || strings.Contains(n.Body, "nháp") || !strings.Contains(n.Body, "Hết") {
		t.Fatalf("body = %q", n.Body)
	}
}

func TestNotesUseOneSpelling(t *testing.T) {
	n := parseNote([]byte("Pho\u0302\u0301i ha\u0300ng"))
	if n.Body != "Phối hàng" || noteTitle(n, "Xua\u0302\u0301t kho.md") != "Xuất kho" {
		t.Fatalf("body = %+q, title = %+q", n.Body, noteTitle(n, "Xua\u0302\u0301t kho.md"))
	}
}

func TestSplitPassagesFollowsHeadings(t *testing.T) {
	long := strings.Repeat("Quy định kho vận chi tiết. ", 120)
	body := "Mở đầu\n\n# Kho\n\n## Nhập\nNhập hàng\n\n```\n# không phải tiêu đề\n```\n\n## Xuất\n" + long + "\n\n# Khác\nHết"
	got := splitPassages(body)
	if len(got) < 4 {
		t.Fatalf("passages = %d", len(got))
	}
	if got[0].Heading != "" || !strings.Contains(got[0].Content, "# không phải tiêu đề") {
		t.Fatalf("first = %+v", got[0])
	}
	for _, p := range got[1 : len(got)-1] {
		if p.Heading != "Kho > Xuất" {
			t.Fatalf("heading = %q", p.Heading)
		}
	}
	if last := got[len(got)-1]; last.Heading != "Khác" || !strings.Contains(last.Content, "Hết") {
		t.Fatalf("last = %+v", last)
	}
	if splitPassages("") != nil {
		t.Fatal("an empty note has no passage")
	}
}

func TestReadable(t *testing.T) {
	rights := []models.KnowledgeAccessTag{
		{Tag: "mua-hang", Audience: models.AccessDepartment, Departments: []string{"mua hàng"}},
		{Tag: "kho-van", Audience: models.AccessDepartment, Departments: []string{"kho vận"}},
		{Tag: "noi-bo", Audience: models.AccessInternal},
		{Tag: "khach-hang", Audience: models.AccessExternal},
		{Tag: "la", Audience: "something else"},
	}
	for name, tc := range map[string]struct {
		reader Reader
		want   []string
	}{
		"nobody":                    {Reader{}, nil},
		"customer":                  {Reader{Customer: true}, []string{"khach-hang"}},
		"staff without department":  {Reader{Staff: true}, []string{"noi-bo", "khach-hang"}},
		"staff":                     {Reader{Staff: true, Department: " Mua  Hàng "}, []string{"mua-hang", "noi-bo", "khach-hang"}},
		"staff next to a customer":  {Reader{Staff: true, Customer: true, Department: "Mua hàng"}, []string{"khach-hang"}},
		"department without a link": {Reader{Department: "Mua hàng"}, nil},
	} {
		if got := Readable(rights, tc.reader); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestParseFolderID(t *testing.T) {
	for in, want := range map[string]string{
		"1AbCdEfGhIjKlMnOp": "1AbCdEfGhIjKlMnOp",
		"https://drive.google.com/drive/folders/1AbCdEfGhIjKlMnOp?usp=sharing": "1AbCdEfGhIjKlMnOp",
		"https://drive.google.com/drive/u/0/folders/1AbCdEfGhIjKlMnOp":         "1AbCdEfGhIjKlMnOp",
		"https://drive.google.com/open?id=1AbCdEfGhIjKlMnOp":                   "1AbCdEfGhIjKlMnOp",
		"https://evil.example/drive/folders/1AbCdEfGhIjKlMnOp":                 "",
		"x' in parents or '1": "",
	} {
		got, ok := ParseFolderID(in)
		if ok != (want != "") || (ok && got != want) {
			t.Errorf("%q: got %q %v", in, got, ok)
		}
	}
}

func TestNoteLinks(t *testing.T) {
	for in, want := range map[string]string{
		"1AbCdEfGhIjKlMnOp":                                  "1AbCdEfGhIjKlMnOp",
		FileURL("1AbCdEfGhIjKlMnOp"):                         "1AbCdEfGhIjKlMnOp",
		"https://drive.google.com/open?id=1AbCdEfGhIjKlMnOp": "1AbCdEfGhIjKlMnOp",
		"https://evil.example/file/d/1AbCdEfGhIjKlMnOp/view": "",
	} {
		if got := idOf(in, "/file/d/"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
