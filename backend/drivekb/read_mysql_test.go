package drivekb

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Exact text comes first, but leaves room for what the question means, and
// follows the rights like the rest.
func TestSearchPutsExactTextFirstMySQL(t *testing.T) {
	h := newSearchHarness(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		h.drive.note("note-"+id, testRoot, "Mã "+id+".md", tagged("quyen/mua-hang", "Mũ FF-807 bản "+id))
	}
	h.syncNow()
	ask := func(r Reader, text, exact string, limit int) SearchResult {
		t.Helper()
		res, err := h.svc.Search(context.Background(), h.tenant, Question{Text: text, Exact: exact, Asker: as(r), Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, h.index.fail = range []bool{false, true} {
		res := ask(buyer, "giá nhập", "ff-807", 4)
		if len(res.Passages) < 3 || res.Passages[2].File.FileID != "note-gia" {
			t.Fatalf("found %v, want two with the code and then the price", found(res))
		}
		for i, p := range res.Passages[:3] {
			if holds := strings.Contains(p.Content, "FF-807"); (i < 2) != holds || p.Open {
				t.Fatalf("passage %d of %v: holds the code %v, open to everyone %v", i, found(res), holds, p.Open)
			}
		}
		// The same passage does not come twice.
		if res := ask(buyer, "giá nhập", "giá nhập 1 triệu", 5); strings.Count(strings.Join(found(res), " "), "note-gia") != 1 {
			t.Fatalf("found %v", found(res))
		}
		if res := ask(staff, "giá nhập", "FF-807", 4); slices.ContainsFunc(res.Passages, func(p Passage) bool { return strings.Contains(p.Content, "FF-807") }) {
			t.Fatalf("a closed note was found: %v", found(res))
		}
		// "%" and "_" are plain characters.
		if res := ask(buyer, "?", "F%7", 4); len(res.Passages) != 0 && res.Passages[0].ByWords {
			t.Fatalf("found %v", found(res))
		}
	}
	h.index.fail = false

	// A code in a note's name does not push out the passage that says it.
	var parts strings.Builder
	for i := range 12 {
		fmt.Fprintf(&parts, "# Phần %d\n%s\n%s\n", i, map[bool]string{true: "BH-05 giá sỉ 1 triệu", false: "Chung"}[i == 9], strings.Repeat("Điều khoản chung. ", 60))
	}
	h.drive.note("note-bang", testRoot, "Bảng BH-05.md", tagged("quyen/mua-hang", parts.String()))
	h.syncNow()
	if res := ask(buyer, "nghỉ phép", "BH-05", 8); res.Exact != 4 || !strings.Contains(res.Passages[0].Content, "1 triệu") {
		t.Fatalf("%d hold the code, first %+v", res.Exact, res.Passages[0])
	}
	if res := ask(buyer, "giá", "ZX-999", 4); res.Exact != 0 || len(res.Passages) == 0 {
		t.Fatalf("a code in no note: %d hold it, found %v", res.Exact, found(res))
	}
	// Part of a longer code is another code; case does not matter.
	h.drive.note("note-dai-hon", testRoot, "FF-8070.md", tagged("quyen/mua-hang", "Mũ XFF-807 và FF-8071\nCốp Đà Nẵng 1.200.000đ, dài 5m2"))
	h.syncNow()
	for text, want := range map[string]int{"FF-8071": 1, "ff-8070": 1, "FF-80": 0, "F-807": 0, "807": 5, "đà nẵng": 1, norm.NFD.String("Đà Nẵng"): 1, "XFF-807": 1, "F.-807": 0, "(FF-807)": 0,
		"1.200.000": 1, "1.200.00": 0, "200.000": 1, "5m": 0} {
		if res := ask(buyer, "mũ", text, 10); res.Exact != want {
			t.Errorf("%d passages hold %q, want %d: %v", res.Exact, text, want, found(res))
		}
	}
	for _, p := range ask(staff, "phép bảo hành", "", 5).Passages {
		if !p.Open {
			t.Fatalf("everyone here reads %s", p.File.FileID)
		}
	}
}

func TestReadNoteMySQL(t *testing.T) {
	h := newSearchHarness(t)
	var lines []string
	for i := range 400 {
		lines = append(lines, strings.Repeat("dòng ", 3)+string(rune('A'+i%26))+strings.Repeat("x", i%7)+".")
	}
	body := strings.Join(lines, "\n")
	h.drive.note("note-dai", testRoot, "Dài.md", tagged("quyen/mua-hang", body))
	h.syncNow()
	read := func(r Reader, id string, from, limit int) ([]Passage, error) {
		return ReadNote(context.Background(), h.tenant, id, as(r), from, limit)
	}
	want := h.file("note-dai").ChunkCount
	if want < 4 {
		t.Fatalf("the note has %d passages: too short for this test", want)
	}
	// In parts it reads as it was written, with nothing twice.
	var got []string
	for from := 0; from < want; from += 2 {
		part, err := read(buyer, "note-dai", from, 2)
		if err != nil || len(part) != min(2, want-from) || part[0].Position != from || part[0].Open {
			t.Fatalf("from %d: %d passages, %v", from, len(part), err)
		}
		for _, p := range part {
			got = append(got, p.Content)
		}
	}
	if plain := func(s string) string { return strings.Join(strings.Fields(s), " ") }; plain(strings.Join(got, "\n")) != plain(body) {
		t.Fatalf("read %q", strings.Join(got, "|"))
	}
	if past, err := read(buyer, "note-dai", want, 2); err != nil || len(past) != 0 {
		t.Fatalf("past the end: %v %v", past, err)
	}

	// A note that is closed, unknown, untagged or gone all look the same.
	h.drive.remove("note-bh")
	h.hourLater()
	for _, c := range []struct {
		r  Reader
		id string
	}{{staff, "note-dai"}, {client, "note-dai"}, {buyer, "note-khong-co"}, {buyer, "note-nhap"}, {buyer, "note-bh"}, {buyer, testRoot}} {
		if part, err := read(c.r, c.id, 0, 5); !errors.Is(err, ErrNoNote) || len(part) != 0 {
			t.Errorf("%s for %+v: %d passages, %v", c.id, c.r, len(part), err)
		}
	}
	other := newSearchHarness(t)
	if _, err := ReadNote(context.Background(), other.tenant, "note-dai", as(buyer), 0, 5); !errors.Is(err, ErrNoNote) {
		t.Errorf("another company: %v", err)
	}
	left := errors.New("left the company")
	if _, err := ReadNote(context.Background(), h.tenant, "note-dai", func(*gorm.DB) (Reader, error) { return Reader{}, left }, 0, 5); !errors.Is(err, left) {
		t.Errorf("someone who left: %v", err)
	}

	// The note on Google Drive moved on: what is loaded says so, and it is
	// still read while its tag stands.
	if Outdated(h.file("note-dai")) {
		t.Error("just loaded, yet outdated")
	}
	h.drive.note("note-dai", testRoot, "Dài.md", tagged("quyen/mua-hang", "Bản mới"))
	h.hourLater()
	part, err := read(buyer, "note-dai", 0, 1)
	if err != nil || len(part) != 1 || !Outdated(part[0].File) || strings.Contains(part[0].Content, "Bản mới") {
		t.Fatalf("changed since: %+v, %v", part, err)
	}
	if err := db.DB.Where("tenant_id = ? AND tag = ?", h.tenant, "mua-hang").Delete(&models.KnowledgeAccessTag{}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := read(buyer, "note-dai", 0, 1); !errors.Is(err, ErrNoNote) {
		t.Fatalf("after the right was taken away: %v", err)
	}
}

// A note its folder shows to some people only is not open to everyone, and
// is read by those Google lets in.
func TestReadNoteKeepsTheGoogleGuardMySQL(t *testing.T) {
	h := newSearchHarness(t)
	h.drive.share(testRoot, user("boss@bbi.vn"))
	h.drive.share("note-phep", user("lan@gmail.com"))
	h.guard(true, "")
	h.syncNow()
	lan := Reader{Staff: true, Google: &GoogleAccount{Email: "lan@gmail.com"}}
	minh := Reader{Staff: true, Google: &GoogleAccount{Email: "minh@gmail.com"}}
	if part, err := ReadNote(context.Background(), h.tenant, "note-phep", as(lan), 0, 5); err != nil || len(part) != 1 || part[0].Open {
		t.Fatalf("lan read %+v, %v", part, err)
	}
	if _, err := ReadNote(context.Background(), h.tenant, "note-phep", as(minh), 0, 5); !errors.Is(err, ErrNoNote) {
		t.Fatalf("minh: %v", err)
	}
	if part, err := ReadNote(context.Background(), h.tenant, "note-bh", as(minh), 0, 5); err != nil || len(part) != 1 || !part[0].Open {
		t.Fatalf("a note for customers: %+v, %v", part, err)
	}
	h.drive.share("note-phep", drivePermission{Type: "anyone"})
	h.syncNow()
	if part, err := ReadNote(context.Background(), h.tenant, "note-phep", as(minh), 0, 5); err != nil || len(part) != 1 || !part[0].Open {
		t.Fatalf("a note Google shows to anyone: %+v, %v", part, err)
	}
}
