package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api/contracts"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// zalo links a personal Zalo account to the workspace, in the groups named by
// this account's number and the one every account sees.
func (f *inboxPageFixture) zalo(t *testing.T, name string, metadata gin.H, groups map[string]string) (channel models.Channel, chats map[string]string) {
	t.Helper()
	account := fmt.Sprint(time.Now().UnixNano())
	if owner, own := metadata["owner"]; own {
		delete(metadata, "owner")
		metadata["account_owners"] = []gin.H{{"account_external_id": account, "user_id": owner}}
	}
	raw, _ := json.Marshal(metadata)
	channel = models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: name, ChannelType: "personal_zalo_import", ExternalID: account,
		IsActive: true, CredentialsEncrypted: []byte("x"), Metadata: string(raw)}
	if err := db.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	roster, chats := []personalZaloInternbotGroup{}, map[string]string{}
	for id, global := range groups {
		roster = append(roster, personalZaloInternbotGroup{ID: id, Name: "Nhóm " + global, GlobalID: global})
		chats[id] = pkg.NewUUID()
		row := models.Conversation{ID: chats[id], TenantID: f.tenant, ChannelID: channel.ID, ExternalConversationID: "group:" + id, CustomerName: "Nhóm " + global,
			Metadata: fmt.Sprintf(`{"thread_type":"group","account_external_id":%q}`, account), LastMessageAt: &f.at}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	slices.SortFunc(roster, func(a, b personalZaloInternbotGroup) int { return strings.Compare(a.ID, b.ID) })
	listed, _ := json.Marshal(roster)
	if err := db.DB.Create(&models.PersonalZaloInternbotRoster{ChannelID: channel.ID, AccountExternalID: account, CapturedAt: time.Now(), Groups: string(listed)}).Error; err != nil {
		t.Fatal(err)
	}
	return channel, chats
}

func TestInboxAccountsMySQL(t *testing.T) {
	f := newInboxPage(t)
	const answers, company = `{"messages":"rw","company_zalo":""}`, `{"messages":"rw","company_zalo":"rw"}`
	lan, minh, admin := f.member(t, "Lan", "member", answers), f.member(t, "Minh", "member", company), f.member(t, "Mai", "admin", "")
	bot, atBot := f.zalo(t, "Bot", gin.H{"chatbot_mode": "chatbot", "owner": lan.id}, map[string]string{"900": "G1", "901": "G2", "902": ""})
	own, atLan := f.zalo(t, "Lan Sỉ", gin.H{"staff_account": true, "owner": lan.id}, map[string]string{"800": "G1", "802": ""})
	_, atMinh := f.zalo(t, "Minh Sỉ", gin.H{"staff_account": true, "owner": minh.id}, map[string]string{"700": "G1", "701": "G2"})

	type label struct{ account, owner any }
	labels := func(m *appChatMember, query string) (map[string]label, map[string]any) {
		list := m.page(http.MethodGet, "/conversations"+query, nil, 200)
		out := map[string]label{}
		for _, row := range list["data"].([]any) {
			row := row.(map[string]any)
			out[row["id"].(string)] = label{row["account"], row["account_owner"]}
		}
		return out, list
	}
	seen, list := labels(lan, "")
	if seen[atBot["900"]] != (label{"company", nil}) || seen[atLan["800"]] != (label{"mine", nil}) || seen[atMinh["700"]] != (label{"staff", "Minh"}) || seen[f.huy] != (label{"company", nil}) || list["own_zalo"] != true {
		t.Errorf("rows = %v, own_zalo = %v", seen, list["own_zalo"])
	}
	if _, list := labels(admin, ""); list["own_zalo"] != false {
		t.Error("offered the chats of a Zalo they do not have")
	}
	// Only their own, also when counted and when a page further down is read.
	mine, list := labels(lan, "?account=mine&per_page=1")
	next, _ := labels(lan, "?account=mine&per_page=1&cursor="+list["next_cursor"].(string))
	if mine[atLan["800"]].account == nil && next[atLan["800"]].account == nil || len(mine)+len(next) != 2 || list["total"] != float64(2) {
		t.Errorf("their own = %v then %v of %v", mine, next, list["total"])
	}
	if mine, _ := labels(admin, "?account=mine"); len(mine) != 0 {
		t.Errorf("somebody without one has %v", mine)
	}

	accounts := func(m *appChatMember, conversation string) (out []string) {
		for _, row := range m.page(http.MethodGet, "/conversations/"+conversation+"/accounts", nil, 200)["accounts"].([]any) {
			row := row.(map[string]any)
			out = append(out, fmt.Sprint(row["account"], " ", row["sender_name"], " ", row["conversation_id"]))
		}
		return out
	}
	for _, c := range []struct {
		name string
		who  *appChatMember
		at   string
		want []string
	}{
		{"from the bot to their own", lan, atBot["900"], []string{"mine Lan Sỉ " + atLan["800"]}},
		{"not to the bot without the right", lan, atLan["800"], nil},
		{"to the bot with the right", minh, atMinh["700"], []string{"company Bot " + atBot["900"]}},
		{"a group only the two are in", minh, atBot["901"], []string{"mine Minh Sỉ " + atMinh["701"]}},
		{"an admin does not get a colleague's", admin, atMinh["700"], []string{"company Bot " + atBot["900"]}},
		{"nobody knows yet which group it is", lan, atBot["902"], nil},
		{"a Zalo OA", minh, f.nhom, nil},
	} {
		if got := accounts(c.who, c.at); !slices.Equal(got, c.want) {
			t.Errorf("%s = %q, want %q", c.name, got, c.want)
		}
	}
	db.DB.Model(&models.Channel{}).Where("id = ?", bot.ID).Update("is_active", false)
	if got := accounts(minh, atMinh["700"]); got != nil {
		t.Errorf("an account that is off = %q", got)
	}
	db.DB.Model(&models.Channel{}).Where("id = ?", bot.ID).Update("is_active", true)
	lan.page(http.MethodGet, "/conversations/"+pkg.NewUUID()+"/accounts", nil, 404)

	rules := func(m *appChatMember, conversation string) map[string]any {
		return m.page(http.MethodGet, "/conversations/"+conversation+"/messages?limit=5", nil, 200)["send"].(map[string]any)
	}
	if got := rules(lan, atMinh["700"]); got["allowed"] != false || got["reason"] != "staff_account" || got["account_owner"] != "Minh" {
		t.Errorf("a colleague's = %v", got)
	}
	if got := rules(lan, atLan["800"]); got["allowed"] != true || got["account"] != "mine" || got["sender_name"] != "Lan Sỉ" {
		t.Errorf("their own = %v", got)
	}
	body := gin.H{"client_id": "c1", "text": "Dạ có ạ"}
	for _, c := range []struct {
		who    *appChatMember
		at     string
		status int
		reason any
	}{
		{lan, atLan["800"], 202, nil}, {lan, atBot["900"], 409, "company_account"}, {lan, f.huy, 409, "company_account"},
		{minh, atBot["900"], 202, nil}, {minh, atLan["800"], 409, "staff_account"}, {admin, atLan["800"], 409, "staff_account"},
	} {
		if got := c.who.page(http.MethodPost, "/conversations/"+c.at+"/messages", body, c.status); got["reason"] != c.reason {
			t.Errorf("%s at %s = %v", c.who.id, c.at, got)
		}
	}
	db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.InboxOutgoing{})

	// The in-app chat says why before it shows a card, and the card says with
	// which account.
	if card, got := lan.prepare("message_send", atBot["900"], gin.H{"text": "Dạ"}); card != nil || !strings.Contains(got, "quyền Nhắn bằng Zalo công ty") {
		t.Errorf("the company's: %v %s", card, got)
	}
	if card, got := admin.prepare("message_send", atLan["800"], gin.H{"text": "Dạ"}); card != nil || !strings.Contains(got, "riêng của một nhân viên khác") {
		t.Errorf("a colleague's: %v %s", card, got)
	}
	card, got := lan.prepare("message_send", atLan["800"], gin.H{"text": "Dạ có ạ"})
	if card == nil || cardField(card, "account") != "mine" {
		t.Fatalf("their own: %v %s", card, got)
	}
	// It is the company's by the time they confirm.
	db.DB.Model(&models.Channel{}).Where("id = ?", own.ID).Update("metadata", "{}")
	if status, result := lan.confirm(card); status == "done" {
		t.Errorf("confirmed: %s %s", status, result)
	}
}

func TestStaffZaloAccountMySQL(t *testing.T) {
	f := newInboxPage(t)
	owner, admin := f.member(t, "Mai", "owner", ""), f.member(t, "An", "admin", "")
	lan, keeper := f.member(t, "Lan", "member", `{"messages":"rw"}`), f.member(t, "Tú", "member", `{"channels":"rw"}`)
	channel, _ := f.zalo(t, "Zalo Lan", gin.H{"sync_interval": 15}, nil)
	path := "/channels/" + channel.ID
	row := gin.H{"account_external_id": channel.ExternalID, "user_id": lan.id}
	metadata := func() (out map[string]any) {
		var now models.Channel
		if err := db.DB.Take(&now, "id = ?", channel.ID).Error; err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(now.Metadata), &out)
		return out
	}

	keeper.page(http.MethodPut, path+"/account-owners", gin.H{"account_owners": []gin.H{row}}, 403)
	// Decoding JSON into a struct takes other spellings of a key for the same one.
	for _, patch := range []string{`{"account_owners":[{"user_id":"x"}]}`, `{"staff_account":true}`, `{"staff_account":false}`,
		`{"Staff_Account":true}`, `{"ſtaff_account":true,"sync_interval":5}`, `{"account_ownerſ":[{"user_id":"x"}]}`} {
		if got := keeper.page(http.MethodPut, path, gin.H{"metadata": patch}, 403); got["error"] != "reserved_metadata_key" {
			t.Errorf("%s = %v", patch, got)
		}
		keeper.page(http.MethodPost, "/channels", gin.H{"channel_type": "personal_zalo_import", "name": "Lách", "metadata": patch}, 403)
	}
	for _, body := range []gin.H{{"account_owners": []gin.H{}, "staff_account": true}, {"account_owners": []gin.H{{"account_external_id": "999", "user_id": lan.id}}, "staff_account": true}} {
		if got := admin.page(http.MethodPut, path+"/account-owners", body, 400); got["error"] != "staff_account_needs_owner" {
			t.Errorf("%v = %v", body, got)
		}
	}
	// What works for the company stops first.
	for _, still := range []struct {
		column string
		value  any
		want   string
	}{
		{"personal_zalo_auto_reply_enabled", true, "staff_account_runs_bot"},
		{"metadata", `{"chatbot_mode":"internbot"}`, "staff_account_runs_bot"},
		{"metadata", `{"sales_assignment_session":{"enabled":true,"trigger_phrase":"giao việc","session_timeout_minutes":10}}`, "staff_account_runs_sales"},
		{"metadata", `{"personal_zalo_alert_confirmed_groups":["123"]}`, "staff_account_alerts"},
	} {
		db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Update(still.column, still.value)
		if got := owner.page(http.MethodPut, path+"/account-owners", gin.H{"account_owners": []gin.H{row}, "staff_account": true}, 409); got["error"] != still.want || got["details"] == "" {
			t.Errorf("%v: %v", still.value, got)
		}
		db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Updates(map[string]any{"personal_zalo_auto_reply_enabled": false, "metadata": channel.Metadata})
	}

	// Named without the account: it is the one the channel has.
	got := admin.page(http.MethodPut, path+"/account-owners", gin.H{"account_owners": []gin.H{{"user_id": lan.id}}, "staff_account": true}, 200)
	if got["staff_account"] != true || got["account_external_id"] != channel.ExternalID || got["account_owners"].([]any)[0].(map[string]any)["account_external_id"] != channel.ExternalID {
		t.Errorf("marked = %v", got)
	}
	if now := metadata(); now["staff_account"] != true || now["sync_interval"] != float64(15) {
		t.Errorf("metadata = %v", now)
	}
	// A page from before this knows nothing of the mark and does not take it off.
	admin.page(http.MethodPut, path+"/account-owners", gin.H{"account_owners": []gin.H{row}}, 200)
	keeper.page(http.MethodPut, path, gin.H{"name": "Zalo của Lan", "metadata": `{"sync_interval":30}`}, 200)
	if now := metadata(); now["staff_account"] != true || now["sync_interval"] != float64(30) {
		t.Errorf("after other changes = %v", now)
	}

	// No bot runs on it, by hand or by schedule.
	for _, body := range []gin.H{{"auto_reply_enabled": true}, {"metadata": `{"chatbot_mode":"internbot","internbot_enabled":false}`}} {
		if got := owner.page(http.MethodPut, path, body, 409); got["error"] != "staff_account_no_bot" {
			t.Errorf("%v = %v", body, got)
		}
	}
	var now models.Channel
	db.DB.Take(&now, "id = ?", channel.ID)
	if changed, err := togglePersonalChatbot(t.Context(), now, true); changed || err != nil {
		t.Errorf("the schedule: %v %v", changed, err)
	}
	if view := channelToResponse(now); view.SupportsAutoReply || !view.StaffAccount {
		t.Errorf("offers a bot: %+v", view)
	}
	now.Metadata = strings.Replace(now.Metadata, "{", `{"sales_assignment_session":{"enabled":true,"trigger_phrase":"giao việc","session_timeout_minutes":10},`, 1)
	if _, _, available, err := resolvePersonalZaloSalesAssignment(t.Context(), f.tenant, now); available || err != nil {
		t.Errorf("a Sales agent works on it: %v %v", available, err)
	}
	if session, err := personalZaloSalesAssignmentResponseFor(t.Context(), now); session.Available || err != nil {
		t.Errorf("a Sales agent is offered: %+v %v", session, err)
	}
	if accounts, err := loadPersonalZaloAccounts(db.DB, f.tenant, nil); err != nil || len(accounts) != 0 {
		t.Errorf("offered to serve CRM groups: %d %v", len(accounts), err)
	}

	list := func(want string) {
		t.Helper()
		answer, err := owner.f.api.pages.do(t.Context(), workspacePerson{tenantID: f.tenant, userID: owner.id}, http.MethodGet, "/channels", nil, nil)
		var listed []ChannelResponse
		if err != nil || json.Unmarshal(answer.body, &listed) != nil {
			t.Fatalf("list the channels: %v %s", err, answer.body)
		}
		at := slices.IndexFunc(listed, func(row ChannelResponse) bool { return row.ID == channel.ID })
		if at < 0 || !listed[at].StaffAccount || listed[at].StaffOwner != want {
			t.Errorf("listed = %+v, want the owner %q", listed, want)
		}
	}
	list("Lan")

	// Its owner leaves: what customers write still comes in, and it is nobody's,
	// not even that of someone who was named without an account.
	db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Update("metadata",
		fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":%q,"user_id":%q},{"account_external_id":"","user_id":%q}]}`, channel.ExternalID, lan.id, keeper.id))
	if err := db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, lan.id).Delete(&models.UserTenant{}).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/import", NewPersonalZaloImportHandler(engine.NewIngestService()))
	at := time.Now().UTC().Truncate(time.Second)
	body, _ := json.Marshal(contracts.PersonalZaloImportRequest{SchemaVersion: "1", RequestID: "r", TenantID: f.tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ImportedAt: at,
		Conversations: []contracts.ImportConversationBundle{{Conversation: contracts.ImportConversation{ExternalID: "user:9", ThreadType: "user", LastMessageAt: at},
			Messages: []contracts.ImportMessage{{ExternalID: "m1", SenderType: "customer", Content: "alo", ContentType: "text", SentAt: at}}}}})
	w, r := httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/import", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if router.ServeHTTP(w, r); w.Code != http.StatusAccepted {
		t.Errorf("import after they left = %d %s", w.Code, w.Body)
	}
	if got := owner.page(http.MethodGet, path+"/account-owners", nil, 200); got["staff_account"] != true || strings.Contains(fmt.Sprint(got["account_owners"]), channel.ExternalID) {
		t.Errorf("after they left = %v", got)
	}
	now = models.Channel{}
	db.DB.Take(&now, "id = ?", channel.ID)
	for _, person := range []string{owner.id, keeper.id} {
		if accounts, err := inbox.AccountsFor(db.DB, person, now); err != nil || accounts[now.ID] != (inbox.ZaloAccount{Kind: inbox.AccountStaff}) {
			t.Errorf("after they left it is %+v, %v", accounts, err)
		}
	}
	list("")
	// Somebody says whose it is from then on.
	owner.page(http.MethodPut, path+"/account-owners", gin.H{"account_owners": []gin.H{}, "staff_account": false}, 200)
	if now := metadata(); now["staff_account"] != nil || now["account_owners"] != nil {
		t.Errorf("the company's again = %v", now)
	}
}

// The page sorts the Zalo groups by what CRM says of them, under every
// account's number for the same group.
func TestInboxGroupsMySQL(t *testing.T) {
	f := newInboxPage(t)
	lan := f.member(t, "Lan", "member", `{"messages":"r"}`)
	lan.page(http.MethodGet, "/conversations", nil, 200)
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.CRMGroupCustomerCode{})
		db.DB.Unscoped().Where("tenant_id = ?", f.tenant).Delete(&models.CRMGroup{})
	})
	bot, atBot := f.zalo(t, "Bot", gin.H{}, map[string]string{"900": "Kho", "901": "KhachA", "902": "La", "903": "Cu", "904": "Lan", "905": "Chua"})
	_, atLan := f.zalo(t, "Lan Sỉ", gin.H{"staff_account": true, "owner": lan.id}, map[string]string{"800": "Kho", "801": "KhachA", "901": "La", "900": ""})
	crm := func(name, channelID, number, global, code string, internal bool) models.CRMGroup {
		row := models.CRMGroup{ID: pkg.NewUUID(), TenantID: f.tenant, Name: name, ChannelID: channelID, ZaloGroupID: number, ZaloGlobalID: global, CustomerCode: code, BotInternal: internal}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	crm("Kho", bot.ID, "900", "Kho", "", true)
	customer := crm("Khách A", bot.ID, "901", "", "", false) // its shared ID is only in the roster yet
	if err := db.DB.Create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: f.tenant, GroupID: customer.ID, CustomerCode: "KH001"}).Error; err != nil {
		t.Fatal(err)
	}
	crm("Chưa có mã khách", bot.ID, "905", "Chua", "", false)
	archived := crm("Khách cũ", bot.ID, "903", "Cu", "KH002", false)
	db.DB.Delete(&archived)
	crm("Lẫn", bot.ID, "904", "Lan", "", true)
	crm("Lẫn, của khách", f.channel, "904x", "Lan", "KH003", false)

	// Groups of the Zalo OA go by their bare number; the sync may have wiped what tells them.
	oaGroup := func(number, metadata string) string {
		row := models.Conversation{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, ExternalConversationID: number, CustomerName: "OA " + number, Metadata: metadata, LastMessageAt: &f.at}
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	crm("OA của khách", f.channel, "oa1", "", "KH004", false)
	crm("OA nội bộ", f.channel, "oa2", "", "", true)
	crm("Số trùng ở kênh khác", bot.ID, "oa3", "", "KH005", false)
	oaCustomer, oaStaff, oaOther := oaGroup("oa1", "{}"), oaGroup("oa2", `{"zalo_group_id":"oa2"}`), oaGroup("oa3", `{"zalo_group_id":"oa3"}`)

	for group, want := range map[string][]string{
		"internal": {atBot["900"], atLan["800"], atLan["900"], oaStaff}, // the last one by its number: nobody has read its shared ID
		"crm":      {atBot["901"], atLan["801"], atBot["904"], oaCustomer},
		"other":    {atBot["902"], atBot["903"], atBot["905"], atLan["901"], oaOther}, // Lan's 901 is another group than the bot's
		"nothing":  {},
	} {
		list := lan.page(http.MethodGet, "/conversations?group="+group, nil, 200)
		got := []string{}
		for _, row := range list["data"].([]any) {
			got = append(got, row.(map[string]any)["id"].(string))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || list["total"] != float64(len(want)) {
			t.Errorf("%s = %v (%v), want %v", group, got, list["total"], want)
		}
	}

	asked := f.says(t, atLan["800"], "customer", 90, "Kho còn hàng không?")
	f.says(t, atBot["901"], "customer", 91, "Giao chưa em?")
	f.says(t, f.huy, "customer", 92, "Alo")
	for _, query := range []string{"", "?group=internal", "?view=waiting"} {
		if list := lan.page(http.MethodGet, "/conversations"+query, nil, 200); fmt.Sprint(list["group_unread"]) != "map[crm:1 internal:1 other:0]" {
			t.Errorf("unread with %q = %v", query, list["group_unread"])
		}
	}
	// Colleagues write to each other in an internal group: it waits only where it was asked for.
	if list := lan.page(http.MethodGet, "/conversations?view=waiting", nil, 200); fmt.Sprint(list["counts"]) != "map[unread:3 waiting:2]" || len(inboxNames(list)) != 2 {
		t.Errorf("waiting = %v %v", inboxNames(list), list["counts"])
	}
	if list := lan.page(http.MethodGet, "/conversations?group=internal&per_page=1", nil, 200); fmt.Sprint(list["counts"]) != "map[unread:1 waiting:1]" {
		t.Errorf("the views of a kind = %v", list["counts"])
	} else if next := lan.page(http.MethodGet, "/conversations?group=internal&per_page=1&cursor="+list["next_cursor"].(string), nil, 200); len(inboxNames(next)) != 1 || next["group_unread"] != nil {
		t.Errorf("further down = %v", next)
	}

	// Who asked there is on the staff list. In a customer's group that would mean
	// that a colleague answered; among colleagues their question still waits.
	var room models.Conversation
	if err := db.DB.Take(&room, "id = ?", atLan["800"]).Error; err != nil {
		t.Fatal(err)
	}
	colleague := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: room.ChannelID, ZaloUserID: "77", Name: "Hòa", Status: "active"}
	if err := db.DB.Create(&colleague).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&colleague) })
	if err := db.DB.Model(&models.Message{}).Where("id = ?", asked).Update("sender_external_id", "77").Error; err != nil {
		t.Fatal(err)
	}
	if list := lan.page(http.MethodGet, "/conversations?group=internal&view=waiting", nil, 200); fmt.Sprint(list["counts"]) != "map[unread:1 waiting:1]" || len(inboxNames(list)) != 1 {
		t.Errorf("a colleague's question among colleagues = %v %v", inboxNames(list), list["counts"])
	}
}
