package handlers

import (
	"bytes"
	"encoding/json"
	"image"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func TestUserAvatarsMySQL(t *testing.T) {
	f := newRoleFixture(t)
	savedRoot := tenantFilesRoot
	tenantFilesRoot = t.TempDir()
	t.Cleanup(func() { tenantFilesRoot = savedRoot })
	member := f.users["member"]
	t.Cleanup(func() { db.DB.Where("user_id = ?", member).Delete(&models.ZaloWhitelist{}) })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/avatars/:photoId", GetUserAvatarPhoto)
	signedIn := r.Group("", func(c *gin.Context) {
		c.Set("user_id", member)
		c.Set("tenant_id", f.tenant)
		c.Set("tenant_role", "admin")
	})
	signedIn.GET("/profile", GetProfile)
	signedIn.POST("/profile/avatar", UploadProfileAvatar)
	signedIn.PUT("/profile/avatar", PickProfileMascot)
	signedIn.DELETE("/profile/avatar", DeleteProfileAvatar)
	signedIn.PUT("/profile", UpdateProfile)
	signedIn.PUT("/profile/password", ChangeProfilePassword)
	signedIn.GET("/users", ListTenantUsers)
	signedIn.GET("/assignee-options", ListInternalWorkAssigneeOptions)

	call := func(method, path, contentType string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	read := func(w *httptest.ResponseRecorder, into any) {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(w *httptest.ResponseRecorder, avatar, zalo string) profileAvatar {
		t.Helper()
		var got profileAvatar
		read(w, &got)
		if avatar != "photo" && got.Avatar != avatar || got.ZaloAvatar != zalo {
			t.Fatalf("avatar = %+v, want %q and Zalo %q", got, avatar, zalo)
		}
		return got
	}
	profile := func() *httptest.ResponseRecorder { return call(http.MethodGet, "/profile", "", nil) }
	pick := func(name string) *httptest.ResponseRecorder {
		return call(http.MethodPut, "/profile/avatar", "application/json", []byte(`{"mascot":"`+name+`"}`))
	}
	upload := func(data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("image", "../../evil.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(data)
		_ = form.Close()
		return call(http.MethodPost, "/profile/avatar", form.FormDataContentType(), body.Bytes())
	}
	link := func(tenant, status, photo string, age time.Duration) {
		t.Helper()
		created := time.Now().Add(-age)
		channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: pkg.NewUUID(), Name: "OA",
			CredentialsEncrypted: []byte{}, Metadata: "{}", CreatedAt: created, UpdatedAt: created}
		if err := db.DB.Create(&channel).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Create(&models.ZaloWhitelist{
			ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, UserID: member, ZaloUserID: "z-" + pkg.NewUUID()[:8], Name: "Kho",
			Avatar: photo, Status: status, CreatedAt: created, UpdatedAt: created,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	const zaloPhoto, otherCompany = "https://s120.zadn.vn/kho.jpg", "https://s120.zadn.vn/other.jpg"

	// Nothing chosen and nothing linked: pages draw initials.
	expect(profile(), "", "")

	// A link gives the default, but only a usable photo of an active link.
	link(f.tenant, "pending", "https://s120.zadn.vn/pending.jpg", 0)
	link(f.tenant, "active", "http://insecure.example/a.jpg", time.Minute)
	link(f.tenant, "active", zaloPhoto, time.Hour)
	expect(profile(), zaloPhoto, zaloPhoto)

	// A chosen avatar wins, and a later link does not overwrite it.
	expect(pick("fox"), "mascot:fox", zaloPhoto)
	other := models.Tenant{ID: pkg.NewUUID(), Name: "other", Settings: "{}", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	other.Slug = "other-" + other.ID[:8]
	if err := db.DB.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	link(other.ID, "active", otherCompany, 0)
	expect(profile(), "mascot:fox", otherCompany)
	for _, bad := range []string{"", "../fox", "photo:x", strings.Repeat("a", 41)} {
		if w := pick(bad); w.Code != http.StatusBadRequest {
			t.Fatalf("mascot %q = %d", bad, w.Code)
		}
	}

	// An uploaded photo is re-encoded, served without sign-in and replaced as one file.
	first := expect(upload(testBannerPNG(t, 900, 900)), "photo", otherCompany).Avatar
	path := "/avatars/" + strings.TrimPrefix(first, "photo:")
	w := call(http.MethodGet, path, "", nil)
	if config, format, err := image.DecodeConfig(w.Body); err != nil || format != "jpeg" || config.Width != 320 || config.Height != 320 {
		t.Fatalf("photo %d = %s %+v, %v", w.Code, format, config, err)
	}
	for _, bad := range [][]byte{nil, []byte("not an image")} {
		if w := upload(bad); w.Code != http.StatusBadRequest {
			t.Fatalf("bad upload = %d: %s", w.Code, w.Body)
		}
	}
	if w := upload(testBannerPNG(t, 2049, 2048)); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload = %d: %s", w.Code, w.Body)
	}
	expect(profile(), first, otherCompany)
	second := expect(upload(testBannerPNG(t, 200, 200)), "photo", otherCompany).Avatar
	if w := call(http.MethodGet, path, "", nil); second == first || w.Code != http.StatusNotFound {
		t.Fatalf("replaced photo is still served: %d", w.Code)
	}
	if w := call(http.MethodGet, "/avatars/..%2F..%2Fevil", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("odd photo id = %d", w.Code)
	}

	// Every list shows the chosen avatar.
	listed := func() string {
		t.Helper()
		var users []TenantUserResponse
		read(call(http.MethodGet, "/users", "", nil), &users)
		for _, user := range users {
			if user.UserID == member {
				return user.Avatar
			}
		}
		t.Fatal("member is not listed")
		return ""
	}
	options := func() []InternalWorkAssigneeOption {
		t.Helper()
		var list []InternalWorkAssigneeOption
		read(call(http.MethodGet, "/assignee-options", "", nil), &list)
		if len(list) != 2 {
			t.Fatalf("options = %+v", list)
		}
		return list
	}
	assignee := func() string {
		t.Helper()
		views := []customerCaseView{{CustomerCase: models.CustomerCase{ID: "work", AssigneeID: member}}}
		if err := resolveCaseAssigneeAvatars(db.DB, f.tenant, views, nil); err != nil {
			t.Fatal(err)
		}
		return views[0].AssigneeAvatar
	}
	if got := listed(); got != second {
		t.Fatalf("users list = %q, want %q", got, second)
	}
	for _, option := range options() {
		if option.Avatar != second {
			t.Fatalf("option = %+v, want %q", option, second)
		}
	}
	if got := assignee(); got != second {
		t.Fatalf("assignee = %q, want %q", got, second)
	}

	// Saving the name or password leaves alone an avatar picked in the meantime.
	hash, err := bcrypt.GenerateFromPassword([]byte("Old@12345"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.User{}).Where("id = ?", member).Update("password_hash", string(hash)).Error; err != nil {
		t.Fatal(err)
	}
	updates := db.DB.Callback().Update()
	for path, body := range map[string]string{
		"/profile":          `{"name":"New name"}`,
		"/profile/password": `{"current_password":"Old@12345","new_password":"New@12345"}`,
	} {
		if err := db.DB.Exec("UPDATE users SET avatar = ? WHERE id = ?", second, member).Error; err != nil {
			t.Fatal(err)
		}
		_ = updates.Before("gorm:begin_transaction").Register("test:pick_meanwhile", func(*gorm.DB) {
			db.DB.Exec("UPDATE users SET avatar = 'mascot:owl' WHERE id = ?", member)
		})
		w := call(http.MethodPut, path, "application/json", []byte(body))
		_ = updates.Remove("test:pick_meanwhile")
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, w.Code, w.Body)
		}
		expect(profile(), "mascot:owl", otherCompany)
	}
	var saved models.User
	if err := db.DB.Take(&saved, "id = ?", member).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Name != "New name" || bcrypt.CompareHashAndPassword([]byte(saved.PasswordHash), []byte("New@12345")) != nil {
		t.Fatalf("name or password was not saved: %q", saved.Name)
	}
	if err := db.DB.Exec("UPDATE users SET avatar = ? WHERE id = ?", second, member).Error; err != nil {
		t.Fatal(err)
	}

	// Removing it brings the Zalo photo back; a company never shows another company's link.
	expect(call(http.MethodDelete, "/profile/avatar", "", nil), otherCompany, otherCompany)
	if left, _ := filepath.Glob(filepath.Join(tenantFilesRoot, avatarPhotoDirectory, "*")); len(left) != 0 {
		t.Fatalf("files left: %v", left)
	}
	if got := listed(); got != zaloPhoto {
		t.Fatalf("users list = %q, want %q", got, zaloPhoto)
	}
	if got := assignee(); got != zaloPhoto {
		t.Fatalf("assignee = %q, want %q", got, zaloPhoto)
	}
}
