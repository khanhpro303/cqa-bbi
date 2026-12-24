package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// Accounts A and B are in the same real group. As on Zalo, each knows the
// group and the people in it by its own numbers; only the global ID is shared.
func TestSharedPersonalZaloGroupHasOneBotInChargeMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{},
		&models.CRMGroupCustomer{}, &models.CRMGroupZaloMember{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.PersonalZaloIdentityLink{},
		&models.PersonalZaloInternbotRoster{}, &models.PersonalZaloRosterState{}, &models.PersonalZaloThreadApproval{},
		&models.Conversation{}, &models.ChatSession{}, &models.OrderCart{}, &models.OrderAction{}, &models.Campaign{}, &models.CampaignSegment{},
		&models.Job{}, &models.CustomerCase{}, &models.ManagedInternalWork{}, &models.ActivityLog{}); err != nil {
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
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("internal_request_id", "fixture")
	})
	router.POST("/roster", IngestPersonalZaloRoster)
	router.GET("/unlinked", ListUnlinkedPersonalZaloGroups)
	router.GET("/bots", ListPersonalZaloCRMGroupBots)
	router.POST("/groups", CreateCRMGroup)
	router.POST("/groups/:id/restore", RestoreCRMGroup)
	router.GET("/groups/:id/bot-change", PreviewCRMGroupBotChange)
	router.PUT("/groups/:id/bot", ChangeCRMGroupBot(&config.Config{}))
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
		stopped := enforcePersonalZaloGroupAccess(c, t.Context(), personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID,
			AccountExternalID: channel.ExternalID, ThreadType: personalZaloThreadGroup, ThreadID: groupID, SenderID: senderID,
			SenderChannelID: senderChannelID, SentAt: time.Now()}, &access)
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
		&models.CustomerCase{ID: "work", TenantID: tenant, Status: "open", Images: "[]"},
		&models.ManagedInternalWork{CaseID: "work", TenantID: tenant, BatchID: "batch", CreatorUserID: "user-an", DeliveryGroupID: group.ID})
	var preview struct {
		UnknownStaff []string `json:"unknown_staff"`
		Campaigns    []string `json:"campaigns"`
		Jobs         []string `json:"jobs"`
		OpenOrders   int      `json:"open_orders"`
		OpenWorks    int      `json:"open_works"`
	}
	request(http.MethodGet, "/groups/"+group.ID+"/bot-change?channel_id=bot-b", "", http.StatusOK, &preview)
	if !slices.Equal(preview.UnknownStaff, []string{"Bình"}) || !slices.Equal(preview.Campaigns, []string{"Chào hàng tháng 1"}) ||
		!slices.Equal(preview.Jobs, []string{"Gửi đối soát"}) || preview.OpenOrders != 1 || preview.OpenWorks != 1 {
		t.Fatalf("preview: %+v", preview)
	}

	// B takes over, under its own number for the group.
	change := func(channelID string, want int) {
		t.Helper()
		request(http.MethodPut, "/groups/"+group.ID+"/bot", fmt.Sprintf(`{"channel_id":%q}`, channelID), want, nil)
	}
	change("bot-a", http.StatusConflict)
	change("bot-c", http.StatusConflict)
	change("nobody", http.StatusNotFound)
	change("bot-b", http.StatusOK)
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
	if hears(a, "9001", "777", "") || !hears(b, "8001", "666", "") || hears(b, "8001", "444", "bot-a") {
		t.Fatal("after the change only B serves the customer, and not A")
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
	change("bot-a", http.StatusConflict)
	if err := database.Model(&models.CRMGroup{}).Where("id = ?", "old-duplicate").Update("archived_at", gorm.Expr("NOW()")).Error; err != nil {
		t.Fatal(err)
	}
	request(http.MethodPost, "/groups/old-duplicate/restore", "", http.StatusConflict, nil)

	// B leaves the group: the page says so, and A can take over.
	push(b)
	request(http.MethodGet, "/bots", "", http.StatusOK, &bots)
	if i := slices.IndexFunc(bots[group.ID].Bots, func(bot personalZaloGroupBot) bool { return bot.ChannelID == "bot-b" }); i < 0 || bots[group.ID].Bots[i].Status != personalZaloGroupLeft {
		t.Fatalf("B left: %+v", bots[group.ID])
	}
	change("bot-a", http.StatusOK)
}
