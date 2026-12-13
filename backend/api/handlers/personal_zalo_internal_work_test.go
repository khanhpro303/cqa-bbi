package handlers

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloWorkAttachmentsKeepExactTurnMessages(t *testing.T) {
	fileURL := "https://file-stal-01.dlfl.vn/orders/order.pdf"
	req := personalZaloChatbotRequest{
		MessageID:        "anchor",
		ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "photo", ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}, SentAt: time.Now().Add(-time.Second)},
			{MessageID: "anchor", SourceAttachments: []models.WorkAttachmentSource{{MessageID: "anchor", Type: "file", URL: fileURL, Name: "order.pdf"}}, SentAt: time.Now()},
		},
	}

	got := personalZaloWorkAttachments(req)
	if len(got) != 2 || got[0].MessageID != "photo" || got[0].Type != "image" ||
		got[1].MessageID != "anchor" || got[1].Type != "file" || got[1].Name != "order.pdf" {
		t.Fatalf("attachments = %#v", got)
	}
}

func TestNormalizePersonalZaloInternbotTurnAcceptsFileOnlyMessage(t *testing.T) {
	now := time.Now()
	attachment := models.WorkAttachmentSource{
		MessageID: "700", Type: "file", URL: "https://file-stal-01.dlfl.vn/orders/order.pdf", Name: "order.pdf",
	}
	req := personalZaloChatbotRequest{
		SupportsTurnCollection: true, TurnCollectionMode: "internbot",
		SenderID: "123", MessageID: "700", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		InternbotTurnMessages: []personalZaloRecentMessage{{
			MessageID: "700", SenderID: "123", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		}},
	}
	if !normalizePersonalZaloInternbotTurn(&req, true) || len(req.InternbotTurnMessages[0].SourceAttachments) != 1 {
		t.Fatalf("file-only collected turn was rejected: %#v", req)
	}

	bad := attachment
	bad.MessageID = "other"
	if _, ok := normalizePersonalZaloWorkAttachments([]models.WorkAttachmentSource{bad}, req.MessageID); ok {
		t.Fatal("attachment bound to another message was accepted")
	}
}

func TestNormalizePersonalZaloInternbotTurnAcceptsVideoOnlyMessage(t *testing.T) {
	now := time.Now()
	attachment := models.WorkAttachmentSource{
		MessageID: "701", Type: "video", URL: testPersonalVideoURL,
	}
	req := personalZaloChatbotRequest{
		SupportsTurnCollection: true, TurnCollectionMode: "internbot",
		SenderID: "123", MessageID: "701", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		InternbotTurnMessages: []personalZaloRecentMessage{{
			MessageID: "701", SenderID: "123", SentAt: now, SourceAttachments: []models.WorkAttachmentSource{attachment},
		}},
	}
	if !normalizePersonalZaloInternbotTurn(&req, true) || len(req.InternbotTurnMessages[0].SourceAttachments) != 1 ||
		req.InternbotTurnMessages[0].SourceAttachments[0].Type != "video" {
		t.Fatalf("video-only collected turn was rejected: %#v", req)
	}
}

func TestPersonalZaloInternbotDraftReservesOriginalAttachmentLink(t *testing.T) {
	const notice = "Xem ảnh/tệp gốc: https://crm.bbi.vn/internal-work/media/attachment-id"
	draft := formatPersonalZaloInternbotDraft(personalZaloChatbotRequest{
		ThreadType: "group", ThreadID: "789", Text: "chốt mẫu này", SentAt: time.Now(), WorkAttachmentNotice: notice,
	}, strings.Repeat("🛡", 2000), true, "", "Kiểm tra mẫu khách gửi.")
	if personalZaloTextBoundary(draft, personalZaloTextLimit) != len(draft) || !strings.HasSuffix(draft, notice) {
		t.Fatalf("draft exceeded the Zalo limit or lost the attachment link: %q", draft)
	}

	update := formatPersonalZaloInternbotWorkNote(personalZaloChatbotRequest{
		ThreadType: "group", ThreadID: "789", SenderID: "123", SentAt: time.Now(), WorkAttachmentNotice: notice,
	}, strings.Repeat("x", personalZaloTextLimit))
	if personalZaloTextBoundary(update, personalZaloTextLimit) != len(update) || !strings.HasSuffix(update, notice) {
		t.Fatalf("work update exceeded the Zalo limit or lost the attachment link: %q", update)
	}
}

func TestInternbotWorkRepeatedTextStillNotifiesForNewAttachment(t *testing.T) {
	item := internbotWorkItem{Ref: "edd7d161aa48", Brief: "chốt mẫu này", Senders: []string{"123"}, LastAt: time.Now()}
	req := personalZaloChatbotRequest{
		SenderID: "123", MessageID: "701", Text: "chốt mẫu này",
		SourceAttachments: []models.WorkAttachmentSource{{
			MessageID: "701", Type: "image", URL: testPersonalPhotoURL,
		}},
	}
	_, receipt := applyInternbotWorkDecision([]internbotWorkItem{item}, req, "turn", time.Now(), false, "", internbotWorkDecision{
		Ref: item.Ref, Brief: item.Brief,
	})
	if receipt.Skip || !receipt.Notice.Update || !strings.Contains(receipt.Notice.Text, item.Ref) {
		t.Fatalf("new attachment did not produce a work update: %#v", receipt)
	}

	req.SourceAttachments = nil
	_, receipt = applyInternbotWorkDecision([]internbotWorkItem{item}, req, "turn", time.Now(), false, "", internbotWorkDecision{
		Ref: item.Ref, Brief: item.Brief,
	})
	if !receipt.Skip {
		t.Fatalf("plain repeated text should still be skipped: %#v", receipt)
	}
}

func TestPersonalZaloRecordQuotedWorkKeepsCollectedReplyBubblesSeparate(t *testing.T) {
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	type call struct {
		turn     engine.InternalWorkTurn
		original string
	}
	var calls []call
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, originalTurnID string) (casework.ReplyResult, error) {
		if originalTurnID != "" {
			t.Fatalf("personal Zalo supplied an unexpected historical turn token %q", originalTurnID)
		}
		calls = append(calls, call{turn: turn, original: original})
		return casework.ReplyResult{Matched: true}, nil
	}
	now := time.Now()
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", ThreadType: personalZaloThreadGroup, ThreadID: "group",
		SenderID: "customer", SenderName: "Khách", MessageID: "reply-2", Text: "Bổ sung size XXL", SentAt: now,
		ZaloReply: &engine.ZaloReply{MessageID: "old-work-message"},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "reply-1", SenderID: "customer", SenderName: "Khách", Text: "Bổ sung màu đen", SentAt: now.Add(-time.Second), ZaloReply: &engine.ZaloReply{MessageID: "other-message"}},
			{MessageID: "reply-2", SenderID: "customer", SenderName: "Khách", Text: "Bổ sung size XXL", SentAt: now},
		},
	}
	matched, _, err := personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &req, "internbot")
	if err != nil || !matched || len(calls) != 2 {
		t.Fatalf("matched=%t calls=%+v err=%v", matched, calls, err)
	}
	if calls[0].turn.TurnID != "reply-1" || calls[0].turn.Text != "Bổ sung màu đen" || calls[0].original != "other-message" ||
		calls[1].turn.TurnID != "reply-2" || calls[1].turn.Text != "Bổ sung size XXL" || calls[1].original != "old-work-message" {
		t.Fatalf("collected reply relationships were merged: %+v", calls)
	}
	mixed := req
	mixed.InternbotTurnMessages = append([]personalZaloRecentMessage{{
		MessageID: "fresh-request", SenderID: "customer", SenderName: "Khách", Text: "Kiểm tra thêm đơn khác", SentAt: now.Add(-2 * time.Second),
	}}, mixed.InternbotTurnMessages...)
	matched, _, err = personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &mixed, "internbot")
	if err != nil || matched {
		t.Fatalf("a distinct unquoted message was swallowed: matched=%t err=%v", matched, err)
	}
	if mixed.Text != "Kiểm tra thêm đơn khác" || mixed.WorkMessageID != "fresh-request" || len(mixed.InternbotTurnMessages) != 1 ||
		mixed.InternbotTurnMessages[0].MessageID != "fresh-request" || len(personalZaloInternalWorkMessageIDs(mixed)) != 1 ||
		personalZaloInternalWorkMessageIDs(mixed)[0] != "fresh-request" {
		t.Fatalf("matched bubbles remained in the fresh subturn: %+v", mixed)
	}
}

func TestPersonalZaloRecordQuotedWorkKeepsTextlessAnchorSeparate(t *testing.T) {
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, _ string) (casework.ReplyResult, error) {
		if original != "900" || turn.TurnID != "902" || turn.Text != "[Ảnh đính kèm]" ||
			len(turn.Attachments) != 1 || turn.Attachments[0].MessageID != "902" {
			t.Fatalf("image-only reply took unrelated text or lost its media: original=%q turn=%+v", original, turn)
		}
		return casework.ReplyResult{Matched: true}, nil
	}
	now := time.Now()
	request := personalZaloChatbotRequest{
		TenantID: "tenant", ThreadType: personalZaloThreadGroup, ThreadID: "group",
		SenderID: "customer", MessageID: "902", SentAt: now, Text: "Nhờ kiểm tra đơn khác",
		ZaloReply: &engine.ZaloReply{MessageID: "900"}, ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "901", SenderID: "customer", SentAt: now.Add(-time.Second), Text: "Nhờ kiểm tra đơn khác"},
			{MessageID: "902", SenderID: "customer", SentAt: now},
		},
	}
	matched, _, err := personalZaloRecordQuotedWork(t.Context(), models.Channel{ID: "channel"}, &request, "internbot")
	if err != nil || matched || request.WorkMessageID != "901" || request.Text != "Nhờ kiểm tra đơn khác" ||
		len(personalZaloWorkAttachments(request)) != 0 {
		t.Fatalf("unmatched reply remainder = %+v, handled=%t, error=%v", request, matched, err)
	}
}

// A collected turn keeps tags in the order the customer sent them, so the
// first bubble's staff is the default person in charge.
func TestPersonalZaloTurnMentionsFollowTheCollectedTurn(t *testing.T) {
	mia := engine.InternalWorkMention{UserID: "21001", DisplayName: "Bbi Mia Huệ"}
	vi := engine.InternalWorkMention{UserID: "21002", DisplayName: "Hue Vi"}
	other := engine.InternalWorkMention{UserID: "21003", DisplayName: "Người khác"}
	req := personalZaloChatbotRequest{
		MessageID: "second", SenderID: "customer", ThreadType: personalZaloThreadGroup, AccountExternalID: "10003",
		Mentions: []engine.InternalWorkMention{vi},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "first", SenderID: "customer", Mentions: []engine.InternalWorkMention{mia}},
			{MessageID: "staff", SenderID: "staff", Mentions: []engine.InternalWorkMention{other}},
			{MessageID: "bot", SenderID: "customer", FromAccount: true, Mentions: []engine.InternalWorkMention{other}},
			{MessageID: "second", SenderID: "customer"},
		},
	}
	got := personalZaloTurnMentions(req)
	if len(got) != 2 || got[0].UserID != "21001" || got[1].UserID != "21002" {
		t.Fatalf("turn mentions = %+v", got)
	}
	// The anchor is not in the collected list: its tags come last.
	req.InternbotTurnMessages = req.InternbotTurnMessages[:1]
	if got := personalZaloTurnMentions(req); len(got) != 2 || got[0].UserID != "21001" || got[1].UserID != "21002" {
		t.Fatalf("turn mentions without anchor = %+v", got)
	}
}

// A complaint with many or repeated tags keeps the first distinct ones.
func TestPersonalZaloComplaintMentionsKeepTheFirstDistinctTags(t *testing.T) {
	req := personalZaloChatbotRequest{MessageID: "anchor", SenderID: "customer", ThreadType: personalZaloThreadGroup, AccountExternalID: "10003"}
	req.Mentions = append(req.Mentions, engine.InternalWorkMention{UserID: "10003", DisplayName: "Shop"})
	for i := range 25 {
		id := strconv.Itoa(30001 + i)
		req.Mentions = append(req.Mentions, engine.InternalWorkMention{UserID: id}, engine.InternalWorkMention{UserID: id})
	}
	got := personalZaloComplaintMentions(req)
	if len(got) != personalZaloComplaintMentionLimit || got[0].UserID != "30001" || got[len(got)-1].UserID != "30020" {
		t.Fatalf("complaint mentions = %+v", got)
	}
}
