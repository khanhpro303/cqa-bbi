package handlers

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Accounts A and B are in the same real group. As on Zalo, each knows the
// group and the people in it by its own numbers; only the global ID is shared.
func TestSharedPersonalZaloGroupHasOneBotInChargeMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{},
		&models.CRMGroupCustomer{}, &models.CRMGroupZaloMember{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{},
		&models.PersonalZaloInternbotRoster{}, &models.PersonalZaloRosterState{}, &models.PersonalZaloThreadApproval{},
		&models.Conversation{}, &models.ChatSession{}, &models.OrderCart{}, &models.OrderAction{}, &models.Campaign{}, &models.CampaignSegment{},
		&models.Job{}, &models.CustomerCase{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkReminderSchedule{},
		&models.CampaignFollowUpDelivery{}, &models.DropshipShipment{}, &models.CloudifyOrderConfirmation{}, &models.CRMGroupOwner{},
		&models.ERPEndpoint{}, &models.ERPGroupRateLimit{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "two-bots"
	createFacebookOAuthTenant(t, database, tenant)
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	chatbot := `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`
	channel := func(id, account, name, metadata string, autoReply bool) models.Channel {
		return models.Channel{ID: id, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: account, Name: name, IsActive: true,
			PersonalZaloAutoReplyEnabled: autoReply, CredentialsEncrypted: []byte("fixture"), Metadata: metadata}
	}
	a, b := channel("bot-a", "101", "Bot A", chatbot, true), channel("bot-b", "102", "Bot B", "{}", false)
	waiting := channel("bot-c", "103", "Bot C", chatbot, true)
	create(&a, &b, &waiting)

	router := gin.New()
	permissions := `{"crm":"rw","jobs":"r"}`
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "member")
		c.Set("tenant_permissions", permissions)
		c.Set("internal_request_id", "fixture")
	})
	router.POST("/roster", IngestPersonalZaloRoster)
	router.GET("/unlinked", ListUnlinkedPersonalZaloGroups)
	router.GET("/bots", ListPersonalZaloCRMGroupBots)
	router.POST("/groups", CreateCRMGroup)
	router.POST("/groups/:id/archive", ArchiveCRMGroup)
	router.POST("/groups/:id/restore", RestoreCRMGroup)
	router.GET("/groups/:id/bot-change", PreviewCRMGroupBotChange)
	router.PUT("/groups/:id/bot", ChangeCRMGroupBot(&config.Config{}))
	router.DELETE("/groups/:id", DeleteCRMGroup)
	request := func(method, path, body string, want int, into any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		if into != nil {
			if err := json.Unmarshal(res.Body.Bytes(), into); err != nil {
				t.Fatalf("%s %s: %s (%v)", method, path, res.Body, err)
			}
		}
	}
	at := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	push := func(channel models.Channel, entries ...personalZaloRosterEntry) {
		t.Helper()
		at = at.Add(time.Second)
		body, _ := json.Marshal(gin.H{"request_id": "fixture", "tenant_id": tenant, "channel_id": channel.ID,
			"account_external_id": channel.ExternalID, "captured_at": at, "entries": append([]personalZaloRosterEntry{}, entries...)})
		request(http.MethodPost, "/roster", string(body), http.StatusNoContent, nil)
	}
	entry := func(id, globalID string) personalZaloRosterEntry {
		return personalZaloRosterEntry{ThreadType: "group", ThreadID: id, DisplayName: "Đại lý Minh", GlobalID: globalID}
	}
	const shared = "GROUP_SHARED_1"
	approve := func(channel models.Channel, groupID string) {
		t.Helper()
		if err := database.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND thread_id = ?", channel.ID, groupID).
			Update("status", personalZaloApproved).Error; err != nil {
			t.Fatal(err)
		}
	}
	push(a, entry("9001", ""))
	push(a, entry("9001", shared))
	push(b, entry("8001", shared))
	if err := database.Model(&b).Update("metadata", `{"chatbot_mode":"internbot","internbot_enabled":true}`).Error; err != nil {
		t.Fatal(err)
	}
	push(waiting, entry("7001", shared))
	push(waiting, entry("7001", "")) // The gateway has not read it this time.
	approve(a, "9001")
	if err := database.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ?", waiting.ID).Update("status", personalZaloPending).Error; err != nil {
		t.Fatal(err)
	}

	// The group is offered once, with every account in it.
	var unlinked []personalZaloGroup
	request(http.MethodGet, "/unlinked", "", http.StatusOK, &unlinked)
	want := []personalZaloGroupBot{
		{ChannelID: "bot-a", ChannelName: "Bot A", ZaloGroupID: "9001", Mode: "chatbot", Status: "ready", CanServe: true},
		{ChannelID: "bot-b", ChannelName: "Bot B", ZaloGroupID: "8001", Mode: "internbot", Status: "ready", CanServe: true},
		{ChannelID: "bot-c", ChannelName: "Bot C", ZaloGroupID: "7001", Mode: "chatbot", Status: "needs_approval"},
	}
	if len(unlinked) != 1 || !slices.Equal(unlinked[0].Bots, want) {
		t.Fatalf("unlinked groups: %+v", unlinked)
	}
	link := func(channelID, groupID string, want int, into any) {
		t.Helper()
		request(http.MethodPost, "/groups", fmt.Sprintf(`{"name":"Đại lý Minh","customer_codes":["S001"],"channel_id":%q,"personal_zalo_group_id":%q}`, channelID, groupID), want, into)
	}
	link("bot-c", "7001", http.StatusConflict, nil)
	var group models.CRMGroup
	link("bot-a", "9001", http.StatusCreated, &group)
	link("bot-b", "8001", http.StatusConflict, nil)
	request(http.MethodGet, "/unlinked", "", http.StatusOK, &unlinked)
	if len(unlinked) != 0 {
		t.Fatalf("the group is linked under another number: %+v", unlinked)
	}

	// B writes in the group. A knows it as 555, a number B does not have.
	hears := func(channel models.Channel, groupID, senderID, senderChannelID string) bool {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		var access engine.ZaloGroupAccess
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID,
			AccountExternalID: channel.ExternalID, ThreadType: personalZaloThreadGroup, ThreadID: groupID, SenderID: senderID,
			SenderChannelID: senderChannelID, SentAt: time.Now()}
		stopped := stopPersonalZaloSibling(c, t.Context(), req) || enforcePersonalZaloGroupAccess(c, t.Context(), req, &access)
		if stopped && c.Writer.Status() != http.StatusNoContent {
			t.Fatalf("group turn failed with %d", c.Writer.Status())
		}
		return !stopped
	}
	if err := database.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ?", a.ID).
		Update("decided_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if !hears(a, "9001", "777", "") || hears(a, "9001", "555", "bot-b") || hears(b, "8001", "666", "") {
		t.Fatal("only A serves the customer, and nobody serves B")
	}
	if hears(a, "9001", "555", "") {
		t.Fatal("a later check without the channel forgot that 555 is B")
	}
	if !hears(a, "9001", "556", "another-workspace") {
		t.Fatal("an unknown channel must not silence a customer")
	}
	var links []models.PersonalZaloIdentityLink
	if err := database.Find(&links).Error; err != nil || len(links) != 1 || links[0].TargetID != "bot-b" || *links[0].SenderID != "555" {
		t.Fatalf("sibling links: %+v (%v)", links, err)
	}

	// What a change of bot would touch.
	staff := func(id, channelID, zaloID, userID, name string) *models.ZaloWhitelist {
		return &models.ZaloWhitelist{ID: id, TenantID: tenant, ChannelID: channelID, ZaloUserID: zaloID, UserID: userID, Name: name, Status: "active"}
	}
	openKey := "open"
	create(staff("an-a", "bot-a", "201", "user-an", "An"), staff("an-b", "bot-b", "301", "user-an", "An"),
		staff("binh-a", "bot-a", "202", "user-binh", "Bình"),
		&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: "an-a"},
		&models.CRMGroupZaloMember{GroupID: group.ID, SenderID: "202", ZaloGroupID: "9001", AccountExternalID: "101", ChannelID: "bot-a", Name: "Bình"},
		&models.OrderCart{ID: "cart", TenantID: tenant, ChannelID: "bot-a", ZaloGroupID: "9001", Status: "open", OpenKey: &openKey, ExpiresAt: time.Now().Add(time.Hour)},
		&models.Campaign{ID: "campaign", TenantID: tenant, Name: "Chào hàng tháng 1", ChannelID: "bot-a", Status: "active"},
		&models.CampaignSegment{ID: "segment", CampaignID: "campaign", GroupID: group.ID},
		&models.Job{ID: "job", TenantID: tenant, Name: "Gửi đối soát", JobType: "reconciliation_send", InputChannelIDs: "[]", Outputs: "[]", IsActive: true,
			RulesConfig: fmt.Sprintf(`{"recipients":[{"group_id":%q}]}`, group.ID)},
		&models.Campaign{ID: "follow-up", TenantID: tenant, Name: "Hỏi thăm sau giao", ChannelID: "bot-a", Status: "active"},
		&models.CampaignFollowUpDelivery{ID: "waiting", TenantID: tenant, CampaignID: "follow-up", EventID: "event", Trigger: "delivered", OrderCode: "DH1",
			CustomerMA: "S001", GroupID: group.ID, ChannelID: "bot-a", ZaloGroupID: "9001", DueAt: time.Now(), Status: "pending"})
	// Two works were posted in the group. Only the first is reminded there.
	private := &models.ManagedWorkDeliveryTarget{ChannelID: "bot-a", RecipientID: "201"}
	for id, target := range map[string]*models.ManagedWorkDeliveryTarget{"work": nil, "work-private": private} {
		create(&models.CustomerCase{ID: id, TenantID: tenant, Status: "open", Images: "[]"},
			&models.ManagedInternalWork{CaseID: id, TenantID: tenant, BatchID: "batch", CreatorUserID: "user-an", DeliveryGroupID: group.ID, ReminderTarget: target},
			&models.InternalWorkReminderSchedule{ID: id, TenantID: tenant, CaseID: id, Kind: "due", IsActive: true})
	}
	// What has to reach the group, or be found in it, after the change.
	delivered := time.Now().Add(-time.Hour)
	complaint := func(id, channelID, groupID, status string) *models.CustomerCase {
		return &models.CustomerCase{ID: id, TenantID: tenant, CaseKind: "complaint", ChannelID: channelID, SubjectType: "group", SubjectID: groupID,
			ZaloGroupID: groupID, CustomerCode: "S001", Status: status, Images: "[]"}
	}
	order := func(id string, confirmedAt *time.Time) *models.CloudifyOrderConfirmation {
		return &models.CloudifyOrderConfirmation{ID: id, TenantID: tenant, EventID: id, GroupID: group.ID, ChannelID: "bot-a", ZaloGroupID: "9001",
			DeliveredAt: &delivered, ConfirmedAt: confirmedAt}
	}
	create(&models.DropshipShipment{ID: "parcel", TenantID: tenant, CRMGroupID: group.ID, ChannelID: "bot-a", ZaloGroupID: "9001", CustomerCode: "S001"},
		order("order-waiting", nil), order("order-confirmed", &delivered),
		complaint("complaint", "bot-a", "9001", "open"), complaint("complaint-closed", "bot-a", "9001", "resolved"), complaint("other-group", "bot-a", "9002", "open"))
	places := func(model any) map[string]string {
		t.Helper()
		var rows []struct{ ID, ChannelID, ZaloGroupID string }
		if err := database.Model(model).Where("zalo_group_id <> ''").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		found := map[string]string{}
		for _, row := range rows {
			found[row.ID] = row.ChannelID + "/" + row.ZaloGroupID
		}
		return found
	}
	var preview struct {
		UnknownStaff []string `json:"unknown_staff"`
		Campaigns    []string `json:"campaigns"`
		Jobs         []string `json:"jobs"`
		HiddenJobs   int      `json:"hidden_jobs"`
		OpenOrders   int      `json:"open_orders"`
		OpenWorks    int      `json:"open_works"`
		Unconfirmed  bool     `json:"unconfirmed"`
	}
	// A posts work in the group as an internal one; B's settings do not name it.
	settings := func(channelID, metadata string) {
		t.Helper()
		if err := database.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", metadata).Error; err != nil {
			t.Fatal(err)
		}
	}
	settings("bot-a", `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true,"personal_zalo_alert_confirmed_groups":["9001"]}`)
	previewB := "/groups/" + group.ID + "/bot-change?channel_id=bot-b&from_channel_id=bot-a"
	request(http.MethodGet, previewB, "", http.StatusOK, &preview)
	if !slices.Equal(preview.UnknownStaff, []string{"Bình"}) || !slices.Equal(preview.Campaigns, []string{"Chào hàng tháng 1", "Hỏi thăm sau giao"}) ||
		!slices.Equal(preview.Jobs, []string{"Gửi đối soát"}) || preview.HiddenJobs != 0 || preview.OpenOrders != 1 || preview.OpenWorks != 1 || !preview.Unconfirmed {
		t.Fatalf("preview: %+v", preview)
	}
	settings("bot-a", chatbot)
	permissions = `{"crm":"rw"}`
	request(http.MethodGet, previewB, "", http.StatusOK, &preview)
	if preview.Unconfirmed {
		t.Fatal("A never named the group as internal, so B does not have to")
	}
	if len(preview.Jobs) != 0 || preview.HiddenJobs != 1 {
		t.Fatalf("job names are only for people who may see jobs: %+v", preview)
	}
	// A group that gets staff alerts keeps its bot. The preview already says so.
	settings("bot-c", fmt.Sprintf(`{"chatbot_mode":"chatbot","handover_alert_group_id":%q}`, group.ID))
	request(http.MethodGet, previewB, "", http.StatusConflict, nil)
	settings("bot-c", chatbot)

	// B takes over, under its own number for the group.
	change := func(from, to string, want int, reason string) {
		t.Helper()
		var refused struct{ Error string }
		request(http.MethodPut, "/groups/"+group.ID+"/bot", fmt.Sprintf(`{"channel_id":%q,"from_channel_id":%q}`, to, from), want, &refused)
		if refused.Error != reason {
			t.Fatalf("%s to %s: got %q, want %q", from, to, refused.Error, reason)
		}
	}
	captured := func(channel models.Channel, at time.Time) {
		t.Helper()
		if err := database.Model(&models.PersonalZaloInternbotRoster{}).Where("channel_id = ?", channel.ID).Update("captured_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	change("bot-a", "bot-a", http.StatusConflict, "personal_zalo_bot_already_in_charge")
	change("bot-a", "bot-c", http.StatusConflict, "personal_zalo_group_approval_required")
	change("bot-a", "nobody", http.StatusNotFound, "personal_zalo_group_not_found")
	// Nobody knows whether B is still in the group.
	create(&models.Conversation{ID: "b-chat", TenantID: tenant, ChannelID: "bot-b", ExternalConversationID: "group:8001", Metadata: "{}"})
	captured(b, time.Now().Add(-48*time.Hour))
	change("bot-a", "bot-b", http.StatusConflict, "personal_zalo_group_unverified")
	captured(b, at)
	// B's number for the group is taken by a CRM group for another real one.
	create(&models.CRMGroup{ID: "other-real-group", TenantID: tenant, ChannelID: "bot-c", ZaloGroupID: "8001", ZaloGlobalID: "GROUP_OTHER_1", Name: "Nhóm khác", CustomerCode: "S002"})
	var separate map[string]personalZaloCRMGroupBots
	request(http.MethodGet, "/bots", "", http.StatusOK, &separate)
	if len(separate[group.ID].Bots) != 3 || len(separate[group.ID].Duplicates) != 0 {
		t.Fatalf("two real groups were taken for one: %+v", separate)
	}
	change("bot-a", "bot-b", http.StatusConflict, "personal_zalo_group_number_taken")
	if err := database.Unscoped().Delete(&models.CRMGroup{}, "id = ?", "other-real-group").Error; err != nil {
		t.Fatal(err)
	}
	// Another account has the number 9001 for a group of its own.
	otherKey := "other"
	create(&models.OrderCart{ID: "other-cart", TenantID: tenant, ChannelID: "bot-c", ZaloGroupID: "9001", Status: "open", OpenKey: &otherKey, ExpiresAt: time.Now().Add(time.Hour)})
	request(http.MethodGet, previewB, "", http.StatusOK, &preview)
	if preview.OpenOrders != 1 {
		t.Fatalf("a cart of another group was counted: %+v", preview)
	}
	change("bot-a", "bot-b", http.StatusOK, "")
	change("bot-a", "bot-c", http.StatusConflict, "crm_group_bot_changed") // From a page opened before.
	var changed models.CRMGroup
	if err := database.Take(&changed, "id = ?", group.ID).Error; err != nil || changed.ChannelID != "bot-b" || changed.ZaloGroupID != "8001" ||
		changed.ZaloGlobalID != shared || changed.CustomerCode != "S001" || changed.Name != group.Name {
		t.Fatalf("group after the change: %+v (%v)", changed, err)
	}
	var employees []string
	var members int64
	var cart models.OrderCart
	if err := database.Model(&models.CRMGroupEmployee{}).Where("group_id = ?", group.ID).Pluck("zalo_whitelist_id", &employees).Error; err != nil || !slices.Equal(employees, []string{"an-b"}) {
		t.Fatalf("An must stay assigned through the record B knows: %v (%v)", employees, err)
	}
	if err := database.Model(&models.CRMGroupZaloMember{}).Count(&members).Error; err != nil || members != 0 {
		t.Fatalf("A's member numbers were kept: %d (%v)", members, err)
	}
	if err := database.Take(&cart, "id = ?", "cart").Error; err != nil || cart.Status != "cancelled" {
		t.Fatalf("unfinished cart: %+v (%v)", cart, err)
	}
	var otherCart models.OrderCart
	if err := database.Take(&otherCart, "id = ?", "other-cart").Error; err != nil || otherCart.Status != "open" {
		t.Fatalf("the cart of another group: %+v (%v)", otherCart, err)
	}
	if hears(a, "9001", "777", "") || !hears(b, "8001", "666", "") || hears(b, "8001", "444", "bot-a") {
		t.Fatal("after the change only B serves the customer, and not A")
	}
	// It is still a customer's group for A, whose drafts must not go there.
	for groupID, want := range map[string]bool{"9001": true, "9002": false} {
		if serves, err := personalZaloGroupServesAnyCustomer(database, a, groupID); err != nil || serves != want {
			t.Fatalf("group %s of A has a customer: %v, want %v (%v)", groupID, serves, want, err)
		}
	}
	if got := places(&models.DropshipShipment{}); !maps.Equal(got, map[string]string{"parcel": "bot-b/8001"}) {
		t.Fatalf("the parcel's notices do not follow the group: %v", got)
	}
	if got := places(&models.CloudifyOrderConfirmation{}); !maps.Equal(got, map[string]string{"order-waiting": "bot-b/8001", "order-confirmed": "bot-a/9001"}) {
		t.Fatalf("the notice that waits for a yes does not follow the group: %v", got)
	}
	if got := places(&models.CustomerCase{}); !maps.Equal(got, map[string]string{
		"complaint": "bot-b/8001", "complaint-closed": "bot-a/9001", "other-group": "bot-a/9002"}) {
		t.Fatalf("the open complaint does not follow the group: %v", got)
	}
	if found, err := customercases.Candidates(t.Context(), tenant, "group", "8001", "S001", time.Hour); err != nil ||
		!slices.ContainsFunc(found, func(item models.CustomerCase) bool { return item.ID == "complaint" }) {
		t.Fatalf("a new report to B would open a second case: %+v (%v)", found, err)
	}

	// A row from before global IDs were known: both bots answer. It shows.
	create(&models.CRMGroup{ID: "old-duplicate", TenantID: tenant, ChannelID: "bot-a", ZaloGroupID: "9001", Name: "Minh cũ", CustomerCode: "S001"})
	push(a, entry("9001", ""))
	var bots map[string]personalZaloCRMGroupBots
	request(http.MethodGet, "/bots", "", http.StatusOK, &bots)
	if view := bots[group.ID]; len(view.Bots) != 3 || !slices.Equal(view.Duplicates, []personalZaloCRMDuplicate{{ID: "old-duplicate", Name: "Minh cũ", ChannelID: "bot-a"}}) ||
		len(bots["old-duplicate"].Duplicates) != 1 {
		t.Fatalf("bots of linked groups: %+v", bots)
	}
	change("bot-b", "bot-a", http.StatusConflict, "crm_group_already_linked")
	// Handing one of them to C would leave A in charge beside it.
	approve(waiting, "7001")
	change("bot-b", "bot-c", http.StatusConflict, "crm_group_already_linked")
	// Two people keep different ones: the second archives nothing.
	request(http.MethodPost, "/groups/old-duplicate/archive?keep="+group.ID, "", http.StatusOK, nil)
	request(http.MethodPost, "/groups/"+group.ID+"/archive?keep=old-duplicate", "", http.StatusConflict, nil)
	if err := database.Take(&changed, "id = ?", group.ID).Error; err != nil {
		t.Fatalf("no CRM group is left for the Zalo group: %v", err)
	}
	request(http.MethodPost, "/groups/old-duplicate/restore", "", http.StatusConflict, nil)

	// B leaves the group: the page says so, and A can take over.
	push(b)
	request(http.MethodGet, "/bots", "", http.StatusOK, &bots)
	if i := slices.IndexFunc(bots[group.ID].Bots, func(bot personalZaloGroupBot) bool { return bot.ChannelID == "bot-b" }); i < 0 || bots[group.ID].Bots[i].Status != personalZaloGroupLeft {
		t.Fatalf("B left: %+v", bots[group.ID])
	}
	// Nothing silences A because of the archived CRM group that had its number.
	change("bot-b", "bot-a", http.StatusOK, "")
	answers := func(channel models.Channel, groupID, senderID string) bool {
		t.Helper()
		blocked, err := personalZaloGroupBlocked(t.Context(), tenant, groupID)
		if err != nil {
			t.Fatal(err)
		}
		return !blocked && hears(channel, groupID, senderID, "")
	}
	if !answers(a, "9001", "777") || answers(b, "8001", "666") {
		t.Fatal("after the group went back only A answers")
	}
	var archived models.CRMGroup
	if err := database.Unscoped().Take(&archived, "id = ?", "old-duplicate").Error; err != nil || !archived.ArchivedAt.Valid ||
		archived.ChannelID != "bot-b" || archived.ZaloGroupID != "8001" {
		t.Fatalf("the archived CRM group must take B's place: %+v (%v)", archived, err)
	}
	// Deleting it for good does not touch what the live group has open.
	create(&models.OrderCart{ID: "new-cart", TenantID: tenant, ChannelID: "bot-a", ZaloGroupID: "9001", Status: "open", OpenKey: &openKey, ExpiresAt: time.Now().Add(time.Hour)})
	request(http.MethodDelete, "/groups/old-duplicate", "", http.StatusOK, nil)
	var kept models.OrderCart
	if err := database.Take(&kept, "id = ?", "new-cart").Error; err != nil || kept.Status != "open" {
		t.Fatalf("cart of the live group: %+v (%v)", kept, err)
	}

	// Every channel in the group is off, so nobody answers. The page can say so.
	create(&models.Channel{ID: "an-oa", TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("fixture"), Metadata: "{}"},
		&models.CRMGroup{ID: "oa-group", TenantID: tenant, ChannelID: "an-oa", ZaloGroupID: "gmf-1", Name: "Nhóm OA"})
	if err := database.Model(&models.Channel{}).Where("tenant_id = ?", tenant).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	bots = nil
	request(http.MethodGet, "/bots", "", http.StatusOK, &bots)
	if view, listed := bots[group.ID]; len(bots) != 1 || !listed || len(view.Bots) != 0 {
		t.Fatalf("bots while every channel is off: %+v", bots)
	}
}
