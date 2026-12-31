package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Colleagues write to the company's Zalos too: from the Zalo an admin linked,
// from their own one, from another account of the workspace, or in a staff-only
// group. None of it is a chat with a customer, for the AI's list, for what waits
// for an answer and for the reports, which all leave out the same chats.
func TestConversationsAmongColleaguesMySQL(t *testing.T) {
	h := newHarness(t)
	now := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	mia := h.newUser("member", `{"messages":"r","crm":"r"}`, h.tenant)
	channel := func(kind, account, metadata string) string {
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: kind, Name: "Kênh " + account, ExternalID: account, CredentialsEncrypted: []byte("x"), IsActive: true, Metadata: metadata}
		h.save(&ch)
		return ch.ID
	}
	const personal = "personal_zalo_import"
	oa, page := channel("zalo_oa", "oa", "{}"), channel("facebook", "page", "{}")
	bot, second := channel(personal, "100", `{"chatbot_mode":"chatbot"}`), channel(personal, "200", `{"chatbot_mode":"internbot"}`)
	own := channel(personal, "300", fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":"300","user_id":%q}]}`, mia.ID))
	plain := channel(personal, "400", "{}")

	staff := func(channelID, zaloID string) string {
		record := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: channelID, ZaloUserID: zaloID, Name: "NV " + zaloID, Status: "active"}
		h.save(&record)
		return record.ID
	}
	linked := staff(oa, "s1")
	older := staff(oa, "s2")
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("id = ?", older).Update("channel_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	staff(bot, "11")
	both := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: h.tenant, ZaloUserID: "s1", Name: "Vừa là khách", Status: "approved", CustomerCode: "S001"}
	h.save(&both)
	link := func(kind, sender, target, targetAccount string) {
		h.save(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: bot, AccountExternalID: "100", Kind: kind, TargetID: target,
			TargetAccountID: targetAccount, SenderID: &sender, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now})
	}
	link("staff", "12", linked, "")
	link(models.PersonalZaloSiblingIdentity, "13", own, "300")
	link(models.PersonalZaloSiblingIdentity, "14", second, "200")
	link(models.PersonalZaloSiblingIdentity, "15", plain, "400")

	h.save(&models.PersonalZaloInternbotRoster{ChannelID: bot, AccountExternalID: "100", CapturedAt: now, Groups: `[{"id":"31","name":"a","global_id":"staff-room"}]`},
		&models.PersonalZaloInternbotRoster{ChannelID: second, AccountExternalID: "200", CapturedAt: now, Groups: `[{"id":"41","name":"a","global_id":"staff-room"}]`})
	group := func(channelID, number, code string, internal bool) {
		h.save(&models.CRMGroup{ID: pkg.NewUUID(), TenantID: h.tenant, Name: number, ChannelID: channelID, ZaloGroupID: number, CustomerCode: code, BotInternal: internal})
	}
	group(bot, "31", "", true)
	group(bot, "32", "S002", true)
	group(bot, "33", "", false)
	group(oa, "g1", "", true)

	names := map[string]string{}
	chat := func(name, channelID, thread, person string, messages ...models.Message) {
		cv := models.Conversation{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: channelID, ExternalConversationID: thread, ExternalUserID: person, CustomerName: name, LastMessageAt: &now, Metadata: "{}"}
		h.save(&cv)
		if len(messages) == 0 {
			messages = []models.Message{{SenderType: "customer"}}
		}
		for i, m := range messages {
			m.ID, m.TenantID, m.ConversationID, m.ExternalMessageID = pkg.NewUUID(), h.tenant, cv.ID, pkg.NewUUID()
			m.Content, m.ContentType, m.Attachments, m.SentAt = "Còn hàng không?", "text", "null", now.Add(time.Duration(i-len(messages))*time.Second)
			if m.RawData == "" {
				m.RawData = "{}"
			}
			h.save(&m)
		}
		names[cv.ID] = name
	}
	from := func(sender string) models.Message { // as an import keeps a line of a group
		return models.Message{SenderType: "customer", RawData: fmt.Sprintf(`{"sender_uid":%q}`, sender)}
	}
	colleagues := []string{"OA nhân viên", "OA nhân viên hồ sơ cũ", "OA nhóm nội bộ", "Zalo có hồ sơ", "Zalo đã liên kết", "Zalo của chính nhân viên", "Bot khác của công ty",
		"Nhóm nội bộ", "Nhóm nội bộ qua bot khác"}
	chat("OA nhân viên", oa, "s1", "s1")
	chat("OA nhân viên hồ sơ cũ", oa, "s2", "s2")
	chat("OA nhóm nội bộ", oa, "g1", "")
	chat("Zalo có hồ sơ", bot, "user:11", "11")
	chat("Zalo đã liên kết", bot, "user:12", "12")
	chat("Zalo của chính nhân viên", bot, "user:13", "13")
	chat("Bot khác của công ty", bot, "user:14", "14")
	chat("Nhóm nội bộ", bot, "group:31", "")
	chat("Nhóm nội bộ qua bot khác", second, "group:41", "")

	customers := []string{"OA khách", "Zalo khách", "Zalo chỉ nhập dữ liệu", "Cùng số ở kênh khác", "Nhóm có mã khách", "Nhóm khách", "Nhóm chưa phân loại", "Messenger"}
	chat("OA khách", oa, "u1", "u1")
	chat("Zalo khách", bot, "user:21", "21")
	chat("Zalo chỉ nhập dữ liệu", bot, "user:15", "15") // Not marked as anybody's, and no bot.
	chat("Cùng số ở kênh khác", second, "user:12", "12")
	chat("Nhóm có mã khách", bot, "group:32", "")
	chat("Nhóm khách", bot, "group:33", "", from("12"), from("21"))
	chat("Nhóm chưa phân loại", bot, "group:34", "")
	chat("Messenger", page, "s1", "s1")
	// A colleague wrote last there: nobody waits for the company.
	answered := []string{"Nhóm khách, đồng nghiệp đã trả lời", "Nhóm khách, đồng nghiệp trả lời bằng Zalo của họ"}
	chat(answered[0], bot, "group:35", "", from("21"), from("12"))
	chat(answered[1], bot, "group:36", "", from("21"), models.Message{SenderType: "customer", SenderExternalID: "13"})

	list := func(args string) map[string]string {
		t.Helper()
		text, failed := CallTaskTool(t.Context(), h.tenant, mia.ID, "cqa_list_conversations", json.RawMessage(args))
		var out struct {
			Conversations []listedConversation `json:"conversations"`
		}
		if err := json.Unmarshal([]byte(text), &out); failed || err != nil {
			t.Fatalf("%s: %v %s", args, err, text)
		}
		kinds := map[string]string{}
		for _, one := range out.Conversations {
			kinds[names[one.ID]] = one.Kind
		}
		return kinds
	}
	sorted := func(lists ...[]string) []string {
		all := slices.Concat(lists...)
		slices.Sort(all)
		return all
	}

	kinds := list(`{"limit":100}`)
	if len(kinds) != len(names) {
		t.Fatalf("%d conversations listed, want %d", len(kinds), len(names))
	}
	for name, kind := range kinds {
		if internal := slices.Contains(colleagues, name); internal != (kind == "internal") {
			t.Errorf("%s is %q", name, kind)
		}
	}
	var waiting []string
	for name := range list(`{"waiting":true,"limit":100}`) {
		waiting = append(waiting, name)
	}
	if got, want := sorted(waiting), sorted(customers); !slices.Equal(got, want) {
		t.Errorf("waiting:\n got %q\nwant %q", got, want)
	}

	ids, err := db.InternalConversations(db.DB, h.tenant)
	if err != nil {
		t.Fatal(err)
	}
	var internal []string
	for _, id := range ids {
		internal = append(internal, names[id])
	}
	if got, want := sorted(internal), sorted(colleagues); !slices.Equal(got, want) {
		t.Errorf("left out of reports:\n got %q\nwant %q", got, want)
	}
	var counted int64
	if err := db.WithCustomers(db.DB.Model(&models.Conversation{}).Where("tenant_id = ?", h.tenant), "id", ids).Count(&counted).Error; err != nil || int(counted) != len(names)-len(colleagues) {
		t.Errorf("%d conversations with customers, error %v", counted, err)
	}
	if ids, err := db.InternalConversations(db.DB, pkg.NewUUID()); err != nil || len(ids) != 0 {
		t.Errorf("another workspace: %v, error %v", ids, err)
	}
}
