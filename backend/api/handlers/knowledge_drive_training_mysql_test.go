package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// An admin lets the app make notes with their Google account, on the callback
// that signing in uses too.
func TestDriveAuthorSignInMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	admin, tenant := f.users[0], pkg.NewUUID()
	member := models.UserTenant{UserID: admin.ID, TenantID: tenant, Role: "admin", Permissions: `{"knowledge":"rw"}`}
	source := models.DriveKnowledgeSource{TenantID: tenant, Enabled: true, FolderID: "folder-1"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "Drive author", Slug: tenant, Settings: "{}"}, &member, &source} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, row := range []any{&models.ActivityLog{}, &models.DriveKnowledgeSource{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(row)
		}
		db.DB.Delete(&models.Tenant{}, "id = ?", tenant)
	})
	var kept []drivekb.NewAuthor
	var refused error
	f.handler.connectAuthor = func(_ context.Context, id string, who drivekb.NewAuthor) error {
		if id != tenant {
			t.Errorf("tenant = %s", id)
		}
		kept = append(kept, who)
		return refused
	}
	f.router.POST("/drive", func(c *gin.Context) { c.Set("user_id", admin.ID); c.Set("tenant_id", tenant) }, f.handler.StartDriveAuthor)
	begin := func(body string) (url.Values, *http.Cookie) {
		t.Helper()
		rec := f.do(http.MethodPost, "/drive", body)
		var out struct {
			RedirectURL string `json:"redirect_url"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("start = %d %s", rec.Code, rec.Body)
		}
		address, err := url.Parse(out.RedirectURL)
		if err != nil {
			t.Fatal(err)
		}
		query := address.Query()
		f.claims = googleTestClaims(query, "google-1", "Kho@Example.com")
		f.refresh, f.scope = "refresh-1", query.Get("scope")
		return query, cookieNamed(rec, googleFlowCookie)
	}
	back := "/" + tenant + "/knowledge?drive_author="

	query, cookie := begin(`{}`)
	if query.Get("scope") != "openid email "+drivekb.AuthorScope || query.Get("access_type") != "offline" || !strings.Contains(query.Get("prompt"), "consent") {
		t.Fatalf("asked Google for %v", query)
	}
	to, rec := f.callback(query, cookie)
	if to != back+"success" || cookieNamed(rec, "cqa_refresh_token") != nil {
		t.Fatalf("connected: %s", to)
	}
	if len(kept) != 1 || kept[0] != (drivekb.NewAuthor{FolderID: "folder-1", Subject: "google-1", Email: "kho@example.com", RefreshToken: "refresh-1", By: "Google test"}) {
		t.Fatalf("kept = %+v", kept)
	}
	if f.identity(admin.ID) != nil {
		t.Error("the account for notes also became a way to sign in")
	}
	var logged int64
	db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "knowledge.drive.author_connected").Count(&logged)
	if logged != 1 {
		t.Errorf("logged %d times", logged)
	}
	if query, _ := begin(`{"wide":true}`); query.Get("scope") != "openid email "+drivekb.AuthorWideScope {
		t.Errorf("wide scope = %s", query.Get("scope"))
	}

	// What stops it on the way back. Nothing may be kept then.
	kept = nil
	for name, tc := range map[string]struct {
		change func(query url.Values)
		want   string
	}{
		"nothing ticked":   {func(url.Values) { f.scope = "openid email" }, "drive_not_allowed"},
		"no lasting token": {func(url.Values) { f.refresh = "" }, "drive_not_allowed"},
		"another nonce":    {func(url.Values) { f.claims["nonce"] = "x" }, "google_rejected"},
		"another state":    {func(q url.Values) { q.Set("state", "drive_x") }, ""},
		"no longer admin": {func(url.Values) {
			db.DB.Model(&models.UserTenant{}).Where("user_id = ?", admin.ID).Update("role", "member")
		}, "permission_denied"},
		"left the company": {func(url.Values) { db.DB.Where("user_id = ?", admin.ID).Delete(&models.UserTenant{}) }, "permission_denied"},
		"new password": {func(url.Values) {
			db.DB.Model(&models.User{}).Where("id = ?", admin.ID).UpdateColumn("password_hash", "replaced")
		}, "permission_denied"},
	} {
		query, cookie := begin(`{}`)
		tc.change(query)
		want := back + tc.want
		if tc.want == "" {
			want = back + "session_expired" // the cookie still says which company
		}
		if to, _ := f.callback(query, cookie); to != want {
			t.Errorf("%s: %s", name, to)
		}
		db.DB.Save(&member)
		db.DB.Model(&models.User{}).Where("id = ?", admin.ID).UpdateColumn("password_hash", admin.PasswordHash)
	}
	query, _ = begin(`{}`)
	if to, _ := f.callback(query, nil); to != "/?drive_author=session_expired" {
		t.Errorf("no cookie: %s", to)
	}
	// A flow for one purpose does not finish another.
	query, cookie = begin(`{}`)
	query.Set("state", strings.Replace(query.Get("state"), googleDriveState, googleLinkState, 1))
	if to, _ := f.callback(query, cookie); !strings.HasSuffix(to, "google_link=session_expired") || f.identity(admin.ID) != nil {
		t.Errorf("as a link: %s", to)
	}
	if len(kept) != 0 {
		t.Fatalf("kept %+v", kept)
	}

	refused = &drivekb.CodeError{Code: drivekb.ErrAuthorScope}
	query, cookie = begin(`{}`)
	if to, _ := f.callback(query, cookie); to != back+drivekb.ErrAuthorScope {
		t.Errorf("folder refused: %s", to)
	}
	refused = drivekb.ErrNotConnected
	query, cookie = begin(`{}`)
	if to, _ := f.callback(query, cookie); to != back+"not_connected" {
		t.Errorf("another folder meanwhile: %s", to)
	}
	db.DB.Model(&source).Update("enabled", false)
	if rec := f.do(http.MethodPost, "/drive", `{}`); rec.Code != http.StatusConflict {
		t.Errorf("without a folder = %d", rec.Code)
	}
}

func TestNoteTrainersMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	tenant := pkg.NewUUID()
	rows := []any{
		&models.Tenant{ID: tenant, Name: "Trainers", Slug: tenant, Settings: "{}"},
		&models.UserTenant{UserID: f.users[0].ID, TenantID: tenant, Role: "member", Permissions: `{"second_brain":"rw"}`},
		&models.UserTenant{UserID: f.users[1].ID, TenantID: tenant, Role: "admin", Permissions: `{"knowledge":"rw"}`},
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.UserTenant{})
		db.DB.Delete(&models.Tenant{}, "id = ?", tenant)
	})
	if err := db.DB.Model(&models.User{}).Where("id = ?", f.users[0].ID).Update("avatar", "mascot:cat").Error; err != nil {
		t.Fatal(err)
	}
	got, err := noteTrainers(t.Context(), tenant)
	if err != nil || len(got) != 1 || got[0].UserID != f.users[0].ID || got[0].Avatar != "mascot:cat" {
		t.Fatalf("trainers = %+v, %v", got, err)
	}
	h := &DriveKnowledge{service: &drivekb.Service{}}
	f.router.GET("/training", func(c *gin.Context) { c.Set("tenant_id", tenant) }, h.Training)
	if rec := f.do(http.MethodGet, "/training", ""); rec.Code != http.StatusConflict {
		t.Fatalf("without a folder = %d %s", rec.Code, rec.Body)
	}

	// An account is of no use to an app that is not registered with Google.
	for _, row := range []any{
		&models.DriveKnowledgeSource{TenantID: tenant, Enabled: true, FolderID: "folder-1"},
		&models.DriveNoteAuthor{TenantID: tenant, FolderID: "folder-1", Subject: tenant, Email: "kho@example.com", TokenEncrypted: []byte("token")},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.DriveKnowledgeSource{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.DriveNoteAuthor{})
	})
	for _, ready := range []bool{true, false} {
		h.googleReady = ready
		rec := f.do(http.MethodGet, "/training", "")
		var out struct {
			Works     bool   `json:"author_works"`
			EditError string `json:"edit_error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || out.Works != ready || out.EditError != drivekb.ErrCredentials {
			t.Errorf("registered with Google %v: %d %s", ready, rec.Code, rec.Body)
		}
	}
}
