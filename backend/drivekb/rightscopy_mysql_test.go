package drivekb

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const rightsMemory = "memory00000001"

// newRightsVault is a vault whose MEMORY.md has a table that people wrote.
func newRightsVault(t *testing.T) *harness {
	h := newVault(t)
	h.drive.put(rightsMemory, testRoot, "MEMORY.md", rightsHead+rightsTitles+
		"| `quyen/noi-bo` | Ai cũng được | Quy trình chung |\n| `quyen/khong-khai` | Sales | Ghi tay |\n| `quyen/cho-duyet` | Không ai | Chưa chọn |\n\nSau bảng.\n")
	return h
}

func (h *harness) askCopy(removed ...string) {
	h.Helper()
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return h.svc.RequestRightsCopy(tx, h.tenant, removed...) }); err != nil {
		h.Fatal(err)
	}
}

func (h *harness) copyState() models.KnowledgeRightsCopy {
	h.Helper()
	src := h.source()
	row, err := RightsCopyOf(context.Background(), &src)
	if err != nil || row == nil {
		h.Fatalf("no copy: %v", err)
	}
	return *row
}

func (h *harness) wantTable(rows string) {
	h.Helper()
	want := rightsHead + rightsTitles + rows + "\nSau bảng.\n"
	if got := h.drive.textOf(rightsMemory); got != want {
		h.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRightsAreCopiedMySQL(t *testing.T) {
	h := newRightsVault(t)
	h.askCopy()
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	const others = "| `quyen/ke-toan` | Kế toán |  |\n| `quyen/khach-hang` | Khách hàng và nhân viên |  |\n| `quyen/kho-van` | Kho vận |  |\n"
	h.wantTable("| `quyen/noi-bo` | Mọi nhân viên | Quy trình chung |\n| `quyen/khong-khai` | Không ai (chưa khai trong app) | Ghi tay |\n" + others + "| `quyen/cho-duyet` | Không ai | Chưa chọn |\n")
	if got := h.copyState(); got.NextAt != nil || got.Error != "" || got.CopiedAt == nil {
		t.Fatalf("state = %+v", got)
	}
	// The words of the table are the app's from now on, those of a tag that the
	// app does not know are not.
	purposes := map[string]string{}
	for _, right := range h.rights() {
		if right.Purpose != nil {
			purposes[right.Tag] = *right.Purpose
		}
	}
	if len(purposes) != 1 || purposes["noi-bo"] != "Quy trình chung" {
		t.Fatalf("purposes = %v", purposes)
	}

	// Nothing to change, nothing written.
	writes := h.drive.writes
	h.askCopy()
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if h.drive.writes != writes || h.copyState().NextAt != nil {
		t.Fatalf("%d writes for the same table", h.drive.writes-writes)
	}

	// A tag deleted in the app leaves the table.
	if err := db.DB.Delete(&models.KnowledgeAccessTag{}, "tenant_id = ? AND tag = ?", h.tenant, "noi-bo").Error; err != nil {
		t.Fatal(err)
	}
	h.askCopy("noi-bo")
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	h.wantTable("| `quyen/khong-khai` | Không ai (chưa khai trong app) | Ghi tay |\n" + others + "| `quyen/cho-duyet` | Không ai | Chưa chọn |\n")
	if got := h.copyState(); len(got.Removed) != 0 {
		t.Fatalf("removed = %v", got.Removed)
	}
}

func TestRightsCopyGoesOnAfterAnOutageMySQL(t *testing.T) {
	h := newRightsVault(t)
	h.drive.set(func() { h.drive.failWrite = http.StatusServiceUnavailable })
	h.askCopy("khong-khai")
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if got := h.copyState(); got.Error != ErrUnavailable || got.NextAt == nil || got.CopiedAt != nil || len(got.Removed) != 1 {
		t.Fatalf("after the outage: %+v", got)
	}
	h.drive.set(func() { h.drive.failWrite = 0 })
	h.svc.copyRightsDue(context.Background()) // not its time yet
	if got := h.copyState(); got.CopiedAt != nil {
		t.Fatalf("copied too early: %+v", got)
	}
	h.clock = h.clock.Add(time.Hour)
	h.svc.copyRightsDue(context.Background())
	if got := h.copyState(); got.Error != "" || got.NextAt != nil || got.CopiedAt == nil {
		t.Fatalf("after the retry: %+v", got)
	}
	if strings.Contains(h.drive.textOf(rightsMemory), "khong-khai") {
		t.Fatal("the deleted tag is still there")
	}
}

func TestRightsCopyThatCannotBeWrittenMySQL(t *testing.T) {
	h := newRightsVault(t)
	h.drive.set(func() { h.drive.failWrite, h.drive.failReason = http.StatusForbidden, "insufficientFilePermissions" })
	h.askCopy()
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if got := h.copyState(); got.Error != ErrForbidden || got.NextAt != nil {
		t.Fatalf("a folder that can only be read: %+v", got)
	}
	// It is tried again when an admin asks for a sync, not on its own.
	h.drive.set(func() { h.drive.failWrite, h.drive.failReason = 0, "" })
	h.clock = h.clock.Add(24 * time.Hour)
	h.svc.copyRightsDue(context.Background())
	if h.copyState().CopiedAt != nil {
		t.Fatal("tried again on its own")
	}
	if err := h.svc.RequestSync(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	h.svc.copyRightsDue(context.Background())
	if got := h.copyState(); got.CopiedAt == nil || got.Error != "" {
		t.Fatalf("after the sync: %+v", got)
	}

	h.drive.put(rightsMemory, testRoot, "MEMORY.md", "# Bối cảnh")
	h.askCopy()
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if got := h.copyState(); got.Error != "no_table" || h.drive.textOf(rightsMemory) != "# Bối cảnh" {
		t.Fatalf("without a table: %+v", got)
	}
}

// A change made while a copy runs is not lost.
func TestRightsCopyAskedForMeanwhileMySQL(t *testing.T) {
	h := newRightsVault(t)
	h.askCopy()
	asked := false
	h.drive.set(func() {
		h.drive.onRead = func(id string) {
			if id == rightsMemory && !asked {
				asked = true
				h.askCopy("khong-khai")
			}
		}
	})
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if got := h.copyState(); !asked || got.NextAt == nil || len(got.Removed) != 1 {
		t.Fatalf("the second request was lost: %+v", got)
	}
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	if got := h.copyState(); got.NextAt != nil || strings.Contains(h.drive.textOf(rightsMemory), "khong-khai") {
		t.Fatalf("after the second copy: %+v", got)
	}
}

func TestRightsCopyFollowsTheFolderMySQL(t *testing.T) {
	h := newRightsVault(t)
	h.askCopy()
	h.svc.CopyRightsNow(context.Background(), h.tenant)
	other := h.source()
	other.FolderID = "anotherfolder01"
	if row, err := RightsCopyOf(context.Background(), &other); err != nil || row != nil {
		t.Fatalf("another folder shows the copy: %+v, %v", row, err)
	}
	if err := h.svc.Disconnect(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	h.askCopy("noi-bo")
	var rows int64
	if err := db.DB.Model(&models.KnowledgeRightsCopy{}).Where("tenant_id = ?", h.tenant).Count(&rows).Error; err != nil || rows != 0 {
		t.Fatalf("%d copies wait without a folder, %v", rows, err)
	}
}

func TestRightsCopyStopsWhenFolderDisconnectsDuringReadMySQL(t *testing.T) {
	for _, scenario := range []string{"table needs rewriting", "table already matches"} {
		t.Run(scenario, func(t *testing.T) {
			h := newRightsVault(t)
			original := h.drive.textOf(rightsMemory)
			if scenario == "table already matches" {
				var err error
				original, _, err = copyRights(original, h.rights(), nil)
				if err != nil {
					t.Fatal(err)
				}
				h.drive.put(rightsMemory, testRoot, "MEMORY.md", original)
			}
			h.askCopy()
			var disconnectErr error
			disconnected := false
			h.drive.set(func() {
				h.drive.onRead = func(id string) {
					if id == rightsMemory && !disconnected {
						disconnected = true
						disconnectErr = h.svc.Disconnect(context.Background(), h.tenant)
					}
				}
			})
			h.svc.CopyRightsNow(context.Background(), h.tenant)
			// textOf takes the fake server's mutex after the content request.
			got := h.drive.textOf(rightsMemory)
			if !disconnected || disconnectErr != nil || h.source().Enabled {
				t.Fatalf("disconnect during read = %t, %v", disconnected, disconnectErr)
			}
			if got != original {
				t.Fatal("copy wrote to the disconnected folder")
			}
			for _, right := range h.rights() {
				if right.Purpose != nil {
					t.Fatalf("copy imported a purpose from the disconnected folder: %s", right.Tag)
				}
			}
		})
	}
}
