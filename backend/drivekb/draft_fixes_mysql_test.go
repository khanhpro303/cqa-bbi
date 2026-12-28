package drivekb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// refused is what the bot is told about a draft that is not made.
func (h *harness) refused(req DraftRequest) Refusal {
	h.Helper()
	if req.RulesVersion == "" {
		req.RulesVersion = h.rulesNow(req.Trainer)
	}
	if req.InZalo {
		req.Turn, req.Show = "turn", func(d Draft) string { return d.Preview }
	}
	d, err := h.svc.DraftNote(context.Background(), h.tenant, req)
	var r *Refusal
	if !errors.As(err, &r) {
		h.Fatalf("not refused: %v %+v", err, d)
	}
	return *r
}

func (h *harness) stateOf(id string) string {
	h.Helper()
	d, err := GetDraft(context.Background(), h.tenant, h.tenant, id)
	if err != nil {
		h.Fatal(err)
	}
	return d.Status
}

func (h *harness) staff() Trainer { return h.trainer(Reader{Staff: true, GoogleUnlinked: true}) }

func (h *harness) onZalo() Trainer {
	who := h.staff()
	who.InZalo = true
	return who
}

func TestDraftHoldsNothingUnseenMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	for field, change := range map[string]func(*DraftRequest){
		"content":    func(r *DraftRequest) { r.Content += "\nGiá\u202e 100" },
		"name":       func(r *DraftRequest) { r.Name = "Xuất\u200b hàng" },
		"work":       func(r *DraftRequest) { r.Work += "\U000e0041" },
		"index.line": func(r *DraftRequest) { r.Index.Line += "\u2066" },
		"moc.line":   func(r *DraftRequest) { r.Map.Line += "\u2060" },
	} {
		req := newNote(h.staff())
		change(&req)
		if r := h.refused(req); r.Code != "hidden_character" || !strings.HasPrefix(r.Message, field+" ") || !strings.Contains(r.Message, "U+") {
			t.Errorf("%s: %+v", field, r)
		}
	}
	// What the note on Google Drive has already does not keep it from being changed.
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", "\ufeff"+tagged("quyen/noi-bo", "Kiểm\u200b đếm.\nKý biên bản."))
	edit := DraftRequest{Trainer: h.staff(), NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}}
	if _, code := h.draft(edit); code != "" {
		t.Errorf("beside it: %q", code)
	}
	edit.Edits = []Edit{{"Ký biên bản.", "Ký.\u200b"}}
	if r := h.refused(edit); r.Code != "hidden_character" || !strings.HasPrefix(r.Message, "edits[0].replace ") {
		t.Errorf("one more: %+v", r)
	}
}

// Every part of a draft that waits can be changed, or taken out, on its own.
func TestDraftIsChangedInPartsMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.staff()
	first, _ := h.draft(newNote(who))
	d, code := h.draft(DraftRequest{Trainer: who, DraftID: first.ID, Map: &VaultLine{}})
	if code != "" || d.MapHeading+d.MapLine != "" || d.IndexLine != first.IndexLine || d.Content != first.Content {
		t.Errorf("without its line in MOC: %q %+v", code, d)
	}
	if d, code = h.draft(DraftRequest{Trainer: who, DraftID: d.ID, Index: &VaultLine{Heading: "Kho"}}); code != "" || d.IndexHeading != "Kho" || d.IndexLine != first.IndexLine {
		t.Errorf("under another heading: %q %+v", code, d)
	}
	if r := h.refused(DraftRequest{Trainer: who, DraftID: d.ID, Index: &VaultLine{}}); r.Code != "index_missing" || h.stateOf(d.ID) != models.NoteDraft {
		t.Errorf("a new note out of INDEX: %+v", r)
	}
	if r := h.refused(DraftRequest{Trainer: who, DraftID: d.ID, Map: &VaultLine{Heading: "1. Kho"}}); r.Code != "line_invalid" {
		t.Errorf("a heading without a line: %+v", r)
	}

	edit := DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}, Map: &VaultLine{"1. Kho", "- [[Nhập hàng]]"}}
	h.drive.note("moc00000000001", testRoot, "MOC.md", "## 1. Kho\n")
	e, code := h.draft(edit)
	if code != "" || e.MapLine == "" {
		t.Fatalf("%q %+v", code, e)
	}
	content := e.Content
	for name, change := range map[string]DraftRequest{
		"work":      {Work: "sửa bước ký"},
		"its MOC":   {Map: &VaultLine{}},
		"its INDEX": {Index: &VaultLine{}},
	} {
		change.Trainer, change.DraftID = who, e.ID
		if e, code = h.draft(change); code != "" || e.Content != content {
			t.Fatalf("%s alone: %q %+v", name, code, e)
		}
	}
	if e.Work != "sửa bước ký" || e.MapHeading+e.MapLine != "" {
		t.Errorf("changed in parts: %+v", e)
	}
	for name, change := range map[string]DraftRequest{
		"nothing":     {DraftID: e.ID},
		"its content": {DraftID: e.ID, Content: "Bản khác.", Work: "x"},
		"no draft":    {NoteID: "nhaphang000001", Work: "x"},
	} {
		change.Trainer = who
		if r := h.refused(change); r.Code != "invalid_arguments" || !strings.Contains(r.Message, "edits") {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// The same letters in another spelling are no change to show.
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", tagged("quyen/noi-bo", "Ke\u0302\u0301t quả."))
	if r := h.refused(DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "x", Edits: []Edit{{"Kết quả.", "Kết quả."}}}); r.Code != "nothing_changed" {
		t.Errorf("another spelling: %+v", r)
	}
}

// What the bot is told leads it on, and tells no more than it may know.
func TestRefusalsLeadOnMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	app, zalo := h.staff(), h.onZalo()
	ask := func(who Trainer, change func(*DraftRequest)) DraftRequest {
		req := newNote(who)
		change(&req)
		return req
	}
	untagged := func(r *DraftRequest) { r.Content = "---\ntags: [chu-de]\n---\nNội dung." }
	unknown := func(r *DraftRequest) { r.Content = tagged("quyen/la-lung", "Nội dung.") }
	taken := func(r *DraftRequest) { r.Name = "Lương" }
	hidden := func(who Trainer) DraftRequest {
		return DraftRequest{Trainer: who, NoteID: "luong000000001", Work: "x", Edits: []Edit{{"a", "b"}}}
	}
	for name, c := range map[string]struct {
		req         DraftRequest
		code        string
		says, hides []string
	}{
		"rules":             {ask(app, func(r *DraftRequest) { r.RulesVersion = "cũ" }), "read_rules_first", []string{"đọc tiếp file=AGENTS tới trang cuối"}, nil},
		"too long":          {ask(app, func(r *DraftRequest) { r.Content += strings.Repeat("dài ", 2100) }), "too_long", []string{"chờ người dùng lưu xong"}, []string{"nhiều lần sửa"}},
		"no tag":            {ask(app, untagged), "tag_missing", []string{"quyen/ke-toan", "quyen/khach-hang", "quyen/cho-duyet"}, []string{"Zalo"}},
		"no tag on Zalo":    {ask(zalo, untagged), "tag_missing", []string{": quyen/noi-bo.", "Hỏi CQA"}, []string{"ke-toan", "khach-hang", "cho-duyet"}},
		"which tag":         {ask(app, unknown), "tag_unknown", []string{"quyen/la-lung", "quyen/ke-toan"}, nil},
		"which tag on Zalo": {ask(zalo, unknown), "tag_unknown", []string{"quyen/la-lung", ": quyen/noi-bo."}, []string{"ke-toan", "khach-hang", "cho-duyet"}},
		"name":              {ask(app, taken), "name_taken", []string{"Đừng tự đặt tên khác", "Hỏi người dùng"}, []string{"luong000000001", "Lương", "Hỏi CQA"}},
		"name on Zalo":      {ask(zalo, taken), "name_taken", []string{"Đừng tự đặt tên khác", "Hỏi CQA"}, []string{"luong000000001", "Lương"}},
		"note":              {hidden(app), "not_found", nil, []string{"Zalo"}},
		"note on Zalo":      {hidden(zalo), "not_found", []string{"Hỏi CQA", "đừng tạo ghi chú mới"}, nil},
	} {
		r := h.refused(c.req)
		if r.Code != c.code {
			t.Errorf("%s: %+v", name, r)
		}
		for _, text := range c.says {
			if !strings.Contains(r.Message, text) {
				t.Errorf("%s: %q does not say %q", name, r.Message, text)
			}
		}
		for _, text := range c.hides {
			if strings.Contains(r.Message, text) {
				t.Errorf("%s: %q says %q", name, r.Message, text)
			}
		}
	}
	// A note that is not there and one that is closed read the same.
	gone := hidden(zalo)
	gone.NoteID = "khongco0000001"
	if a, b := h.refused(gone), h.refused(hidden(zalo)); a != b {
		t.Errorf("%+v, %+v", a, b)
	}
	h.remap("noi-bo", models.AccessDepartment, "kho vận")
	if r := h.refused(ask(zalo, untagged)); r.Code != "open_app" || !strings.Contains(r.Message, "Hỏi CQA") {
		t.Errorf("no tag will do on Zalo: %+v", r)
	}
}

// A vault whose INDEX has no list still takes new notes. The person hears
// which line to add by hand.
func TestNewNoteWithoutAPlaceInIndexMySQL(t *testing.T) {
	const table = "# Mục lục\n\n## Kho\n| Tên | Mô tả |\n|---|---|\n| [[Nhập hàng]] | cách nhập |\n"
	for name, c := range map[string]struct {
		index string
		asked *VaultLine
		line  string // to add by hand
	}{
		"a table":                {table, &VaultLine{"Kho", "- [[Xuất hàng]] — cách xuất"}, "- [[Xuất hàng]] — cách xuất"},
		"a table, nothing asked": {table, nil, "- [[Xuất hàng]]"},
		"no heading":             {"Chưa có gì.\n", &VaultLine{"Kho", "- [[Xuất hàng]]"}, "- [[Xuất hàng]]"},
		"empty":                  {"", nil, "- [[Xuất hàng]]"},
		"listed already":         {table + "| [[Xuất hàng]] | cách xuất |\n", nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newVault(t)
			h.withAuthor()
			h.drive.note("index000000001", testRoot, "INDEX.md", c.index)
			req := newNote(h.staff())
			req.Index = c.asked
			d, code := h.draft(req)
			if code != "" || d.IndexHeading != "" || d.IndexLine != c.line {
				t.Fatalf("%q, heading %q, line %q", code, d.IndexHeading, d.IndexLine)
			}
			// Another look at it keeps the line.
			if d, code = h.draft(DraftRequest{Trainer: req.Trainer, DraftID: d.ID, Work: "thêm"}); code != "" || d.IndexHeading != "" || d.IndexLine != c.line {
				t.Fatalf("changed: %q, heading %q, line %q", code, d.IndexHeading, d.IndexLine)
			}
			saved := h.save(d.ID)
			if saved.Status != models.NoteSaved || saved.HasDone(StepIndex) || (saved.WhySkipped(StepIndex) == "no_list") != (c.line != "") || !saved.HasDone(StepMap) || !saved.HasDone(StepLog) {
				t.Errorf("saved: %+v", saved)
			}
			if got := h.drive.textOf("index000000001"); got != c.index {
				t.Errorf("INDEX %q", got)
			}
		})
	}
	// With one place that takes a line, the bot still has to choose.
	h := newVault(t)
	h.withAuthor()
	h.drive.note("index000000001", testRoot, "INDEX.md", table+"\n## Mới\n")
	req := newNote(h.staff())
	req.Index.Heading = "Kho"
	if r := h.refused(req); r.Code != "section_is_a_table" {
		t.Errorf("%+v", r)
	}
	req.Index = nil
	if r := h.refused(req); r.Code != "index_missing" {
		t.Errorf("%+v", r)
	}
}

// Two drafts at once, of one person or of two, do not stand in each other's
// way. Both are held where the older drafts are replaced and theirs is not kept yet.
func TestDraftsMadeAtOnceMySQL(t *testing.T) {
	h := newVault(t)
	h.drive.note("dongbo00000001", "folderkho00001", "Đóng bộ.md", tagged("quyen/noi-bo", "Đóng gói."))
	h.syncNow()
	version := h.rulesNow(h.staff())
	colleague := h.onZalo()
	colleague.UserID = "another-person"
	for name, second := range map[string]Trainer{"one person": h.onZalo(), "two": colleague} {
		var ready, done sync.WaitGroup
		ready.Add(2)
		errs := make([]error, 2)
		for i, req := range []DraftRequest{
			{Trainer: h.onZalo(), NoteID: "nhaphang000001", Edits: []Edit{{"Ký biên bản.", "Ký."}}},
			{Trainer: second, NoteID: "dongbo00000001", Edits: []Edit{{"Đóng gói.", "Đóng."}}},
		} {
			var once sync.Once
			req.RulesVersion, req.By, req.Work, req.Turn = version, "An", "sửa", "turn"
			req.Show = func(d Draft) string {
				once.Do(ready.Done)
				ready.Wait()
				return d.Preview
			}
			done.Add(1)
			go func() {
				defer done.Done()
				_, errs[i] = h.svc.DraftNote(context.Background(), h.tenant, req)
				once.Do(ready.Done) // it failed before
			}()
		}
		done.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	db.DB.Where("tenant_id = ? AND user_id = ?", h.tenant, colleague.UserID).Delete(&models.DriveNoteDraft{})
}

// A newer draft takes the place of that of the same note, not of one whose name
// only looks like it to MySQL.
func TestDraftReplacesOnlyItsOwnMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	make := func(name string) Draft {
		t.Helper()
		h.drive.set(func() { h.drive.files[fmt.Sprint("filler", time.Now().UnixNano())] = &driveFile{} }) // so that the next ID differs
		req := newNote(h.staff())
		req.Name, req.Map = name, nil
		req.Index.Line = "- [[" + name + "]]"
		d, code := h.draft(req)
		if code != "" {
			t.Fatal(code)
		}
		return d
	}
	price, spider := make("Giá"), make("Gia")
	if price.FileID == spider.FileID {
		t.Fatal("both have one ID")
	}
	if h.stateOf(price.ID) != models.NoteDraft {
		t.Error("“Gia” took the place of “Giá”")
	}
	make("giá")
	if h.stateOf(price.ID) != models.NoteReplaced || h.stateOf(spider.ID) != models.NoteDraft {
		t.Error("“giá” did not take the place of “Giá” alone")
	}
}

// What was drafted in the app may be about what Zalo must not show.
func TestZaloDoesNotGoOnWithADraftOfTheAppMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	accountant := h.trainer(Reader{Staff: true, Department: "Kế toán", GoogleUnlinked: true})
	req := newNote(accountant)
	req.Content = tagged("quyen/ke-toan", "Lương tháng 2.")
	d, code := h.draft(req)
	if code != "" {
		t.Fatal(code)
	}
	accountant.InZalo = true
	r := h.refused(DraftRequest{Trainer: accountant, DraftID: d.ID, Edits: []Edit{{"quyen/ke-toan", "quyen/noi-bo"}}})
	if r.Code != "draft_closed" || h.stateOf(d.ID) != models.NoteDraft {
		t.Errorf("%+v, the draft is %s", r, h.stateOf(d.ID))
	}
	// The other way round nothing is given away.
	z, code := h.draft(newNote(accountant))
	if code != "" {
		t.Fatal(code)
	}
	accountant.InZalo = false
	if again, code := h.draft(DraftRequest{Trainer: accountant, DraftID: z.ID, Work: "thêm"}); code != "" || again.Code != "" {
		t.Errorf("in the app: %q %+v", code, again)
	}
}

func TestDraftWhoseFolderIsGoneMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	d, _ := h.draft(newNote(h.staff()))
	h.drive.folder("folderkho00001", testRoot, "999-Kho cũ")
	h.syncNow()
	if r := h.refused(DraftRequest{Trainer: h.staff(), DraftID: d.ID, Work: "thêm"}); r.Code != "folder_not_found" {
		t.Errorf("into the archive: %+v", r)
	}
	h.drive.folder("folderkho00001", "elsewhere00001", "001-Kho")
	h.syncNow()
	if r := h.refused(DraftRequest{Trainer: h.staff(), DraftID: d.ID, Work: "thêm"}); r.Code != "folder_not_found" {
		t.Errorf("out of the vault: %+v", r)
	}
}
