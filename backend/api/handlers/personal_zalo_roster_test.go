package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
)

func TestPersonalZaloRosterSnapshotValidation(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name    string
		at      time.Time
		entries []personalZaloRosterEntry
		valid   bool
	}{
		{name: "missing roster", at: now},
		{name: "verified empty roster", at: now, entries: []personalZaloRosterEntry{}, valid: true},
		{name: "stale roster", at: now.Add(-3 * time.Minute), entries: []personalZaloRosterEntry{}},
		{name: "future roster", at: now.Add(time.Minute), entries: []personalZaloRosterEntry{}},
		{name: "self as friend", at: now, entries: []personalZaloRosterEntry{{ThreadType: "user", ThreadID: "111"}}},
		{name: "duplicate payload", at: now, entries: []personalZaloRosterEntry{
			{ThreadType: "user", ThreadID: "222"}, {ThreadType: "user", ThreadID: "222"},
		}},
		{name: "same numeric ID across types", at: now, entries: []personalZaloRosterEntry{
			{ThreadType: "user", ThreadID: "222"}, {ThreadType: "group", ThreadID: "222"},
		}, valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := personalZaloRosterSnapshot{AccountExternalID: "111", CapturedAt: tc.at, Entries: tc.entries}
			if snapshot.validate(now) != tc.valid {
				t.Fatalf("unexpected validity for %+v", snapshot)
			}
		})
	}
}

func TestPersonalZaloRosterChangesTrackKnownGroupsInInternbot(t *testing.T) {
	const channel, account = "channel", "111"
	existing := []models.PersonalZaloThreadApproval{
		{ThreadType: personalZaloThreadGroup, ThreadID: "222", Status: personalZaloPending, Present: true},
		{ThreadType: personalZaloThreadGroup, ThreadID: "333", Status: personalZaloApproved, Present: true},
	}
	snapshot := personalZaloRosterSnapshot{AccountExternalID: account, CapturedAt: time.Now(), Entries: []personalZaloRosterEntry{
		{ThreadType: personalZaloThreadGroup, ThreadID: "333"},
		{ThreadType: personalZaloThreadGroup, ThreadID: "444"},
		{ThreadType: personalZaloThreadUser, ThreadID: "555"},
		{ThreadType: personalZaloThreadGroup, ThreadID: "666"},
	}}
	changes := personalZaloRosterChanges(channel, snapshot, personalZaloRosterRefreshInternbot, false, func(id string) bool { return id == "444" }, existing)
	if len(changes) != 3 || changes[0].ThreadID != "555" || changes[0].Status != personalZaloPending || !changes[0].Present ||
		changes[1].ThreadID != "666" || changes[1].Status != personalZaloPending || !changes[1].Present ||
		changes[2].ThreadID != "222" || changes[2].Status != personalZaloPending || changes[2].Present {
		t.Fatalf("expected the new friend and group pending and the departed group hidden, got %+v", changes)
	}
}

// Friends and groups follow one rule: anything first seen after the first
// activation, including while Chatbot was off, waits for review.
func TestPersonalZaloChatbotReenableReviewsNewContacts(t *testing.T) {
	now := time.Now().UTC()
	before := now.Add(-time.Hour)
	var existing []models.PersonalZaloThreadApproval
	var entries []personalZaloRosterEntry
	for _, kind := range []string{personalZaloThreadUser, personalZaloThreadGroup} {
		existing = append(existing,
			models.PersonalZaloThreadApproval{ThreadType: kind, ThreadID: "100", Status: personalZaloApproved, Present: true},
			models.PersonalZaloThreadApproval{ThreadType: kind, ThreadID: "200", Status: personalZaloApproved, FirstSeenAt: before, DecidedAt: &before, DecidedBy: "admin"},
			models.PersonalZaloThreadApproval{ThreadType: kind, ThreadID: "300", Status: personalZaloRejected, Present: true},
			models.PersonalZaloThreadApproval{ThreadType: kind, ThreadID: "400", Status: personalZaloPending, Present: true},
		)
		entries = append(entries, personalZaloRosterEntry{ThreadType: kind, ThreadID: "100", DisplayName: ""}, personalZaloRosterEntry{ThreadType: kind, ThreadID: "200", DisplayName: ""},
			personalZaloRosterEntry{ThreadType: kind, ThreadID: "300", DisplayName: ""}, personalZaloRosterEntry{ThreadType: kind, ThreadID: "400", DisplayName: ""},
			personalZaloRosterEntry{ThreadType: kind, ThreadID: "500", DisplayName: "Added while off"})
	}
	snapshot := personalZaloRosterSnapshot{AccountExternalID: "111", CapturedAt: now, Entries: entries}
	changes := personalZaloRosterChanges("channel", snapshot, personalZaloRosterBaseline, false, nil, existing)
	if len(changes) != 4 {
		t.Fatalf("expected only the returning and new friend and group to change: %+v", changes)
	}
	for _, row := range changes {
		if (row.ThreadID != "200" && row.ThreadID != "500") || row.Status != personalZaloPending || !row.Present ||
			!row.FirstSeenAt.Equal(now) || row.DecidedAt != nil || row.DecidedBy != "" {
			t.Errorf("expected a fresh pending entry on re-enable, got %+v", row)
		}
	}
}

func TestPersonalZaloAccessRequiresFirstActivation(t *testing.T) {
	snapshot := personalZaloRosterSnapshot{AccountExternalID: "111", CapturedAt: time.Now(), Entries: []personalZaloRosterEntry{
		{ThreadType: "group", ThreadID: "500", DisplayName: "Existing group"}, {ThreadType: "user", ThreadID: "500", DisplayName: "Existing friend"},
	}}
	for _, tc := range []struct {
		update personalZaloRosterUpdate
		first  bool
		want   string
	}{
		{personalZaloRosterBaseline, true, personalZaloApproved},
		{personalZaloRosterBaseline, false, personalZaloPending},
		{personalZaloRosterEnableInternbot, true, personalZaloApproved},
		{personalZaloRosterResumeChatbot, false, personalZaloPending},
		{personalZaloRosterRefresh, true, personalZaloPending},
	} {
		changes := personalZaloRosterChanges("channel", snapshot, tc.update, tc.first, nil, nil)
		if len(changes) != 2 || changes[0].Status != tc.want || changes[1].Status != tc.want {
			t.Errorf("update=%d first=%t: want %s, got %+v", tc.update, tc.first, tc.want, changes)
		}
	}
}

func TestPersonalZaloRosterApprovalLifecycleMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.PersonalZaloRosterState{}, &models.PersonalZaloThreadApproval{}, &models.PersonalZaloInternbotRoster{}, &models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const tenant, channelID, account = "zalo-approvals-tenant", "zalo-approvals-channel", "111"
	const key, importSecret, gatewaySecret = "0123456789abcdef0123456789abcdef", "zalo-friend-fixture-import-secret", "zalo-friend-fixture-gateway-secret"
	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+importSecret+`"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, tenant)
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: channelID, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: account,
		Name: "Bound Zalo", Metadata: `{"personal_zalo_group_reply_enabled":true}`, CredentialsEncrypted: credentials}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Millisecond).Add(-2 * time.Second)
	oldFriend := personalZaloRosterEntry{ThreadType: "user", ThreadID: "222", DisplayName: "Existing friend"}
	newFriend := personalZaloRosterEntry{ThreadType: "user", ThreadID: "333", DisplayName: "New friend"}
	newGroup := personalZaloRosterEntry{ThreadType: "group", ThreadID: "333", DisplayName: "New group"}
	offFriend := personalZaloRosterEntry{ThreadType: "user", ThreadID: "444", DisplayName: "Added while off"}
	var liveRoster atomic.Pointer[personalZaloRosterSnapshot]
	setRoster := func(at time.Time, entries ...personalZaloRosterEntry) {
		liveRoster.Store(&personalZaloRosterSnapshot{AccountExternalID: account, CapturedAt: at, Entries: entries})
	}
	setRoster(start, oldFriend)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "gateway-account", TenantID: tenant, ChannelID: channelID, Status: "connected", ZaloUID: account,
			}}})
		case "/api/v1/accounts/gateway-account/roster":
			_ = json.NewEncoder(w).Encode(liveRoster.Load())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "test-gateway-admin-secret-fixture-111")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "fixture")

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", c.GetHeader("Test-Tenant"))
		c.Set("tenant_role", c.GetHeader("Test-Role"))
		c.Set("user_id", "zalo-approval-reviewer")
		c.Set("internal_request_id", "fixture-request")
	})
	router.PUT("/channels/:channelId", UpdateChannel)
	router.GET("/channels/:channelId/approvals", GetPersonalZaloApprovals)
	router.PUT("/channels/:channelId/approvals/:threadType/:threadId", DecidePersonalZaloApproval)
	router.GET("/pending-approval-channels", GetPendingPersonalZaloApprovalChannels)
	router.GET("/channels/:channelId/groups", GetPersonalZaloInternbotGroups)
	router.POST("/roster", IngestPersonalZaloRoster)
	auth := middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(key, gatewaySecret), 5*time.Minute)
	router.POST("/roster/friend-added", auth, IngestPersonalZaloFriendAdded)
	router.POST("/roster/group-joined", auth, IngestPersonalZaloGroupJoined)
	router.POST("/roster/display-name", auth, UpdatePersonalZaloApprovalDisplayName)
	router.POST("/thread-access", CheckPersonalZaloGroupThreadAccess)

	send := func(method, path, tenantID, role string, payload any, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Test-Tenant", tenantID)
		req.Header.Set("Test-Role", role)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	path := "/channels/" + channelID
	toggle := func(enabled bool, role string, want int) {
		t.Helper()
		send(http.MethodPut, path, tenant, role, gin.H{"auto_reply_enabled": enabled}, want)
	}
	probe := func(want int) {
		t.Helper()
		send(http.MethodPost, "/roster", tenant, "admin", gin.H{
			"request_id": "fixture-request", "tenant_id": tenant, "channel_id": channelID,
			"account_external_id": account, "check_only": true,
		}, want)
	}
	push := func(snapshot personalZaloRosterSnapshot) {
		t.Helper()
		payload := struct {
			RequestID string `json:"request_id"`
			TenantID  string `json:"tenant_id"`
			ChannelID string `json:"channel_id"`
			personalZaloRosterSnapshot
		}{"fixture-request", tenant, channelID, snapshot}
		send(http.MethodPost, "/roster", tenant, "admin", payload, http.StatusNoContent)
	}
	list := func(status string, wantTotal int) []models.PersonalZaloThreadApproval {
		t.Helper()
		w := send(http.MethodGet, path+"/approvals?status="+status, tenant, "admin", nil, http.StatusOK)
		var page struct {
			Items []models.PersonalZaloThreadApproval `json:"items"`
			Total int                                 `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Items == nil ||
			page.Total != wantTotal || len(page.Items) != wantTotal {
			t.Fatalf("%s: got %s, want %d items: %v", status, w.Body, wantTotal, err)
		}
		return page.Items
	}
	decision := func(kind, id, status, expected string, want int) {
		t.Helper()
		send(http.MethodPut, path+"/approvals/"+kind+"/"+id, tenant, "admin",
			gin.H{"status": status, "expected_status": expected}, want)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, ZaloGroupID: newGroup.ThreadID, CustomerCode: "S001", Name: "Group"}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	signedReply := func(sentAt time.Time) personalZaloChatbotRequest {
		t.Helper()
		req := personalZaloChatbotRequest{RequestID: "fixture-request", TenantID: tenant, ChannelID: channelID,
			AccountExternalID: account, ThreadID: newGroup.ThreadID, ThreadType: "group", SentAt: sentAt, SenderID: "555", MessageID: "msg1",
			DeliveryPart: "text", DeliveryDigest: personalZaloIdentityDigest("reply")}
		var current models.CRMGroup
		if err := database.First(&current, "id = ?", group.ID).Error; err != nil {
			t.Fatal(err)
		}
		access := engine.ZaloGroupAccess{Allowed: true, CustomerCodes: []string{"S001"}, CRMGroupID: group.ID, GroupUpdatedMillis: current.UpdatedAt.UnixMilli()}
		token, err := signPersonalZaloDeliveryClaims(key, personalZaloDeliveryClaims{
			RegisteredClaims: jwt.RegisteredClaims{Subject: personalZaloDeliveryBinding(req), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))},
			GroupAccess:      access.Fingerprint(), TextDigest: req.DeliveryDigest})
		if err != nil {
			t.Fatal(err)
		}
		req.DeliveryToken = token
		return req
	}
	groupAccess := func(sentAt time.Time, want int) {
		t.Helper()
		send(http.MethodPost, "/thread-access", tenant, "admin", signedReply(sentAt), want)
	}
	events, err := realtime.Subscribe(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	expectEvent := func() {
		t.Helper()
		timeout := time.After(time.Second)
		for {
			select {
			case event := <-events:
				if event == realtime.EventPersonalZaloApprovalsUpdated {
					return
				}
				if event != realtime.EventCRMPersonalZaloGroupsUpdated {
					t.Fatalf("unexpected SSE event: %s", event)
				}
			case <-timeout:
				t.Fatal("missing approval update SSE event")
			}
		}
	}

	probe(http.StatusOK)
	toggle(true, "member", http.StatusForbidden)
	toggle(true, "admin", http.StatusOK)
	expectEvent()
	probe(http.StatusOK)
	list(personalZaloApproved, 1)
	list(personalZaloPending, 0)

	setRoster(start.Add(time.Millisecond), oldFriend, newFriend, newGroup)
	push(*liveRoster.Load())
	expectEvent()
	list(personalZaloPending, 2)
	groupAccess(time.Now(), http.StatusNoContent)
	send(http.MethodPut, path+"/approvals/group/333", "foreign-tenant", "admin",
		gin.H{"status": "approved", "expected_status": "pending"}, http.StatusNotFound)
	decision("user", newFriend.ThreadID, personalZaloRejected, personalZaloPending, http.StatusNoContent)
	expectEvent()
	decision("user", newFriend.ThreadID, personalZaloApproved, personalZaloPending, http.StatusConflict)
	oldMessage := time.Now().Add(-time.Second)
	decision("group", newGroup.ThreadID, personalZaloApproved, personalZaloPending, http.StatusNoContent)
	expectEvent()
	groupAccess(oldMessage, http.StatusNoContent)
	groupAccess(time.Now(), http.StatusOK)
	stored := signedReply(time.Now())
	for _, alter := range []func(*personalZaloChatbotRequest){
		func(r *personalZaloChatbotRequest) { r.SenderID = "666" },
		func(r *personalZaloChatbotRequest) { r.MessageID = "different" },
		func(r *personalZaloChatbotRequest) { r.DeliveryDigest = personalZaloIdentityDigest("edited") },
	} {
		changed := stored
		alter(&changed)
		send(http.MethodPost, "/thread-access", tenant, "admin", changed, http.StatusNoContent)
	}
	for _, code := range []string{"S002", "", "S001"} {
		if err := database.Model(&group).Updates(map[string]any{"customer_code": code, "updated_at": time.Now().Add(time.Second)}).Error; err != nil {
			t.Fatal(err)
		}
		// Restoring the old code must not restore the old delivery grant.
		send(http.MethodPost, "/thread-access", tenant, "admin", stored, http.StatusNoContent)
	}

	setRoster(start.Add(2*time.Millisecond), oldFriend, newFriend)
	push(*liveRoster.Load())
	expectEvent()
	groupAccess(time.Now(), http.StatusNoContent)
	push(personalZaloRosterSnapshot{AccountExternalID: account, CapturedAt: start, Entries: []personalZaloRosterEntry{oldFriend, newGroup}})
	groupAccess(time.Now(), http.StatusNoContent)
	setRoster(start.Add(3*time.Millisecond), oldFriend, newFriend, newGroup)
	push(*liveRoster.Load())
	expectEvent()
	list(personalZaloPending, 1)
	groupAccess(time.Now(), http.StatusNoContent)

	toggle(false, "owner", http.StatusOK)
	probe(http.StatusOK)
	offGroup := personalZaloRosterEntry{ThreadType: "group", ThreadID: "991", DisplayName: "Joined while off"}
	setRoster(start.Add(4*time.Millisecond), oldFriend, newFriend, newGroup, offFriend, offGroup)
	push(*liveRoster.Load())
	list(personalZaloApproved, 1)
	toggle(true, "admin", http.StatusOK)
	expectEvent()
	list(personalZaloApproved, 1)
	list(personalZaloRejected, 1)
	list(personalZaloPending, 3)
	for _, entry := range []personalZaloRosterEntry{offFriend, offGroup} {
		approved, err := personalZaloThreadApprovedFor(database, personalZaloChatbotRequest{
			ChannelID: channelID, AccountExternalID: account, ThreadType: entry.ThreadType, ThreadID: entry.ThreadID, SentAt: time.Now(),
		})
		if err != nil || approved {
			t.Fatalf("%s added while off bypassed review: approved=%t, err=%v", entry.ThreadType, approved, err)
		}
	}
	decision("user", offFriend.ThreadID, personalZaloApproved, personalZaloPending, http.StatusNoContent)
	expectEvent()
	list(personalZaloApproved, 2)

	decision("group", newGroup.ThreadID, personalZaloApproved, personalZaloPending, http.StatusNoContent)
	expectEvent()
	groupAccess(time.Now(), http.StatusOK)

	expectPendingNotice := func(want int) {
		t.Helper()
		w := send(http.MethodGet, "/pending-approval-channels", tenant, "admin", nil, http.StatusOK)
		var notice struct {
			Channels []struct {
				ChannelID string `json:"channel_id"`
				Count     int    `json:"count"`
			} `json:"channels"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &notice); err != nil {
			t.Fatal(err)
		}
		if want == 0 && len(notice.Channels) == 0 {
			return
		}
		if want == 0 || len(notice.Channels) != 1 || notice.Channels[0].ChannelID != channelID || notice.Channels[0].Count != want {
			t.Fatalf("approval notice: got %s, want %d pending for channel %s", w.Body, want, channelID)
		}
	}
	expectPendingNotice(1)
	if row := list(personalZaloPending, 1)[0]; row.ThreadType != "group" || row.ThreadID != offGroup.ThreadID || row.DecidedAt != nil {
		t.Fatalf("expected the group joined while off to remain pending: %+v", row)
	}
	updateMetadata := func(metadata string) {
		t.Helper()
		send(http.MethodPut, path, tenant, "admin", gin.H{"metadata": metadata}, http.StatusOK)
	}
	existing := []personalZaloRosterEntry{oldFriend, newFriend, newGroup, offFriend}
	chatbotFriend := personalZaloRosterEntry{ThreadType: "user", ThreadID: "555", DisplayName: "Added in Chatbot"}
	internbotFriendA := personalZaloRosterEntry{ThreadType: "user", ThreadID: "666", DisplayName: "First added in Internbot"}
	internbotFriendB := personalZaloRosterEntry{ThreadType: "user", ThreadID: "777", DisplayName: "Second added in Internbot"}
	setRoster(start.Add(5*time.Millisecond), append(existing, chatbotFriend)...)
	push(*liveRoster.Load())
	expectEvent()
	list(personalZaloPending, 1)
	expectPendingNotice(1)

	updateMetadata(`{"chatbot_mode":"internbot"}`)
	expectEvent()
	expectPendingNotice(0)
	historicalGroup := personalZaloRosterEntry{ThreadType: "group", ThreadID: "808", DisplayName: "Joined before enabling Internbot"}
	existing = append(existing, historicalGroup)
	setRoster(start.Add(6*time.Millisecond), append(existing, chatbotFriend)...)
	updateMetadata(`{"supervisor_group_id":"333","internbot_enabled":true}`)
	expectEvent()
	expectPendingNotice(1)
	postMembership := func(route string, payload gin.H, want int, secrets ...string) *httptest.ResponseRecorder {
		t.Helper()
		channelSignatureSecret, gatewaySignatureSecret := importSecret, gatewaySecret
		if len(secrets) != 0 {
			channelSignatureSecret, gatewaySignatureSecret = secrets[0], secrets[1]
		}
		requestID := pkg.NewUUID()
		payload["request_id"], payload["tenant_id"], payload["channel_id"] = requestID, tenant, channelID
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		timestamp := fmt.Sprint(time.Now().Unix())
		sign := func(secret string) string {
			mac := hmac.New(sha256.New, []byte(secret))
			fmt.Fprintf(mac, "%s.%s.", timestamp, requestID)
			mac.Write(body)
			return hex.EncodeToString(mac.Sum(nil))
		}
		request := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CQA-Request-Id", requestID)
		request.Header.Set("X-CQA-Timestamp", timestamp)
		request.Header.Set("X-CQA-Signature", sign(channelSignatureSecret))
		request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySignatureSecret))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", route, response.Code, want, response.Body)
		}
		return response
	}
	friendAdded := func(accountID, friendID string, observedAt time.Time, want int, secrets ...string) string {
		t.Helper()
		return postMembership("/roster/friend-added", gin.H{"account_external_id": accountID, "friend_id": friendID, "observed_at": observedAt}, want, secrets...).Header().Get(personalZaloNeedsDisplayNameHeader)
	}
	groupJoined := func(accountID string, group personalZaloRosterEntry, observedAt time.Time, want int, secrets ...string) string {
		t.Helper()
		return postMembership("/roster/group-joined", gin.H{
			"account_external_id": accountID, "group_id": group.ThreadID, "display_name": group.DisplayName, "observed_at": observedAt,
		}, want, secrets...).Header().Get(personalZaloNeedsDisplayNameHeader)
	}
	updateName := func(accountID, kind, threadID, name string, at time.Time, want int, secrets ...string) {
		t.Helper()
		postMembership("/roster/display-name", gin.H{
			"account_external_id": accountID, "thread_type": kind, "thread_id": threadID, "display_name": name, "observed_at": at,
		}, want, secrets...)
	}
	readApproval := func(kind, id string) models.PersonalZaloThreadApproval {
		t.Helper()
		var approval models.PersonalZaloThreadApproval
		if err := database.Take(&approval, "channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ?", channelID, account, kind, id).Error; err != nil {
			t.Fatal(err)
		}
		return approval
	}
	observedAt := time.Now().UTC().Truncate(time.Millisecond).Add(time.Millisecond)
	friendAdded(account, internbotFriendA.ThreadID, observedAt, http.StatusUnauthorized, "invalid", gatewaySecret)
	friendAdded(account, internbotFriendA.ThreadID, observedAt, http.StatusUnauthorized, importSecret, "invalid")
	friendAdded(account, account, observedAt, http.StatusBadRequest)
	friendAdded("999", internbotFriendA.ThreadID, observedAt, http.StatusNoContent)
	friendAdded(account, internbotFriendA.ThreadID, start, http.StatusNoContent)
	expectPendingNotice(1)

	// ADD creates an approval even before Zalo's next roster capture.
	if got := friendAdded(account, internbotFriendA.ThreadID, observedAt, http.StatusNoContent); got != "1" {
		t.Fatalf("unnamed new friend lookup header = %q, want 1", got)
	}
	expectEvent()
	expectPendingNotice(2)
	list(personalZaloPending, 2)
	if row := readApproval("user", internbotFriendA.ThreadID); row.DisplayName != "" || row.Status != personalZaloPending {
		t.Fatalf("expected unnamed approval before lookup: %+v", row)
	}

	// A capture already in flight when ADD arrived cannot hide the new friend.
	setRoster(observedAt.Add(-time.Millisecond), append(existing, chatbotFriend)...)
	push(*liveRoster.Load())
	expectPendingNotice(2)

	friendAdded(account, internbotFriendB.ThreadID, observedAt.Add(time.Millisecond), http.StatusNoContent)
	expectEvent()
	expectPendingNotice(3)
	pending := list(personalZaloPending, 3)
	for _, item := range pending {
		if item.ThreadType != "user" || item.DecidedAt != nil ||
			(item.ThreadID != chatbotFriend.ThreadID && item.ThreadID != internbotFriendA.ThreadID && item.ThreadID != internbotFriendB.ThreadID) {
			t.Fatalf("unexpected pending approval: %+v", item)
		}
	}
	decision("user", internbotFriendA.ThreadID, personalZaloApproved, personalZaloPending, http.StatusNoContent)
	expectEvent()
	duplicateEvents, err := realtime.Subscribe(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if got := friendAdded(account, internbotFriendA.ThreadID, observedAt.Add(2*time.Millisecond), http.StatusNoContent); got != "" {
		t.Fatalf("duplicate ADD requested another name lookup: %q", got)
	}
	approvedBefore := readApproval("user", internbotFriendA.ThreadID)
	updateName(account, "user", internbotFriendA.ThreadID, "Unsigned name", observedAt, http.StatusUnauthorized, importSecret, "invalid")
	updateName("999", "user", internbotFriendA.ThreadID, "Foreign name", observedAt, http.StatusNoContent)
	updateName(account, "user", internbotFriendA.ThreadID, "Stale name", observedAt.Add(-time.Millisecond), http.StatusNoContent)
	select {
	case event := <-duplicateEvents:
		t.Fatalf("duplicate ADD or mismatched name emitted an event: %s", event)
	default:
	}
	updateName(account, "user", internbotFriendA.ThreadID, internbotFriendA.DisplayName, observedAt, http.StatusNoContent)
	expectEvent()
	select {
	case event := <-duplicateEvents:
		if event != realtime.EventPersonalZaloApprovalsUpdated {
			t.Fatalf("unexpected name update event: %s", event)
		}
	case <-time.After(time.Second):
		t.Fatal("name update did not publish an approval update")
	}
	updateName(account, "user", internbotFriendA.ThreadID, "Replacement name", observedAt, http.StatusNoContent)
	approvedAfter := readApproval("user", internbotFriendA.ThreadID)
	if approvedAfter.DisplayName != internbotFriendA.DisplayName || approvedBefore.Status != personalZaloApproved || approvedBefore.DecidedBy != "zalo-approval-reviewer" ||
		approvedAfter.Status != approvedBefore.Status || approvedAfter.DecidedAt == nil || approvedBefore.DecidedAt == nil ||
		!approvedAfter.DecidedAt.Equal(*approvedBefore.DecidedAt) || approvedAfter.DecidedBy != approvedBefore.DecidedBy ||
		!approvedAfter.FirstSeenAt.Equal(approvedBefore.FirstSeenAt) || approvedAfter.Present != approvedBefore.Present {
		t.Fatalf("updating a name changed approval state: before=%+v after=%+v", approvedBefore, approvedAfter)
	}
	expectPendingNotice(2)
	list(personalZaloApproved, 4)
	list(personalZaloRejected, 1)

	joinedGroup := personalZaloRosterEntry{ThreadType: "group", ThreadID: "888", DisplayName: "Group joined in Internbot"}
	groupJoined(account, joinedGroup, observedAt.Add(3*time.Millisecond), http.StatusUnauthorized, importSecret, "invalid")
	groupJoined("999", joinedGroup, observedAt.Add(3*time.Millisecond), http.StatusNoContent)
	groupJoined(account, historicalGroup, observedAt.Add(3*time.Millisecond), http.StatusNoContent)
	expectPendingNotice(2)
	groupObservation := personalZaloRosterEntry{ThreadType: "group", ThreadID: joinedGroup.ThreadID, DisplayName: ""}
	if got := groupJoined(account, groupObservation, observedAt.Add(3*time.Millisecond), http.StatusNoContent); got != "1" {
		t.Fatalf("unnamed new group lookup header = %q, want 1", got)
	}
	expectEvent()
	expectPendingNotice(3)
	if row := readApproval("group", joinedGroup.ThreadID); row.DisplayName != "" || row.Status != personalZaloPending {
		t.Fatalf("expected unnamed pending group before lookup: %+v", row)
	}
	updateName(account, "group", joinedGroup.ThreadID, joinedGroup.DisplayName, observedAt.Add(3*time.Millisecond), http.StatusNoContent)
	expectEvent()
	expectPendingNotice(3)
	var foundGroup bool
	for _, item := range list(personalZaloPending, 3) {
		if item.ThreadType == "group" && item.ThreadID == joinedGroup.ThreadID && item.DisplayName == joinedGroup.DisplayName {
			foundGroup = true
		}
	}
	if !foundGroup {
		t.Fatal("joined group did not appear in pending approvals before the next roster")
	}
	groupJoined(account, joinedGroup, observedAt.Add(4*time.Millisecond), http.StatusNoContent)
	expectPendingNotice(3)

	// The periodic roster still discovers friends and groups whose socket events were missed.
	fallbackFriend := personalZaloRosterEntry{ThreadType: "user", ThreadID: "999", DisplayName: "Recovered by periodic scan"}
	fallbackGroup := personalZaloRosterEntry{ThreadType: "group", ThreadID: "889", DisplayName: "Group recovered by periodic scan"}
	withFallback := append(existing, chatbotFriend, internbotFriendA, internbotFriendB, fallbackFriend, joinedGroup, fallbackGroup)
	setRoster(observedAt.Add(5*time.Millisecond), withFallback...)
	// On upgrade, a group-picker refresh can see a missed JOIN before the periodic push.
	if err := database.Model(&models.PersonalZaloRosterState{}).Where("channel_id = ?", channelID).Update("group_ids", nil).Error; err != nil {
		t.Fatal(err)
	}
	groups := send(http.MethodGet, path+"/groups?refresh=true", tenant, "admin", nil, http.StatusOK)
	if !bytes.Contains(groups.Body.Bytes(), []byte(fallbackGroup.DisplayName)) {
		t.Fatalf("manual refresh did not return the missed group: %s", groups.Body)
	}
	expectPendingNotice(3)
	push(*liveRoster.Load())
	expectEvent()
	expectPendingNotice(5)
	for _, item := range list(personalZaloPending, 5) {
		if item.ThreadID == historicalGroup.ThreadID {
			t.Fatal("an existing Internbot group was treated as a new join")
		}
	}

	updateMetadata(`{"chatbot_mode":"chatbot"}`)
	expectEvent()
	expectPendingNotice(0)
	setRoster(observedAt.Add(6*time.Millisecond), withFallback...)
	toggle(true, "admin", http.StatusOK)
	expectEvent()
	expectPendingNotice(6)
	list(personalZaloPending, 6)
	list(personalZaloApproved, 4)
	list(personalZaloRejected, 1)
	groupAccess(time.Now(), http.StatusOK)
}
