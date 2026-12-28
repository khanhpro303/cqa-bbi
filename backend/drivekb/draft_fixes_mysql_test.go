package drivekb

import (
	"context"
	"errors"
	"fmt"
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
