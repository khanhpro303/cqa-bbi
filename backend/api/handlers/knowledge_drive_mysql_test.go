package handlers

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestDriveKnowledgeRightsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.User{}, &models.GoogleIdentity{}); err != nil {
		t.Fatal(err)
	}
	tables := []any{&models.KnowledgeAccessTag{}, &models.KnowledgeRightsCopy{}, &models.DriveKnowledgeSource{}, &models.DriveKnowledgeFile{}, &models.DriveKnowledgeChunk{}, &models.DriveNoteAuthor{},
		&models.InternalWorkStaffProfile{}, &models.InternalWorkAssignmentGrant{}, &models.UserTenant{}, &models.ActivityLog{}}
	if err := database.AutoMigrate(tables...); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenant, other := pkg.NewUUID(), pkg.NewUUID()
	users := make([]models.User, 4)
	for i := range users {
		id := pkg.NewUUID()
		users[i] = models.User{ID: id, Email: id + "@drive.test", Name: "Drive test"}
	}
	t.Cleanup(func() {
		db.DB = previousDB
		for _, table := range tables {
			if err := database.Where("tenant_id IN ?", []string{tenant, other}).Delete(table).Error; err != nil {
				t.Error(err)
			}
		}
		if err := database.Delete(&users).Error; err != nil {
			t.Error(err)
		}
		if err := database.Delete(&models.Tenant{ID: tenant}).Error; err != nil {
			t.Error(err)
		}
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	if err := database.Create(&models.Tenant{ID: tenant, Name: "Drive test", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&users).Error; err != nil {
		t.Fatal(err)
	}

	// Two people in one department, typed differently; one who left the tenant.
	for i, department := range []string{"Mua hàng", " mua  HÀNG", "Kho vận", ""} {
		user := users[i].ID
		if err := database.Create(&models.InternalWorkStaffProfile{TenantID: tenant, UserID: user, Department: department}).Error; err != nil {
			t.Fatal(err)
		}
		if i != 2 {
			if err := database.Create(&models.UserTenant{TenantID: tenant, UserID: user, Role: "member"}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	now := time.Now()
	note := func(tenantID, id, md5, loaded string, live ...string) models.DriveKnowledgeFile {
		return models.DriveKnowledgeFile{
			TenantID: tenantID, FileID: id, Name: id + ".md", Path: "Areas/" + id + ".md", MD5: md5, TagsMD5: md5, LoadedMD5: loaded, Version: id,
			ModifiedAt: now, AccessTags: live, LiveTags: live, LoadedAt: &now,
		}
	}
	gone := note(tenant, "gone", "a", "a", "noi-bo")
	gone.RemovedAt = &now
	if err := database.Create(&[]models.DriveKnowledgeFile{
		note(tenant, "gia", "a", "a", "mua-hang"), note(tenant, "luat", "a", "a", "noi-bo"), note(tenant, "bao-hanh", "a", "a", "khach-hang"),
		note(tenant, "nhap", "a", ""), note(tenant, "moi", "a", "", "noi-bo"), gone, note(other, "khac", "a", "a", "noi-bo"),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.DriveKnowledgeSource{TenantID: tenant, Enabled: true, MaxFileKB: 1024}).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	h := NewDriveKnowledge(&config.Config{EncryptionKey: strings.Repeat("k", 32)})
	admin := ""
	call := func(handler gin.HandlerFunc, method, query, body string, want int) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("tenant_id", tenant)
		c.Set("user_id", admin)
		c.Request = httptest.NewRequest(method, "/?"+query, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		if rec.Code != want {
			t.Fatalf("%s %s %s: got %d, want %d: %s", method, query, body, rec.Code, want, rec.Body.String())
		}
		out := map[string]any{}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	names := func(query string) []string {
		t.Helper()
		out := []string{}
		for _, item := range call(h.Files, http.MethodGet, query, "", http.StatusOK)["items"].([]any) {
			out = append(out, item.(map[string]any)["file_id"].(string))
		}
		slices.Sort(out)
		return out
	}

	// The staff settings offer the departments of this company's folder, and
	// keep what was typed before.
	staff := func(c *gin.Context) {
		c.Params = gin.Params{{Key: "userId", Value: users[1].ID}}
		GetManagedInternalWorkStaff(c)
	}
	if got := call(staff, http.MethodGet, "", "", http.StatusOK); got["department"] != " mua  HÀNG" || !reflect.DeepEqual(got["departments"], []any{}) {
		t.Fatalf("staff settings = %v", got)
	}
	lists := []models.DriveKnowledgeFile{note(tenant, "memory", "a", ""), note(other, "memory", "a", "")}
	lists[0].Path, lists[0].Departments = "MEMORY.md", models.KnowledgeTagList{"Mua hàng", "Kho vận"}
	lists[1].Path, lists[1].Departments = "MEMORY.md", models.KnowledgeTagList{"Khác"}
	if err := database.Create(&lists).Error; err != nil {
		t.Fatal(err)
	}
	if got := call(staff, http.MethodGet, "", "", http.StatusOK); got["department"] != " mua  HÀNG" || !reflect.DeepEqual(got["departments"], []any{"Mua hàng", "Kho vận"}) || got["departments_unreadable"] != false {
		t.Fatalf("staff settings = %v", got)
	}
	// A note that can no longer be read keeps its last list, marked as such.
	if err := database.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND file_id = ?", tenant, "memory").Update("tag_error", "front_matter_invalid").Error; err != nil {
		t.Fatal(err)
	}
	if got := call(staff, http.MethodGet, "", "", http.StatusOK); !reflect.DeepEqual(got["departments"], []any{"Mua hàng", "Kho vận"}) || got["departments_unreadable"] != true {
		t.Fatalf("staff settings = %v", got)
	}
	if err := database.Where("file_id = ?", "memory").Where("tenant_id IN ?", []string{tenant, other}).Delete(&models.DriveKnowledgeFile{}).Error; err != nil {
		t.Fatal(err)
	}

	overview := call(h.Get, http.MethodGet, "", "", http.StatusOK)
	if got := overview["departments"].([]any); len(got) != 1 || got[0].(map[string]any)["name"] != "mua hàng" || got[0].(map[string]any)["people"] != float64(2) {
		t.Fatalf("departments = %v", got)
	}
	if got := overview["unknown_tags"].([]any); len(got) != 3 {
		t.Fatalf("unknown tags = %v", got)
	}
	// Without a rights table nobody reads anything.
	for _, reader := range []string{"customer", "staff", "department"} {
		if got := names("reader=" + reader + "&department=mua+h%C3%A0ng"); len(got) != 0 {
			t.Fatalf("%s reads %v without rights", reader, got)
		}
	}

	// One member linked Google: they lose what is not shared with them.
	if err := database.Create(&models.GoogleIdentity{UserID: users[0].ID, Subject: users[0].ID, Email: "l.an@gmail.com"}).Error; err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{
		`{"tag":"a/b","audience":"internal"}`, `{"tag":"","audience":"internal"}`, `{"tag":"x","audience":"everyone"}`, `{"tag":"x","audience":"department"}`,
		`{"tag":"quyen/Cho-Duyet","audience":"internal"}`, `{"tag":"x","audience":"internal","purpose":"a %% b"}`,
	} {
		call(h.SaveRight, http.MethodPut, "", body, http.StatusBadRequest)
	}
	call(h.SaveRight, http.MethodPut, "", `{"tag":"quyen/Mua-Hang","audience":"department","departments":["Mua Hàng"]}`, http.StatusOK)
	call(h.SaveRight, http.MethodPut, "", `{"tag":"khach-hang","audience":"external"}`, http.StatusOK)
	overview = call(h.SaveRight, http.MethodPut, "", `{"tag":"noi-bo","audience":"internal"}`, http.StatusOK)
	if got := overview["states"].(map[string]any); got["ready"] != float64(3) || got["waiting"] != float64(1) || got["no_tag"] != float64(1) {
		t.Fatalf("states = %v", got)
	}

	for query, want := range map[string][]string{
		"reader=customer": {"bao-hanh"},
		"reader=staff":    {"bao-hanh", "luat"},
		"reader=department&department=" + url.QueryEscape("mua hàng"): {"bao-hanh", "gia", "luat"},
		"reader=department&department=" + url.QueryEscape("kho vận"):  {"bao-hanh", "luat"},
		"state=no_tag": {"nhap"},
		"q=GIA":        {"gia"},
		"":             {"bao-hanh", "gia", "luat", "moi", "nhap"},
	} {
		if got := names(query); !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", query, got, want)
		}
	}

	// Trying the search as someone else never shows an admin more text than
	// they may read themselves.
	for _, id := range []string{"gia", "luat", "bao-hanh"} {
		if err := database.Create(&models.DriveKnowledgeChunk{
			ID: pkg.NewUUID(), TenantID: tenant, FileID: id, Version: id, Heading: "Mục " + id, Content: "Nội dung về lương " + id,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	search := func(body string) map[string]string {
		t.Helper()
		res := call(h.Search, http.MethodPost, "", body, http.StatusOK)
		if res["problem"] != drivekb.ErrNoVectorStore {
			t.Fatalf("result = %v", res)
		}
		out := map[string]string{}
		for _, item := range res["passages"].([]any) {
			p := item.(map[string]any)
			out[p["file_id"].(string)] = p["content"].(string)
			if p["by_words"] != true || p["heading"] == "" || p["name"] == "" || p["url"] == "" {
				t.Fatalf("passage = %v", p)
			}
		}
		return out
	}
	const asBuyer = `{"query":"lương","reader":"department","department":"Mua hàng"}`
	text := func(id string) string { return "Nội dung về lương " + id }
	for _, c := range []struct {
		admin, body string
		want        map[string]string
	}{
		{users[0].ID, asBuyer, map[string]string{"gia": text("gia"), "luat": text("luat"), "bao-hanh": text("bao-hanh")}},
		{users[3].ID, asBuyer, map[string]string{"luat": text("luat"), "bao-hanh": text("bao-hanh")}},
		{pkg.NewUUID(), asBuyer, map[string]string{}},
		{users[0].ID, `{"query":"lương","reader":"customer"}`, map[string]string{"bao-hanh": text("bao-hanh")}},
		{users[0].ID, `{"query":"lương","reader":"member","user_id":"` + users[3].ID + `"}`, map[string]string{"luat": text("luat"), "bao-hanh": text("bao-hanh")}},
		{users[0].ID, `{"query":"không-có","reader":"customer"}`, map[string]string{}},
	} {
		admin = c.admin
		if got := search(c.body); !maps.Equal(got, c.want) {
			t.Errorf("%s as admin %s: got %v, want %v", c.body, c.admin, got, c.want)
		}
	}
	for _, body := range []string{
		`{"query":" ","reader":"staff"}`, `{"query":"lương"}`, `{"query":"lương","reader":"everyone"}`,
		`{"query":"lương","reader":"member","user_id":"` + users[2].ID + `"}`, `{"query":"` + strings.Repeat("a", 501) + `","reader":"staff"}`,
	} {
		call(h.Search, http.MethodPost, "", body, http.StatusBadRequest)
	}

	member := func(i int) string { return "reader=member&user_id=" + users[i].ID }
	everything := []string{"bao-hanh", "gia", "luat"}
	if a, b := names(member(0)), names(member(1)); !slices.Equal(a, everything) || !slices.Equal(b, everything) {
		t.Fatalf("members without the guard read %v and %v", a, b)
	}
	call(h.Files, http.MethodGet, member(2), "", http.StatusBadRequest) // left the company
	if err := database.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", tenant).
		Updates(map[string]any{"google_guard": true, "page_token": "1"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND file_id = ?", tenant, "gia").
		Update("google_readers", &models.KnowledgeTagList{"group:mua@bbi.test", "lan@gmail.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if got := names(member(0)); !slices.Equal(got, []string{"bao-hanh", "gia"}) {
		t.Fatalf("the linked member reads %v", got)
	}
	if got := names(member(1)); !slices.Equal(got, everything) {
		t.Fatalf("the member without Google reads %v", got)
	}
	overview = call(h.Get, http.MethodGet, "", "", http.StatusOK)
	if got := overview["sharing"].(map[string]any); got["hidden"] != float64(1) || got["grouped"] != float64(1) || got["public"] != float64(0) {
		t.Fatalf("sharing = %v", got)
	}
	if got := overview["members"].([]any); len(got) != 3 {
		t.Fatalf("members = %v", got)
	}
	if err := database.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", tenant).Update("google_guard", false).Error; err != nil {
		t.Fatal(err)
	}
	call(h.SaveGoogleGuard, http.MethodPut, "", `{}`, http.StatusBadRequest)

	// What a tag is for stays until it is changed, and an empty text clears it.
	settled := func() map[string]any {
		t.Helper()
		var out map[string]any
		for range 100 {
			out = call(h.Get, http.MethodGet, "", "", http.StatusOK)
			if state, _ := out["rights_copy"].(map[string]any); state != nil && state["error"] != "" {
				return out
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("the copy of the rights did not end: %v", out["rights_copy"])
		return nil
	}
	for _, c := range []struct {
		body string
		want any
	}{
		{`{"tag":"noi-bo","audience":"internal"}`, nil},
		{`{"tag":"noi-bo","audience":"internal","purpose":" Quy trình\n chung "}`, "Quy trình chung"},
		{`{"tag":"noi-bo","audience":"internal"}`, "Quy trình chung"},
		{`{"tag":"noi-bo","audience":"internal","purpose":""}`, ""},
	} {
		for _, item := range call(h.SaveRight, http.MethodPut, "", c.body, http.StatusOK)["rights"].([]any) {
			if right := item.(map[string]any); right["tag"] == "noi-bo" && right["purpose"] != c.want {
				t.Fatalf("%s: purpose = %v", c.body, right["purpose"])
			}
		}
	}
	// The rights are saved although this source has no key to copy them with.
	if state := settled()["rights_copy"].(map[string]any); state["error"] != drivekb.ErrCredentials || state["next_at"] != nil {
		t.Fatalf("copy = %v", state)
	}
	var copyBefore, copyAfter models.KnowledgeRightsCopy
	if err := database.Take(&copyBefore, "tenant_id = ?", tenant).Error; err != nil {
		t.Fatal(err)
	}
	call(h.DeleteRight, http.MethodDelete, "tag=chi-co-trong-memory", "", http.StatusOK)
	if err := database.Take(&copyAfter, "tenant_id = ?", tenant).Error; err != nil {
		t.Fatal(err)
	}
	if copyAfter.Asked != copyBefore.Asked || !slices.Equal(copyAfter.Removed, copyBefore.Removed) {
		t.Fatalf("deleting an absent tag changed the copy: asked = %d, removed = %v", copyAfter.Asked, copyAfter.Removed)
	}

	// Notes with the pending tag are counted, not offered for rights.
	waiting := note(tenant, "cho", "a", "a", drivekb.PendingTag)
	if err := database.Create(&waiting).Error; err != nil {
		t.Fatal(err)
	}
	overview = call(h.Get, http.MethodGet, "", "", http.StatusOK)
	if got := overview["pending_tag"].(map[string]any); got["tag"] != drivekb.PendingTag || got["files"] != float64(1) || len(overview["unknown_tags"].([]any)) != 0 {
		t.Fatalf("pending = %v, unknown = %v", got, overview["unknown_tags"])
	}
	if err := database.Delete(&waiting).Error; err != nil {
		t.Fatal(err)
	}

	// Taking the right away closes the notes at once.
	call(h.DeleteRight, http.MethodDelete, "tag=noi-bo", "", http.StatusOK)
	if got := names("reader=staff"); !slices.Equal(got, []string{"bao-hanh"}) {
		t.Fatalf("after delete: %v", got)
	}

	settled()

	call(h.Save, http.MethodPut, "", `{"max_file_kb":0}`, http.StatusBadRequest)
	call(h.Save, http.MethodPut, "", `{"max_file_kb":10,"folder":"https://evil.example/folders/abcdefghijkl"}`, http.StatusBadRequest)
	call(h.Save, http.MethodPut, "", `{"max_file_kb":10,"folder":"abcdefghijkl","credentials":"{}"}`, http.StatusUnprocessableEntity)
	call(h.Save, http.MethodPut, "", `{"max_file_kb":10,"load_from_hour":0,"load_to_hour":0}`, http.StatusOK)
	call(h.Sync, http.MethodPost, "", "", http.StatusAccepted)
	overview = call(h.Disconnect, http.MethodDelete, "", "", http.StatusOK)
	if src := overview["source"].(map[string]any); src["enabled"] != false || src["max_file_kb"] != float64(10) {
		t.Fatalf("source = %v", src)
	}
	call(h.Sync, http.MethodPost, "", "", http.StatusConflict)
	if got := names("reader=customer"); len(got) != 0 {
		t.Fatalf("still readable after disconnect: %v", got)
	}
}
