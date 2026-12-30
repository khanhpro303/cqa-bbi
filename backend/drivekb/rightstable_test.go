package drivekb

import (
	"maps"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

const rightsHead = "---\nphong-ban:\n  - Sales\n  - Kho vận & Bảo hành\n---\n## 5. Bảng tag quyền\nLời dẫn.\n\n"
const rightsTitles = "| Tag trong ghi chú | Ai được đọc qua trợ lý AI | Dùng cho |\n| :---- | --- | --- |\n"

func rightFor(tag, audience string, purpose *string, departments ...string) models.KnowledgeAccessTag {
	return models.KnowledgeAccessTag{Tag: tag, Audience: audience, Purpose: purpose, Departments: departments}
}

func TestCopyRights(t *testing.T) {
	said := func(s string) *string { return &s }
	kho := rightFor("kho-van", models.AccessDepartment, nil, "kế toán", "kho vận & bảo hành", "sales")
	for name, c := range map[string]struct {
		rows, want string
		rights     []models.KnowledgeAccessTag
		removed    []string
		purposes   map[string]string
	}{
		"readers in the words of the list at the top": {
			rows: "| `quyen/kho-van` | Kho | Quy trình kho |\n", rights: []models.KnowledgeAccessTag{kho},
			want: "| `quyen/kho-van` | Sales, Kho vận & Bảo hành, Kế toán | Quy trình kho |\n", purposes: map[string]string{"kho-van": "Quy trình kho"},
		},
		"a line that is right stays as typed": {
			rows: "|  quyen/noi-bo|Mọi nhân viên   |Chung|\n", rights: []models.KnowledgeAccessTag{rightFor("noi-bo", models.AccessInternal, said("Chung"))},
			want: "| `quyen/noi-bo` | Mọi nhân viên | Chung |\n",
		},
		"the app decides on a purpose it has, also an empty one": {
			rows:   "| `quyen/a` | x | cũ |\n| `quyen/b` | x | cũ |\n",
			rights: []models.KnowledgeAccessTag{rightFor("a", models.AccessExternal, said(`A | B \`)), rightFor("b", models.AccessInternal, said(""))},
			want:   "| `quyen/a` | Khách hàng và nhân viên | A \\| B \\\\ |\n| `quyen/b` | Mọi nhân viên |  |\n",
		},
		"new tags come before the pending one, which opens nothing": {
			rows:   "| `quyen/cho-duyet` | Ban điều hành | **Không khai** |\n",
			rights: []models.KnowledgeAccessTag{rightFor("noi-bo", models.AccessInternal, nil)},
			want:   "| `quyen/noi-bo` | Mọi nhân viên |  |\n| `quyen/cho-duyet` | Không ai | **Không khai** |\n",
		},
		"a deleted tag leaves, a tag nobody declared stays and says so": {
			rows: "| `quyen/cu` | Sales | x |\n| `quyen/tai-chinh` | Tài chính | Kế toán |\n", removed: []string{"cu", "cho-duyet"},
			want: "| `quyen/tai-chinh` | Không ai (chưa khai trong app) | Kế toán |\n",
		},
		"other lines are not touched": {
			rows: "| ghi chú tay | a | b |\n| `quyen/a/b` | a | b |\n", rights: []models.KnowledgeAccessTag{rightFor("noi-bo", models.AccessInternal, nil)},
			want: "| ghi chú tay | a | b |\n| `quyen/a/b` | a | b |\n| `quyen/noi-bo` | Mọi nhân viên |  |\n",
		},
		"the escapes people wrote stay": {
			rows: "| `quyen/a` | x | Mục \\#1, mã A\\_B |\n", rights: []models.KnowledgeAccessTag{rightFor("a", models.AccessInternal, said("Mục #1, mã A_B"))},
			want: "| `quyen/a` | Mọi nhân viên | Mục \\#1, mã A\\_B |\n",
		},
		"the app takes over what people see, not the escapes": {
			rows: "| quyen/tai\\_chinh | x | A\\_B |\n", rights: []models.KnowledgeAccessTag{rightFor("tai_chinh", models.AccessInternal, nil)},
			want: "| `quyen/tai_chinh` | Mọi nhân viên | A\\_B |\n", purposes: map[string]string{"tai_chinh": "A_B"},
		},
		"a second line of a tag keeps its words": {
			rows: "| `quyen/a` | x | một |\n| `quyen/a` | y | hai |\n", rights: []models.KnowledgeAccessTag{rightFor("a", models.AccessInternal, said("mới"))},
			want: "| `quyen/a` | Mọi nhân viên | mới |\n| `quyen/a` | Mọi nhân viên | hai |\n",
		},
		"a department cannot hide the rest": {
			rows: "", rights: []models.KnowledgeAccessTag{rightFor("a", models.AccessDepartment, said(""), "a %% b", "<!-- c")},
			want: "| `quyen/a` | A \\%\\% b, \\<!-- c |  |\n",
		},
		"a purpose that the app could not keep stays in the table": {
			rows: "| `quyen/noi-bo` | x | " + strings.Repeat("a", MaxPurposeRunes+1) + " |\n", rights: []models.KnowledgeAccessTag{rightFor("noi-bo", models.AccessInternal, nil)},
			want: "| `quyen/noi-bo` | Mọi nhân viên | " + strings.Repeat("a", MaxPurposeRunes+1) + " |\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, nl := range []string{"\n", "\r\n"} {
				with := func(rows string) string {
					return strings.ReplaceAll(rightsHead+rightsTitles+rows+"\nSau bảng.\n", "\n", nl)
				}
				got, purposes, err := copyRights(with(c.rows), c.rights, c.removed)
				if err != nil || got != with(c.want) {
					t.Fatalf("err %v, got:\n%s\nwant:\n%s", err, got, with(c.want))
				}
				if !maps.Equal(purposes, c.purposes) {
					t.Fatalf("purposes %v, want %v", purposes, c.purposes)
				}
				// Doing it again changes nothing.
				if again, _, err := copyRights(got, c.rights, c.removed); err != nil || again != got {
					t.Fatalf("second copy: %v\n%s", err, again)
				}
			}
		})
	}
}

func TestCopyRightsFindsTheTable(t *testing.T) {
	rights := []models.KnowledgeAccessTag{rightFor("noi-bo", models.AccessInternal, nil)}
	row := "| `quyen/noi-bo` | x | y |\n"
	for name, c := range map[string]struct{ text, code string }{
		"none":            {"# Bối cảnh\n| a | b |\n| - | - |\n| 1 | 2 |\n", "no_table"},
		"only in code":    {"```\n" + rightsTitles + row + "```\n", "no_table"},
		"only in comment": {"%%\n" + rightsTitles + row + "%%\n", "no_table"},
		"no ruler":        {"| Tag trong ghi chú | b | c |\n" + row, "no_table"},
		"two":             {rightsTitles + row + "\n" + rightsTitles, "table_not_unique"},
		"two columns":     {"| Tag trong ghi chú | b |\n| - | - |\n| `quyen/noi-bo` | x |\n", "table_shape"},
		"a bar too many":  {rightsTitles + "| `quyen/noi-bo` | x | y | z |\n", "table_shape"},
		"empty table":     {rightsTitles, ""},
		"by its rows":     {"| Thẻ | Ai được đọc | Dùng cho |\n|---|---|---|\n" + row, ""},
		"other titles":    {"| Tag trong ghi chú | Dùng cho | Ai được đọc |\n|---|---|---|\n" + row, "table_shape"},
		"no first bar":    {rightsTitles + row + "quyen/cu | Sales | z |\n| `quyen/b` | Sales | z |\n", "table_broken"},
		"an empty line":   {rightsTitles + row + "\n| `quyen/cu` | Sales | z |\n", "table_broken"},
		"words after it":  {rightsTitles + row + "Xem [[Kho|kho]], quyen/noi-bo dùng [[A|a]].\nquyen/noi-bo dùng [[A|a]].\n", ""},
		"at the very end": {strings.TrimSuffix(rightsTitles+row, "\n"), ""},
	} {
		if _, _, err := copyRights(c.text, rights, nil); refusalCode(err) != c.code {
			t.Errorf("%s: got %v, want %q", name, err, c.code)
		}
	}
}

func TestCleanPurpose(t *testing.T) {
	if got, err := CleanPurpose("  Quy  trình\nkho\u200b "); err != nil || got != "Quy trình kho" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{strings.Repeat("ă", MaxPurposeRunes+1), "a %% b", "a <!-- b"} {
		if _, err := CleanPurpose(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
