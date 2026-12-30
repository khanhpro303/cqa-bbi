package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type listedConversation struct {
	ID     string    `json:"id"`
	Kind   string    `json:"kind"`
	Codes  []string  `json:"customer_codes"`
	Latest []message `json:"latest_messages"`
}

// One customer writes on Zalo OA, in a group and to a colleague's own Zalo: a
// customer code finds all of it, whoever's account numbers the group how.
func TestConversationsOfACustomerAcrossChannelsMySQL(t *testing.T) {
	h := newHarness(t)
	now := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	channel := func(kind, account string) string {
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: kind, Name: "Kênh " + account, ExternalID: account, CredentialsEncrypted: []byte("x"), IsActive: true, Metadata: "{}"}
		h.save(&ch)
		return ch.ID
	}
	oa, mine, hers, page := channel("zalo_oa", "oa"), channel("personal_zalo_import", "100"), channel("personal_zalo_import", "200"), channel("facebook", "page")
	names := map[string]string{}
	chat := func(name, channelID, thread, person, lastSender string, messages ...models.Message) string {
		cv := models.Conversation{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: channelID, ExternalConversationID: thread, ExternalUserID: person, CustomerName: name, LastMessageAt: &now, Metadata: "{}"}
		h.save(&cv)
		messages = append(messages, models.Message{SenderType: lastSender, Content: "tin của " + name, ContentType: "text", SentAt: now},
			models.Message{SenderType: "system", Content: "thông báo của kênh", ContentType: "text", SentAt: now.Add(time.Second)})
		for _, m := range messages {
			m.ID, m.TenantID, m.ConversationID, m.ExternalMessageID, m.SenderName = pkg.NewUUID(), h.tenant, cv.ID, pkg.NewUUID(), name
			if m.Attachments == "" {
				m.Attachments = "null"
			}
			m.RawData = "{}"
			h.save(&m)
		}
		names[cv.ID] = name
		return cv.ID
	}
	chat("OA riêng", oa, "u1", "u1", "customer")
	chat("OA người khác", oa, "u2", "u2", "customer")
	chat("OA nhóm", oa, "g-oa", "", "customer")
	picture := models.Message{SenderType: "customer", ContentType: "image", SentAt: now.Add(-time.Second),
		Content: `{"title":"","description":"hàng bị trầy","href":"https://zalo/` + secret + `"}`, Attachments: `[{"type":"image","url":"https://x/` + secret + `","name":"tray.jpg","local_path":"` + secret + `"}]`}
	group := chat("Nhóm qua Zalo của Lan", mine, "group:11", "", "agent", picture)
	chat("Nhóm qua Zalo của Mai", hers, "group:22", "", "customer")
	chat("Zalo riêng", hers, "user:7", "", "customer")
	chat("Cùng số nhưng khác tài khoản", mine, "user:7", "", "customer")
	chat("Nội bộ", mine, "group:33", "", "customer")
	chat("Đồng nghiệp", oa, "s1", "s1", "customer")
	chat("Messenger", page, "p_1", "1", "customer")

	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: h.tenant, ZaloUserID: "u1", Name: "Anh Đen", Status: "approved", CustomerCode: "S001 - Đen Helmets"}
	other := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: h.tenant, ZaloUserID: "u2", Name: "Chị Hai", Status: "approved", CustomerCode: "S0010"}
	crm := func(name, channelID, number, global, code string, internal bool) string {
		g := models.CRMGroup{ID: pkg.NewUUID(), TenantID: h.tenant, Name: name, ChannelID: channelID, ZaloGroupID: number, ZaloGlobalID: global, CustomerCode: code, BotInternal: internal}
		h.save(&g)
		return g.ID
	}
	sender := "7"
	h.save(&customer, &other,
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: oa, ZaloUserID: "s1", Name: "Lan", Status: "active"},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: hers, AccountExternalID: "200", Kind: "customer", TargetID: customer.ID, SenderID: &sender, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now},
		&models.PersonalZaloInternbotRoster{ChannelID: mine, AccountExternalID: "100", CapturedAt: now, Groups: `[{"id":"11","name":"a","global_id":"shared-group-1"}]`},
		&models.PersonalZaloInternbotRoster{ChannelID: hers, AccountExternalID: "200", CapturedAt: now, Groups: `[{"id":"22","name":"a","global_id":"shared-group-1"}]`})
	crm("Nhóm OA", oa, "g-oa", "", "S001 - Đen Helmets", false)
	shared := crm("Nhóm chung", mine, "11", "", "", false)
	h.save(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: h.tenant, GroupID: shared, CustomerCode: "S001", CreatedAt: now, UpdatedAt: now})
	crm("Nội bộ", mine, "33", "", "", true)

	reader := h.newUser("member", `{"messages":"r","crm":"r"}`, h.tenant)
	ask := func(user models.User, tool, args string) string {
		t.Helper()
		text, failed := CallTaskTool(t.Context(), h.tenant, user.ID, tool, json.RawMessage(args))
		if failed || strings.Contains(text, secret) {
			t.Fatalf("%s %s: %s", tool, args, text)
		}
		return text
	}
	list := func(user models.User, args string) map[string]listedConversation {
		t.Helper()
		var out struct {
			Conversations []listedConversation `json:"conversations"`
		}
		if err := json.Unmarshal([]byte(ask(user, "cqa_list_conversations", args)), &out); err != nil {
			t.Fatal(err)
		}
		found := map[string]listedConversation{}
		for _, one := range out.Conversations {
			found[names[one.ID]] = one
		}
		return found
	}
	keys := func(found map[string]listedConversation) []string {
		var out []string
		for name := range found {
			out = append(out, name)
		}
		slices.Sort(out)
		return out
	}

	all := list(reader, `{}`)
	kinds := map[string]string{"OA riêng": "crm", "OA người khác": "crm", "OA nhóm": "crm", "Nhóm qua Zalo của Lan": "crm", "Nhóm qua Zalo của Mai": "crm", "Zalo riêng": "crm",
		"Cùng số nhưng khác tài khoản": "other", "Nội bộ": "internal", "Đồng nghiệp": "internal", "Messenger": "other"}
	for name, kind := range kinds {
		if all[name].Kind != kind {
			t.Errorf("%s is %q, want %q", name, all[name].Kind, kind)
		}
	}
	if !slices.Equal(all["Nhóm qua Zalo của Mai"].Codes, []string{"S001"}) || all["Messenger"].Codes != nil {
		t.Errorf("codes: %+v", all)
	}
	want := []string{"Nhóm qua Zalo của Lan", "Nhóm qua Zalo của Mai", "OA nhóm", "OA riêng", "Zalo riêng"}
	for _, code := range []string{"S001", "s001", "S001 - Đen Helmets"} {
		if got := keys(list(reader, fmt.Sprintf(`{"customer_code":%q}`, code))); !slices.Equal(got, want) {
			t.Errorf("conversations of %s: %q", code, got)
		}
	}
	for _, code := range []string{"S00", "S999", "%", "_"} {
		if got := list(reader, fmt.Sprintf(`{"customer_code":%q}`, code)); len(got) != 0 {
			t.Errorf("conversations of %s: %q", code, keys(got))
		}
	}

	waiting := list(reader, `{"waiting":true,"latest":2}`)
	if got := keys(waiting); !slices.Equal(got, []string{"Cùng số nhưng khác tài khoản", "Messenger", "Nhóm qua Zalo của Mai", "OA người khác", "OA nhóm", "OA riêng", "Zalo riêng"}) {
		t.Errorf("waiting: %q", got)
	}
	if latest := waiting["Messenger"].Latest; len(latest) != 1 || latest[0].Content != "tin của Messenger" {
		t.Errorf("latest: %+v", latest)
	}

	// A sticker alone asks for no answer, as on the Messages page.
	sticker := func(kind string) {
		t.Helper()
		if err := db.DB.Model(&models.Message{}).Where("tenant_id = ? AND content = ?", h.tenant, "tin của Messenger").UpdateColumn("content_type", kind).Error; err != nil {
			t.Fatal(err)
		}
	}
	sticker("sticker")
	if got := keys(list(reader, `{"waiting":true}`)); len(got) != 6 || slices.Contains(got, "Messenger") {
		t.Errorf("waiting beside a sticker: %q", got)
	}
	sticker("text")

	text := ask(reader, "cqa_get_messages", `{"conversation_id":"`+group+`"}`)
	var read struct {
		Kind     string    `json:"kind"`
		Channel  string    `json:"channel_type"`
		Codes    []string  `json:"customer_codes"`
		Messages []message `json:"messages"`
	}
	if err := json.Unmarshal([]byte(text), &read); err != nil || read.Kind != "crm" || read.Channel != "personal_zalo_import" || !slices.Equal(read.Codes, []string{"S001"}) || len(read.Messages) != 3 {
		t.Fatalf("%v %s", err, text)
	}
	seen := read.Messages[0]
	if seen.Content != "hàng bị trầy" || seen.Attachments != 1 || len(seen.Files) != 1 || seen.Files[0].Name != "tray.jpg" {
		t.Errorf("a picture reads as %+v", seen)
	}
	if id, i, ok := ParseMessageFileID(seen.Files[0].ID); !ok || id != seen.ID || i != 0 {
		t.Errorf("file id %q", seen.Files[0].ID)
	}

	// Whose code is whose is CRM's to tell.
	noCRM := h.newUser("member", `{"messages":"r"}`, h.tenant)
	if got := list(noCRM, `{}`)["OA riêng"]; got.Kind != "crm" || got.Codes != nil {
		t.Errorf("without the right to CRM: %+v", got)
	}
	if text := ask(noCRM, "cqa_get_messages", `{"conversation_id":"`+group+`"}`); strings.Contains(text, "S001") {
		t.Errorf("without the right to CRM: %s", text)
	}
	if text, failed := CallTaskTool(t.Context(), h.tenant, noCRM.ID, "cqa_list_conversations", json.RawMessage(`{"customer_code":"S001"}`)); !failed || !strings.Contains(text, "crm:r") {
		t.Errorf("a code asked without the right to CRM: %s", text)
	}
}

// An agent reads at most 40,000 characters of one answer: what does not fit is
// the oldest, and is said to be there.
func TestLongMessagesKeepTheNewestMySQL(t *testing.T) {
	h := newHarness(t)
	now := time.Now().UTC().Truncate(time.Second)
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelType: "facebook", Name: "Trang", ExternalID: "p", CredentialsEncrypted: []byte("x"), IsActive: true, Metadata: "{}"}
	cv := models.Conversation{ID: pkg.NewUUID(), TenantID: h.tenant, ChannelID: ch.ID, ExternalConversationID: "c", CustomerName: "Khách", LastMessageAt: &now, Metadata: "{}"}
	h.save(&ch, &cv)
	for i := range 30 {
		h.save(&models.Message{ID: pkg.NewUUID(), TenantID: h.tenant, ConversationID: cv.ID, ExternalMessageID: pkg.NewUUID(), SenderType: "customer", SenderName: "Khách",
			Content: fmt.Sprintf("số %d ", i) + strings.Repeat("dài ", 900), ContentType: "text", Attachments: "null", RawData: "{}", SentAt: now.Add(time.Duration(i) * time.Second)})
	}
	reader := h.newUser("member", `{"messages":"r"}`, h.tenant)
	read, before, pages := 0, "", 0
	for more := true; more && pages < 10; pages++ {
		text, failed := CallTaskTool(t.Context(), h.tenant, reader.ID, "cqa_get_messages", json.RawMessage(`{"conversation_id":"`+cv.ID+`","before":"`+before+`"}`))
		var page struct {
			Messages []message `json:"messages"`
			Older    bool      `json:"has_older"`
		}
		if err := json.Unmarshal([]byte(text), &page); failed || err != nil || len([]rune(text)) > 38000 || len(page.Messages) == 0 {
			t.Fatalf("%v, %d characters: %.200s", err, len([]rune(text)), text)
		}
		if last := page.Messages[len(page.Messages)-1].Content; !strings.HasPrefix(last, fmt.Sprintf("số %d ", 29-read)) {
			t.Fatalf("page %d ends with %.10s", pages, last)
		}
		read, before, more = read+len(page.Messages), page.Messages[0].ID, page.Older
	}
	if read != 30 {
		t.Errorf("read %d of 30 messages in %d pages", read, pages)
	}
}
