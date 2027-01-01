package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func openDryRunHandlerDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	prev := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = prev; _ = pool.Close() })
	return database
}

func TestListInternalWorkAssigneeOptionsFiltersActiveMappedAndSanitizesAvatar(t *testing.T) {
	database := openDryRunHandlerDB(t)
	if err := database.Callback().Query().After("gorm:query").Register("test:iw-options", func(tx *gorm.DB) {
		switch dest := tx.Statement.Dest.(type) {
		case *[]models.ZaloWhitelist:
			*dest = []models.ZaloWhitelist{
				{
					ID: "wl-chau", TenantID: "t1", ChannelID: "oa-1", UserID: "u-chau",
					ZaloUserID: "20003", Name: "Bbi - Châu", Avatar: "https://s120.zadn.vn/chau.jpg",
					Status: "active", Channel: &models.Channel{ID: "oa-1", Name: "Zalo OA BBI"},
				},
				{
					ID: "wl-unsafe-avatar", TenantID: "t1", ChannelID: "oa-1", UserID: "u-minh",
					ZaloUserID: "20004", Name: "Minh", Avatar: "http://insecure.example/minh.jpg",
					Status: "active", Channel: &models.Channel{ID: "oa-1", Name: "Zalo OA BBI"},
				},
				{
					ID: "wl-removed-user", TenantID: "t1", ChannelID: "oa-1", UserID: "u-removed",
					ZaloUserID: "20005", Name: "Đã nghỉ", Avatar: "https://s120.zadn.vn/old.jpg",
					Status: "active",
				},
			}
		case *[]TenantUserResponse:
			*dest = []TenantUserResponse{
				{UserID: "u-chau", Email: "chau@bbi.vn", Name: "Châu", Role: "member"},
				{UserID: "u-minh", Email: "minh@bbi.vn", Name: "Minh", Role: "member"},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", "t1")
		c.Set("tenant_role", "admin")
		c.Set("user_id", "admin-1")
	})
	router.GET("/internal-work/assignee-options", InternalWorkOnly, middleware.RequireRole("owner", "admin"), ListInternalWorkAssigneeOptions)

	req := httptest.NewRequest(http.MethodGet, "/internal-work/assignee-options", nil)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", res.Code, res.Body.String())
	}
	var options []InternalWorkAssigneeOption
	if err := json.Unmarshal(res.Body.Bytes(), &options); err != nil {
		t.Fatal(err)
	}
	if len(options) != 2 {
		t.Fatalf("expected 2 valid mapped options, got %+v", options)
	}
	if options[0].WhitelistID != "wl-chau" || options[0].Avatar != "https://s120.zadn.vn/chau.jpg" || options[0].UserID != "u-chau" {
		t.Fatalf("unexpected first option: %+v", options[0])
	}
	if options[1].WhitelistID != "wl-unsafe-avatar" || options[1].Avatar != "" {
		t.Fatalf("unsafe http avatar must be stripped: %+v", options[1])
	}
}

func TestResolveCaseAssigneeAvatarsPriorityAndSafety(t *testing.T) {
	database := openDryRunHandlerDB(t)
	if err := database.Callback().Query().After("gorm:query").Register("test:avatar-views", func(tx *gorm.DB) {
		switch dest := tx.Statement.Dest.(type) {
		case *int64:
			*dest = 1 // satisfy Migrator().HasTable(...)
		case *[]models.ZaloWhitelist:
			*dest = []models.ZaloWhitelist{
				{ID: "wl-oa", ChannelID: "oa-1", UserID: "u-chau", ZaloUserID: "20003", Avatar: "https://s120.zadn.vn/chau.jpg", Status: "active"},
				{ID: "wl-pz-linked", ChannelID: "oa-1", UserID: "u-minh", ZaloUserID: "20004", Avatar: "https://s120.zadn.vn/minh.jpg", Status: "active"},
				{ID: "wl-unsafe", ChannelID: "oa-1", UserID: "u-bad", ZaloUserID: "20005", Avatar: "http://evil.example/a.jpg", Status: "active"},
			}
		case *[]models.PersonalZaloIdentityLink:
			sender := "90004"
			*dest = []models.PersonalZaloIdentityLink{
				{ChannelID: "pz-1", AccountExternalID: "123", Kind: personalZaloStaffIdentity, TargetID: "wl-pz-linked", SenderID: &sender},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	channelsByID := map[string]complaintChannel{
		"oa-1": {ID: "oa-1", ChannelType: "zalo_oa"},
		"pz-1": {ID: "pz-1", ChannelType: "personal_zalo_import", ExternalID: "123"},
	}
	views := []customerCaseView{
		{CustomerCase: models.CustomerCase{ID: "by-whitelist", ChannelID: "pz-1", AssigneeWhitelistID: "wl-oa", AssigneeID: "u-chau"}},
		{CustomerCase: models.CustomerCase{ID: "by-personal-link", ChannelID: "pz-1", AssigneeZaloID: "90004"}},
		{CustomerCase: models.CustomerCase{ID: "by-user-fallback", ChannelID: "pz-1", AssigneeID: "u-minh"}},
		{CustomerCase: models.CustomerCase{ID: "unsafe-avatar", ChannelID: "oa-1", AssigneeWhitelistID: "wl-unsafe"}},
	}
	if err := resolveCaseAssigneeAvatars(database, "t1", views, channelsByID); err != nil {
		t.Fatal(err)
	}
	if views[0].AssigneeAvatar != "https://s120.zadn.vn/chau.jpg" {
		t.Fatalf("by-whitelist avatar = %q", views[0].AssigneeAvatar)
	}
	if views[1].AssigneeAvatar != "https://s120.zadn.vn/minh.jpg" {
		t.Fatalf("by-personal-link avatar = %q", views[1].AssigneeAvatar)
	}
	if views[2].AssigneeAvatar != "https://s120.zadn.vn/minh.jpg" {
		t.Fatalf("by-user-fallback avatar = %q", views[2].AssigneeAvatar)
	}
	if views[3].AssigneeAvatar != "" {
		t.Fatalf("unsafe avatar should be stripped, got %q", views[3].AssigneeAvatar)
	}
}

func TestUpdateCustomerCaseRejectsMemberAndUnmappedWhitelist(t *testing.T) {
	database := openDryRunHandlerDB(t)
	var whitelistRow models.ZaloWhitelist
	whitelistErr := error(nil)
	if err := database.Callback().Query().After("gorm:query").Register("test:case-wl-guard", func(tx *gorm.DB) {
		switch dest := tx.Statement.Dest.(type) {
		case *models.CustomerCase:
			*dest = models.CustomerCase{ID: "iw-1", TenantID: "t1", CaseKind: casework.Kind, AssigneeID: "u-member", Status: "open"}
		case *models.ZaloWhitelist:
			if whitelistErr != nil {
				tx.AddError(whitelistErr)
				return
			}
			*dest = whitelistRow
		}
	}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", "t1")
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
		c.Set("user_id", "u-member")
	})
	router.PATCH("/internal-work/:caseId", InternalWorkOnly, UpdateCustomerCase)

	// Member cannot assign via assignee_whitelist_id.
	req := httptest.NewRequest(http.MethodPatch, "/internal-work/iw-1", strings.NewReader(`{"assignee_whitelist_id":"wl-1"}`))
	req.Header.Set("X-Test-Role", "member")
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("member patch status = %d, want 403", res.Code)
	}

	// Admin cannot assign an unmapped whitelist entry.
	whitelistRow = models.ZaloWhitelist{ID: "wl-unmapped", TenantID: "t1", Status: "active", UserID: ""}
	req = httptest.NewRequest(http.MethodPatch, "/internal-work/iw-1", strings.NewReader(`{"assignee_whitelist_id":"wl-unmapped"}`))
	req.Header.Set("X-Test-Role", "admin")
	req.Header.Set("Content-Type", "application/json")
	res = httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "assignee_not_mapped") {
		t.Fatalf("unmapped whitelist status = %d, body = %s", res.Code, res.Body.String())
	}

	// Admin cannot assign a non-existent or pending whitelist entry.
	whitelistErr = gorm.ErrRecordNotFound
	req = httptest.NewRequest(http.MethodPatch, "/internal-work/iw-1", strings.NewReader(`{"assignee_whitelist_id":"wl-missing"}`))
	req.Header.Set("X-Test-Role", "admin")
	req.Header.Set("Content-Type", "application/json")
	res = httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "invalid_assignee") {
		t.Fatalf("missing whitelist status = %d, body = %s", res.Code, res.Body.String())
	}
}

func TestWhitelistUserMappingAndInternalWorkPermissionsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.ZaloWhitelist{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{},
		&models.PersonalZaloIdentityLink{}, &models.CustomerCase{}, &models.CustomerCaseEvent{},
		&models.CustomerCaseAlert{}, &models.CRMGroup{}, &models.Conversation{}, &models.ActivityLog{},
	); err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.UserTenant{}, &models.AIAgent{}, &models.AIAgentRevision{}, &models.AssistantChat{}, &models.AssistantSchedule{}, &models.AgentTask{}, &models.AgentTaskEvent{}); err != nil {
		t.Fatal(err)
	}

	const tenant = "wl-map-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	createFacebookOAuthTenant(t, database, "wl-other-tenant")
	now := time.Now().UTC()
	personalSender := "90003"
	fixtures := []any{
		&models.User{ID: "admin-1", Email: "admin@example.test", Name: "Admin"},
		&models.User{ID: "chau", Email: "chau@example.test", Name: "Nguyễn Châu"},
		&models.User{ID: "minh", Email: "minh@example.test", Name: "Trần Minh"},
		&models.UserTenant{UserID: "admin-1", TenantID: tenant, Role: "admin"},
		&models.UserTenant{UserID: "chau", TenantID: tenant, Role: "member"},
		&models.UserTenant{UserID: "minh", TenantID: tenant, Role: "member"},
		&models.Channel{ID: "oa-1", TenantID: tenant, ChannelType: "zalo_oa", Name: "Zalo OA", ExternalID: "oa-ext", IsActive: true, Metadata: `{"private":"channel-setting"}`, CredentialsEncrypted: []byte("test")},
		&models.Channel{ID: "oa-other", TenantID: "wl-other-tenant", ChannelType: "zalo_oa", Name: "Other OA", ExternalID: "oa-other-ext", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.Channel{ID: "pz-1", TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Personal Zalo", ExternalID: "pz-ext", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.ZaloWhitelist{ID: "wl-chau", TenantID: tenant, ChannelID: "oa-1", ZaloUserID: "20003", Name: "Bbi - Châu", Avatar: "https://s120.zadn.vn/chau.jpg", Status: "active", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: "wl-minh", TenantID: tenant, ChannelID: "oa-1", ZaloUserID: "20004", Name: "Bbi - Minh", Avatar: "https://s120.zadn.vn/minh.jpg", Status: "active", UserID: "minh", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: "wl-pending", TenantID: tenant, ChannelID: "oa-1", Name: "Chờ quét", Status: "pending", UserID: "chau", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: "wl-legacy-channel", TenantID: tenant, ChannelID: "oa-other", Name: "Kênh cũ", Status: "pending", VerifyToken: "LEGACY", CreatedAt: now, UpdatedAt: now},
		&models.PersonalZaloIdentityLink{ID: "pzl-1", TenantID: tenant, ChannelID: "pz-1", AccountExternalID: "pz-ext", Kind: "staff", TargetID: "wl-chau", SenderID: &personalSender, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now},
		&models.CustomerCase{ID: "work-pending", TenantID: tenant, ChannelID: "pz-1", CaseKind: casework.Kind, AssigneeZaloID: personalSender, AssigneeName: "Bbi - Châu", Title: "Soạn đơn gấp", Images: "[]"},
	}
	for _, row := range fixtures {
		if err := database.Create(row).Error; err != nil {
			t.Fatalf("create %T fixture: %v", row, err)
		}
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
		c.Set("tenant_permissions", `{"channels":"r"}`)
		c.Set("user_id", c.GetHeader("X-Test-User"))
		c.Set("user_email", "actor@example.test")
	})
	router.GET("/zalo-whitelist", middleware.RequireAnyPermission("crm:r", "settings:r", "channels:r"), ListZaloWhitelist)
	router.POST("/zalo-whitelist", middleware.RequireRole("owner", "admin"), AddZaloWhitelist)
	router.POST("/zalo-whitelist/invite", middleware.RequireRole("owner", "admin"), InviteZaloWhitelist)
	router.PUT("/zalo-whitelist/:id/user", middleware.RequireRole("owner", "admin"), UpdateZaloWhitelistUser)
	router.DELETE("/users/:userId", middleware.RequireRole("owner"), RemoveUserFromTenant)
	router.GET("/internal-work", InternalWorkOnly, ListCustomerCases)
	router.GET("/internal-work/assignee-options", InternalWorkOnly, middleware.RequireRole("owner", "admin"), ListInternalWorkAssigneeOptions)
	router.PATCH("/internal-work/:caseId", InternalWorkOnly, UpdateCustomerCase)

	doReq := func(role, user, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Test-Role", role)
		req.Header.Set("X-Test-User", user)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s (%s/%s) = %d, want %d: %s", method, path, role, user, res.Code, want, res.Body.String())
		}
		return res
	}

	doReq("admin", "admin-1", http.MethodPost, "/zalo-whitelist", `{"name":"New staff","zalo_user_id":"90101","channel_id":"oa-other"}`, http.StatusBadRequest)
	doReq("admin", "admin-1", http.MethodPost, "/zalo-whitelist/invite", `{"name":"New invite","channel_id":"oa-other"}`, http.StatusBadRequest)
	inviteRes := doReq("owner", "admin-1", http.MethodPost, "/zalo-whitelist/invite", `{"name":"New invite","channel_id":"oa-1","user_id":"chau"}`, http.StatusCreated)
	var invite ZaloWhitelistResponse
	if err := json.Unmarshal(inviteRes.Body.Bytes(), &invite); err != nil || invite.VerifyToken == "" || invite.UserID != "chau" {
		t.Fatalf("owner invite did not return the code and mapping: %+v, %v", invite, err)
	}
	for _, role := range []string{"admin", "member"} {
		body := doReq(role, "admin-1", http.MethodGet, "/zalo-whitelist?status=pending", "", http.StatusOK).Body.String()
		if strings.Contains(body, "Other OA") || strings.Contains(body, "channel-setting") || !strings.Contains(body, `"name":"Zalo OA"`) {
			t.Fatalf("%s whitelist channel scope or projection is incorrect: %s", role, body)
		}
		if got := strings.Contains(body, `"verify_token"`); got != (role == "admin") {
			t.Fatalf("%s verification code presence = %t", role, got)
		}
	}

	// Initially chau has 0 visible tasks because wl-chau is not mapped yet.
	res := doReq("member", "chau", http.MethodGet, "/internal-work?status=all", "", http.StatusOK)
	var listResp struct{ Data []customerCaseView }
	if err := json.Unmarshal(res.Body.Bytes(), &listResp); err != nil || len(listResp.Data) != 0 {
		t.Fatalf("chau initial list = %+v, err = %v", listResp, err)
	}

	// Map wl-chau -> chau: should backfill work-pending via PersonalZaloIdentityLink!
	doReq("member", "chau", http.MethodPut, "/zalo-whitelist/wl-chau/user", `{"user_id":"chau"}`, http.StatusForbidden)
	doReq("admin", "admin-1", http.MethodPut, "/zalo-whitelist/wl-chau/user", `{"user_id":"non-member"}`, http.StatusBadRequest)
	doReq("admin", "admin-1", http.MethodPut, "/zalo-whitelist/wl-chau/user", `{"user_id":"chau"}`, http.StatusOK)

	// Now chau sees work-pending AND receives her Zalo avatar!
	res = doReq("member", "chau", http.MethodGet, "/internal-work?status=all", "", http.StatusOK)
	listResp.Data = nil
	if err := json.Unmarshal(res.Body.Bytes(), &listResp); err != nil || len(listResp.Data) != 1 {
		t.Fatalf("chau after map list = %+v, err = %v", listResp, err)
	}
	if listResp.Data[0].AssigneeID != "chau" || listResp.Data[0].AssigneeAvatar != "https://s120.zadn.vn/chau.jpg" {
		t.Fatalf("expected mapped assignee_id and zalo avatar, got %+v", listResp.Data[0])
	}

	// Assignee options only return active mapped whitelist entries (excludes wl-pending).
	res = doReq("admin", "admin-1", http.MethodGet, "/internal-work/assignee-options", "", http.StatusOK)
	var options []InternalWorkAssigneeOption
	if err := json.Unmarshal(res.Body.Bytes(), &options); err != nil || len(options) != 2 {
		t.Fatalf("options = %+v, err = %v", options, err)
	}
	if slices.ContainsFunc(options, func(o InternalWorkAssigneeOption) bool { return o.WhitelistID == "wl-pending" }) {
		t.Fatalf("pending whitelist must not appear in assignee-options: %+v", options)
	}

	// Reassign work-pending to wl-minh via PATCH /internal-work/:caseId.
	res = doReq("admin", "admin-1", http.MethodPatch, "/internal-work/work-pending", `{"assignee_whitelist_id":"wl-minh"}`, http.StatusOK)
	var patchResp struct{ Case customerCaseView }
	if err := json.Unmarshal(res.Body.Bytes(), &patchResp); err != nil {
		t.Fatal(err)
	}
	if patchResp.Case.AssigneeID != "minh" || patchResp.Case.AssigneeWhitelistID != "wl-minh" ||
		patchResp.Case.AssigneeName != "Bbi - Minh" || patchResp.Case.AssigneeAvatar != "https://s120.zadn.vn/minh.jpg" {
		t.Fatalf("unexpected patched case = %+v", patchResp.Case)
	}

	// Permission mechanism preserved: chau no longer sees it, minh sees it with Zalo avatar!
	res = doReq("member", "chau", http.MethodGet, "/internal-work?status=all", "", http.StatusOK)
	listResp.Data = nil
	_ = json.Unmarshal(res.Body.Bytes(), &listResp)
	if len(listResp.Data) != 0 {
		t.Fatalf("chau should no longer see reassigned task: %+v", listResp.Data)
	}
	res = doReq("member", "minh", http.MethodGet, "/internal-work?status=all", "", http.StatusOK)
	listResp.Data = nil
	_ = json.Unmarshal(res.Body.Bytes(), &listResp)
	if len(listResp.Data) != 1 || listResp.Data[0].AssigneeAvatar != "https://s120.zadn.vn/minh.jpg" {
		t.Fatalf("minh should see reassigned task with Zalo avatar: %+v", listResp.Data)
	}

	// Clearing assignee clears all fields.
	res = doReq("admin", "admin-1", http.MethodPatch, "/internal-work/work-pending", `{"assignee_whitelist_id":""}`, http.StatusOK)
	patchResp = struct{ Case customerCaseView }{}
	_ = json.Unmarshal(res.Body.Bytes(), &patchResp)
	if patchResp.Case.AssigneeID != "" || patchResp.Case.AssigneeWhitelistID != "" || patchResp.Case.AssigneeZaloID != "" || patchResp.Case.AssigneeName != "" {
		t.Fatalf("clear assignee left fields set: %+v", patchResp.Case)
	}

	// Removing a member ends their staff record; assigning it to a current
	// member again brings it back without a new QR scan.
	record := func(id string) (item models.ZaloWhitelist) {
		t.Helper()
		if err := database.Take(&item, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return item
	}
	for _, owner := range []string{"minh", "chau"} {
		if err := database.Create(&models.AIAgent{ID: "assistant-" + owner, TenantID: tenant, Key: "rieng-" + owner, Name: "Trợ lý", OwnerUserID: owner, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, owner := range []string{"minh", "chau"} {
		if err := database.Create(&models.AgentTask{ID: "task-" + owner, TenantID: tenant, RootID: "task-" + owner, AgentID: "assistant-" + owner, OwnerUserID: owner, CreatedBy: owner,
			Title: "Gửi báo giá", Goal: "x", Status: agenttask.WaitingHuman, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	doReq("owner", "admin-1", http.MethodDelete, "/users/minh", "", http.StatusOK)
	// So does what they were on, an email that waits for approval too.
	for owner, want := range map[string]string{"minh": agenttask.Cancelled, "chau": agenttask.WaitingHuman} {
		var task models.AgentTask
		if err := database.Take(&task, "id = ?", "task-"+owner).Error; err != nil || task.Status != want {
			t.Errorf("work of %s = %s (%v), want %s", owner, task.Status, err, want)
		}
	}
	// Their own assistants go with them; a colleague's stay.
	var assistants []string
	if err := database.Model(&models.AIAgent{}).Where("tenant_id = ?", tenant).Pluck("id", &assistants).Error; err != nil || !slices.Equal(assistants, []string{"assistant-chau"}) {
		t.Fatalf("assistants after a member left = %v (%v)", assistants, err)
	}
	if got := record("wl-minh"); got.UserID != "" || got.Status != models.ZaloWhitelistRevoked {
		t.Fatalf("removed member is still staff: %+v", got)
	}
	doReq("owner", "admin-1", http.MethodDelete, "/users/minh", "", http.StatusNotFound)
	doReq("admin", "admin-1", http.MethodPut, "/zalo-whitelist/wl-minh/user", `{"user_id":""}`, http.StatusOK)
	if got := record("wl-minh"); got.Status != models.ZaloWhitelistRevoked {
		t.Fatalf("clearing the user restored a revoked record: %+v", got)
	}
	doReq("admin", "admin-1", http.MethodPut, "/zalo-whitelist/wl-minh/user", `{"user_id":"chau"}`, http.StatusOK)
	if got := record("wl-minh"); got.UserID != "chau" || got.Status != "active" {
		t.Fatalf("reassigned record is not active: %+v", got)
	}
}

// Linking a staff member's Zalo to another account asks whether it is the same
// person when they taught the AI on it: the memories follow the person.
func TestWhitelistHandoverAsksAboutMemoriesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	// The members' table first, on its own: with models that point to a user,
	// gorm makes it from the link alone, without the role.
	if err := database.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.ZaloWhitelist{}, &models.AgentMemory{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{},
		&models.PersonalZaloIdentityLink{}, &models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "wl-handover-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	now := time.Now().UTC()
	memory := func(id, staff string) *models.AgentMemory {
		return &models.AgentMemory{ID: id, TenantID: tenant, Scope: models.AgentMemoryPersonal, OwnerUserID: "lan", OwnerStaffID: staff,
			Content: "Báo cáo ngắn", CustomerCodes: []string{}, Topics: []string{}, Status: models.AgentMemoryActive, CreatedAt: now, UpdatedAt: now}
	}
	for _, row := range []any{
		&models.User{ID: "lan", Email: "lan@example.test", Name: "Lan"}, &models.User{ID: "hoa", Email: "hoa@example.test", Name: "Hoa"},
		&models.UserTenant{UserID: "lan", TenantID: tenant, Role: "member"}, &models.UserTenant{UserID: "hoa", TenantID: tenant, Role: "member"},
		&models.Channel{ID: "oa-handover", TenantID: tenant, ChannelType: "zalo_oa", Name: "Zalo OA", ExternalID: "oa-handover-ext", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")},
		&models.ZaloWhitelist{ID: "wl-new-owner", TenantID: tenant, ChannelID: "oa-handover", Name: "Máy công ty 1", ZaloUserID: "31", Status: "active", UserID: "lan", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: "wl-same", TenantID: tenant, ChannelID: "oa-handover", Name: "Máy công ty 2", ZaloUserID: "32", Status: "active", UserID: "lan", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: "wl-nothing", TenantID: tenant, ChannelID: "oa-handover", Name: "Máy công ty 3", ZaloUserID: "33", Status: "active", UserID: "lan", CreatedAt: now, UpdatedAt: now},
		memory("mem-new-owner", "wl-new-owner"), memory("mem-same", "wl-same"),
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatalf("create %T fixture: %v", row, err)
		}
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "admin")
		c.Set("user_id", "admin-1")
	})
	router.PUT("/zalo-whitelist/:id/user", UpdateZaloWhitelistUser)
	link := func(id, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/zalo-whitelist/"+id+"/user", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("link %s %s = %d, want %d: %s", id, body, res.Code, want, res.Body.String())
		}
		return res.Body.String()
	}
	owner := func(id string) string {
		t.Helper()
		var m models.AgentMemory
		if err := database.Take(&m, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return m.OwnerUserID
	}

	link("wl-nothing", `{"user_id":"hoa"}`, http.StatusOK) // nothing taught on it: no question
	if body := link("wl-new-owner", `{"user_id":"hoa"}`, http.StatusConflict); !strings.Contains(body, "memory_owner_unconfirmed") || !strings.Contains(body, `"taught":1`) {
		t.Fatalf("question = %s", body)
	}
	var row models.ZaloWhitelist
	if database.Take(&row, "id = ?", "wl-new-owner"); row.UserID != "lan" {
		t.Fatalf("the link was saved before the answer: %q", row.UserID)
	}
	link("wl-new-owner", `{"user_id":"hoa","same_person":false}`, http.StatusOK)
	link("wl-same", `{"user_id":"hoa","same_person":true}`, http.StatusOK)
	if a, b := owner("mem-new-owner"), owner("mem-same"); a != "lan" || b != "hoa" {
		t.Fatalf("owners: another person %q, the same person %q", a, b)
	}
}
