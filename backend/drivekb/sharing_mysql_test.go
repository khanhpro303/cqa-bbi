package drivekb

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// share replaces the sharing of a file. It leaves no trace in the change feed.
func (d *fakeDrive) share(id string, permissions ...drivePermission) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[id].Permissions = permissions
}

func user(email string) drivePermission { return drivePermission{Type: "user", EmailAddress: email} }

func (h *harness) guard(on bool, wantCode string) {
	h.Helper()
	err := h.svc.SetGoogleGuard(context.Background(), h.tenant, on)
	if got := ""; err != nil {
		got = CodeOf(err)
		if got != wantCode {
			h.Fatalf("guard %v: %v, want %q", on, err, wantCode)
		}
	} else if wantCode != "" {
		h.Fatalf("guard %v succeeded, want %q", on, wantCode)
	}
}

func (h *harness) wantReads(id string, r Reader, want bool) {
	h.Helper()
	rights, err := ListRights(context.Background(), db.DB, h.tenant)
	if err != nil {
		h.Fatal(err)
	}
	if got := (Rules{Tags: rights, GoogleGuard: h.source().GoogleGuard}).CanRead(h.file(id), r); got != want {
		h.Fatalf("%s read by %+v = %v, want %v (shared with %v)", id, r, got, want, h.file(id).GoogleReaders)
	}
}

func TestGoogleGuardFollowsTheSharingMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.right("khach", models.AccessExternal)
	h.drive.note("note-staff", testRoot, "Quy trình.md", tagged("quyen/noi-bo", "Trong nhà"))
	h.drive.note("note-guest", testRoot, "Bảo hành.md", tagged("quyen/khach", "Cho khách"))
	lan := Reader{Staff: true, Google: &GoogleAccount{Email: "lan@gmail.com"}}
	unlinked := Reader{Staff: true, GoogleUnlinked: true}
	unknown := Reader{Staff: true}
	h.syncNow()

	// Off: only tags count, and nothing about the sharing is kept.
	h.drive.share("note-staff", user("boss@bbi.vn"))
	h.hourLater()
	for _, r := range []Reader{lan, unlinked, unknown} {
		h.wantReads("note-staff", r, true)
	}
	if h.file("note-staff").GoogleReaders != nil {
		t.Fatal("the sharing was stored with the guard off")
	}

	// It can't be turned on while Google hides the sharing of the folder.
	h.guard(true, ErrSharingHidden)
	h.drive.share(testRoot, user("boss@bbi.vn"))
	h.guard(true, "")
	h.wantReads("note-staff", lan, false) // not listed yet
	h.wantReads("note-staff", unlinked, true)
	h.wantReads("note-guest", lan, true)
	h.drive.take("download")
	h.tick()
	h.wantReads("note-staff", lan, false)
	h.wantReads("note-staff", unknown, false)
	h.wantReads("note-staff", unlinked, true)
	h.wantReads("note-staff", Reader{Customer: true}, false)
	h.wantReads("note-guest", Reader{Customer: true}, true)

	// Sharing and unsharing arrive with the next check, without a new load.
	h.drive.share("note-staff", user("boss@bbi.vn"), user("L.an+kho@GMail.com"))
	h.hourLater()
	h.wantReads("note-staff", lan, true)
	h.drive.share("note-staff", user("boss@bbi.vn"))
	h.hourLater()
	h.wantReads("note-staff", lan, false)
	h.drive.share("note-staff")
	h.hourLater()
	if h.file("note-staff").GoogleReaders != nil {
		t.Fatal("a hidden sharing must be unknown")
	}
	h.wantReads("note-staff", lan, false)
	if n := h.drive.take("download"); n != 0 {
		t.Fatalf("sharing changes loaded %d notes again", n)
	}

	// Another key or limit does not switch the guard off, and a folder whose
	// sharing is hidden is not accepted while it is on.
	h.drive.share("note-staff", user("lan@gmail.com"))
	h.hourLater()
	if err := h.svc.Connect(context.Background(), h.tenant, keyFile(t), testRoot, DefaultSettings); err != nil {
		t.Fatal(err)
	}
	if !h.source().GoogleGuard || h.file("note-staff").GoogleReaders != nil {
		t.Fatalf("after reconnecting: guard=%v readers=%v", h.source().GoogleGuard, h.file("note-staff").GoogleReaders)
	}
	h.tick()
	h.wantReads("note-staff", lan, true)
	h.drive.folder("other-folder-1", "elsewhere", "Khác")
	if err := h.svc.Connect(context.Background(), h.tenant, nil, "other-folder-1", DefaultSettings); CodeOf(err) != ErrSharingHidden {
		t.Fatalf("connect a folder with hidden sharing: %v", err)
	}
	h.wantReads("note-staff", lan, true)

	h.guard(false, "")
	h.wantReads("note-staff", unknown, true)
	if h.file("note-staff").GoogleReaders != nil {
		t.Fatal("the sharing outlived the guard")
	}
	h.tick()
	h.drive.take("list")
	h.hourLater()
	if n := h.drive.take("list"); n != 0 {
		t.Fatalf("the hourly check lists the folder %d times with the guard off", n)
	}

	// The guard outlives a disconnect, so that connecting again does not widen
	// who reads. It can be turned off meanwhile, but not on.
	h.guard(true, "")
	if err := h.svc.Disconnect(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Connect(context.Background(), h.tenant, keyFile(t), "other-folder-1", DefaultSettings); CodeOf(err) != ErrSharingHidden {
		t.Fatalf("connect again to a hidden sharing: %v", err)
	}
	if err := h.svc.SetGoogleGuard(context.Background(), h.tenant, false); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.SetGoogleGuard(context.Background(), h.tenant, true); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("turned on while disconnected: %v", err)
	}
	if err := h.svc.Connect(context.Background(), h.tenant, keyFile(t), "other-folder-1", DefaultSettings); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchingTheGuardStopsARunningSyncMySQL(t *testing.T) {
	h := newHarness(t)
	h.drive.share(testRoot, user("boss@bbi.vn"))
	stale := h.source()
	stale.LeaseToken = pkg.NewUUID()
	if err := db.DB.Model(&stale).Update("lease_token", stale.LeaseToken).Error; err != nil {
		t.Fatal(err)
	}
	h.guard(true, "")
	if err := h.svc.saveSource(context.Background(), stale, map[string]any{"page_token": "old"}); !errors.Is(err, errLeaseLost) {
		t.Fatalf("a worker of the old rule could still write: %v", err)
	}
	if src := h.source(); src.PageToken != "" || !src.GoogleGuard {
		t.Fatalf("source = %+v", src)
	}
}

func TestMemberReaderMySQL(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	users := []models.User{}
	for range 3 {
		id := pkg.NewUUID()
		users = append(users, models.User{ID: id, Email: id + "@reader.test"})
	}
	links := []models.InternalWorkStaffProfile{
		{TenantID: h.tenant, UserID: users[0].ID, Department: "Kho"}, {TenantID: h.tenant, UserID: users[2].ID, Department: "Kho"},
	}
	for _, rows := range []any{
		&models.Tenant{ID: h.tenant, Name: "t", Slug: h.tenant, Settings: "{}"}, &users, &links,
		&models.UserTenant{TenantID: h.tenant, UserID: users[0].ID}, &models.UserTenant{TenantID: h.tenant, UserID: users[1].ID},
		&models.GoogleIdentity{UserID: users[0].ID, Subject: users[0].ID, Email: "lan@bbi.vn"},
	} {
		if err := db.DB.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", h.tenant).Delete(&models.InternalWorkStaffProfile{})
		db.DB.Where("tenant_id = ?", h.tenant).Delete(&models.UserTenant{})
		db.DB.Delete(&users)
		db.DB.Delete(&models.Tenant{ID: h.tenant})
	})
	r, err := MemberReader(ctx, db.DB, h.tenant, users[0].ID)
	if err != nil || !r.Staff || r.Department != "Kho" || r.GoogleUnlinked || r.Google == nil || *r.Google != (GoogleAccount{Email: "lan@bbi.vn"}) {
		t.Fatalf("linked member = %+v, %v", r, err)
	}
	r, err = MemberReader(ctx, db.DB, h.tenant, users[1].ID)
	if err != nil || !r.Staff || r.Department != "" || !r.GoogleUnlinked || r.Google != nil {
		t.Fatalf("member without Google = %+v, %v", r, err)
	}
	// A former member keeps a staff profile but reads nothing.
	if r, err = MemberReader(ctx, db.DB, h.tenant, users[2].ID); !errors.Is(err, gorm.ErrRecordNotFound) || r != (Reader{}) {
		t.Fatalf("former member = %+v, %v", r, err)
	}
	// Nor does anyone when the lookup fails.
	failed, cancel := context.WithCancel(ctx)
	cancel()
	if r, err = MemberReader(failed, db.DB, h.tenant, users[1].ID); err == nil || r != (Reader{}) {
		t.Fatalf("failed lookup = %+v, %v", r, err)
	}
}

func TestGoogleReaders(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	readers := googleReaders([]drivePermission{
		user(" An@BBI.vn"), user("an@bbi.vn"), {Type: "user", EmailAddress: "soon@bbi.vn", ExpirationTime: &future},
		{Type: "user", EmailAddress: "late@bbi.vn", ExpirationTime: &past}, {Type: "user", EmailAddress: "gone@bbi.vn", Deleted: true},
		{Type: "user", EmailAddress: "meta@bbi.vn", View: "metadata"}, {Type: "user"},
		{Type: "group", EmailAddress: "Kho@bbi.vn"}, {Type: "domain"},
	}, now)
	if want := (models.KnowledgeTagList{"an@bbi.vn", "group:kho@bbi.vn", "soon@bbi.vn"}); !equalReaders(readers, &want) {
		t.Fatalf("readers = %v, want %v", *readers, want)
	}
	if googleReaders(nil, now) != nil {
		t.Fatal("no answer from Google must stay unknown")
	}
	for _, tc := range []struct {
		account GoogleAccount
		want    bool
	}{
		{GoogleAccount{Email: "AN@bbi.vn"}, true},
		{GoogleAccount{Email: "x@bbi.vn"}, false},
		{GoogleAccount{Email: "kho@bbi.vn"}, false},
		{GoogleAccount{Email: "a.n@bbi.vn"}, false},
		{GoogleAccount{}, false},
	} {
		if got := tc.account.sharedWith(readers); got != tc.want {
			t.Errorf("%+v = %v, want %v", tc.account, got, tc.want)
		}
	}
	anyone := googleReaders([]drivePermission{{Type: "anyone"}}, now)
	if !(GoogleAccount{Email: "x@y.vn"}).sharedWith(anyone) || (GoogleAccount{Email: "x@y.vn"}).sharedWith(nil) {
		t.Fatal("anyone with the link must open a note, unknown sharing must not")
	}
	for in, want := range map[string]string{"L.a.n+x@googlemail.com": "lan@gmail.com", "l.an+x@bbi.vn": "l.an+x@bbi.vn", "": ""} {
		if got := normalizeGoogleEmail(in); got != want {
			t.Errorf("normalize %q = %q", in, got)
		}
	}
}

// The owner removes a secret from a note, then shares it with someone new.
func TestNewReadersWaitForTheEditedNoteMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	lan := Reader{Staff: true, Google: &GoogleAccount{Email: "lan@gmail.com"}}
	minh := Reader{Staff: true, Google: &GoogleAccount{Email: "minh@gmail.com"}}
	h.drive.share(testRoot, user("boss@bbi.vn"))
	h.drive.note("note", testRoot, "Giá.md", tagged("quyen/noi-bo", "Giá vốn bí mật"))
	h.drive.share("note", user("lan@gmail.com"), user("boss@bbi.vn"))
	h.guard(true, "")
	h.syncNow()
	h.wantReads("note", lan, true)
	h.wantReads("note", minh, false)

	h.drive.note("note", testRoot, "Giá.md", tagged("quyen/noi-bo", "Giá bán"))
	h.drive.share("note", user("minh@gmail.com"), user("boss@bbi.vn"))
	h.hourLater() // outside the loading hours: the old text is still what is read
	if f := h.file("note"); f.LoadedMD5 == f.MD5 {
		t.Fatal("the edited note was loaded already")
	}
	h.wantReads("note", lan, false) // removed at once
	h.wantReads("note", minh, false)
	h.syncNow()
	h.hourLater()
	h.wantReads("note", minh, true)
}

func TestConnectSeesAGuardSwitchedOnMeanwhileMySQL(t *testing.T) {
	h := newHarness(t)
	h.drive.share(testRoot, user("boss@bbi.vn"))
	h.guard(true, "")
	h.drive.share(testRoot)
	// Connect read the source before the switch.
	name := "test:before-the-switch"
	reads := 0
	if err := db.DB.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if found, ok := tx.Statement.Dest.(*[]models.DriveKnowledgeSource); ok && len(*found) == 1 {
			if reads++; reads == 1 {
				(*found)[0].GoogleGuard = false
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(name) })
	if err := h.svc.Connect(context.Background(), h.tenant, nil, testRoot, DefaultSettings); CodeOf(err) != ErrSharingHidden {
		t.Fatalf("connect = %v", err)
	}
}

func TestConnectSeesAnotherFolderConnectedMeanwhileMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.drive.files["rootfolder0002"] = &driveFile{ID: "rootfolder0002", Name: "Vault B", MimeType: folderMime}
	h.drive.note("note-b", "rootfolder0002", "B.md", tagged("quyen/noi-bo", "Nội quy"))
	if err := h.svc.Connect(context.Background(), h.tenant, nil, "rootfolder0002", DefaultSettings); err != nil {
		t.Fatal(err)
	}
	h.syncNow()
	h.wantReadable("note-b", "noi-bo", true)
	// Connect read the source while the first folder was still connected.
	name := "test:before-the-other-folder"
	reads := 0
	if err := db.DB.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		if found, ok := tx.Statement.Dest.(*[]models.DriveKnowledgeSource); ok && len(*found) == 1 {
			if reads++; reads == 1 {
				(*found)[0].FolderID = testRoot
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(name) })
	if err := h.svc.Connect(context.Background(), h.tenant, nil, testRoot, DefaultSettings); err != nil {
		t.Fatal(err)
	}
	h.wantReadable("note-b", "noi-bo", false)
}
