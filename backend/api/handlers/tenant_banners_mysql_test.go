package handlers

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func testBannerPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		img.Set(x, height/2, color.RGBA{200, 30, 30, 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestTenantBannersMySQL(t *testing.T) {
	f := newRoleFixture(t)
	savedRoot := tenantFilesRoot
	tenantFilesRoot = t.TempDir()
	t.Cleanup(func() { tenantFilesRoot = savedRoot })
	gin.SetMode(gin.TestMode)

	call := func(user, method, path, contentType string, body []byte) *httptest.ResponseRecorder {
		r := gin.New()
		g := r.Group("/tenants/:tenantId", func(c *gin.Context) { c.Set("user_id", f.users[user]) }, middleware.TenantContext())
		edit := middleware.RequirePermission(models.PermSettings, "w")
		g.GET("/banners/:bannerId/:size", GetTenantBannerImage)
		g.POST("/banners", edit, UploadTenantBanner)
		g.PUT("/banners", edit, UpdateTenantBanners)
		g.DELETE("/banners/:bannerId", edit, DeleteTenantBanner)
		req := httptest.NewRequest(method, "/tenants/"+f.tenant+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	upload := func(user string, data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("image", "../../evil.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(data)
		_ = form.Close()
		return call(user, http.MethodPost, "/banners", form.FormDataContentType(), body.Bytes())
	}
	list := func(w *httptest.ResponseRecorder, status int) []TenantBanner {
		t.Helper()
		var got struct {
			Banners []TenantBanner `json:"banners"`
		}
		if w.Code != status {
			t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got.Banners
	}
	reject := func(w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if w.Code != status || !strings.Contains(w.Body.String(), code) {
			t.Fatalf("got %d %s, want %d %s", w.Code, w.Body, status, code)
		}
	}

	photo := testBannerPNG(t, 3000, 1000)
	reject(upload("member", photo), http.StatusForbidden, "permission_denied")
	reject(upload("admin", []byte("<svg onload=alert(1)>")), http.StatusBadRequest, "invalid_image")
	reject(upload("admin", testBannerPNG(t, 7000, 3000)), http.StatusRequestEntityTooLarge, "image_too_large")

	list(upload("admin", photo), http.StatusCreated)
	two := list(upload("admin", photo), http.StatusCreated)
	if len(two) != 2 || two[0].Offset != defaultBannerOffset || !strings.HasPrefix(two[0].Tiny, "data:image/jpeg;base64,") {
		t.Fatalf("unexpected banners: %+v", two)
	}

	// Members see the photo, scaled for its use; unknown ids and sizes do not resolve.
	for size, width := range map[string]int{"card": tenantBannerCardSide, "full": tenantBannerFullSide} {
		w := call("member", http.MethodGet, "/banners/"+two[0].ID+"/"+size, "", nil)
		config, format, err := image.DecodeConfig(w.Body)
		if w.Code != http.StatusOK || err != nil || format != "jpeg" || config.Width != width {
			t.Fatalf("%s: status %d, %s %dx%d, err %v", size, w.Code, format, config.Width, config.Height, err)
		}
	}
	reject(call("member", http.MethodGet, "/banners/"+two[0].ID+"/huge", "", nil), http.StatusNotFound, "banner_not_found")
	reject(call("member", http.MethodGet, "/banners/"+pkg.NewUUID()+"/card", "", nil), http.StatusNotFound, "banner_not_found")

	// Reorder and crop; a list that misses a photo is refused, not applied.
	order := func(body string) *httptest.ResponseRecorder {
		return call("admin", http.MethodPut, "/banners", "application/json", []byte(body))
	}
	swapped := list(order(`{"banners":[{"id":"`+two[1].ID+`","offset":140},{"id":"`+two[0].ID+`","offset":20}]}`), http.StatusOK)
	if swapped[0].ID != two[1].ID || swapped[0].Offset != 100 || swapped[1].Offset != 20 || swapped[0].Tiny == "" {
		t.Fatalf("unexpected order: %+v", swapped)
	}
	reject(order(`{"banners":[{"id":"`+two[0].ID+`","offset":1}]}`), http.StatusConflict, "banners_changed")
	reject(order(`{"banners":[{"id":"`+two[0].ID+`"},{"id":"`+two[0].ID+`"}]}`), http.StatusConflict, "banners_changed")

	stored, err := loadTenantBanners(db.DB, f.tenant)
	if err != nil || len(stored[f.tenant]) != 2 || stored[f.tenant][0].ID != two[1].ID {
		t.Fatalf("stored %+v, err %v", stored, err)
	}

	for len(list(upload("admin", photo), http.StatusCreated)) < maxTenantBanners {
	}
	reject(upload("admin", photo), http.StatusConflict, "too_many_banners")
	files, _ := filepath.Glob(filepath.Join(tenantFilesRoot, f.tenant, tenantBannersDirectory, "*"))
	if len(files) != maxTenantBanners*len(tenantBannerSizes) {
		t.Fatalf("%d files on disk after a refused upload", len(files))
	}

	left := list(call("admin", http.MethodDelete, "/banners/"+two[0].ID, "", nil), http.StatusOK)
	if len(left) != maxTenantBanners-1 {
		t.Fatalf("%d banners left", len(left))
	}
	if _, err := os.Stat(tenantBannerPath(f.tenant, two[0].ID, "full")); !os.IsNotExist(err) {
		t.Fatalf("deleted photo still on disk: %v", err)
	}
	reject(call("admin", http.MethodDelete, "/banners/"+two[0].ID, "", nil), http.StatusNotFound, "banner_not_found")
}

func TestAdoptBundledBannersMySQL(t *testing.T) {
	f := newRoleFixture(t)
	savedRoot := tenantFilesRoot
	tenantFilesRoot = t.TempDir()
	const slug = "bbi"
	key := bundledBannersMigrationKey + slug
	reset := func() {
		db.DB.Where("slug = ?", slug).Delete(&models.Tenant{})
		db.DB.Where("`key` = ?", key).Delete(&models.DataMigration{})
	}
	reset()
	t.Cleanup(func() { reset(); tenantFilesRoot = savedRoot })
	photos, err := bundledBanners.ReadDir(bundledBannersDirectory + "/" + slug)
	if err != nil || len(photos) != 3 {
		t.Fatalf("%d bundled photos, err %v", len(photos), err)
	}

	adopt := func() {
		t.Helper()
		if err := AdoptBundledBanners(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	banners := func(tenant string) []TenantBanner {
		t.Helper()
		got, err := loadTenantBanners(db.DB, tenant)
		if err != nil {
			t.Fatal(err)
		}
		return got[tenant]
	}
	files := func() int {
		found, _ := filepath.Glob(filepath.Join(tenantFilesRoot, "*", tenantBannersDirectory, "*"))
		return len(found)
	}
	company := func(settings map[string]string) string {
		t.Helper()
		now := time.Now()
		id := pkg.NewUUID()
		if err := db.DB.Create(&models.Tenant{ID: id, Name: slug, Slug: slug, Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
		for name, value := range settings {
			if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: id, SettingKey: name, ValuePlain: value, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
				t.Fatal(err)
			}
		}
		return id
	}

	// No such company here: nothing happens, and it still gets them later.
	adopt()
	id := company(map[string]string{bundledBannerCropsKey: "[10,140]"})

	// A folder it cannot write to leaves no trace, so the next start retries.
	writable := tenantFilesRoot
	tenantFilesRoot = filepath.Join(writable, "blocked")
	if err := os.WriteFile(tenantFilesRoot, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AdoptBundledBanners(t.Context()); err == nil || len(banners(id)) != 0 {
		t.Fatalf("err %v, banners %+v", err, banners(id))
	}
	tenantFilesRoot = writable

	adopt()
	got := banners(id)
	if len(got) != 3 || got[0].Offset != 10 || got[1].Offset != 100 || got[2].Offset != defaultBannerOffset || got[0].Tiny == "" {
		t.Fatalf("unexpected banners: %+v", got)
	}
	if files() != 3*len(tenantBannerSizes) {
		t.Fatalf("%d files on disk", files())
	}
	if other := banners(f.tenant); len(other) != 0 {
		t.Fatalf("another company got the photos: %+v", other)
	}

	// Deleted photos stay deleted.
	if _, err := editTenantBanners(db.DB, id, func([]TenantBanner) ([]TenantBanner, error) { return []TenantBanner{}, nil }); err != nil {
		t.Fatal(err)
	}
	adopt()
	if got := banners(id); len(got) != 0 {
		t.Fatalf("photos came back: %+v", got)
	}

	// A company that uploaded its own keeps only those.
	reset()
	before := files()
	id = company(map[string]string{tenantBannersKey: `[{"id":"own","offset":5}]`})
	adopt()
	if got := banners(id); len(got) != 1 || got[0].ID != "own" || files() != before {
		t.Fatalf("unexpected banners: %+v, %d files", got, files())
	}
}
