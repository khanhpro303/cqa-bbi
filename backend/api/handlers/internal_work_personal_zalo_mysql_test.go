package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestPersonalZaloInternalWorkAlertsMySQL(t *testing.T) {
	const (
		tenantID    = "personal-internal-work"
		channelID   = "personal-internal-work-bot"
		accountID   = "700001"
		defaultTeam = "700101"
		streamTeam  = "700102"
		customer    = "700103"
	)
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(
		&models.ActivityLog{}, &models.AppSetting{}, &models.NotificationLog{},
		&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupCustomer{}, &models.CRMGroupOwner{},
		&models.Conversation{}, &models.PersonalZaloThreadApproval{}, &models.PersonalZaloIdentityLink{},
		&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.ZaloWhitelist{},
	); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, tenantID)
	now := time.Now().UTC().Truncate(time.Millisecond)
	channel := models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Bot việc nội bộ",
		ExternalID: accountID, IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}",
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	for _, approval := range []models.PersonalZaloThreadApproval{
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "user", ThreadID: "700301", Status: "approved", Present: true, FirstSeenAt: now},
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "user", ThreadID: "700302", Status: "approved", Present: true, FirstSeenAt: now},
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: defaultTeam, DisplayName: "Điều phối", Status: "approved", Present: true, FirstSeenAt: now},
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: streamTeam, DisplayName: "Kho", Status: "approved", Present: true, FirstSeenAt: now},
		{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: customer, DisplayName: "Nhóm khách", Status: "approved", Present: true, FirstSeenAt: now},
	} {
		if err := database.Create(&approval).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Create(&models.CRMGroup{
		ID: "customer-group", TenantID: tenantID, ChannelID: channelID, Name: "Nhóm khách",
		ZaloGroupID: customer, CustomerCode: "KH001", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("tenant_role", c.GetHeader("X-Test-Role"))
	})
	router.PATCH("/channels/:channelId", UpdateChannel)
	target := "/channels/" + channelID
	update := func(role string, metadata map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		rawMetadata, err := json.Marshal(metadata)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(map[string]string{"metadata": string(rawMetadata)})
		if err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPatch, target, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Test-Role", role)
		router.ServeHTTP(response, request)
		return response
	}
	settings := func(defaultGroup string, streams []any) map[string]any {
		return map[string]any{
			"enabled": true, "notify_assignee": true, "also_group": false, "include_handover": false,
			"default_group_id": "", "default_staff_id": "", "default_personal_zalo_group_id": defaultGroup,
			"streams": streams,
		}
	}
	stream := map[string]any{
		"key": "kho", "name": "Kho", "description": "Soạn hàng", "group_id": "", "staff_id": "",
		"personal_zalo_group_id": streamTeam,
	}
	metadata := map[string]any{
		engine.MetaInternalWorkAlerts:         settings(defaultTeam, []any{stream}),
		personalzaloalerts.ConfirmedGroupsKey: []string{defaultTeam, streamTeam},
	}
	if response := update("member", metadata); response.Code != http.StatusForbidden {
		t.Fatalf("member confirmed new internal-work groups: status=%d body=%s", response.Code, response.Body)
	}
	if response := update("owner", metadata); response.Code != http.StatusOK {
		t.Fatalf("owner could not save internal-work personal groups: status=%d body=%s", response.Code, response.Body)
	}
	if response := update("member", metadata); response.Code != http.StatusOK {
		t.Fatalf("member could not preserve existing internal-work group confirmations: status=%d body=%s", response.Code, response.Body)
	}
	if err := database.First(&channel, "id = ?", channelID).Error; err != nil {
		t.Fatal(err)
	}
	saved := engine.ParseInternalWorkAlertSettings(channel.Metadata)
	if !saved.Enabled || saved.DefaultPersonalZaloGroupID != defaultTeam || len(saved.Streams) != 1 ||
		saved.Streams[0].PersonalZaloGroupID != streamTeam || saved.Streams[0].GroupID != "" {
		t.Fatalf("personal internal-work groups were not stored: %+v", saved)
	}
	var stored map[string]any
	if json.Unmarshal([]byte(channel.Metadata), &stored) != nil {
		t.Fatal("saved channel metadata is invalid JSON")
	}
	confirmed, err := personalzaloalerts.ConfirmedGroups(stored[personalzaloalerts.ConfirmedGroupsKey])
	if err != nil || strings.Join(confirmed, ",") != defaultTeam+","+streamTeam {
		t.Fatalf("selected internal-work groups were not retained as confirmed: %v / %v", confirmed, err)
	}

	badMetadata := map[string]any{
		engine.MetaInternalWorkAlerts:         settings(customer, []any{stream}),
		personalzaloalerts.ConfirmedGroupsKey: []string{customer, streamTeam},
	}
	if response := update("owner", badMetadata); response.Code != http.StatusBadRequest {
		t.Fatalf("customer group was accepted for internal work: status=%d body=%s", response.Code, response.Body)
	}
	var afterRejected models.Channel
	if err := database.First(&afterRejected, "id = ?", channelID).Error; err != nil {
		t.Fatal(err)
	}
	if afterRejected.Metadata != channel.Metadata {
		t.Fatal("a rejected customer destination changed channel metadata")
	}

	redisAddress := os.Getenv("TEST_REDIS_ADDR")
	if redisAddress == "" {
		t.Skip("TEST_REDIS_ADDR is required for delivery assertions")
	}
	redisClient := redis.NewClient(&redis.Options{Addr: redisAddress, DB: 14})
	if err := redisClient.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = redisClient.Close()
	})

	secret := strings.Repeat("s", 32)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	var mu sync.Mutex
	var notices []map[string]string
	var directNotices []map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch request.URL.Path {
		case "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"id":"fixture","tenantId":"` + tenantID + `","channelId":"` + channelID + `","accountExternalId":"` + accountID + `","zaloUid":"` + accountID + `","status":"connected"}]}`))
		case "/api/v1/accounts/fixture/orders/notice":
			var notice map[string]string
			if json.NewDecoder(request.Body).Decode(&notice) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			notices = append(notices, notice)
			mu.Unlock()
			if strings.Contains(notice["text"], "Chưa rõ kết quả") {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/internal-work/delivery":
			var notice map[string]any
			if json.NewDecoder(request.Body).Decode(&notice) != nil || request.Header.Get("X-CQA-Internal-Work-Signature") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			directNotices = append(directNotices, notice)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if notice["recipientId"] == "700302" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"status":"unknown"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"sent","messageId":"99001"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)

	newWork := func(sourceGroup, title string) models.CustomerCase {
		t.Helper()
		work := models.CustomerCase{
			ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, CaseKind: casework.Kind, WorkRef: pkg.NewUUID()[:12],
			SubjectType: "group", SubjectID: sourceGroup, ZaloGroupID: sourceGroup, ReporterName: "Lan",
			Type: "staff_request", Title: title, Detail: title, Images: "[]", Status: "open", Source: "bot",
			CreatedAt: now, UpdatedAt: now,
		}
		if err := database.Create(&work).Error; err != nil {
			t.Fatal(err)
		}
		return work
	}
	noticeCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(notices)
	}
	noticeAt := func(index int) map[string]string {
		mu.Lock()
		defer mu.Unlock()
		return notices[index]
	}

	streamWork := newWork("700201", "Soạn hai áo mẫu")
	if !engine.NotifyNewInternalWork(t.Context(), channel, saved, streamWork) {
		t.Fatal("new internal work was not delivered to its personal Zalo stream group")
	}
	if noticeCount() != 1 || noticeAt(0)["groupId"] != streamTeam || !strings.Contains(noticeAt(0)["text"], "Soạn hai áo mẫu") {
		t.Fatalf("unexpected stream notice: %#v", noticeAt(0))
	}
	if engine.NotifyNewInternalWork(t.Context(), channel, saved, streamWork) || noticeCount() != 1 {
		t.Fatal("new-work retry sent a duplicate personal Zalo notice")
	}

	event := models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: tenantID, CaseID: streamWork.ID, Kind: "followup", Actor: "bot",
		Text: "Bổ sung size XL", Images: "[]", CreatedAt: now.Add(time.Second),
	}
	if err := database.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	result := casework.Result{Work: streamWork, Event: event}
	if !engine.NotifyInternalWorkFollowup(t.Context(), channel, saved, result) ||
		!engine.NotifyInternalWorkFollowup(t.Context(), channel, saved, result) {
		t.Fatal("follow-up delivery was not confirmed")
	}
	if noticeCount() != 2 || noticeAt(1)["groupId"] != streamTeam || !strings.Contains(noticeAt(1)["text"], "Bổ sung size XL") {
		t.Fatalf("unexpected follow-up notice or duplicate: %#v", notices)
	}
	if got := noticeAt(0)["deliveryId"]; len(got) != 64 || got == noticeAt(1)["deliveryId"] {
		t.Fatalf("delivery receipts are not stable event-scoped hashes: %q / %q", got, noticeAt(1)["deliveryId"])
	}

	if engine.NotifyNewInternalWork(t.Context(), channel, saved, newWork(streamTeam, "Không gửi ngược nguồn")) || noticeCount() != 2 {
		t.Fatal("internal-work notice was sent back into its source personal Zalo group")
	}

	defaultMetadata := map[string]any{
		engine.MetaInternalWorkAlerts:         settings(defaultTeam, []any{}),
		personalzaloalerts.ConfirmedGroupsKey: []string{defaultTeam},
	}
	if response := update("owner", defaultMetadata); response.Code != http.StatusOK {
		t.Fatalf("owner could not remove stream destination: status=%d body=%s", response.Code, response.Body)
	}
	if err := database.First(&channel, "id = ?", channelID).Error; err != nil {
		t.Fatal(err)
	}
	saved = engine.ParseInternalWorkAlertSettings(channel.Metadata)
	if len(saved.Streams) != 0 || saved.DefaultPersonalZaloGroupID != defaultTeam {
		t.Fatalf("default-only settings were not saved: %+v", saved)
	}
	if !engine.NotifyNewInternalWork(context.Background(), channel, saved, newWork("700202", "Việc điều phối chung")) {
		t.Fatal("default personal Zalo internal-work group did not receive the notice")
	}
	if noticeCount() != 3 || noticeAt(2)["groupId"] != defaultTeam {
		t.Fatalf("unexpected default notice: %#v", noticeAt(2))
	}

	t.Run("personal whitelist employee and also group", func(t *testing.T) {
		staffID := pkg.NewUUID()
		if err := database.Create(&models.ZaloWhitelist{
			ID: staffID, TenantID: tenantID, ChannelID: channelID, ZaloUserID: "700301", Name: "Châu",
			Status: "active", CreatedAt: now, UpdatedAt: now,
		}).Error; err != nil {
			t.Fatal(err)
		}
		staffSettings := settings(defaultTeam, []any{})
		staffSettings["default_staff_id"] = staffID
		staffSettings["also_group"] = true
		staffMetadata := map[string]any{
			engine.MetaInternalWorkAlerts:         staffSettings,
			personalzaloalerts.ConfirmedGroupsKey: []string{defaultTeam},
		}
		if response := update("owner", staffMetadata); response.Code != http.StatusOK {
			t.Fatalf("owner could not save personal employee and group: status=%d body=%s", response.Code, response.Body)
		}
		if err := database.First(&channel, "id = ?", channelID).Error; err != nil {
			t.Fatal(err)
		}
		staffAlerts := engine.ParseInternalWorkAlertSettings(channel.Metadata)
		if staffAlerts.DefaultStaffID != staffID || !staffAlerts.AlsoGroup || staffAlerts.DefaultPersonalZaloGroupID != defaultTeam {
			t.Fatalf("personal staff routing was not saved: %+v", staffAlerts)
		}
		beforeGroups := noticeCount()
		mu.Lock()
		beforeDirect := len(directNotices)
		mu.Unlock()
		work := newWork("700204", "Châu kiểm tra đơn")
		if !engine.NotifyNewInternalWork(t.Context(), channel, staffAlerts, work) {
			t.Fatal("personal whitelist employee did not receive the internal-work DM")
		}
		mu.Lock()
		defer mu.Unlock()
		if len(directNotices) != beforeDirect+1 {
			t.Fatalf("expected one personal employee DM, got %#v", directNotices)
		}
		direct := directNotices[len(directNotices)-1]
		text, _ := direct["text"].(string)
		deliveryID, _ := direct["deliveryId"].(string)
		if direct["recipientId"] != "700301" || !regexp.MustCompile(`^work-[a-f0-9]{64}$`).MatchString(deliveryID) ||
			!strings.Contains(text, "Châu kiểm tra đơn") {
			t.Fatalf("unexpected personal employee DM: %#v", direct)
		}
		if len(notices) != beforeGroups+1 || notices[len(notices)-1]["groupId"] != defaultTeam {
			t.Fatalf("also_group did not notify the personal staff group: %#v", notices)
		}
	})

	t.Run("uncertain tagged DM does not spill into the group", func(t *testing.T) {
		oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA", ExternalID: "800001",
			IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
		member := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: oa.ID, ZaloUserID: "800302", Name: "Lan", Status: "active"}
		id := "700302"
		link := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channel.ID, AccountExternalID: accountID,
			Kind: "staff", TargetID: member.ID, SenderID: &id, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)}
		for _, row := range []any{&oa, &member, &link} {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		work := newWork("700205", "Lan kiểm tra đơn")
		work.AssigneeWhitelistID, work.AssigneeZaloID = member.ID, id
		before := noticeCount()
		if engine.NotifyNewInternalWork(t.Context(), channel, saved, work) || noticeCount() != before {
			t.Fatal("uncertain DM must not be reported as sent or trigger group fallback")
		}
		work.AssigneeWhitelistID, work.AssigneeZaloID = "", ""
		if engine.NotifyNewInternalWork(t.Context(), channel, saved, work) || noticeCount() != before {
			t.Fatal("replay after an uncertain DM sent to a different destination")
		}
		mu.Lock()
		defer mu.Unlock()
		if len(directNotices) == 0 || directNotices[len(directNotices)-1]["recipientId"] != id {
			t.Fatal("the verified personal ID was not used for the tagged employee")
		}
	})

	t.Run("uncertain group delivery keeps its claim", func(t *testing.T) {
		work := newWork("700206", "Chưa rõ kết quả")
		before := noticeCount()
		for range 2 {
			if engine.NotifyNewInternalWork(t.Context(), channel, saved, work) {
				t.Fatal("unconfirmed group delivery reported as sent")
			}
		}
		if noticeCount() != before+1 {
			t.Fatal("an uncertain group delivery was attempted more than once")
		}
	})

	beforeRemoved := noticeCount()
	if err := database.Model(&models.PersonalZaloThreadApproval{}).
		Where("channel_id = ? AND thread_id = ?", channelID, defaultTeam).Update("present", false).Error; err != nil {
		t.Fatal(err)
	}
	if engine.NotifyNewInternalWork(t.Context(), channel, saved, newWork("700203", "Nhóm đã rời tài khoản")) || noticeCount() != beforeRemoved {
		t.Fatal("a removed personal Zalo group still received internal-work notices")
	}
}
