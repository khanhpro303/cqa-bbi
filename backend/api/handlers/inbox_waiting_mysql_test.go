package handlers

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Who wrote last is not yet who waits: a thank-you, a sticker and what somebody
// marked as handled ask for no answer, as on the page of the service quality.
func TestInboxWaitingMySQL(t *testing.T) {
	f := newInboxPage(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw"}`)
	chat := func(name string) string {
		t.Helper()
		row := models.Conversation{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, CustomerName: name, Metadata: "{}", LastMessageAt: &f.at}
		row.ExternalConversationID, row.ExternalUserID = row.ID, row.ID
		if err := db.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	sticker := func(id string) {
		t.Helper()
		if err := db.DB.Model(&models.Message{}).Where("id = ?", id).UpdateColumn("content_type", "sticker").Error; err != nil {
			t.Fatal(err)
		}
	}
	handled := func(conversation, message string, minute int) {
		t.Helper()
		at := f.at.Add(time.Duration(minute) * time.Minute)
		mark := models.ServiceResolution{ID: pkg.NewUUID(), TenantID: f.tenant, ConversationID: conversation, ThroughMessageID: message, ThroughAt: at, ResolvedAt: at.Add(time.Minute), ResolvedBy: lan.id, Note: "gọi điện rồi"}
		if err := db.DB.Create(&mark).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Delete(&mark) })
	}

	f.says(t, chat("Hỏi giá"), "customer", 1, "xin giá")

	thanks := chat("Cảm ơn")
	f.says(t, thanks, "customer", 1, "xin giá")
	f.says(t, thanks, "agent", 2, "Dạ 500k ạ")
	f.says(t, thanks, "customer", 3, "Ok")
	sticker(f.says(t, thanks, "customer", 4, "[Sticker]"))

	more := chat("Hỏi thêm rồi ok")
	f.says(t, more, "agent", 1, "Dạ 500k ạ")
	f.says(t, more, "customer", 2, "Ship Huế nhiêu?")
	f.says(t, more, "customer", 3, "ok")

	late := chat("Ok muộn")
	f.says(t, late, "agent", 1, "Mai em gọi nhé")
	f.says(t, late, "customer", 32, "ok")

	sticker(f.says(t, chat("Chỉ sticker"), "customer", 1, "[Sticker]"))

	legacy := chat("Tin cũ rồi sticker")
	legacyMessage := f.says(t, legacy, "customer", 1, "xin giá")
	if err := db.DB.Model(&models.Message{}).Where("id = ?", legacyMessage).UpdateColumn("content_type", nil).Error; err != nil {
		t.Fatal(err)
	}
	sticker(f.says(t, legacy, "customer", 2, "[Sticker]"))

	greeted := chat("Sticker sau tin chào")
	f.says(t, greeted, "agent", 1, "Shop có mẫu mới ạ")
	sticker(f.says(t, greeted, "customer", 120, "[Sticker]"))

	called := chat("Đã gọi điện")
	handled(called, f.says(t, called, "customer", 1, "xin giá"), 1)

	again := chat("Gọi rồi lại hỏi")
	handled(again, f.says(t, again, "customer", 1, "xin giá"), 1)
	f.says(t, again, "customer", 5, "còn màu đen không?")

	list := lan.page(http.MethodGet, "/conversations?view=waiting", nil, 200)
	got, want := inboxNames(list), []string{"Hỏi giá", "Hỏi thêm rồi ok", "Ok muộn", "Gọi rồi lại hỏi", "Tin cũ rồi sticker"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("waiting = %q, want %q", got, want)
	}
	if counts := list["counts"].(map[string]any); counts["waiting"] != float64(len(want)) || list["total"] != float64(len(want)) {
		t.Errorf("counts = %v, total = %v", counts, list["total"])
	}
	if counts := lan.page(http.MethodGet, "/conversations", nil, 200)["counts"].(map[string]any); counts["waiting"] != float64(len(want)) {
		t.Errorf("counts beside the whole list = %v", counts)
	}

	// The next part of the list leaves out the same ones.
	names, path := []string{}, "/conversations?view=waiting&per_page=3"
	for cursor := ""; ; {
		part := lan.page(http.MethodGet, path+cursor, nil, 200)
		names = append(names, inboxNames(part)...)
		next, _ := part["next_cursor"].(string)
		if next == "" || len(names) > 10 {
			break
		}
		cursor = "&cursor=" + next
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Errorf("in parts = %q", names)
	}
}
