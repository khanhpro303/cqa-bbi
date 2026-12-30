package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestListTenantsCarriesEachTenantsBannersMySQL(t *testing.T) {
	f := newRoleFixture(t)
	now := time.Now()
	user := f.users["member"]
	plain, outsider := pkg.NewUUID(), pkg.NewUUID()
	for _, id := range []string{plain, outsider} {
		if err := db.DB.Create(&models.Tenant{ID: id, Name: "t", Slug: "t-" + id[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Create(&models.UserTenant{UserID: user, TenantID: plain, Role: "member"}).Error; err != nil {
		t.Fatal(err)
	}
	for id, photo := range map[string]string{f.tenant: "mine", outsider: "theirs"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: id, SettingKey: tenantBannersKey, ValuePlain: `[{"id":"` + photo + `","offset":20}]`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/tenants", nil)
	c.Set("user_id", user)
	ListTenants(c)

	var got []TenantResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d, err %v, body %s", w.Code, err, w.Body)
	}
	banners := map[string][]TenantBanner{}
	for _, tenant := range got {
		banners[tenant.ID] = tenant.Banners
	}
	if len(got) != 2 || len(banners[f.tenant]) != 1 || banners[f.tenant][0].ID != "mine" || len(banners[plain]) != 0 {
		t.Fatalf("unexpected tenants: %+v", got)
	}
	// This member may only read messages, so the list offers no banner editing.
	if got[0].CanEditBanners || got[1].CanEditBanners {
		t.Fatalf("read-only member offered banner editing: %+v", got)
	}
}

// A deleted company leaves neither its Google sign-ins nor what its people had
// written in drafts, and the sync has nothing left to go on with.
func TestDeleteTenantForgetsItsDriveMySQL(t *testing.T) {
	f := newRoleFixture(t)
	other, later := pkg.NewUUID(), time.Now().Add(time.Hour)
	for _, id := range []string{f.tenant, other} {
		// The token cannot be opened, so that no test asks Google to end it.
		for _, row := range []any{
			&models.DriveKnowledgeSource{TenantID: id, Enabled: true, FolderID: "folder-1", CredentialsEncrypted: []byte("key")},
			&models.DriveNoteAuthor{TenantID: id, FolderID: "folder-1", Subject: id, Email: "kho@example.com", TokenEncrypted: []byte("token")},
			&models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: id, UserID: f.users["member"], Status: models.NoteDraft, FolderID: "folder-1", Name: "Đổi trả.md", Content: "Đổi trong 7 ngày", ExpiresAt: later},
		} {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for _, table := range []any{&models.DriveKnowledgeSource{}, &models.DriveNoteAuthor{}, &models.DriveNoteDraft{}} {
			db.DB.Where("tenant_id IN ?", []string{f.tenant, other}).Delete(table)
		}
	})
	if code := f.call(DeleteTenant, "primary", "owner", "", ""); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	for id, want := range map[string]int64{f.tenant: 0, other: 1} {
		for name, table := range map[string]any{"accounts": &models.DriveNoteAuthor{}, "drafts": &models.DriveNoteDraft{}} {
			var n int64
			if err := db.DB.Model(table).Where("tenant_id = ?", id).Count(&n).Error; err != nil || n != want {
				t.Errorf("%d %s left, want %d, %v", n, name, want, err)
			}
		}
		var src models.DriveKnowledgeSource
		if err := db.DB.Take(&src, "tenant_id = ?", id).Error; err != nil || src.Enabled != (want == 1) || (len(src.CredentialsEncrypted) > 0) != (want == 1) {
			t.Errorf("source = %+v, %v", src, err)
		}
	}
}
