package drivekb

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Disconnecting is all or nothing: the account goes with the folder, not
// before it.
func TestDisconnectKeepsTheAccountWhenItFailsMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	h.svc.revokeURL = h.drive.server.URL + "/revoke"
	h.withAuthor()
	broken := errors.New("broken")
	hook := db.DB.Callback().Update().Before("gorm:update")
	if err := hook.Register("test:broken", func(tx *gorm.DB) {
		if tx.Statement.Table == "drive_knowledge_files" {
			_ = tx.AddError(broken)
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := h.svc.Disconnect(ctx, h.tenant)
	_ = db.DB.Callback().Update().Remove("test:broken")
	if a, _ := GetAuthor(ctx, h.tenant); !errors.Is(err, broken) || a == nil || !h.source().Enabled || len(h.drive.revoked) != 0 {
		t.Fatalf("%v: account %+v, taken back %v", err, a, h.drive.revoked)
	}
	if err := h.svc.Disconnect(ctx, h.tenant); err != nil {
		t.Fatal(err)
	}
	if a, _ := GetAuthor(ctx, h.tenant); a != nil || h.source().Enabled || !slices.Equal(h.drive.revoked, []string{"r"}) {
		t.Errorf("account %+v, taken back %v", a, h.drive.revoked)
	}
}

// The account of a deleted company ends once the deletion holds, and not when
// it was given up.
func TestDeletingACompanyEndsItsAccessMySQL(t *testing.T) {
	ctx := context.Background()
	h := newVault(t)
	h.svc.revokeURL = h.drive.server.URL + "/revoke"
	h.withAuthor()
	h.adding()
	rows := func() (n int64) {
		var drafts, authors int64
		db.DB.Model(&models.DriveNoteDraft{}).Where("tenant_id = ?", h.tenant).Count(&drafts)
		db.DB.Model(&models.DriveNoteAuthor{}).Where("tenant_id = ?", h.tenant).Count(&authors)
		return drafts + authors
	}
	broken := errors.New("broken")
	if err := db.DB.Transaction(func(tx *gorm.DB) error {
		_, err := h.svc.DeleteTenant(tx, h.tenant)
		return errors.Join(err, broken)
	}); !errors.Is(err, broken) || rows() != 2 || !h.source().Enabled || len(h.drive.revoked) != 0 {
		t.Fatalf("a deletion that failed: %v, %d rows, taken back %v", err, rows(), h.drive.revoked)
	}
	var endAccess func(context.Context)
	if err := db.DB.Transaction(func(tx *gorm.DB) (err error) {
		endAccess, err = h.svc.DeleteTenant(tx, h.tenant)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	endAccess(ctx)
	if src := h.source(); rows() != 0 || src.Enabled || len(src.CredentialsEncrypted) != 0 || !slices.Equal(h.drive.revoked, []string{"r"}) {
		t.Errorf("%d rows, source %+v, taken back %v", rows(), src, h.drive.revoked)
	}
	h.wantReadable("nhaphang000001", "noi-bo", false)
}
