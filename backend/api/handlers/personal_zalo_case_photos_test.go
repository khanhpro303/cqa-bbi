package handlers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The EG04 incident (2026-12-14, 19:16 +07): Diệp Mai posts two photos of
// E8 SV Plus helmets without a word; a minute later Spidvn writes "2con E8
// SV Plus này bị bể đuôi gió". Earlier Spidvn had asked for an extra
// accessory. The complaint turn holds no photo of its own (turns are
// collected per sender), so Diệp Mai's photos are its candidates, read as
// what they show, and the model picks them.
func eg04CaptionTurn(thread string, now time.Time) personalZaloChatbotRequest {
	return personalZaloChatbotRequest{
		TenantID: "t", ChannelID: "c", AccountExternalID: "10001",
		ThreadType: personalZaloThreadGroup, ThreadID: thread,
		SenderID: "20002", SenderName: "Spidvn", MessageID: "8003", SentAt: now,
		Text: "2con E8 SV Plus này bị bể đuôi gió, phần đuôi gió mình có gửi phụ kiện thay hăm em hàng của shop",
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: "7990", SenderID: "20009", SenderName: "Khách cũ", Text: "[ảnh]", SentAt: now.Add(-40 * time.Minute),
				SourceAttachments: []models.WorkAttachmentSource{{MessageID: "7990", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/old.jpg"}}},
			{MessageID: "8001", SenderID: "20002", SenderName: "Spidvn", SentAt: now.Add(-11 * time.Minute),
				Text: "Nào giao đơn thêm giúp Spid: 1 SP002920 Phụ Kiện Sửa Chữa BULLDOG Pom - Chốt kính chắn nhen em"},
			{MessageID: "8002", SenderID: "20005", SenderName: "Diệp Mai", Text: "[ảnh]", SentAt: now.Add(-time.Minute),
				SourceAttachments: []models.WorkAttachmentSource{{MessageID: "8002", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/e8.jpg"}}},
			{MessageID: "8004", FromAccount: true, SenderName: "Bot", Text: "[ảnh]", SentAt: now.Add(-30 * time.Second),
				SourceAttachments: []models.WorkAttachmentSource{{MessageID: "8004", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/bot.jpg"}}},
		},
	}
}

// withGroupStaff makes these members of any group staff.
func withGroupStaff(t *testing.T, staff ...string) {
	t.Helper()
	saved := personalZaloGroupStaffAmong
	t.Cleanup(func() { personalZaloGroupStaffAmong = saved })
	personalZaloGroupStaffAmong = func(_ context.Context, _ personalZaloChatbotRequest, senderIDs []string) (map[string]bool, error) {
		among := map[string]bool{}
		for _, id := range senderIDs {
			among[id] = slices.Contains(staff, id)
		}
		return among, nil
	}
}

func TestComplaintLeavesOutWhatOtherStaffPosted(t *testing.T) {
	testRedis(t)
	now := time.Date(2026, 12, 14, 12, 17, 0, 0, time.UTC)
	req := eg04CaptionTurn(fmt.Sprintf("8%d", time.Now().UnixNano()%1_000_000_000_000), now)
	req.RecentMessages = append(req.RecentMessages,
		personalZaloRecentMessage{MessageID: "8005", SenderID: "30003", SenderName: "Lan", Text: "[ảnh]", SentAt: now.Add(-20 * time.Second),
			SourceAttachments: []models.WorkAttachmentSource{{MessageID: "8005", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/kho.jpg"}}})
	ids := func(req personalZaloChatbotRequest) string {
		var ids []string
		for _, photo := range personalZaloCasePhotoCandidates(t.Context(), req) {
			ids = append(ids, photo.MessageID)
		}
		return strings.Join(ids, ",")
	}

	withGroupStaff(t, "30003")
	if got := ids(req); got != "8002" {
		t.Fatalf("photos for the customer's complaint = %q, want the customer's only", got)
	}
	// Lan reports it for the customer: Lan's own photo counts.
	reported := req
	reported.SenderID, reported.SenderName = "30003", "Lan"
	if got := ids(reported); got != "8002,8005" {
		t.Fatalf("photos when staff report = %q, want the customer's and their own", got)
	}

	// Not knowing who posted them, nobody else's photos become evidence.
	personalZaloGroupStaffAmong = func(context.Context, personalZaloChatbotRequest, []string) (map[string]bool, error) {
		return nil, errors.New("database is down")
	}
	if got := ids(reported); got != "8005" {
		t.Fatalf("photos while senders are unknown = %q, want the reporter's own", got)
	}
}

func TestComplaintTakesAnotherMembersPhotosInGroup(t *testing.T) {
	testRedis(t)
	withGroupStaff(t)
	now := time.Date(2026, 12, 14, 12, 17, 0, 0, time.UTC)
	thread := fmt.Sprintf("8%d", time.Now().UnixNano()%1_000_000_000_000)
	req := eg04CaptionTurn(thread, now)
	const read = "Hai mũ bảo hiểm EGO E8 nhìn từ sau, đuôi gió bị bể"
	rememberPersonalZaloImageReads(t.Context(), req, map[string]string{"8002": read})

	candidates := personalZaloCasePhotoCandidates(t.Context(), req)
	if len(candidates) != 1 || candidates[0].MessageID != "8002" || candidates[0].Own || candidates[0].Read != read ||
		candidates[0].SenderName != "Diệp Mai" {
		t.Fatalf("candidates = %+v, want only Diệp Mai's photo (not the bot's, not a 40-minute-old one)", candidates)
	}
	chat := personalZaloCasePhotoChatText(t.Context(), req)
	if !strings.Contains(chat, "Diệp Mai: [ảnh: "+read+"]") || !strings.Contains(chat, "BULLDOG Pom") || !strings.Contains(chat, "bể đuôi gió") {
		t.Fatalf("chat for the defect check and the picker:\n%s", chat)
	}

	saved := customercases.PickComplaintPhotos
	t.Cleanup(func() { customercases.PickComplaintPhotos = saved })
	var pickerInput string
	customercases.PickComplaintPhotos = func(_ context.Context, _, complaint, chat string, peers []personalZaloCasePhoto) []personalZaloCasePhoto {
		pickerInput = customercases.ComplaintPhotoPickInput(complaint, chat, peers)
		return peers[:1]
	}
	photos := customercases.SelectComplaintPhotos(t.Context(), req.TenantID, req.ChannelID, req.Text, chat, candidates, now.Add(-2*time.Hour))
	if len(photos) != 1 || photos[0].MessageID != "8002" {
		t.Fatalf("selected = %+v", photos)
	}
	if !strings.Contains(pickerInput, "[1] 19:16 Diệp Mai: "+read) || !strings.Contains(pickerInput, "Khiếu nại đang ghi: 2con E8") {
		t.Fatalf("picker input:\n%s", pickerInput)
	}
	images := customercases.ComplaintPhotoImages(photos)
	if len(images) != 1 || images[0].URL != "https://f21-zpc.zdn.vn/jpg/1/e8.jpg" || images[0].SourceMessageID != "8002" || images[0].Description != read {
		t.Fatalf("case images = %+v", images)
	}

	// Before the complaint is saved, Diệp Mai's uncaptioned photo turn is
	// its own turn; after it, the photos belong to the complaint and that
	// turn stays quiet (no draft, no work of its own).
	photoTurn := personalZaloChatbotRequest{
		TenantID: "t", ChannelID: "c", AccountExternalID: "10001", ThreadType: personalZaloThreadGroup, ThreadID: thread,
		SenderID: "20005", SenderName: "Diệp Mai", MessageID: "8002", SentAt: now.Add(-time.Minute),
		SourceAttachments: []models.WorkAttachmentSource{{MessageID: "8002", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/e8.jpg"}},
	}
	if personalZaloPhotoTurnClaimed(t.Context(), photoTurn) {
		t.Fatal("photos claimed before any complaint")
	}
	complaint := models.CustomerCase{ID: "case-1", ReceiptCode: ptrString("KH608898291435")}
	customercases.FinishComplaintPhotos(t.Context(), personalZaloCasePhotoChatOf(req), personalZaloComplaintTurnID(req), "internbot", photos, complaint)
	if !personalZaloPhotoTurnClaimed(t.Context(), photoTurn) {
		t.Fatal("the photo turn must stay quiet once its photos went to the complaint")
	}
	captioned := photoTurn
	captioned.Text = "mũ này lỗi nè"
	if personalZaloPhotoTurnClaimed(t.Context(), captioned) {
		t.Fatal("a photo with its own words is still its own turn")
	}
	// A later complaint does not take photos another complaint holds.
	later := req
	later.MessageID, later.SentAt = "8010", now.Add(time.Minute)
	if again := personalZaloCasePhotoCandidates(t.Context(), later); len(again) != 0 {
		t.Fatalf("claimed photo offered again: %+v", again)
	}
	// The complaint's own retry still sees them.
	if retry := personalZaloCasePhotoCandidates(t.Context(), req); len(retry) != 1 {
		t.Fatalf("retry of the same turn lost its photos: %+v", retry)
	}

	// complaint_record (agent path) reads the same photos from the stash.
	stashPersonalZaloCasePhotos(t.Context(), later, "later-turn")
	stashPersonalZaloCasePhotos(t.Context(), req, personalZaloComplaintTurnID(req))
	stash, _ := customercases.ReadComplaintPhotoStash(t.Context(), req.TenantID, personalZaloComplaintTurnID(req))
	if len(stash.Photos) != 1 || stash.Photos[0].MessageID != "8002" || !strings.Contains(stash.Chat, "bể đuôi gió") {
		t.Fatalf("stash = %+v", stash)
	}
	perm := &engine.GroupPermissionContext{TenantID: "t", ChannelID: "c", ZaloUserID: "20002", ZaloGroupID: thread}
	if chat := complaintPhotoChatOfPermission(perm); chat != personalZaloCasePhotoChatOf(req) {
		t.Fatalf("token chat %+v != turn chat %+v", chat, personalZaloCasePhotoChatOf(req))
	}
}

func TestComplaintPhotosOneToOneAreTheSendersOwn(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 17, 0, 0, time.UTC)
	req := eg04CaptionTurn("20002", now)
	req.ThreadType = personalZaloThreadUser
	req.RecentMessages = append(req.RecentMessages, personalZaloRecentMessage{
		MessageID: "8000", SenderID: "20002", SenderName: "Spidvn", Text: "[ảnh]", SentAt: now.Add(-90 * time.Minute),
		ImageAttachments: []personalZaloPhoto{{URL: "https://f21-zpc.zdn.vn/jpg/1/own.jpg"}},
	})
	candidates := personalZaloCasePhotoCandidates(context.Background(), req)
	if len(candidates) != 1 || candidates[0].MessageID != "8000" || !candidates[0].Own {
		t.Fatalf("1:1 candidates = %+v, want only the sender's own photo", candidates)
	}
	saved := customercases.PickComplaintPhotos
	t.Cleanup(func() { customercases.PickComplaintPhotos = saved })
	customercases.PickComplaintPhotos = func(context.Context, string, string, string, []personalZaloCasePhoto) []personalZaloCasePhoto {
		t.Fatal("own photos need no model")
		return nil
	}
	if got := customercases.SelectComplaintPhotos(context.Background(), "t", "c", req.Text, "", candidates, now.Add(-2*time.Hour)); len(got) != 1 {
		t.Fatalf("own photo since the last report = %+v", got)
	}
	// Photos sent before the sender's last report were attached then.
	if got := customercases.SelectComplaintPhotos(context.Background(), "t", "c", req.Text, "", candidates, now.Add(-time.Hour)); len(got) != 0 {
		t.Fatalf("photo older than the last report = %+v", got)
	}
}

// An uncaptioned photo is no longer "[Ảnh đính kèm]" to the work recorder:
// it reads what the photo shows, so the work is not named after an older
// request in the chat.
func TestInternalWorkTurnReadsWhatThePhotoShows(t *testing.T) {
	req := personalZaloChatbotRequest{
		TenantID: "t", ChannelID: "c", ThreadType: personalZaloThreadGroup, ThreadID: "g", SenderID: "20005",
		MessageID: "8002", SentAt: time.Now(),
		ImageAttachments:    []personalZaloPhoto{{URL: "https://f21-zpc.zdn.vn/jpg/1/e8.jpg"}},
		CurrentImageContext: "19:16:05 [Ảnh khách gửi: Hai mũ EGO E8, đuôi gió bị bể]",
	}
	got := buildPersonalZaloWorkTurn(models.Channel{ID: "c"}, req, personalZaloWorkAttachments(req), "internbot", "ref", "", "", personalZaloInternalWorkOptions{})
	if !strings.HasPrefix(got.Text, "[Ảnh đính kèm]\n") || !strings.Contains(got.Text, "đuôi gió bị bể") || len(got.Attachments) != 1 {
		t.Fatalf("work turn text = %q, attachments %+v", got.Text, got.Attachments)
	}
	// Staff who post it for the group: the file is theirs.
	req.groupAccess = &engine.ZaloGroupAccess{Allowed: true, Staff: true}
	if got := buildPersonalZaloWorkTurn(models.Channel{ID: "c"}, req, personalZaloWorkAttachments(req), "internbot", "ref", "", "", personalZaloInternalWorkOptions{}); len(got.Attachments) != 1 || got.Attachments[0].Name != "Ảnh nhân viên gửi" {
		t.Fatalf("staff attachments = %+v", got.Attachments)
	}
}

func ptrString(value string) *string { return &value }
