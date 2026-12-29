package drivekb

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// An access token can end before its time, and not every refusal is about
// rights: what a person agreed to waits for the next try.
func TestSaveOutlivesAPassingRefusalMySQL(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			h := newVault(t)
			d := h.changing("Ký biên bản.", "Ký.")
			h.drive.set(func() { h.drive.failWrite = status })
			if saved := h.save(d.ID); saved.Status != models.NoteSaving || saved.Content == "" {
				t.Fatalf("given up: %s %q", saved.Status, saved.Error)
			}
			h.drive.set(func() { h.drive.failWrite = 0 })
			h.clock = h.clock.Add(3 * time.Minute)
			h.svc.settleDue(context.Background())
			if saved := h.save(d.ID); saved.Status != models.NoteSaved || len(saved.Skipped) > 0 {
				t.Errorf("afterwards: %+v", saved)
			}
		})
	}
	h := newVault(t)
	d := h.changing("Ký biên bản.", "Ký.")
	h.drive.set(func() { h.drive.refused = 1 })
	if saved := h.save(d.ID); saved.Status != models.NoteSaved || saved.Attempts != 1 {
		t.Errorf("one token was refused: %+v", saved)
	}
	d = h.changing("Kiểm đếm", "Đếm")
	h.drive.set(func() { h.drive.noKey = "invalid_grant" })
	if saved := h.save(d.ID); saved.Status != models.NoteFailed || saved.Error != ErrCredentials {
		t.Errorf("a key that Google no longer takes: %s %q", saved.Status, saved.Error)
	}
}

func TestSyncTellsABadKeyFromAPassingRefusalMySQL(t *testing.T) {
	h := newVault(t)
	h.drive.set(func() { h.drive.refused = 2 })
	h.syncNow()
	for _, c := range []struct {
		status int
		key    string
		want   string
	}{{http.StatusUnauthorized, "", ErrUnavailable}, {0, "invalid_grant", ErrCredentials}, {0, "", ""}} {
		h.drive.set(func() { h.drive.fail, h.drive.noKey = c.status, c.key })
		h.clock = h.clock.Add(2 * time.Hour)
		h.tick()
		if src := h.source(); src.Error != c.want {
			t.Errorf("status %d, key %q: %q, want %q", c.status, c.key, src.Error, c.want)
		}
	}
}

func TestRefusalsOfGoogle(t *testing.T) {
	for _, c := range []struct {
		status       int
		reason, code string
		atOnce       bool
	}{
		{401, "authError", "drive_unavailable", true},
		{403, "", "drive_unavailable", true},
		{403, "userRateLimitExceeded", "drive_unavailable", true},
		{403, "dailyLimitExceeded", "drive_unavailable", false},
		{403, "sharingRateLimitExceeded", "drive_unavailable", false},
		{403, "storageQuotaExceeded", "storage_full", false},
		{403, "teamDriveFileLimitExceeded", "folder_full", false},
		{403, "numChildrenInNonRootLimitExceeded", "folder_full", false},
		{403, "insufficientFilePermissions", "drive_forbidden", false},
		{403, "accessNotConfigured", "drive_api_disabled", false},
		{408, "", "drive_unavailable", true},
		{429, "rateLimitExceeded", "drive_unavailable", true},
		{503, "backendError", "drive_unavailable", true},
	} {
		body := `{"error":{"errors":[{"reason":"` + c.reason + `"}]}}`
		if c.reason == "" {
			body = "<html>Sorry</html>"
		}
		client := &driveClient{token: "t"}
		atOnce, err := client.refusal(&http.Response{StatusCode: c.status, Body: io.NopCloser(strings.NewReader(body))})
		if CodeOf(err) != c.code || atOnce != c.atOnce || (client.token == "") != (c.status == 401) {
			t.Errorf("%d %s: %v, again at once %v, token %q", c.status, c.reason, err, atOnce, client.token)
		}
	}
}

// No room is not a lack of rights: asking for the whole Drive would not help.
func TestFullDriveIsNotALackOfAccessMySQL(t *testing.T) {
	for reason, want := range map[string]string{"storageQuotaExceeded": "storage_full", "numChildrenInNonRootLimitExceeded": "folder_full"} {
		t.Run(want, func(t *testing.T) {
			h := newVault(t)
			h.withAuthor()
			d := h.adding()
			h.drive.set(func() { h.drive.failWrite, h.drive.failReason = http.StatusForbidden, reason })
			account := NewAuthor{FolderID: testRoot, Subject: h.tenant, Email: "a@example.com", RefreshToken: "r"}
			if err := h.svc.ConnectAuthor(context.Background(), h.tenant, account); CodeOf(err) != want {
				t.Errorf("connecting the account: %v", err)
			}
			if saved := h.save(d.ID); saved.Status != models.NoteFailed || saved.Error != want {
				t.Errorf("saved: %s %q", saved.Status, saved.Error)
			}
		})
	}
	h := newVault(t)
	h.drive.set(func() {
		h.drive.failWrite, h.drive.failReason = http.StatusForbidden, "insufficientFilePermissions"
	})
	if err := h.svc.ConnectAuthor(context.Background(), h.tenant, NewAuthor{FolderID: testRoot, Subject: h.tenant, RefreshToken: "r"}); CodeOf(err) != ErrAuthorScope {
		t.Errorf("no right to the folder: %v", err)
	}
}

// What Google says when it gives no access token decides who has to act.
func TestSignInRefusalsMySQL(t *testing.T) {
	ctx := context.Background()
	for refused, want := range map[string]string{
		"invalid_grant": ErrAuthor, "unauthorized_client": ErrAuthor, "invalid_client": "google_app_rejected",
	} {
		h := newVault(t)
		h.withAuthor()
		d := h.adding()
		h.drive.set(func() { h.drive.noSignIn = refused })
		if saved := h.save(d.ID); saved.Status != models.NoteFailed || saved.Error != want {
			t.Errorf("%s: %s %q", refused, saved.Status, saved.Error)
		}
		a, err := GetAuthor(ctx, h.tenant)
		if err != nil || (a.Error == ErrAuthor) != (want == ErrAuthor) {
			t.Errorf("%s: the account is marked %q, %v", refused, a.Error, err)
		}
	}
}

// A save that began with one account must not tell on the next one.
func TestFailureOfAnOldAccountMySQL(t *testing.T) {
	h := newVault(t)
	h.withAuthor()
	d := h.adding()
	h.drive.set(func() { h.drive.noSignIn = "invalid_grant" })
	h.once("/token person", func() {
		sealed, _ := pkg.Encrypt([]byte("r2"), testKey)
		if err := db.DB.Model(&models.DriveNoteAuthor{}).Where("tenant_id = ?", h.tenant).Update("token_encrypted", sealed).Error; err != nil {
			t.Error(err)
		}
	})
	h.save(d.ID)
	if a, err := GetAuthor(context.Background(), h.tenant); err != nil || a.Error != "" {
		t.Errorf("the account connected meanwhile: %+v %v", a, err)
	}
}

// The rights of the folder may take some seconds to reach the trial file.
func TestNewAuthorMayTakeAMomentMySQL(t *testing.T) {
	h := newVault(t)
	h.drive.set(func() { h.drive.hidden = 4 })
	h.withAuthor()
}
