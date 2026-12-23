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
