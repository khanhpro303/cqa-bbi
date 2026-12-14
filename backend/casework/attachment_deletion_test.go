package casework

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestRemoveDeletedWorkAttachment(t *testing.T) {
	archive := t.TempDir()
	root, err := os.OpenRoot(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write := func(name string) {
		t.Helper()
		target := filepath.Join(archive, name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"tenant/batch/managed.pdf", "tenant/work/personal-zalo/inbound.bin",
		"tenant/batch/another.pdf", "other/batch/saved.pdf"} {
		write(name)
	}
	for _, name := range []string{"tenant/batch/managed.pdf", "tenant/work/personal-zalo/inbound.bin"} {
		item := models.InternalWorkAttachmentDeletion{TenantID: "tenant", LocalPath: name}
		for range 2 {
			if err := removeDeletedWorkAttachment(root, item); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := root.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("deleted file %s: %v", name, err)
		}
	}
	for _, name := range []string{"other/batch/saved.pdf", "tenant/../other/batch/saved.pdf"} {
		if err := removeDeletedWorkAttachment(root, models.InternalWorkAttachmentDeletion{TenantID: "tenant", LocalPath: name}); err == nil {
			t.Fatalf("allowed deletion outside the tenant: %s", name)
		}
	}
	for _, name := range []string{"tenant/batch/another.pdf", "other/batch/saved.pdf"} {
		if _, err := root.Stat(name); err != nil {
			t.Fatalf("shared or unrelated file lost: %s: %v", name, err)
		}
	}
}

func TestPurgeDeletedWorkAttachmentMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	archive := t.TempDir()
	tenant := pkg.NewUUID()
	localPath := tenant + "/batch/upload.pdf"
	filename := filepath.Join(archive, localPath)
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	pending := models.InternalWorkAttachmentDeletion{ID: pkg.NewUUID(), TenantID: tenant, LocalPath: localPath, RetryAt: now}
	err := db.DB.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		// The worker consumes all due rows. A connection-local table keeps
		// this test from consuming other tests' cleanup jobs.
		if err := conn.Exec(`CREATE TEMPORARY TABLE internal_work_attachment_deletions (
			id CHAR(36) PRIMARY KEY,
			tenant_id CHAR(36) NOT NULL,
			local_path VARCHAR(512) NOT NULL,
			retry_at DATETIME(3) NOT NULL
		)`).Error; err != nil {
			return err
		}
		defer conn.Exec("DROP TEMPORARY TABLE internal_work_attachment_deletions")
		original := db.DB
		db.DB = conn
		defer func() { db.DB = original }()
		if err := conn.Create(&pending).Error; err != nil {
			return err
		}
		if err := purgeDeletedWorkAttachments(context.Background(), archive, now.Add(time.Second)); err != nil {
			return err
		}
		if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("archive file still accessible: %v", err)
		}
		var queued int64
		if err := conn.Model(&pending).Where("id = ?", pending.ID).Count(&queued).Error; err != nil || queued != 0 {
			t.Errorf("removed file's cleanup row remains: count=%d, %v", queued, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
