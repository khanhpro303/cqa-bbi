package drivekb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// embedTopics stands in for an embedding model: texts about the same topics
// point the same way, whatever else they say.
func embedTopics(_ context.Context, _ string, text string) ([]float32, error) {
	out := []float32{0.01}
	for _, topic := range []string{"giá", "phép", "bảo hành"} {
		out = append(out, float32(strings.Count(strings.ToLower(text), topic)))
	}
	return out, nil
}

func as(r Reader) Asker { return func(*gorm.DB) (Reader, error) { return r, nil } }

func (h *harness) search(r Reader, query string) (ids []string, res SearchResult) {
	h.Helper()
	h.index.asked = nil
	res, err := h.svc.Search(context.Background(), h.tenant, Question{Text: query, Asker: as(r), Limit: 5})
	if err != nil {
		h.Fatal(err)
	}
	return found(res), res
}

// found names the notes of res, those found by words with a "~".
func found(res SearchResult) (ids []string) {
	for _, p := range res.Passages {
		if p.ByWords {
			ids = append(ids, "~"+p.File.FileID)
		} else {
			ids = append(ids, p.File.FileID)
		}
	}
	return ids
}

func (h *harness) wantFound(r Reader, query string, want ...string) SearchResult {
	h.Helper()
	got, res := h.search(r, query)
	if !slices.Equal(got, want) {
		h.Fatalf("%q as %+v found %v, want %v (problem %q)", query, r, got, want, res.Problem)
	}
	return res
}

var (
	buyer  = Reader{Staff: true, GoogleUnlinked: true, Department: "Mua hàng"}
	staff  = Reader{Staff: true, GoogleUnlinked: true}
	client = Reader{Customer: true}
)

func newSearchHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.svc.embed = embedTopics
	h.right("mua-hang", models.AccessDepartment, "mua hàng")
	h.right("noi-bo", models.AccessInternal)
	h.right("khach", models.AccessExternal)
	h.drive.note("note-gia", testRoot, "Giá nhập.md", tagged("quyen/mua-hang", "# LS2\nGiá nhập 1 triệu"))
	h.drive.note("note-phep", testRoot, "Nghỉ phép.md", tagged("quyen/noi-bo, quyen/mua-hang", "Nghỉ phép báo trước 7 ngày"))
	h.drive.note("note-bh", testRoot, "Bảo hành.md", tagged("quyen/khach", "Bảo hành 12 tháng"))
	h.drive.note("note-nhap", testRoot, "Nháp.md", tagged("bbi-hr", "Giá nháp chưa chia quyền"))
	return h
}

func TestSearchFollowsTheRightsMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.tick()

	// Nothing is loaded yet: no reason to ask anyone.
	h.wantFound(buyer, "giá")
	if len(h.index.asked) != 0 {
		t.Fatalf("an empty library asked %v", h.index.asked)
	}
	h.syncNow()

	// The best match comes first, and a note under two tags comes once.
	got, res := h.search(buyer, "giá bao nhiêu")
	if len(got) != 3 || got[0] != "note-gia" || res.Problem != "" {
		t.Fatalf("buyer found %v, %+v", got, res)
	}
	if p := res.Passages[0]; p.Heading != "LS2" || !strings.Contains(p.Content, "1 triệu") || p.File.Title != "Giá nhập" || p.Score < res.Passages[1].Score {
		t.Fatalf("passage = %+v", p)
	}
	for _, c := range []struct {
		reader Reader
		tags   []string
		found  []string
	}{
		{buyer, []string{"khach", "mua-hang", "noi-bo"}, []string{"note-bh", "note-gia", "note-phep"}},
		{staff, []string{"khach", "noi-bo"}, []string{"note-bh", "note-phep"}},
		{client, []string{"khach"}, []string{"note-bh"}},
		{Reader{Staff: true, Customer: true, Department: "Mua hàng"}, []string{"khach"}, []string{"note-bh"}},
		{Reader{}, nil, nil},
	} {
		// The rights hold even if the store ignores what it was asked for.
		for _, h.index.sloppy = range []bool{false, true} {
			got, _ := h.search(c.reader, "giá")
			slices.Sort(got)
			slices.Sort(h.index.asked)
			if !slices.Equal(got, c.found) || !slices.Equal(h.index.asked, c.tags) {
				t.Fatalf("%+v found %v under %v, want %v under %v", c.reader, got, h.index.asked, c.found, c.tags)
			}
		}
		h.index.sloppy = false
	}

	// Another company finds only its own notes.
	other := newSearchHarness(t)
	other.drive.note("note-other", testRoot, "Giá.md", tagged("quyen/noi-bo", "Giá của công ty khác"))
	other.syncNow()
	h.index.sloppy, other.svc.index = true, h.index
	for id, d := range other.index.docs {
		h.index.docs[id] = d
	}
	for _, x := range []*harness{h, other} {
		res, err := x.svc.Search(context.Background(), x.tenant, Question{Text: "giá", Asker: as(staff), Limit: 10})
		if err != nil || len(res.Passages) == 0 {
			t.Fatalf("tenant found %v %v", found(res), err)
		}
		for _, p := range res.Passages {
			if p.File.TenantID != x.tenant || (x == h && strings.Contains(p.Content, "công ty khác")) {
				t.Fatalf("a passage of another tenant: %+v", p)
			}
		}
	}
	h.index.sloppy = false

	// A right taken away while the store is thinking counts.
	h.index.onQuery = func() {
		h.index.onQuery = nil
		db.DB.Where("tenant_id = ? AND tag = ?", h.tenant, "khach").Delete(&models.KnowledgeAccessTag{})
	}
	h.wantFound(client, "bảo hành")
	if len(h.index.asked) != 1 {
		t.Fatalf("asked %v", h.index.asked)
	}

	// So does someone who leaves the department, or the company, meanwhile.
	now := buyer
	h.index.onQuery = func() { now = staff }
	res, err := h.svc.Search(context.Background(), h.tenant, Question{Text: "giá", Asker: func(*gorm.DB) (Reader, error) { return now, nil }, Limit: 5})
	if err != nil || !slices.Equal(found(res), []string{"note-phep"}) {
		t.Fatalf("after leaving the department: %v %v", found(res), err)
	}
	gone := false
	h.index.onQuery = func() { gone = true }
	res, err = h.svc.Search(context.Background(), h.tenant, Question{Text: "giá", Asker: func(*gorm.DB) (Reader, error) {
		if gone {
			return Reader{}, gorm.ErrRecordNotFound
		}
		return buyer, nil
	}, Limit: 5})
	if !errors.Is(err, gorm.ErrRecordNotFound) || len(res.Passages) != 0 {
		t.Fatalf("after leaving the company: %v %v", found(res), err)
	}
}

func TestSearchUsesOnlyTheCurrentNoteMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.syncNow()
	old := maps.Clone(h.index.docs)

	// Vectors of a replaced version may linger in the store.
	h.drive.note("note-phep", testRoot, "Nghỉ phép.md", tagged("quyen/noi-bo", "Nghỉ phép báo trước 10 ngày"))
	h.syncNow()
	maps.Copy(h.index.docs, old)
	res := h.wantFound(staff, "nghỉ phép", "note-phep", "note-bh")
	if got := res.Passages[0].Content; got != "Nghỉ phép báo trước 10 ngày" {
		t.Fatalf("content = %q", got)
	}

	// Losing the tag closes the note before it is loaded again, and a removed
	// note is gone although its vectors stay for a week.
	h.drive.note("note-phep", testRoot, "Nghỉ phép.md", tagged("bbi-hr", "Nghỉ phép báo trước 10 ngày"))
	h.hourLater()
	h.wantFound(staff, "nghỉ phép", "note-bh")
	h.drive.remove("note-bh")
	h.hourLater()
	h.wantFound(staff, "bảo hành")

	// A renamed note waits for the night to be loaded again, but stays found.
	h.drive.note("note-gia", testRoot, "Bảng giá.md", tagged("quyen/mua-hang", "# LS2\nGiá nhập 1 triệu"))
	h.hourLater()
	if f := h.file("note-gia"); f.Name != "Bảng giá.md" || f.IndexKey != "" {
		t.Fatalf("not renamed: %+v", f)
	}
	h.wantFound(buyer, "giá", "note-gia")

	// Vectors of another embedding model are not comparable.
	h.svc.embedModel = "another-model"
	h.wantFound(buyer, "giá", "~note-gia")
}

func TestSearchLeavesOutAnUnfinishedLoadMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.syncNow()
	f := h.file("note-gia")
	draft := models.DriveKnowledgeChunk{
		ID: pkg.NewUUID(), TenantID: h.tenant, FileID: f.FileID, Version: pkg.NewUUID(), Heading: "LS2", Content: "Giá nhập 2 triệu", Tags: f.LiveTags,
		EmbedHash: digest(h.svc.embedModel, embedInput(f.Title, passage{Heading: "LS2", Content: "Giá nhập 2 triệu"})), Vector: encodeVector([]float32{0, 1, 0, 0}),
	}
	if err := db.DB.Create(&draft).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND file_id = ?", h.tenant, f.FileID).Update("attempt_version", draft.Version).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.svc.upsertVectors(context.Background(), []models.DriveKnowledgeChunk{draft}); err != nil {
		t.Fatal(err)
	}
	for _, h.index.fail = range []bool{false, true} {
		_, res := h.search(buyer, "giá nhập 2 triệu")
		if len(res.Passages) == 0 {
			t.Fatal("the loaded version is gone")
		}
		for _, p := range res.Passages {
			if strings.Contains(p.Content, "2 triệu") {
				t.Fatalf("text of an unfinished load: %+v", p)
			}
		}
	}
}

func TestSearchKeepsTheGoogleGuardMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.drive.share(testRoot, user("boss@bbi.vn"))
	h.drive.share("note-phep", user("lan@gmail.com"))
	h.drive.share("note-gia", user("boss@bbi.vn"))
	h.guard(true, "")
	h.syncNow()
	lan := Reader{Staff: true, Department: "Mua hàng", Google: &GoogleAccount{Email: "lan@gmail.com"}}
	for _, h.index.fail = range []bool{false, true} {
		mark := ""
		if h.index.fail {
			mark = "~"
		}
		got, _ := h.search(lan, "giá nghỉ phép bảo hành")
		slices.Sort(got)
		if !slices.Equal(got, []string{mark + "note-bh", mark + "note-phep"}) {
			t.Fatalf("lan found %v", got)
		}
		if got, _ := h.search(buyer, "giá nghỉ phép bảo hành"); !slices.Contains(got, mark+"note-gia") {
			t.Fatalf("someone who has not linked Google found %v", got)
		}
	}
	h.index.fail = false

	// The store proposes only notes that are closed to her: the words find hers.
	for i := range neighbours {
		h.drive.note(fmt.Sprintf("note-dong%02d", i), testRoot, "Giá.md", tagged("quyen/noi-bo", "Giá giá giá"))
	}
	h.drive.note("note-lan", testRoot, "Phép.md", tagged("quyen/noi-bo", "Giá FF-807 và phép"))
	h.drive.share("note-lan", user("lan@gmail.com"))
	h.syncNow()
	h.wantFound(lan, "giá FF-807", "note-bh", "note-phep", "~note-lan")
}

// An admin tries the search as someone else. What they may not read must not
// show, nor how well it matches.
func TestSearchHidesFromTheViewerMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.drive.note("note-gia2", testRoot, "Bảng giá.md", tagged("quyen/mua-hang", "Giá bán giá sỉ"))
	h.syncNow()
	try := func(text string, limit int, viewer Reader) (passages, closed []string) {
		t.Helper()
		res, err := h.svc.Search(context.Background(), h.tenant, Question{Text: text, Asker: as(buyer), Viewer: as(viewer), Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Passages {
			if !(Rules{Tags: h.rights()}).CanRead(p.File, viewer) {
				t.Fatalf("%+v was shown %+v", viewer, p)
			}
		}
		for _, f := range res.Closed {
			closed = append(closed, f.FileID)
		}
		return found(res), closed
	}
	// Closed notes are named in the order of their names, take no place in the
	// list, and only come up while they are among the best.
	passages, closed := try("giá nhập", 5, staff)
	if len(passages) != 2 || !slices.Equal(closed, []string{"note-gia2", "note-gia"}) {
		t.Fatalf("by meaning: %v, closed %v", passages, closed)
	}
	if passages, closed = try("giá nhập", 1, staff); len(passages) != 1 || len(closed) != 1 {
		t.Fatalf("one passage: %v, closed %v", passages, closed)
	}
	if passages, closed = try("giá nhập", 5, buyer); len(passages) != 4 || len(closed) != 0 {
		t.Fatalf("a viewer with the same rights: %v, closed %v", passages, closed)
	}
	if passages, closed = try("giá nhập", 5, Reader{}); len(passages) != 0 || len(closed) != 4 {
		t.Fatalf("a viewer without rights: %v, closed %v", passages, closed)
	}
	// The words of a closed note must not even be looked up.
	h.index.fail = true
	for _, text := range []string{"nhập", "không có", "nhập phép"} {
		if passages, closed = try(text, 5, staff); slices.Contains(passages, "~note-gia") || len(closed) != 0 {
			t.Fatalf("%q tells what a closed note says: %v, closed %v", text, passages, closed)
		}
	}
	if passages, _ = try("phép", 5, staff); !slices.Equal(passages, []string{"~note-phep"}) {
		t.Fatalf("by words: %v", passages)
	}
}

func (h *harness) rights() []models.KnowledgeAccessTag {
	h.Helper()
	rights, err := ListRights(context.Background(), db.DB, h.tenant)
	if err != nil {
		h.Fatal(err)
	}
	return rights
}

func TestSearchFallsBackToWordsMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.drive.note("note-ma", testRoot, "Mã hàng.md", tagged("quyen/mua-hang", "Mũ LS2 mã FF-807, giá 100%"))
	h.syncNow()
	check := func(problem string) {
		t.Helper()
		// Both words beat one; the title counts; rights still decide.
		if res := h.wantFound(buyer, "FF 807 giá", "~note-ma", "~note-gia"); res.Problem != problem {
			t.Fatalf("result = %+v, want problem %q", res, problem)
		}
		h.wantFound(staff, "FF 807 giá")
		h.wantFound(staff, "%_ ?!")
		h.wantFound(client, "bảo hành", "~note-bh")
	}
	h.index.fail = true
	check(ErrVectorStore)
	h.svc.embed = func(context.Context, string, string) ([]float32, error) { return nil, errors.New("no key") }
	check(ErrEmbedding)
	h.svc.index = nil
	check(ErrNoVectorStore)
}

func TestQueryWords(t *testing.T) {
	for query, want := range map[string][]string{
		"Giá  GIÁ của mũ FF-807?": {"807", "của", "giá", "ff", "mũ"},
		"a % _ !":                 {},
		"mo\u0323\u0302t":         {"một"},
		"Khách hỏi mũ LS2 được bảo hành trong bao nhiêu tháng": {"ls2", "khách", "nhiêu", "tháng", "trong", "hành", "được", "bao"},
	} {
		if got := queryWords(query); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}
}
