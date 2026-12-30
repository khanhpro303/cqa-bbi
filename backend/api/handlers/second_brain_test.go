package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// vaultStub answers for the vault. Drafts live in MySQL when db is set, as
// those of the vault do.
type vaultStub struct {
	vault  drivekb.Vault
	index  drivekb.Contents
	notes  map[string]drivekb.LiveNote
	found  drivekb.SearchResult
	drafts []models.DriveNoteDraft
	// asked are the drafts asked for, draft answers them.
	asked []drivekb.DraftRequest
	draft func(drivekb.DraftRequest) (drivekb.Draft, error)
	save  func(id string) (models.DriveNoteDraft, error)
	saved []string
	shown []string
	who   []drivekb.Trainer
	// page answers for a draft behind a link.
	page func(who drivekb.Trainer, id string) (drivekb.Draft, error)
}

func (v *vaultStub) DraftOnPage(_ context.Context, _ string, who drivekb.Trainer, id string) (drivekb.Draft, error) {
	if v.page == nil {
		return drivekb.Draft{}, gorm.ErrRecordNotFound
	}
	return v.page(who, id)
}

func (v *vaultStub) Vault(_ context.Context, _ string, who drivekb.Trainer) (drivekb.Vault, error) {
	return v.vault, nil
}

func (v *vaultStub) VaultContents(_ context.Context, _ string, _ drivekb.Trainer, name string) (drivekb.Contents, error) {
	if name != drivekb.VaultIndex {
		return drivekb.Contents{}, &drivekb.Refusal{Code: "not_found", Message: "Không có file " + name}
	}
	return v.index, nil
}

func (v *vaultStub) ReadLive(_ context.Context, _ string, who drivekb.Trainer, id string) (drivekb.LiveNote, error) {
	v.who = append(v.who, who)
	if id == "MEMORY" { // as drivekb does
		return drivekb.LiveNote{}, &drivekb.Refusal{Code: "rule_file", Message: "file=MEMORY"}
	}
	note, ok := v.notes[id]
	if !ok || (who.InZalo && !note.Open) {
		return drivekb.LiveNote{}, drivekb.ErrNoNote
	}
	return note, nil
}

func (v *vaultStub) SearchNotes(context.Context, string, drivekb.Trainer, string, string, int) (drivekb.SearchResult, error) {
	return v.found, nil
}

func (v *vaultStub) DraftNote(_ context.Context, _ string, req drivekb.DraftRequest) (drivekb.Draft, error) {
	v.asked = append(v.asked, req)
	return v.draft(req)
}

func (v *vaultStub) RecentDrafts(_ context.Context, _, _ string, inZalo bool, _ int) ([]models.DriveNoteDraft, error) {
	return slices.DeleteFunc(slices.Clone(v.drafts), func(d models.DriveNoteDraft) bool { return inZalo && d.Code == "" }), nil
}

func (v *vaultStub) DraftsByCode(_ context.Context, _, _ string, codes []string) ([]models.DriveNoteDraft, error) {
	return slices.DeleteFunc(slices.Clone(v.drafts), func(d models.DriveNoteDraft) bool { return !slices.Contains(codes, d.Code) }), nil
}

func (v *vaultStub) ShowAgain(_ context.Context, _, _, id, turn string) error {
	v.shown = append(v.shown, id+" "+turn)
	return nil
}

func (v *vaultStub) SaveDraft(_ context.Context, _, _, id string, _ time.Duration) (models.DriveNoteDraft, error) {
	v.saved = append(v.saved, id)
	return v.save(id)
}

// useVault puts v in the place of Google Drive.
func useVault(t *testing.T, v noteVault) {
	t.Helper()
	was := openNoteVault
	openNoteVault = func() (noteVault, error) { return v, nil }
	t.Cleanup(func() { openNoteVault = was })
}

func openVault(t *testing.T, v noteVault) (vaultOpening, int) {
	t.Helper()
	body, err := secondBrain{vault: v}.read(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return body.(vaultOpening), jsonLetters(body)
}

// The first answer holds all that the bot works by: how to write such notes
// and what the vault itself asks for.
func TestSecondBrainOpensWithAllItNeeds(t *testing.T) {
	purpose := "Quy trình chung"
	v := &vaultStub{
		vault: drivekb.Vault{Rules: "# Nguyên tắc\n> Hỏi quyền trước khi ghi", Memory: "Phòng ban: Kho", RulesVersion: "abc", Folders: []string{"01-quy-trinh"}, CanEdit: true, CanCreate: true,
			Tags: []models.KnowledgeAccessTag{{Tag: "noi-bo", Audience: models.AccessInternal, Purpose: &purpose}, {Tag: "kho", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"kho"}}}},
		index:  drivekb.Contents{Text: "### Quy trình\n- [[Đổi trả]] — cách đổi", Hidden: 2},
		drafts: []models.DriveNoteDraft{{ID: "d1", Status: models.NoteDraft, Path: "01-quy-trinh/Đổi trả.md", ExpiresAt: time.Now().Add(time.Hour)}},
	}
	out, _ := openVault(t, v)
	if out.Skill != engine.TaskPromptText("", engine.PromptSecondBrainSkill) || !strings.Contains(out.Skill, "[[Tên file]]") || !strings.Contains(out.Skill, "AGENTS.md") {
		t.Errorf("skill = %q", out.Skill)
	}
	if out.Rules != v.vault.Rules || out.Memory != v.vault.Memory || out.Index != v.index.Text || out.RulesVersion != "abc" || !slices.Equal(out.Folders, v.vault.Folders) {
		t.Errorf("the vault = %+v", out)
	}
	if want := []vaultTag{{"quyen/noi-bo", "mọi nhân viên", purpose}, {"quyen/kho", "chỉ nhân viên bộ phận kho", ""}, {"quyen/cho-duyet", "chưa ai đọc được, dùng khi chưa chốt quyền", ""}}; !slices.Equal(out.AccessTags, want) {
		t.Errorf("tags = %v", out.AccessTags)
	}
	if len(out.Drafts) != 1 || out.Drafts[0]["status"] != noteWaiting || !strings.Contains(out.Next, "2 dòng") || strings.Contains(out.Next, "chưa tạo được ghi chú mới") {
		t.Errorf("drafts = %v, next = %q", out.Drafts, out.Next)
	}
	for _, want := range []string{"không cho bạn sửa AGENTS.md và MEMORY.md", "đừng hỏi quyền đọc", "phong-ban", "Đồng bộ ngay"} {
		if !strings.Contains(out.Note, want) {
			t.Errorf("note does not say %q: %s", want, out.Note)
		}
	}
	if text := vaultJSON(out); strings.Contains(text, `\u003e`) || !json.Valid([]byte(text)) {
		t.Errorf("answer = %s", text)
	}
	v.vault.CanCreate = false
	if out, _ = openVault(t, v); !strings.Contains(out.Next, "chưa tạo được ghi chú mới") || strings.Contains(out.Next, "Zalo") {
		t.Errorf("without an author, next = %q", out.Next)
	}
	v.vault.CanEdit = false
	if out, _ = openVault(t, v); !strings.Contains(out.Next, "chỉ xem được thư mục") || strings.Contains(out.Next, "chưa tạo được ghi chú mới") || out.Rules == "" {
		t.Errorf("a folder that can only be read, next = %q", out.Next)
	}
	v.vault.Folders = strings.Split(strings.Repeat("thư mục,", maxVaultFolders+1), ",")
	if out, _ = openVault(t, v); len(out.Folders) != maxVaultFolders || out.FoldersLeft != 2 || !strings.Contains(out.Next, "còn 2 thư mục") {
		t.Errorf("%d folders, %d left out, next = %q", len(out.Folders), out.FoldersLeft, out.Next)
	}
}

// What the company wants kept goes into the vault, in either chat, and not into
// the bot's own memory. Changes to one note come in one draft.
func TestSecondBrainToolsSayWhenToUseThem(t *testing.T) {
	for _, inZalo := range []bool{false, true} {
		tools := secondBrainTools(inZalo)
		if read := tools[0].Description; !strings.Contains(read, `Người dùng nhờ "ghi nhớ", "nhớ giúp", "lưu lại" một quy định, quy trình hay thông tin chung của công ty`) || !strings.Contains(read, "không gọi remember") || !strings.Contains(read, "khi họ nói rõ muốn bot nhớ hoặc làm theo cho cả công ty") {
			t.Errorf("on Zalo %t: %s", inZalo, read)
		}
		if read := tools[0].Description; !strings.Contains(read, `"Nạp vào tri thức"`) || strings.Contains(read, "read_file") == inZalo || strings.Contains(read, "sent_files") != inZalo || strings.Contains(vaultJSON(tools), "file_id") != inZalo {
			t.Errorf("on Zalo %t, a file: %s", inZalo, read)
		}
		if draft := tools[1].Description; !strings.Contains(draft, "Mọi chỗ sửa trong cùng một ghi chú gộp vào một lần gọi") {
			t.Errorf("on Zalo %t: %s", inZalo, draft)
		}
	}
	if skill := engine.TaskPromptText("", engine.PromptSecondBrainSkill); !strings.Contains(skill, "đọc file=MOC trước rồi mới truyền moc") {
		t.Error("the skill does not say where the headings of MOC are")
	}
}

// On Zalo the bot offers only the rights that a note may have there.
func TestSecondBrainOffersTheRightsOfTheChatMySQL(t *testing.T) {
	staff := models.KnowledgeAccessTag{Tag: "noi-bo", Audience: models.AccessInternal}
	kho := models.KnowledgeAccessTag{Tag: "kho", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"kho"}}
	guests := models.KnowledgeAccessTag{Tag: "khach", Audience: models.AccessExternal}
	pending := models.KnowledgeAccessTag{Tag: drivekb.PendingTag, Audience: models.AccessInternal}
	v := &vaultStub{vault: drivekb.Vault{Rules: "x", RulesVersion: "abc", CanEdit: true, CanCreate: true, Tags: []models.KnowledgeAccessTag{kho, staff, guests, pending}}}
	person := workspacePerson{tenantID: newTaskERPFixture(t, nil).tenant}
	open := func(inZalo bool) vaultOpening {
		t.Helper()
		body, err := secondBrain{vault: v, person: person, inZalo: inZalo}.read(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return body.(vaultOpening)
	}
	if out := open(false); len(out.AccessTags) != 4 {
		t.Errorf("in the app: %v", out.AccessTags)
	}
	if out := open(true); !slices.Equal(out.AccessTags, []vaultTag{{"quyen/noi-bo", "mọi nhân viên", ""}}) {
		t.Errorf("on Zalo: %v", out.AccessTags)
	}
	v.vault.Tags = []models.KnowledgeAccessTag{kho}
	if out := open(true); len(out.AccessTags) != 0 || !strings.Contains(out.Next, "chưa ghi được gì trên Zalo: mời người dùng nhắn ở Hỏi CQA") || !strings.Contains(vaultJSON(out), `"access_tags":[]`) {
		t.Errorf("without a right for all staff: %v, %q", out.AccessTags, out.Next)
	}
}

// Whatever is left out of the first answer, it says so and how to go on.
func TestSecondBrainSaysWhatItLeftOut(t *testing.T) {
	const ready = "Bạn đã có đủ kỹ năng và nguyên tắc"
	index := "# Mục lục\n" + strings.Repeat("- [[Ghi chú]] — mô tả\n", 1500)
	v := &vaultStub{vault: drivekb.Vault{Rules: "ngắn", Memory: "ngắn", RulesVersion: "abc", CanEdit: true, CanCreate: true}, index: drivekb.Contents{Text: index, Hidden: 3}}
	out, size := openVault(t, v)
	if n := len([]rune(out.Index)); n < 7000 || n > 8000 || size > 20000 || out.IndexNext == 0 || !strings.Contains(out.Next, fmt.Sprintf("file=INDEX, from=%d", out.IndexNext)) || !strings.Contains(out.Next, "search_drive") {
		t.Errorf("%d characters of the index, %d in all, next = %q", n, size, out.Next)
	}
	if !strings.HasPrefix(out.Next, ready) || !strings.Contains(out.Next, "index đã bỏ 3 dòng: dòng về ghi chú không hiện được ở đây, hoặc dòng không có liên kết.") {
		t.Errorf("next = %q", out.Next)
	}
	long := strings.Repeat("nguyên tắc dài\n", 2000)
	for name, vault := range map[string]drivekb.Vault{"rules": {Rules: long, Memory: "ngắn"}, "memory": {Rules: "ngắn", Memory: long}} {
		v.vault = vault
		if out, _ := openVault(t, v); strings.Contains(out.Next, ready) || !strings.Contains(out.Next, name+" còn phần sau") {
			t.Errorf("%s cut: next = %q", name, out.Next)
		}
	}
	// All of it at once still fits.
	v.vault = drivekb.Vault{CanEdit: true, Rules: long, Memory: long, Folders: strings.Split(strings.Repeat("thư mục,", maxVaultFolders+1), ",")}
	for _, inZalo := range []bool{false, true} {
		body, err := secondBrain{vault: v, inZalo: inZalo}.read(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if next := len([]rune(body.(vaultOpening).Next)); next > maxVaultNext || jsonLetters(body) > maxVaultAnswer {
			t.Errorf("on Zalo %t: %d characters, next takes %d", inZalo, jsonLetters(body), next)
		}
	}
	contents, err := secondBrain{vault: v}.file(t.Context(), "INDEX", 0)
	if err != nil || !strings.Contains(contents.(vaultFile).Note, "INDEX.md đã bỏ 3 dòng") {
		t.Errorf("INDEX = %+v, %v", contents.(vaultFile).Note, err)
	}
}

// A vault that does not fit in one answer is read on, and nothing can be
// drafted by rules that were read in part.
func TestSecondBrainReadsLongRulesToTheEnd(t *testing.T) {
	line := strings.Repeat("nguyên tắc \"dài\" ", 8) + "\n"
	v := &vaultStub{vault: drivekb.Vault{Rules: strings.Repeat(line, 260), Memory: strings.Repeat(line, 120), RulesVersion: "abc", CanEdit: true},
		index: drivekb.Contents{Text: strings.Repeat("- [[Ghi chú]] — mô tả\n", 1500)}}
	out, size := openVault(t, v)
	if size > maxVaultAnswer || out.RulesNext == 0 || out.MemoryNext == 0 || out.IndexNext == 0 || out.RulesVersion != "" {
		t.Fatalf("%d characters, next %d %d %d, version %q", size, out.RulesNext, out.MemoryNext, out.IndexNext, out.RulesVersion)
	}
	for name, read := range map[string]struct {
		whole, text string
		from        int
	}{"AGENTS": {v.vault.Rules, out.Rules, out.RulesNext}, "MEMORY": {v.vault.Memory, out.Memory, out.MemoryNext}, "INDEX": {v.index.Text, out.Index, out.IndexNext}} {
		version := ""
		for from, pages := read.from, 0; from > 0 && pages < 10; pages++ {
			if version != "" {
				t.Errorf("%s: a version before the end", name)
			}
			raw, _ := json.Marshal(from)
			body, err := secondBrain{vault: v}.read(t.Context(), map[string]json.RawMessage{"file": json.RawMessage(`"` + name + `"`), "from": raw})
			if err != nil {
				t.Fatal(err)
			}
			page := body.(vaultFile)
			if jsonLetters(page) > maxVaultAnswer {
				t.Errorf("%s: a page of %d characters", name, jsonLetters(page))
			}
			read.text, from, version = read.text+page.Text, page.Next, page.RulesVersion
		}
		if read.text != read.whole || (version == "abc") != (name == "AGENTS") {
			t.Errorf("%s: %d of %d characters, version %q", name, len(read.text), len(read.whole), version)
		}
	}
}

// What only some may read never shows in Zalo, and the app says who may.
func TestSecondBrainNotesFitTheChatMySQL(t *testing.T) {
	person := workspacePerson{tenantID: newTaskERPFixture(t, nil).tenant}
	kho := []models.KnowledgeAccessTag{{Tag: "kho", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"kho"}}}
	v := &vaultStub{notes: map[string]drivekb.LiveNote{"n1": {File: models.DriveKnowledgeFile{FileID: "n1", Path: "Giá.md"}, Text: "<b>1 triệu</b>", Rights: kho}},
		found: drivekb.SearchResult{Passages: []drivekb.Passage{{File: models.DriveKnowledgeFile{FileID: "n1", Path: "Giá.md"}, Content: "1 triệu"},
			{File: models.DriveKnowledgeFile{FileID: "n2", Path: "Giờ làm.md"}, Content: "8 giờ", Open: true}}},
		drafts: []models.DriveNoteDraft{{ID: "in-app", Path: "Giá.md", Status: models.NoteSaved}, {ID: "here", Code: "1234", Status: models.NoteSaved}}}
	read := func(b secondBrain, args string) (string, error) {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(args), &raw); err != nil {
			t.Fatal(err)
		}
		body, err := b.read(t.Context(), raw)
		return vaultJSON(body), err
	}
	app, zalo := secondBrain{vault: v, person: person}, secondBrain{vault: v, person: person, inZalo: true}
	if text, err := read(app, `{"note_id":"n1"}`); err != nil || !strings.Contains(text, "<b>1 triệu</b>") || !strings.Contains(text, "chỉ nhân viên bộ phận kho") || !strings.Contains(text, "chỉ một số người") {
		t.Errorf("in the app: %s, %v", text, err)
	}
	if _, err := read(zalo, `{"note_id":"n1"}`); !errors.Is(err, drivekb.ErrNoNote) || !v.who[1].InZalo {
		t.Errorf("on Zalo: %v", err)
	}
	if text, err := read(zalo, `{"query":"giá"}`); err != nil || strings.Contains(text, "triệu") || !strings.Contains(text, "8 giờ") {
		t.Errorf("found on Zalo: %s, %v", text, err)
	}
	// What has only the sense of a code is not what was asked for.
	const notExact = "Không ghi chú nào ở đây có nguyên văn chữ exact"
	if text, _ := read(zalo, `{"query":"giờ làm","exact":"BH-05"}`); !strings.Contains(text, notExact) {
		t.Errorf("without the code: %s", text)
	}
	v.found.Exact = 1 // the first, which is closed
	if text, _ := read(zalo, `{"exact":"BH-05"}`); !strings.Contains(text, notExact) || strings.Contains(text, "Giá") {
		t.Errorf("only a closed note has the code: %s", text)
	}
	v.found.Exact = 2
	if text, _ := read(zalo, `{"exact":"BH-05"}`); strings.Contains(text, notExact) {
		t.Errorf("with the code: %s", text)
	}
	v.found = drivekb.SearchResult{Passages: v.found.Passages[:1]}
	if text, _ := read(zalo, `{"query":"giá"}`); !strings.Contains(text, "không hiện trên Zalo") || strings.Contains(text, notExact) {
		t.Errorf("found nothing on Zalo: %s", text)
	}
	if _, err := read(app, `{"query":"giá"}`); secondBrainError("", err)["error"] != "use_search_drive" {
		t.Errorf("the app has a search of its own: %v", err)
	}
	if out, _ := openVault(t, v); len(out.Drafts) != 2 {
		t.Errorf("drafts in the app = %v", out.Drafts)
	}
	if body, err := zalo.open(t.Context()); err != nil || strings.Contains(vaultJSON(body), "in-app") || !strings.Contains(vaultJSON(body), `"here"`) {
		t.Errorf("drafts on Zalo = %v, %v", body, err)
	}
	for _, args := range []string{`{"from":-1}`, `{"file":"LOG"}`, `{"note_id":5}`} {
		if _, err := read(app, args); secondBrainError("", err)["error"] != "invalid_arguments" {
			t.Errorf("%s = %v", args, err)
		}
	}
}

// The person hears exactly what was written and what was not.
func TestSecondBrainTellsWhatWasSaved(t *testing.T) {
	now := time.Now()
	d := models.DriveNoteDraft{Path: "a/Đổi trả.md", IsNew: true, IndexLine: "- [[Đổi trả]] — cách đổi", ExpiresAt: now.Add(time.Minute)}
	for name, c := range map[string]struct {
		change      func(*models.DriveNoteDraft)
		state       string
		says, hides []string
	}{
		"waiting":  {func(d *models.DriveNoteDraft) { d.Status = models.NoteDraft }, noteWaiting, []string{"Chưa lưu"}, nil},
		"late":     {func(d *models.DriveNoteDraft) { d.Status, d.ExpiresAt = models.NoteDraft, now }, noteExpired, []string{"chưa lưu gì"}, nil},
		"replaced": {func(d *models.DriveNoteDraft) { d.Status = models.NoteReplaced }, noteExpired, []string{"bản soạn mới hơn"}, nil},
		"unsure":   {func(d *models.DriveNoteDraft) { d.Status = models.NoteSaving }, noteSaving, []string{"Chưa biết chắc"}, []string{"Đã tạo"}},
		"note written": {func(d *models.DriveNoteDraft) {
			d.Status, d.Done = models.NoteSaving, models.KnowledgeTagList{drivekb.StepNote}
		}, noteSaved,
			[]string{"Đã tạo ghi chú a/Đổi trả.md", "đang ghi tiếp vào INDEX.md, LOG.md"}, nil},
		"all": {func(d *models.DriveNoteDraft) {
			d.Status, d.IsNew, d.Done = models.NoteSaved, false, models.KnowledgeTagList{drivekb.StepNote, drivekb.StepIndex, drivekb.StepLog, drivekb.StepLoad}
		}, noteSaved, []string{"Đã sửa ghi chú", "Đã ghi thêm vào INDEX.md, LOG.md."}, []string{"MOC", "Chưa", "đồng bộ"}},
		"in part": {func(d *models.DriveNoteDraft) {
			d.Status, d.Done = models.NoteSaved, models.KnowledgeTagList{drivekb.StepNote, drivekb.StepLog}
			d.Skipped = models.KnowledgeTagList{drivekb.StepIndex + ": heading_not_found", drivekb.StepLoad + ": " + drivekb.ErrEmbedding}
		}, noteSaved, []string{"Đã ghi thêm vào LOG.md.", "Chưa ghi được vào INDEX.md vì không còn mục đã chọn", "- [[Đổi trả]] — cách đổi", "đồng bộ tới"}, nil},
		"failed": {func(d *models.DriveNoteDraft) { d.Status, d.Error = models.NoteFailed, "note_changed" }, noteFailed, []string{"Chưa lưu được", "được sửa"}, []string{"Đã tạo", "xem lại"}},
		"failed after a while": {func(d *models.DriveNoteDraft) {
			d.Status, d.Error, d.Attempts = models.NoteFailed, drivekb.ErrUnavailable, 8
		}, noteFailed, []string{"đang bận", "xem lại cho chắc"}, []string{"Đã tạo"}},
	} {
		d := d
		c.change(&d)
		got := noteState(d, now)
		if got.name != c.state {
			t.Errorf("%s: %s, want %s", name, got.name, c.state)
		}
		for _, text := range c.says {
			if !strings.Contains(got.text, text) {
				t.Errorf("%s: %q does not say %q", name, got.text, text)
			}
		}
		for _, text := range c.hides {
			if strings.Contains(got.text, text) {
				t.Errorf("%s: %q says %q", name, got.text, text)
			}
		}
	}
}

// On Zalo the person sees all that saving will do, and how to agree last.
func TestSecondBrainShowsTheWholeDraftOnZaloMySQL(t *testing.T) {
	at, b := time.Date(2030, 1, 10, 8, 30, 0, 0, time.UTC), secondBrain{person: workspacePerson{tenantID: newTaskERPFixture(t, nil).tenant}}
	d := drivekb.Draft{DriveNoteDraft: models.DriveNoteDraft{Code: "4821", ExpiresAt: at, IsNew: true, Path: "a/Đổi trả.md", Preview: "Đổi trong 7 ngày\n", IndexHeading: "Quy trình", IndexLine: "- [[Đổi trả]] — cách đổi",
		MapHeading: "Kho", MapLine: "- [[Đổi trả]]"}, After: []models.KnowledgeAccessTag{{Audience: models.AccessInternal}}, LogLine: "- hôm nay"}
	want := "Ghi chú mới: a/Đổi trả.md\nAi đọc được: mọi nhân viên\n\nĐổi trong 7 ngày\n\nThêm vào INDEX.md, mục Quy trình:\n- [[Đổi trả]] — cách đổi\n\n" +
		"Thêm vào MOC.md, mục Kho:\n- [[Đổi trả]]\n\nGhi vào LOG.md:\n- hôm nay\n\nNhắn LƯU 4821 trước 15:30 để lưu, hoặc nói chỗ cần đổi."
	if got := b.zaloNoteText(d); got != want {
		t.Errorf("got %q", got)
	}
	d.IsNew, d.IndexLine, d.MapLine, d.Preview = false, "", "", "- cũ\n+ mới"
	if got := b.zaloNoteText(d); !strings.HasPrefix(got, "Sửa ghi chú: a/Đổi trả.md") || !strings.Contains(got, "Dòng + là thêm") || strings.Contains(got, "INDEX") {
		t.Errorf("a change: %q", got)
	}
}

// Only a code the person typed saves, each draft by its own.
func TestSecondBrainSavesByCode(t *testing.T) {
	later := time.Now().Add(time.Minute)
	v := &vaultStub{drafts: []models.DriveNoteDraft{
		{ID: "old", Code: "1111", Status: models.NoteSaved, Path: "Cũ.md", Done: models.KnowledgeTagList{drivekb.StepNote}},
		{ID: "a", Code: "1111", Status: models.NoteDraft, Path: "A.md", ExpiresAt: later},
		{ID: "b", Code: "2222", Status: models.NoteDraft, Path: "B.md", ExpiresAt: later},
	}}
	v.save = func(id string) (models.DriveNoteDraft, error) {
		return models.DriveNoteDraft{ID: id, Path: id, Status: models.NoteSaved, Done: models.KnowledgeTagList{drivekb.StepNote, drivekb.StepLog}}, nil
	}
	run := func(codes ...string) string {
		body, err := secondBrain{vault: v, inZalo: true, codes: codes}.save(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return vaultJSON(body)
	}
	if text := run(); !strings.Contains(text, "app chỉ nhận dòng ghi đúng LƯU và mã số, không kèm chữ khác") || strings.Contains(text, "không có LƯU kèm mã số") {
		t.Errorf("without a code: %s", text)
	}
	if text := run(); len(v.saved) != 0 || !strings.Contains(text, "nothing_saved") || !strings.Contains(text, "A.md") || !strings.Contains(text, "B.md") || strings.Contains(text, "1111") {
		t.Errorf("without a code: saved %v, %s", v.saved, text)
	}
	if text := run("1111", "9999"); !slices.Equal(v.saved, []string{"a"}) || !strings.Contains(text, `"status":"saved"`) || !strings.Contains(text, `"status":"not_found"`) {
		t.Errorf("saved %v, %s", v.saved, text)
	} else if _, waiting, _ := strings.Cut(text, `"waiting":`); !strings.Contains(waiting, "B.md") || strings.Contains(waiting, "A.md") || !strings.Contains(text, "Còn bản đang chờ thì gọi second_brain_read") {
		t.Errorf("the other draft is forgotten: %s", text)
	}
	if text := run("1111", "2222"); strings.Contains(text, `"waiting"`) {
		t.Errorf("nothing waits: %s", text)
	}
	// One that got no answer does not hide what became of the other.
	save := v.save
	v.save = func(id string) (models.DriveNoteDraft, error) {
		if id == "b" {
			return models.DriveNoteDraft{}, errors.New("no database")
		}
		return save(id)
	}
	if text := run("1111", "2222"); !strings.Contains(text, `"status":"saved"`) || !strings.Contains(text, "Chưa biết chắc B.md") {
		t.Errorf("one without an answer: %s", text)
	}
	v.saved, v.drafts = nil, v.drafts[:1]
	if text := run("1111"); len(v.saved) != 0 || !strings.Contains(text, "Cũ.md") {
		t.Errorf("the same code again: saved %v, %s", v.saved, text)
	}
}

// What is written into the vault is kept out of the run log.
func TestSecondBrainKeepsNotesOutOfTheLog(t *testing.T) {
	args := map[string]json.RawMessage{"note_id": json.RawMessage(`"n1"`), "content": json.RawMessage(`"bí mật"`), "edits": json.RawMessage(`[]`), "name": json.RawMessage(`"Giá"`)}
	if kept := agents.LoggedToolArgs(agents.ToolSecondBrainDraft, args); len(kept) != 1 || kept["note_id"] == nil {
		t.Errorf("kept %v", kept)
	}
	read := map[string]json.RawMessage{"file_id": json.RawMessage(`"z1"`), "page": json.RawMessage(`4`), "sheet": json.RawMessage(`"Lương"`)}
	if kept := agents.LoggedToolArgs(agents.ToolSecondBrainRead, read); len(kept) != 2 || kept["sheet"] != nil {
		t.Errorf("kept %v", kept)
	}
	if kept := agents.LoggedToolArgs("search_products", args); len(kept) != len(args) {
		t.Errorf("another tool keeps %v", kept)
	}
}

// What the person wrote before this turn is in the first answer on Zalo, whole
// or with the way to the rest, and nowhere in the app.
func TestSecondBrainReadsWhatWasToldBefore(t *testing.T) {
	v := &vaultStub{vault: drivekb.Vault{Rules: "x", RulesVersion: "abc"}}
	told := strings.Repeat("Đổi trả trong 7 ngày. ", 400)
	b := secondBrain{vault: v, inZalo: true, told: func(context.Context) string { return told }}
	body, err := b.read(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := body.(vaultOpening)
	if out.Told == "" || !strings.HasPrefix(told, out.Told) || out.ToldNext == 0 || !strings.Contains(out.Next, fmt.Sprintf("file=MESSAGES, from=%d", out.ToldNext)) {
		t.Fatalf("told %d letters, next %d: %s", len(out.Told), out.ToldNext, out.Next)
	}
	rest, err := b.read(t.Context(), map[string]json.RawMessage{"file": json.RawMessage(`"MESSAGES"`), "from": json.RawMessage(fmt.Sprint(out.ToldNext))})
	if err != nil || !strings.Contains(vaultJSON(rest), "Đổi trả trong 7 ngày") {
		t.Errorf("the rest: %v, %v", rest, err)
	}
	if out, _ := openVault(t, v); out.Told != "" || strings.Contains(vaultJSON(out), "recent_messages") {
		t.Errorf("in the app: %q", out.Told)
	}
	if _, err := (secondBrain{vault: v}).read(t.Context(), map[string]json.RawMessage{"file": json.RawMessage(`"MESSAGES"`)}); err == nil {
		t.Error("the app has a file of messages")
	}
	if tools := vaultJSON(secondBrainTools(false)); strings.Contains(tools, "MESSAGES") || strings.Contains(tools, "recent_messages") || strings.Contains(tools, "discard") {
		t.Error("the app is told of what only Zalo has")
	}
}
