package drivekb

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const othersNote = "---\ntags: [quyen/noi-bo]\n---\nBản của người khác."

func (h *harness) othersEdit() {
	h.drive.put("nhaphang000001", "folderkho00001", "Nhập hàng.md", othersNote)
}

// Google has no change "only if nobody else did", so nothing that takes time
// may come between the last look at a file and the change.
func TestSaveNeverCoversAnEditMadeMeanwhileMySQL(t *testing.T) {
	signIn := "/token " + writeScope
	for name, asked := range map[string]string{"while its folder is looked at": "/files/folderkho00001", "while the app signs in to write": signIn} {
		t.Run(name, func(t *testing.T) {
			h := newVault(t)
			d := h.changing("Ký biên bản.", "Ký.")
			h.once(asked, h.othersEdit)
			if saved := h.save(d.ID); saved.Status != models.NoteFailed || saved.Error != "note_changed" || h.drive.textOf("nhaphang000001") != othersNote {
				t.Errorf("%s %q, the note says %q", saved.Status, saved.Error, h.drive.textOf("nhaphang000001"))
			}
		})
	}
	h := newVault(t)
	h.withAuthor()
	d := h.adding()
	h.once(signIn, func() {
		h.drive.put("index000000001", testRoot, "INDEX.md", indexText+"- [[Lương]] — dòng của người khác\n")
	})
	saved, index := h.save(d.ID), h.drive.textOf("index000000001")
	if !saved.HasDone(StepIndex) || !strings.Contains(index, "[[Xuất hàng]]") || !strings.Contains(index, "dòng của người khác") {
		t.Errorf("INDEX %q", index)
	}
}

// While the sync has the vault, a note that the app just made is not in the
// ledger, and only its draft tells that its name is taken.
func TestSaveFindsANameThatTheSyncHasNotListedMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	h.drive.folder("folderban00001", testRoot, "002-Bán")
	h.syncNow()
	h.withAuthor()
	lease := func(until any) {
		t.Helper()
		if err := db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", h.tenant).
			Updates(map[string]any{"lease_token": "x", "lease_until": until}).Error; err != nil {
			t.Fatal(err)
		}
	}
	elsewhere := func() models.DriveNoteDraft {
		t.Helper()
		req := newNote(h.anyone())
		req.Folder = "002-Bán"
		d, code := h.draft(req)
		if code != "" {
			t.Fatal(code)
		}
		return h.save(d.ID)
	}
	first := h.adding()
	lease(h.clock.Add(time.Hour))
	if saved := h.save(first.ID); !saved.HasDone(StepNote) || saved.HasDone(StepLoad) {
		t.Fatalf("the first: %+v", saved)
	}
	if saved := elsewhere(); saved.Status != models.NoteFailed || saved.Error != "name_taken" {
		t.Errorf("a second note of that name: %s %q", saved.Status, saved.Error)
	}

	// Renamed on Google Drive, it gives its name back with the next check.
	h.drive.set(func() { h.drive.put(first.FileID, "folderkho00001", "Xuất kho.md", h.drive.text[first.FileID]) })
	lease(nil)
	h.clock = h.clock.Add(time.Hour)
	h.svc.settleDue(ctx)
	h.clock = h.clock.Add(time.Hour)
	h.syncNow()
	second := elsewhere()
	if second.Status != models.NoteSaved {
		t.Fatalf("the name stayed taken: %s %q", second.Status, second.Error)
	}
	// Deleted right after it was made, too.
	h.drive.remove(second.FileID)
	h.syncNow()
	if saved := elsewhere(); saved.Status != models.NoteSaved {
		t.Errorf("a deleted note keeps its name: %s %q", saved.Status, saved.Error)
	}
}

func TestSaveTellsThatANoteIsNotSearchableYetMySQL(t *testing.T) {
	h := newVault(t)
	d := h.changing("Ký biên bản.", "Ký.")
	h.index.fail = true
	if saved := h.save(d.ID); saved.Status != models.NoteSaved || saved.HasDone(StepLoad) || saved.WhySkipped(StepLoad) != ErrVectorStore {
		t.Fatalf("saved: %+v", saved)
	}
	h.index.fail = false
	h.clock = h.clock.Add(time.Hour)
	h.syncNow()
	if !strings.Contains(h.text(d.FileID), "Ký.") {
		t.Error("the sync did not load it afterwards")
	}
}

// The answer to a change is lost and someone else edits the note before the
// next look: its history tells whether the change was made.
func TestSaveKnowsItsOwnChangeFromTheHistoryMySQL(t *testing.T) {
	for name, c := range map[string]struct {
		made, before bool
		want         string
	}{
		"it was made":                          {true, false, models.NoteSaved},
		"it was not made":                      {false, false, models.NoteFailed},
		"it was made once and undone long ago": {false, true, models.NoteFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newVault(t)
			if c.before {
				text := h.drive.textOf("nhaphang000001")
				h.save(h.changing("Ký biên bản.", "Ký.").ID)
				h.drive.note("nhaphang000001", "folderkho00001", "Nhập hàng.md", text)
				h.drive.note("log00000000001", testRoot, "LOG.md", logText)
				h.drive.set(func() { h.drive.writes = 0 })
			}
			d := h.changing("Ký biên bản.", "Ký.")
			h.drive.set(func() {
				h.drive.failWrite, h.drive.lateWrite = http.StatusServiceUnavailable, c.made
				h.drive.onAsk = func(path string) {
					if h.drive.writes > 0 && path == "/files/nhaphang000001" {
						h.drive.onAsk, h.drive.failWrite = nil, 0
						h.othersEdit()
					}
				}
			})
			saved := h.save(d.ID)
			if saved.Status != c.want || (saved.Error == "note_changed") != (c.want == models.NoteFailed) {
				t.Errorf("%s %q", saved.Status, saved.Error)
			}
			if got := strings.Count(h.drive.textOf("log00000000001"), d.LogLine); got != map[bool]int{true: 1}[c.made] {
				t.Errorf("LOG has the line %d times", got)
			}
			if h.drive.textOf("nhaphang000001") != othersNote {
				t.Error("the edit of the other person is gone")
			}
		})
	}
}

func TestSaveLeavesAFileThatIsNotUTF8MySQL(t *testing.T) {
	wide := func(text string) string {
		var out []byte
		for _, unit := range utf16.Encode([]rune(text)) {
			out = append(out, byte(unit), byte(unit>>8))
		}
		return string(out)
	}
	for name, text := range map[string]string{"with a mark": "\xff\xfe" + wide(logText), "without": wide("## 2030-01-09\n- old\n")} {
		h := newVault(t)
		h.drive.note("log00000000001", testRoot, "LOG.md", text)
		if saved := h.save(h.changing("Ký biên bản.", "Ký.").ID); saved.Status != models.NoteSaved || saved.WhySkipped(StepLog) != "not_text" || h.drive.textOf("log00000000001") != text {
			t.Errorf("%s: %+v, LOG %q", name, saved, h.drive.textOf("log00000000001"))
		}
	}
}
