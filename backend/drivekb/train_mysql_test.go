package drivekb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// change answers the calls that write.
func (d *fakeDrive) change(w http.ResponseWriter, r *http.Request, reply func(any)) {
	d.writes++
	fail := d.failWrite
	if d.goodWrites > 0 {
		d.goodWrites, fail = d.goodWrites-1, 0
	}
	if fail != 0 && !d.lateWrite {
		w.WriteHeader(fail)
		if d.failReason != "" {
			reply(map[string]any{"error": map[string]any{"errors": []map[string]string{{"reason": d.failReason}}}})
		}
		return
	}
	id := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	var text []byte
	switch r.Method {
	case http.MethodDelete:
		delete(d.files, id)
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPatch:
		if d.files[id] == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		text, _ = io.ReadAll(r.Body)
	case http.MethodPost:
		_, about, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		parts := multipart.NewReader(r.Body, about["boundary"])
		var f driveFile
		part, _ := parts.NextPart()
		_ = json.NewDecoder(part).Decode(&f)
		if id = f.ID; d.files[id] != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		part, _ = parts.NextPart()
		text, _ = io.ReadAll(part)
		d.files[id] = &f
	}
	f := d.files[id]
	f.Size, f.MD5, f.ModifiedTime = strconv.Itoa(len(text)), checksum(text), time.Now().UTC().Truncate(time.Millisecond)
	d.text[id], d.held[id] = string(text), append(d.held[id], f.MD5)
	d.touch(id)
	if fail != 0 {
		w.WriteHeader(fail)
		return
	}
	reply(*f)
}

func (d *fakeDrive) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

func (d *fakeDrive) textOf(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.text[id]
}

const (
	indexText = "---\nupdated: 2029-12-01\n---\n## Kho\n- [[Nhập hàng]] — cách nhập\n- [[Lương]] — bảng lương\n\n## Mới\n- *(Chưa có tài liệu)*\n"
	mapText   = "## 1. Kho\n- [[Nhập hàng]]\n"
	logText   = "---\ntype: log\n---\n\n## 2030-01-09\n- 2030-01-09: việc cũ\n"
)

// newVault is a small vault with its rules, one note for the staff and one for
// a department, all loaded.
func newVault(t *testing.T) *harness {
	h := newHarness(t)
	h.svc.oauth = OAuthApp{ID: "id", Secret: "secret"}
	h.right("noi-bo", models.AccessInternal)
	h.right("khach-hang", models.AccessExternal)
	h.right("ke-toan", models.AccessDepartment, "kế toán")
	h.right("kho-van", models.AccessDepartment, "kho vận")
	h.drive.folder("folderkho00001", testRoot, "001-Kho")
	h.drive.folder("folderold00001", testRoot, "999-Archive")
	h.drive.note("agents00000001", testRoot, "AGENTS.md", "# Nguyên tắc\nLuôn hỏi quyền.")
	h.drive.note("memory00000001", testRoot, "MEMORY.md", "# Bối cảnh")
	h.drive.note("index000000001", testRoot, "INDEX.md", indexText)
	h.drive.note("moc00000000001", testRoot, "MOC.md", mapText)
	h.drive.note("log00000000001", testRoot, "LOG.md", logText)
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", tagged("quyen/noi-bo", "Kiểm đếm trước khi nhập.\nKý biên bản."))
	h.drive.note("luong000000001", "folderkho00001", "Lương.md", tagged("quyen/ke-toan", "Lương tháng 1."))
	h.syncNow()
	return h
}

func (h *harness) trainer(r Reader) Trainer { return Trainer{UserID: h.tenant, Asker: as(r)} }

func (h *harness) withAuthor() {
	h.Helper()
	if err := h.svc.ConnectAuthor(context.Background(), h.tenant, NewAuthor{FolderID: testRoot, Subject: h.tenant, Email: "a@example.com", RefreshToken: "r"}); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) rulesNow(who Trainer) string {
	h.Helper()
	v, err := h.svc.Vault(context.Background(), h.tenant, who)
	if err != nil {
		h.Fatal(err)
	}
	return v.RulesVersion
}

func (h *harness) draft(req DraftRequest) (Draft, string) {
	h.Helper()
	if req.RulesVersion == "" {
		req.RulesVersion = h.rulesNow(req.Trainer)
	}
	if req.By == "" {
		req.By = "An"
	}
	if req.InZalo && req.Show == nil {
		req.Turn, req.Show = "turn", func(d Draft) string { return d.Path + d.Preview + d.IndexLine + d.MapLine + d.LogLine + d.Code }
	}
	d, err := h.svc.DraftNote(context.Background(), h.tenant, req)
	code := refusalCode(err)
	if strings.HasPrefix(code, "error") {
		h.Fatal(err)
	}
	return d, code
}

func (h *harness) save(id string) models.DriveNoteDraft {
	h.Helper()
	d, err := h.svc.SaveDraft(context.Background(), h.tenant, h.tenant, id, time.Minute)
	if err != nil {
		h.Fatal(err)
	}
	return d
}

func newNote(who Trainer) DraftRequest {
	return DraftRequest{
		Trainer: who, Folder: "001-kho", Name: "Xuất hàng", Work: "thêm quy trình xuất",
		Content: "---\ntags: [quyen/noi-bo]\nupdated: 2000-01-01\n---\nXem [[Nhập hàng]].",
		Index:   &VaultLine{"Mới", "- [[Xuất hàng]] — cách xuất"}, Map: &VaultLine{"1. Kho", "- [[Xuất hàng]]"},
	}
}

// anyone is a trainer without a department.
func (h *harness) anyone() Trainer { return h.trainer(Reader{Staff: true, GoogleUnlinked: true}) }

// changing is a draft that changes a place in "Nhập hàng", adding one of a new
// note.
func (h *harness) changing(find, replace string) Draft {
	h.Helper()
	d, code := h.draft(DraftRequest{Trainer: h.anyone(), NoteID: "nhaphang000001", Work: "sửa quy trình nhập", Edits: []Edit{{find, replace}}})
	if code != "" {
		h.Fatal(code)
	}
	return d
}

func (h *harness) adding() Draft {
	h.Helper()
	d, code := h.draft(newNote(h.anyone()))
	if code != "" {
		h.Fatal(code)
	}
	return d
}

// once runs then the next time the app asks Google for path.
func (h *harness) once(path string, then func()) {
	h.drive.set(func() {
		h.drive.onAsk = func(asked string) {
			if asked == path {
				h.drive.onAsk = nil
				then()
			}
		}
	})
}

func TestTrainerMakesANoteMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	if n := len(h.drive.files); n != 10 {
		t.Fatalf("the trial file stayed: %d files", n)
	}
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	d, code := h.draft(newNote(who))
	if code != "" {
		t.Fatal(code)
	}
	if want := "- 2030-01-10: [CQA] thêm quy trình xuất — [[Xuất hàng]] — quyền: quyen/noi-bo (An)"; d.LogLine != want {
		t.Errorf("log line %q", d.LogLine)
	}
	if h.drive.files[d.FileID] != nil || !d.Wider || d.Locked || d.Path != "001-Kho/Xuất hàng.md" {
		t.Fatalf("draft: %+v", d)
	}
	saved := h.save(d.ID)
	if saved.Status != models.NoteSaved || len(saved.Skipped) > 0 || saved.Content != "" || saved.Preview != "" {
		t.Fatalf("saved: %+v", saved)
	}
	if got, want := h.drive.textOf(d.FileID), "---\ntags: [quyen/noi-bo]\nupdated: 2030-01-10\n---\nXem [[Nhập hàng]].\n"; got != want {
		t.Errorf("note %q", got)
	}
	if got, want := h.drive.textOf("index000000001"), strings.NewReplacer("2029-12-01", "2030-01-10", "- *(Chưa có tài liệu)*", "- [[Xuất hàng]] — cách xuất").Replace(indexText); got != want {
		t.Errorf("INDEX %q", got)
	}
	if got := h.drive.textOf("moc00000000001"); got != mapText+"- [[Xuất hàng]]\n" {
		t.Errorf("MOC %q", got)
	}
	if got := h.drive.textOf("log00000000001"); got != logText+"\n## 2030-01-10\n"+d.LogLine+"\n" {
		t.Errorf("LOG %q", got)
	}
	h.wantReadable(d.FileID, "noi-bo", true)
	if h.text(d.FileID) == "" {
		t.Error("the note cannot be searched yet")
	}
	writes := h.drive.writes
	if again := h.save(d.ID); again.Status != models.NoteSaved || h.drive.writes != writes {
		t.Error("a second yes wrote again")
	}
	if _, code := h.draft(newNote(who)); code != "name_taken" {
		t.Errorf("a second note of the same name: %q", code)
	}
}

func TestTrainerChangesANoteMySQL(t *testing.T) {
	h := newVault(t)
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", "---\r\ntags: [quyen/noi-bo]\r\nupdated: 2029-01-01\r\n---\r\nKiểm đếm.\r\nKý biên bản.")
	h.syncNow()
	who := h.trainer(Reader{Staff: true, Department: "Kho vận", GoogleUnlinked: true})
	edit := DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "sửa bước ký", Edits: []Edit{{"Ký biên bản.", "Ký biên bản, chụp ảnh."}}}
	first, code := h.draft(edit)
	if code != "" || first.Wider || !strings.Contains(first.LogLine, "quyen/noi-bo giữ nguyên") || !strings.Contains(first.Preview, "+ Ký biên bản, chụp ảnh.") {
		t.Fatalf("%q %+v", code, first)
	}
	// The second draft goes on from the first, takes its place and closes the
	// note to the other departments.
	d, code := h.draft(DraftRequest{Trainer: who, DraftID: first.ID, Edits: []Edit{{"quyen/noi-bo", "quyen/kho-van"}}})
	if code != "" || d.Wider || d.Locked || !strings.Contains(d.LogLine, "quyen/noi-bo → quyen/kho-van") {
		t.Fatalf("%q %+v", code, d)
	}
	if old := h.save(first.ID); old.Status != models.NoteReplaced || h.drive.writes != 0 {
		t.Fatalf("a replaced draft was saved: %+v", old)
	}
	if saved := h.save(d.ID); saved.Status != models.NoteSaved || len(saved.Skipped) > 0 {
		t.Fatalf("saved: %+v", saved)
	}
	if got, want := h.drive.textOf("nhaphang000001"), "---\r\ntags: [quyen/kho-van]\r\nupdated: 2030-01-10\r\n---\r\nKiểm đếm.\r\nKý biên bản, chụp ảnh."; got != want {
		t.Errorf("note %q", got)
	}
	h.wantReadable("nhaphang000001", "noi-bo", false)
	h.wantReadable("nhaphang000001", "kho-van", true)
	if h.drive.textOf("index000000001") != indexText {
		t.Error("INDEX changed without a line for it")
	}

	// Someone else edits the note after it was drafted.
	edit.Edits = []Edit{{"Kiểm đếm.", "Kiểm đếm hai lần."}}
	d, _ = h.draft(edit)
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", tagged("quyen/kho-van", "Bản của người khác."))
	if saved := h.save(d.ID); saved.Status != models.NoteFailed || saved.Error != "note_changed" || !strings.Contains(h.drive.textOf("nhaphang000001"), "người khác") {
		t.Fatalf("saved over another change: %+v", saved)
	}
}

func TestDraftKeepsTheVaultRulesMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, Department: "kho vận", GoogleUnlinked: true})
	with := func(change func(*DraftRequest)) DraftRequest {
		req := newNote(who)
		change(&req)
		return req
	}
	tags := func(tags string) DraftRequest {
		return with(func(r *DraftRequest) { r.Content = "---\ntags: [" + tags + "]\n---\nNội dung." })
	}
	for name, c := range map[string]struct {
		req  DraftRequest
		want string
	}{
		"old rules":          {with(func(r *DraftRequest) { r.RulesVersion = "cũ" }), "read_rules_first"},
		"no folder":          {with(func(r *DraftRequest) { r.Folder = "Không có" }), "folder_not_found"},
		"root folder":        {with(func(r *DraftRequest) { r.Folder = "/" }), "folder_not_found"},
		"archive":            {with(func(r *DraftRequest) { r.Folder = "999-Archive" }), "folder_not_found"},
		"bad name":           {with(func(r *DraftRequest) { r.Name = "a/b" }), "name_invalid"},
		"hidden name taken":  {with(func(r *DraftRequest) { r.Name = "lương" }), "name_taken"},
		"no properties":      {with(func(r *DraftRequest) { r.Content = "Nội dung." }), "front_matter_invalid"},
		"no right":           {tags("chu-de"), "tag_missing"},
		"unknown right":      {tags("quyen/la-lung"), "tag_unknown"},
		"mixed rights":       {tags("quyen/noi-bo, quyen/kho-van"), "tag_conflict"},
		"pending and more":   {tags("quyen/cho-duyet, quyen/kho-van"), "tag_conflict"},
		"link to a secret":   {with(func(r *DraftRequest) { r.Content += "\n[[Lương]]" }), "link_not_found"},
		"link to nothing":    {with(func(r *DraftRequest) { r.Content += "\n[[Không có]]" }), "link_not_found"},
		"a key":              {with(func(r *DraftRequest) { r.Content += "\nAKIA" + strings.Repeat("A", 16) }), "secret"},
		"too long":           {with(func(r *DraftRequest) { r.Content += strings.Repeat("dài ", 2100) }), "too_long"},
		"not in INDEX":       {with(func(r *DraftRequest) { r.Index = nil }), "index_missing"},
		"no such heading":    {with(func(r *DraftRequest) { r.Index.Heading = "Lạ" }), "heading_not_found"},
		"another note there": {with(func(r *DraftRequest) { r.Index.Line = "- [[Nhập hàng]]" }), "line_invalid"},
		"a key in the line":  {with(func(r *DraftRequest) { r.Index.Line += " AKIA" + strings.Repeat("A", 16) }), "secret"},
		"already in INDEX": {DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "x", Edits: []Edit{{"Ký biên bản.", "Ký."}},
			Index: &VaultLine{"Kho", "- [[Nhập hàng]] — cách khác"}}, "already_listed"},
		"no work":          {with(func(r *DraftRequest) { r.Work = "" }), "work_invalid"},
		"hidden note":      {DraftRequest{Trainer: who, NoteID: "luong000000001", Work: "x", Edits: []Edit{{"a", "b"}}}, "not_found"},
		"rule file, named": {DraftRequest{Trainer: who, NoteID: "MEMORY", Work: "x", Edits: []Edit{{"a", "b"}}}, "rule_file"},
		"rule file":        {DraftRequest{Trainer: who, NoteID: "agents00000001", Work: "x", Edits: []Edit{{"a", "b"}}}, "rule_file"},
		"two departments":  {tags("quyen/ke-toan, quyen/kho-van"), ""},
		"right to decide":  {tags("quyen/cho-duyet"), ""},
	} {
		if d, code := h.draft(c.req); code != c.want {
			t.Errorf("%s: got %q, want %q", name, code, c.want)
		} else if name == "right to decide" && (d.Locked || d.Wider) || name == "two departments" && d.Locked {
			t.Errorf("%s: %+v", name, d)
		}
	}
	if h.drive.writes != 2 { // the trial file, made and deleted
		t.Errorf("%d writes without a yes", h.drive.writes)
	}
	var kept int64
	db.DB.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND status = ?", h.tenant, models.NoteDraft).Count(&kept)
	if kept != 1 {
		t.Errorf("%d drafts of one note", kept)
	}
}

func TestTrainerSeesOnlyWhatTheyMayMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	staff, accountant := h.trainer(Reader{Staff: true, GoogleUnlinked: true}), h.trainer(Reader{Staff: true, Department: "Kế toán", GoogleUnlinked: true})
	for _, c := range []struct {
		who    Trainer
		hidden int
	}{{staff, 1}, {accountant, 0}} {
		got, err := h.svc.VaultContents(ctx, h.tenant, c.who, VaultIndex)
		if err != nil || got.Hidden != c.hidden || strings.Contains(got.Text, "Lương") != (c.hidden == 0) || !strings.Contains(got.Text, "Nhập hàng") {
			t.Errorf("INDEX: %+v %v", got, err)
		}
	}
	if _, err := h.svc.ReadLive(ctx, h.tenant, staff, "luong000000001"); !errors.Is(err, ErrNoNote) {
		t.Errorf("read a closed note: %v", err)
	}
	if n, err := h.svc.ReadLive(ctx, h.tenant, accountant, "luong000000001"); err != nil || !strings.Contains(n.Text, "Lương tháng 1") {
		t.Errorf("own note: %v", err)
	}
	accountant.InZalo = true
	if _, err := h.svc.ReadLive(ctx, h.tenant, accountant, "luong000000001"); !errors.Is(err, ErrNoNote) {
		t.Errorf("a closed note was shown on Zalo: %v", err)
	}
	// The rights follow the text of this moment, not the last check.
	h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", tagged("quyen/ke-toan", "Đã khoá."))
	if _, err := h.svc.ReadLive(ctx, h.tenant, staff, "nhaphang000001"); !errors.Is(err, ErrNoNote) {
		t.Errorf("read a note that has just been closed: %v", err)
	}
	h.drive.note("outside0000001", "elsewhere00001", "Ngoài.md", tagged("quyen/noi-bo", "Ngoài kho."))
	if _, err := h.svc.ReadLive(ctx, h.tenant, staff, "outside0000001"); !errors.Is(err, ErrNoNote) {
		t.Errorf("read a file outside the vault: %v", err)
	}
	v, err := h.svc.Vault(ctx, h.tenant, staff)
	if err != nil || v.CanCreate || !slices.Equal(v.Folders, []string{"001-Kho"}) || !strings.Contains(v.Rules, "Luôn hỏi quyền") {
		t.Errorf("vault: %+v %v", v, err)
	}
	if _, code := h.draft(newNote(staff)); code != "cannot_create" {
		t.Errorf("a new note without an account: %q", code)
	}
}

func TestPendingNoteStaysWithItsAuthorMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	req := newNote(who)
	req.Content = tagged("quyen/cho-duyet", "Chưa chốt.")
	d, _ := h.draft(req)
	if saved := h.save(d.ID); saved.Status != models.NoteSaved || len(saved.Skipped) > 0 {
		t.Fatalf("saved: %+v", saved)
	}
	if _, err := h.svc.ReadLive(ctx, h.tenant, who, d.FileID); err != nil {
		t.Errorf("the author lost it: %v", err)
	}
	if again, code := h.draft(DraftRequest{Trainer: who, NoteID: d.FileID, Work: "sửa", Edits: []Edit{{"Chưa chốt.", "Vẫn chưa."}}}); code != "" || again.Locked {
		t.Errorf("the author is told they cannot read it: %q %+v", code, again)
	}
	other := who
	other.UserID = pkg.NewUUID()
	if _, err := h.svc.ReadLive(ctx, h.tenant, other, d.FileID); !errors.Is(err, ErrNoNote) {
		t.Errorf("someone else read it: %v", err)
	}
	if d, code := h.draft(DraftRequest{Trainer: who, NoteID: d.FileID, Work: "chốt quyền", Edits: []Edit{{"cho-duyet", "noi-bo"}}}); code != "" || !d.Wider {
		t.Errorf("deciding its right: %q %+v", code, d)
	}
}

func TestZaloDraftMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	who.InZalo = true
	d, code := h.draft(newNote(who))
	if code != "" || len(d.Code) != 4 || d.Turn != "turn" || !strings.HasPrefix(d.Preview, d.Path+"---\n") || !strings.HasSuffix(d.Preview, d.LogLine+d.Code) {
		t.Fatalf("%q %+v", code, d)
	}
	for _, by := range []string{pkg.NewUUID(), who.UserID} {
		if err := h.svc.ShowAgain(context.Background(), h.tenant, by, d.ID, "turn of "+by[:8]); err != nil {
			t.Fatal(err)
		}
	}
	if now, err := GetDraft(context.Background(), h.tenant, who.UserID, d.ID); err != nil || now.Turn != "turn of "+who.UserID[:8] || now.Preview != d.Preview {
		t.Errorf("shown again: %+v %v", now, err)
	}
	for name, change := range map[string]func(*DraftRequest){
		"customers":  func(r *DraftRequest) { r.Content = tagged("quyen/khach-hang", "Chào.") },
		"department": func(r *DraftRequest) { r.Content = tagged("quyen/ke-toan", "Lương.") },
		"undecided":  func(r *DraftRequest) { r.Content = tagged("quyen/cho-duyet", "Chưa chốt.") },
		"long":       func(r *DraftRequest) { r.Content += strings.Repeat("dài ", 500) },
		"long lines": func(r *DraftRequest) {
			r.Content += strings.Repeat("dài ", 250)
			r.Index.Line += strings.Repeat(" dài", 80)
			r.Map.Line += strings.Repeat(" dài", 80)
		},
	} {
		req := newNote(who)
		change(&req)
		if _, code := h.draft(req); code != "open_app" {
			t.Errorf("%s: %q", name, code)
		}
	}
	req := DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "đổi quyền", Edits: []Edit{{"quyen/noi-bo", "quyen/kho-van"}}}
	if _, code := h.draft(req); code != "open_app" {
		t.Errorf("rights changed on Zalo: %q", code)
	}
	waiting := func(inZalo bool, codes ...string) (n int) {
		t.Helper()
		found, err := h.svc.RecentDrafts(context.Background(), h.tenant, who.UserID, inZalo, 1)
		if codes != nil {
			found, err = h.svc.DraftsByCode(context.Background(), h.tenant, who.UserID, codes)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if f.ID == d.ID {
				n++
			}
		}
		return n
	}
	inApp := who
	inApp.InZalo = false
	h.clock = h.clock.Add(time.Second)
	if _, code := h.draft(DraftRequest{Trainer: inApp, NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}}); code != "" {
		t.Fatal(code)
	}
	if waiting(true) != 1 || waiting(false) != 0 || waiting(true, d.Code) != 1 || waiting(true, "0000", "") != 0 {
		t.Error("the draft of Zalo is not found by its code, behind one of the app")
	}
	// A yes sent in time may be read a little later: until then it is kept.
	h.clock = h.clock.Add(DraftTTL + lateYes - time.Second)
	h.svc.settleDue(context.Background())
	if kept, err := GetDraft(context.Background(), h.tenant, who.UserID, d.ID); err != nil || kept.Status != models.NoteDraft || kept.Content == "" {
		t.Errorf("a draft is dropped the moment its time is over: %+v, %v", kept, err)
	}
	h.clock = h.clock.Add(2 * time.Second)
	if late := h.save(d.ID); late.Status != models.NoteDraft || h.drive.files[d.FileID] != nil {
		t.Errorf("a draft was saved too late: %+v", late)
	}
	h.svc.settleDue(context.Background())
	if late := h.save(d.ID); late.Status != models.NoteExpired || late.Content != "" {
		t.Errorf("the draft stayed: %+v", late)
	}
}

func TestSaveGoesOnAfterAnOutageMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	d, _ := h.draft(newNote(who))
	// The note is made, then Google is down for the vault's own files.
	h.drive.set(func() { h.drive.failWrite, h.drive.goodWrites = http.StatusServiceUnavailable, 1 })
	saved := h.save(d.ID)
	if saved.Status != models.NoteSaving || !saved.HasDone(StepNote) || saved.HasDone(StepLog) {
		t.Fatalf("during the outage: %+v", saved)
	}
	h.drive.set(func() { h.drive.failWrite = 0 })
	h.svc.settleDue(context.Background())
	if d := h.save(d.ID); d.Status != models.NoteSaving {
		t.Fatalf("tried again too early: %+v", d)
	}
	h.clock = h.clock.Add(3 * time.Minute)
	h.svc.settleDue(context.Background())
	if saved = h.save(d.ID); saved.Status != models.NoteSaved || len(saved.Skipped) > 0 {
		t.Fatalf("after the outage: %+v", saved)
	}
	h.wantOnce("Xuất hàng.md", d.LogLine)
}

// A draft can be agreed to while the bot is making the next one from it. The
// next one must not take the note that is being written for its own.
func TestDraftIsNotMadeFromOneThatIsBeingSavedMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	first, _ := h.draft(newNote(who))
	next := newNote(who)
	next.DraftID, next.Content, next.RulesVersion = first.ID, strings.Replace(next.Content, "Xem", "Đọc", 1), h.rulesNow(who)
	// The yes comes when the draft has been read but not yet replaced.
	h.drive.set(func() {
		h.drive.onRead = func(id string) {
			if id == "moc00000000001" {
				h.drive.onRead = nil
				db.DB.Model(&models.DriveNoteDraft{}).Where("id = ?", first.ID).Update("status", models.NoteSaving)
			}
		}
	})
	if _, code := h.draft(next); code != "draft_closed" {
		t.Fatalf("a draft from one that is being saved: %q", code)
	}
	var waiting int64
	db.DB.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND status = ?", h.tenant, models.NoteDraft).Count(&waiting)
	if waiting != 0 {
		t.Errorf("%d drafts wait", waiting)
	}
}

func TestSaveEndsWhenEveryAttemptBreaksOffMySQL(t *testing.T) {
	h := newVault(t)
	d, code := h.draft(DraftRequest{Trainer: h.trainer(Reader{Staff: true, GoogleUnlinked: true}), NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}})
	if code != "" {
		t.Fatal(code)
	}
	if err := db.DB.Model(&models.DriveNoteDraft{}).Where("id = ?", d.ID).
		Updates(map[string]any{"status": models.NoteSaving, "attempts": maxSaveAttempts, "next_try_at": h.clock}).Error; err != nil {
		t.Fatal(err)
	}
	h.svc.settleDue(context.Background())
	if got := h.save(d.ID); got.Status != models.NoteFailed || got.Error != ErrInternal || h.drive.writes != 0 {
		t.Fatalf("%+v", got)
	}
}

// The activity log has more readers than some notes.
func TestActivityLogNamesOnlyOpenNotesMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	if err := db.DB.AutoMigrate(&models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", h.tenant).Delete(&models.ActivityLog{}) })
	who := h.trainer(Reader{Staff: true, Department: "kế toán", GoogleUnlinked: true})
	logged := func(req DraftRequest) string {
		t.Helper()
		d, code := h.draft(req)
		if code != "" {
			t.Fatal(code)
		}
		h.save(d.ID)
		var row models.ActivityLog
		if err := db.DB.Take(&row, "tenant_id = ? AND resource_id = ?", h.tenant, d.FileID).Error; err != nil {
			t.Fatal(err)
		}
		return row.Detail
	}
	if got := logged(newNote(who)); got != "001-Kho/Xuất hàng.md" {
		t.Errorf("an open note: %q", got)
	}
	if got := logged(DraftRequest{Trainer: who, NoteID: "luong000000001", Work: "mở ghi chú", Edits: []Edit{{"quyen/ke-toan", "quyen/noi-bo"}}}); got != "" {
		t.Errorf("a note that was closed until now: %q", got)
	}
}

func (h *harness) wantOnce(name, logged string) {
	h.Helper()
	made := 0
	for _, f := range h.drive.files {
		if f.Name == name {
			made++
		}
	}
	for id, line := range map[string]string{"index000000001": "- [[Xuất hàng]]", "moc00000000001": "- [[Xuất hàng]]", "log00000000001": logged} {
		if n := strings.Count(h.drive.textOf(id), line); n != 1 {
			h.Errorf("%s has the line %d times", id, n)
		}
	}
	if made != 1 {
		h.Errorf("%d notes were made", made)
	}
}

func TestSaveWritesOnceWhenAnswersAreLostMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	d, _ := h.draft(newNote(h.trainer(Reader{Staff: true, GoogleUnlinked: true})))
	h.drive.set(func() { h.drive.failWrite, h.drive.lateWrite = http.StatusServiceUnavailable, true })
	if saved := h.save(d.ID); saved.Status != models.NoteSaved || len(saved.Skipped) > 0 {
		t.Fatalf("saved: %+v", saved)
	}
	h.wantOnce("Xuất hàng.md", d.LogLine)
}

func (h *harness) remap(tag, audience string, departments ...string) {
	h.Helper()
	if err := db.DB.Save(&models.KnowledgeAccessTag{TenantID: h.tenant, Tag: tag, Audience: audience, Departments: departments, CreatedAt: time.Now()}).Error; err != nil {
		h.Fatal(err)
	}
}

// What the person agreed to is the text, where it goes and who gets to read it:
// the app and Google Drive may have changed the last two since.
func TestSaveKeepsToWhatWasShownMySQL(t *testing.T) {
	who := Reader{Staff: true, GoogleUnlinked: true}
	edit := DraftRequest{NoteID: "nhaphang000001", Work: "sửa bước ký", Edits: []Edit{{"Ký biên bản.", "Ký."}}}
	for name, c := range map[string]struct {
		change    func(h *harness)
		add, edit string // why it is not written
	}{
		"the tag opens to customers": {func(h *harness) { h.remap("noi-bo", models.AccessExternal) }, "rights_changed", "rights_changed"},
		"the tag opens to fewer":     {func(h *harness) { h.remap("noi-bo", models.AccessDepartment, "kho vận") }, "rights_changed", "rights_changed"},
		"another tag changes":        {func(h *harness) { h.remap("ke-toan", models.AccessExternal) }, "", ""},
		"the folder leaves the vault": {func(h *harness) { h.drive.folder("folderkho00001", "elsewhere00001", "001-Kho") },
			"folder_gone", "note_changed"},
		"a folder above it leaves the vault": {func(h *harness) {
			h.drive.folder("outside0000001", "elsewhere00001", "Ngoài")
			h.drive.folder("folderkho00001", "outside0000001", "001-Kho")
		}, "folder_gone", "note_changed"},
		"the folder is thrown away": {func(h *harness) { h.drive.set(func() { h.drive.files["folderkho00001"].Trashed = true }) }, "folder_gone", "note_changed"},
		"the folder is archived":    {func(h *harness) { h.drive.folder("folderkho00001", testRoot, "999-Kho") }, "folder_archived", "folder_archived"},
		"a folder above it is archived": {func(h *harness) { h.drive.folder("folderkho00001", "folderold00001", "001-Kho") },
			"folder_archived", "folder_archived"},
		"the folder moves within the vault": {func(h *harness) {
			h.drive.folder("inside00000001", testRoot, "002-Khối")
			h.drive.folder("folderkho00001", "inside00000001", "001-Kho")
		}, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newVault(t)
			h.withAuthor()
			add, change := newNote(h.trainer(who)), edit
			change.Trainer = h.trainer(who)
			created, code := h.draft(add)
			edited, code2 := h.draft(change)
			if code+code2 != "" {
				t.Fatal(code, code2)
			}
			c.change(h)
			for _, d := range []struct{ id, file, want string }{{created.ID, created.FileID, c.add}, {edited.ID, edited.FileID, c.edit}} {
				before := h.drive.textOf(d.file)
				status := models.NoteSaved
				if d.want != "" {
					status = models.NoteFailed
				}
				if saved := h.save(d.id); saved.Status != status || saved.Error != d.want || (h.drive.textOf(d.file) == before) != (d.want != "") {
					t.Errorf("%s: %s %q, text %q", saved.Path, saved.Status, saved.Error, h.drive.textOf(d.file))
				}
			}
		})
	}
}

func TestSaveTellsWhatItCouldNotWriteMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	d, _ := h.draft(newNote(who))
	h.drive.note("index000000001", testRoot, "INDEX.md", "## Khác\n")
	saved := h.save(d.ID)
	if saved.Status != models.NoteSaved || saved.WhySkipped(StepIndex) != "heading_not_found" || !saved.HasDone(StepLog) || !saved.HasDone(StepLoad) {
		t.Fatalf("saved: %+v", saved)
	}
	// While the sync has the vault, only the copy for the bots waits.
	if err := db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", h.tenant).
		Updates(map[string]any{"lease_token": "x", "lease_until": h.clock.Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	d, code := h.draft(DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}})
	if code != "" {
		t.Fatal(code)
	}
	if saved = h.save(d.ID); saved.Status != models.NoteSaving || !saved.HasDone(StepNote) || !saved.HasDone(StepLog) || saved.HasDone(StepLoad) {
		t.Fatalf("saved: %+v", saved)
	}
}

func TestNoteAuthorMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	account := NewAuthor{FolderID: testRoot, Subject: h.tenant, Email: "a@example.com", RefreshToken: "r"}
	h.drive.set(func() { h.drive.failWrite = http.StatusNotFound })
	if err := h.svc.ConnectAuthor(ctx, h.tenant, account); CodeOf(err) != ErrAuthorScope {
		t.Errorf("an account that may not make files: %v", err)
	}
	h.drive.set(func() { h.drive.failWrite, h.drive.readOnly = 0, true })
	if err := h.svc.ConnectAuthor(ctx, h.tenant, account); CodeOf(err) != ErrAuthorHidden || len(h.drive.files) != 10 {
		t.Errorf("a file the service account cannot change: %v, %d files", err, len(h.drive.files))
	}
	if ok, err := h.svc.CanEdit(ctx, h.tenant); ok || err != nil {
		t.Errorf("can edit a folder it only reads: %v %v", ok, err)
	}
	h.drive.set(func() { h.drive.readOnly = false })
	other := account
	other.FolderID = "anotherfolder1"
	if err := h.svc.ConnectAuthor(ctx, h.tenant, other); !errors.Is(err, ErrNotConnected) {
		t.Errorf("another folder: %v", err)
	}
	h.withAuthor()
	h.drive.folder("folderkhac0001", "", "Kho khác")
	if err := h.svc.Connect(ctx, h.tenant, nil, "folderkhac0001", DefaultSettings); err != nil {
		t.Fatal(err)
	}
	if a, err := GetAuthor(ctx, h.tenant); a != nil || err != nil {
		t.Errorf("the account of another folder stayed: %+v %v", a, err)
	}
	if err := h.svc.Connect(ctx, h.tenant, nil, testRoot, DefaultSettings); err != nil {
		t.Fatal(err)
	}
	h.syncNow()
	h.withAuthor()
	who := h.trainer(Reader{Staff: true, GoogleUnlinked: true})
	h.drive.set(func() { h.drive.noSignIn = "invalid_grant" })
	if _, code := h.draft(newNote(who)); code != "cannot_create" {
		t.Errorf("a sign-in that ended: %q", code)
	}
	a, err := GetAuthor(ctx, h.tenant)
	if err != nil || a.Error != ErrAuthor || AuthorWorks(h.source(), a) {
		t.Errorf("author: %+v %v", a, err)
	}
	if err := h.svc.Disconnect(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if a, err := GetAuthor(ctx, h.tenant); a != nil || err != nil {
		t.Errorf("the sign-in outlived the connection: %+v %v", a, err)
	}
	if _, err := h.svc.Vault(ctx, h.tenant, who); !errors.Is(err, ErrNotConnected) {
		t.Errorf("a vault without a connection: %v", err)
	}
	gone := Trainer{UserID: h.tenant, Asker: func(*gorm.DB) (Reader, error) { return Reader{}, gorm.ErrRecordNotFound }}
	if _, err := h.svc.Vault(ctx, h.tenant, gone); err == nil {
		t.Error("someone who left read the rules")
	}
}

// People who train the vault hear that it can only be read before they agree
// to a draft, and still read it then.
func TestVaultThatCanOnlyBeReadMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	for _, c := range []struct {
		readOnly, down bool
		want           bool
	}{{false, false, true}, {true, false, false}, {true, true, true}} {
		h.drive.set(func() {
			h.drive.readOnly, h.drive.downAt = c.readOnly, ""
			if c.down {
				h.drive.downAt = "/files/" + testRoot
			}
		})
		v, err := h.svc.Vault(context.Background(), h.tenant, h.anyone())
		if err != nil || v.CanEdit != c.want || v.CanCreate != c.want || !strings.Contains(v.Rules, "Luôn hỏi quyền") {
			t.Errorf("only read %v, no answer %v: %+v %v", c.readOnly, c.down, v, err)
		}
		// Nobody is asked to agree to what cannot be saved.
		_, code := h.draft(DraftRequest{Trainer: h.anyone(), NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}})
		if refused := code == "read_only"; refused == c.want {
			t.Errorf("only read %v, no answer %v: a draft gives %q", c.readOnly, c.down, code)
		}
	}
}

// With a page to show it on, Zalo also takes what is too long for it, what
// customers read and what changes the readers. None of these has a code that a
// message could answer, and only whose draft it is sees it.
func TestDraftOnPageMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	ctx := context.Background()
	who := h.anyone()
	who.InZalo, who.Page = true, true
	draft := func(req DraftRequest) (Draft, string) {
		t.Helper()
		req.ShowLink = func(d Draft) string { return "LINK " + d.ID + " " + d.Code }
		return h.draft(req)
	}
	if d, code := draft(newNote(who)); code != "" || len(d.Code) != 4 || strings.HasPrefix(d.Preview, "LINK") || d.Notice != "" {
		t.Fatalf("one that fits is agreed to by code: %q %+v", code, d)
	}
	for name, change := range map[string]func(*DraftRequest){
		"department": func(r *DraftRequest) { r.Content = tagged("quyen/ke-toan", "Lương.") },
		"undecided":  func(r *DraftRequest) { r.Content = tagged("quyen/cho-duyet", "Chưa chốt.") },
	} {
		req := newNote(who)
		change(&req)
		if _, code := draft(req); code != "open_app" {
			t.Errorf("%s: %q", name, code)
		}
	}
	inApp := h.anyone()
	page := func(name string, req DraftRequest) Draft {
		t.Helper()
		d, code := draft(req)
		if code != "" || d.Code != models.NoteOnPage || d.Turn != "turn" || d.Notice != "LINK "+d.ID+" page" || strings.HasPrefix(d.Preview, "LINK") {
			t.Fatalf("%s: %q %+v", name, code, d)
		}
		shown, err := h.svc.DraftOnPage(ctx, h.tenant, inApp, d.ID)
		if err != nil || shown.Preview != d.Preview || !slices.EqualFunc(shown.After, d.After, func(a, b models.KnowledgeAccessTag) bool { return a.Tag == b.Tag }) || shown.LogLine != d.LogLine || shown.Wider != d.Wider {
			t.Errorf("%s on the page: %+v, %v", name, shown, err)
		}
		if found, err := h.svc.DraftsByCode(ctx, h.tenant, who.UserID, []string{"4821", models.NoteOnPage[:1]}); err != nil || len(found) != 0 {
			t.Errorf("%s has a code: %+v, %v", name, found, err)
		}
		other := inApp
		other.UserID = pkg.NewUUID()
		if _, err := h.svc.DraftOnPage(ctx, h.tenant, other, d.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("%s for a colleague: %v", name, err)
		}
		return d
	}
	customers := newNote(who)
	customers.Content = tagged("quyen/khach-hang", "Chào.")
	page("customers", customers)
	moved := page("moved", DraftRequest{Trainer: who, NoteID: "nhaphang000001", Work: "mở cho khách", Edits: []Edit{{"quyen/noi-bo", "quyen/khach-hang"}}})
	if saved := h.save(moved.ID); saved.Status != models.NoteSaved || !strings.Contains(h.drive.textOf("nhaphang000001"), "quyen/khach-hang") {
		t.Errorf("saved from the page: %+v", saved)
	}
	if done, err := h.svc.DraftOnPage(ctx, h.tenant, inApp, moved.ID); err != nil || done.Status != models.NoteSaved || done.Content != "" {
		t.Errorf("after it was saved: %+v, %v", done, err)
	}
	long := newNote(who)
	long.Content += strings.Repeat("dài ", 500)
	d := page("long", long)
	for i, want := range []bool{true, false} {
		if dropped, err := DropDraft(ctx, h.tenant, who.UserID, d.ID); err != nil || dropped != want {
			t.Errorf("turned down, time %d: %t, %v", i+1, dropped, err)
		}
	}
	if gone, err := GetDraft(ctx, h.tenant, who.UserID, d.ID); err != nil || gone.Status != models.NoteExpired || gone.Content != "" || gone.Notice != "" {
		t.Errorf("turned down: %+v, %v", gone, err)
	}
	// Who the readers are may change while the page is open.
	d = page("long", long)
	if err := db.DB.Model(&models.KnowledgeAccessTag{}).Where("tenant_id = ? AND tag = ?", h.tenant, "noi-bo").Update("audience", models.AccessExternal).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DraftOnPage(ctx, h.tenant, inApp, d.ID); refusalCode(err) != "rights_changed" {
		t.Errorf("the readers changed: %v", err)
	}
	// One of the app has its card there, not here.
	if d, code := h.draft(DraftRequest{Trainer: inApp, NoteID: "nhaphang000001", Work: "sửa", Edits: []Edit{{"Ký biên bản.", "Ký."}}}); code != "" {
		t.Fatal(code)
	} else if _, err := h.svc.DraftOnPage(ctx, h.tenant, inApp, d.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("a draft of the app: %v", err)
	}
}

// The vault's own files have no rights and open as no note. The bot is told how
// to read them instead of that there is no such note.
func TestRuleFilesAreNoNotesMySQL(t *testing.T) {
	h := newVault(t)
	h.drive.note("memory00000002", "folderkho00001", "MEMORY.md", "# Khác")
	h.syncNow()
	zalo := h.anyone()
	zalo.InZalo = true
	for _, who := range []Trainer{h.anyone(), zalo} {
		for id, want := range map[string]string{"memory00000001": "file=MEMORY", "MEMORY": "file=MEMORY", " agents.md ": "file=AGENTS", "index000000001": "file=INDEX",
			"https://drive.google.com/file/d/moc00000000001/view": "file=MOC", "LOG.md": "App tự ghi"} {
			_, err := h.svc.ReadLive(context.Background(), h.tenant, who, id)
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != "rule_file" || !strings.Contains(refusal.Message, want) {
				t.Errorf("on Zalo %t, %q: %v, %+v", who.InZalo, id, err, refusal)
			}
		}
		// One of that name elsewhere is a note like any other.
		for _, id := range []string{"memory00000002", "luong000000001", "Lương"} {
			if _, err := h.svc.ReadLive(context.Background(), h.tenant, who, id); !errors.Is(err, ErrNoNote) {
				t.Errorf("on Zalo %t, %q: %v", who.InZalo, id, err)
			}
		}
	}
}
