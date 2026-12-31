package handlers

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const testPhotoURL = "https://f21-zpc.zdn.vn/jpg/123/phieu-xuat-kho.jpg"

// The S052 incident: staff post a phiếu xuất kho photo, a customer quotes it
// ("đơn này c thanh toán nhanh"), and five minutes later another member asks
// for the bank account and the amount. The later turn must see what the photo
// said, not "[ảnh]".
func TestRecentChatShowsWhatEarlierPhotosSaid(t *testing.T) {
	testRedis(t)
	withoutTenantPrompts(t)
	savedStaff := isInternbotGroupStaff
	isInternbotGroupStaff = func(_ context.Context, _ models.Channel, senderID string) (bool, error) {
		return senderID == "30003", nil
	}
	t.Cleanup(func() { isInternbotGroupStaff = savedStaff })
	withGroupStaff(t, "30003")
	var reads atomic.Int32
	savedDescribe := describePersonalZaloPhotos
	describePersonalZaloPhotos = func(_ context.Context, _ *config.Config, _, _ string, photos []zaloimage.PersonalPhoto) []string {
		out := make([]string, len(photos))
		for i := range photos {
			if !photos[i].Staff {
				t.Error("a photo staff posted was read as a customer's")
			}
			reads.Add(1)
			out[i] = "Phiếu xuất kho đơn DHWS060488, khách S052, tổng cộng 12.880.000"
		}
		return out
	}
	t.Cleanup(func() { describePersonalZaloPhotos = savedDescribe })

	now := time.Date(2026, 12, 14, 2, 55, 0, 0, time.UTC)
	thread := fmt.Sprintf("9%d", time.Now().UnixNano()%1_000_000_000_000)
	staffText := personalZaloRecentMessage{MessageID: "7001", SenderID: "30003", SenderName: "Bbi Mia",
		Text: "Em gửi đơn, check lại đơn giúp em xem ok chưa nha anh", SentAt: now.Add(-8 * time.Minute)}
	staffPhoto := personalZaloRecentMessage{MessageID: "7002", SenderID: "30003", SenderName: "Bbi Mia",
		Text: "[ảnh]", SentAt: now.Add(-8 * time.Minute)}
	quote := personalZaloRecentMessage{MessageID: "7003", SenderID: "20002", SenderName: "Mỹ Nữ",
		Text: "@Bbi Mia đơn này c thanh toán nhanh e nhé, gửi bill nha e", SentAt: now.Add(-5 * time.Minute), ReplyTo: "7002"}
	req := personalZaloChatbotRequest{TenantID: "t", ChannelID: "c", AccountExternalID: "10001",
		ThreadType: personalZaloThreadGroup, ThreadID: thread, SenderID: "20004", SenderName: "Trung Trực",
		MessageID: "7004", SentAt: now, Text: "Xin lại stk . Số tiền em nha",
		RecentMessages: []personalZaloRecentMessage{staffText, staffPhoto, quote}}

	// Before any turn read the photo, the recent chat can only say "[ảnh]".
	lines := internbotConversationLines(t.Context(), models.Channel{}, req)
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "Nhân viên Bbi Mia: [ảnh]") || strings.Contains(got, "DHWS060488") {
		t.Fatalf("lines before reading:\n%s", got)
	}

	// The 09:50 turn read the photo through the quote: later turns see it.
	quoted := req
	quoted.MessageID, quoted.SenderID, quoted.SentAt = quote.MessageID, quote.SenderID, quote.SentAt
	rememberPersonalZaloImageReads(t.Context(), quoted, map[string]string{staffPhoto.MessageID: "Phiếu xuất kho đơn DHWS060488, tổng cộng 12.880.000"})
	lines = internbotConversationLines(t.Context(), models.Channel{}, req)
	if got := strings.Join(lines, "\n"); !strings.Contains(got, "Nhân viên Bbi Mia: [ảnh: Phiếu xuất kho đơn DHWS060488, tổng cộng 12.880.000]") ||
		!strings.Contains(got, "Khách Mỹ Nữ: (trả lời tin 09:47 của Nhân viên Bbi Mia) @Bbi Mia đơn này") {
		t.Fatalf("lines after the quoted read:\n%s", got)
	}
	prompt := internbotConversation(req.TenantID, engine.PromptPZInternbotRecent, lines)
	if !strings.Contains(prompt, "[ảnh: …]") || !strings.Contains(prompt, "dùng công cụ tra đơn của khách trước khi hỏi lại") {
		t.Fatalf("recent chat prompt must explain photo reads and order lookups:\n%s", prompt)
	}

	// Another chat with the same message ids does not see that read.
	other := req
	other.ThreadID = thread + "9"
	if got := strings.Join(internbotConversationLines(t.Context(), models.Channel{}, other), "\n"); strings.Contains(got, "DHWS060488") {
		t.Fatalf("read leaked into another chat:\n%s", got)
	}

	// A photo nobody read yet (no archive here: the gateway URL) is read once
	// by an Internbot turn, then served from the cache.
	unread := other
	unread.RecentMessages = []personalZaloRecentMessage{staffText,
		{MessageID: "7002", SenderID: "30003", SenderName: "Bbi Mia", Text: "[ảnh]", SentAt: staffPhoto.SentAt,
			ImageAttachments: []personalZaloPhoto{{URL: testPhotoURL}}}, quote}
	readPersonalZaloTurnImages(t.Context(), &config.Config{}, &unread)
	if reads.Load() != 1 || !strings.Contains(unread.RecentImageReads["7002"], "DHWS060488") {
		t.Fatalf("reads = %d, recent = %v", reads.Load(), unread.RecentImageReads)
	}
	if got := strings.Join(internbotConversationLines(t.Context(), models.Channel{}, unread), "\n"); !strings.Contains(got, "[ảnh: Phiếu xuất kho đơn DHWS060488") {
		t.Fatalf("lines after the turn read the photo:\n%s", got)
	}
	again := unread
	again.RecentImageReads = nil
	readPersonalZaloTurnImages(t.Context(), &config.Config{}, &again)
	if reads.Load() != 1 || !strings.Contains(again.RecentImageReads["7002"], "DHWS060488") {
		t.Fatalf("a cached photo was read again: reads = %d, recent = %v", reads.Load(), again.RecentImageReads)
	}
}

func TestRecentImageMessagesSkipTheTurnAndItsQuotes(t *testing.T) {
	now := time.Date(2026, 12, 14, 2, 55, 0, 0, time.UTC)
	photo := func(id string, minutes int) personalZaloRecentMessage {
		return personalZaloRecentMessage{MessageID: id, SenderID: "30003", Text: "[ảnh]", SentAt: now.Add(-time.Duration(minutes) * time.Minute)}
	}
	req := personalZaloChatbotRequest{MessageID: "9", SentAt: now,
		InternbotTurnMessages: []personalZaloRecentMessage{{MessageID: "8"}},
		ResolvedQuoteSources:  []personalZaloResolvedQuote{{}},
		RecentMessages: []personalZaloRecentMessage{
			photo("1", 7*60), // older than the recent chat
			photo("2", 30),
			{MessageID: "3", SenderID: "30003", Text: "chữ thường", SentAt: now.Add(-20 * time.Minute)},
			photo("4", 10),
			photo("5", 6),
			photo("8", 1),
			photo("9", 0),
		}}
	req.ResolvedQuoteSources[0].MessageID = "5"
	var ids []string
	for _, m := range personalZaloRecentImageMessages(req) {
		ids = append(ids, m.MessageID)
	}
	if strings.Join(ids, ",") != "4,2" {
		t.Fatalf("recent photos = %v, want newest first without the turn, its quote or old photos", ids)
	}
	if got := personalZaloRecentLineText("hàng về rồi", "Ảnh mũ FF399"); got != "hàng về rồi [ảnh: Ảnh mũ FF399]" {
		t.Fatalf("captioned photo = %q", got)
	}
	if got := personalZaloRecentLineText("[ảnh]", ""); got != "[ảnh]" {
		t.Fatalf("unread photo = %q", got)
	}
}

// The cached work item takes the WorkRef CRM saved (S052: Redis had
// dfab822b4d1b, CRM a9d6298f7357), so a later turn's match names the CRM work.
func TestInternbotWorkItemAdoptsTheSavedRef(t *testing.T) {
	req := personalZaloChatbotRequest{SenderID: "838401", MessageID: "701", Text: "đơn này c thanh toán nhanh e nhé"}
	items, receipt := applyInternbotWorkDecision(nil, req, "dfab822b4d1baaaa", time.Now(), true, "Gửi bill đơn DHWS060488", internbotWorkDecision{})
	items, receipt = adoptInternbotSavedRef(items, receipt, "a9d6298f7357")
	if items[0].Ref != "a9d6298f7357" || receipt.Ref != "a9d6298f7357" || !strings.HasPrefix(receipt.Notice.Text, "Việc #a9d6298f7357 — ") ||
		internbotNoticeReference(receipt.Notice) != "a9d6298f7357" {
		t.Fatalf("items = %+v, receipt = %+v", items, receipt)
	}
	// An update keeps the item's ref; a ref already used by another item is not taken.
	update := internbotWorkReceipt{Ref: "a9d6298f7357", Notice: internbotWorkNotice{Text: "Cập nhật việc #a9d6298f7357 — x", Update: true}}
	if _, got := adoptInternbotSavedRef(items, update, "other"); got.Ref != "a9d6298f7357" {
		t.Fatalf("update renamed: %+v", got)
	}
	two := append([]internbotWorkItem{{Ref: "taken"}}, internbotWorkItem{Ref: "fresh"})
	if _, got := adoptInternbotSavedRef(two, internbotWorkReceipt{Ref: "fresh", Notice: internbotWorkNotice{Text: "Việc #fresh — y"}}, "taken"); got.Ref != "fresh" {
		t.Fatalf("took another item's ref: %+v", got)
	}
}
