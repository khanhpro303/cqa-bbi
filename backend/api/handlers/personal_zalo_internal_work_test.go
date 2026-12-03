package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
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
