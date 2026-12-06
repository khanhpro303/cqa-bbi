package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestChatSessionTranscriptPersonalZaloRecallAndMedia(t *testing.T) {
	const archive = "tenant/conversation/personal-zalo/photo.jpg"
	const remote = "https://photo-stal-1.zdn.vn/gr/jpg/photo.jpg"
	const recall = `{"globalMsgId":731205,"cliMsgId":962501,"deleteMsg":0,"srcId":"4566","destId":"8843"}`
	rows := chatSessionTranscript([]models.Message{
		{ID: "original", ExternalMessageID: "731205", ContentType: "image", Content: "recalled photo"},
		{ID: "old-recall", SenderType: "customer", SenderName: "Bảo hành", ContentType: "rich", Content: recall},
		{ID: "live-recall", ContentType: "rich", Content: recall},
		{ID: "archive", ContentType: "image", Content: `{"description":"Danh sách hàng ký gửi"}`,
			Attachments: `[{"type":"image","local_path":"` + archive + `","url":"` + remote + `"}]`},
		{ID: "legacy", ContentType: "image", Content: `{"title":"","href":"` + remote + `","thumb":"` + remote + `"}`},
		{ID: "expired", ContentType: "image", Content: `{"href":"invalid","title":123}`},
		{ID: "file", ContentType: "file", Content: `{"fileName":"hang.pdf","href":"https://photo-stal-1.zdn.vn/hang.pdf"}`},
		{ID: "plain", ContentType: "text", Content: "Em gửi danh sách ạ"},
		{ID: "previous-session", ExternalMessageID: "from-earlier", ContentType: "text", Content: "Message recalled in another session"},
	}, true, map[string]bool{"from-earlier": true})

	if len(rows) != 7 {
		t.Fatalf("expected seven visible messages, got %+v", rows)
	}
	if row := rows[0]; row.ID != "old-recall" || row.ContentType != "recalled" || row.Content != "" ||
		row.SenderName != "Bảo hành" || len(row.Attachments) != 0 {
		t.Fatalf("incorrect recall notice: %+v", row)
	}
	if row := rows[1]; row.Content != "Danh sách hàng ký gửi" || len(row.Attachments) != 1 || row.Attachments[0].LocalPath != archive {
		t.Fatalf("archived image was not preserved: %+v", row)
	}
	if row := rows[2]; row.Content != "" || len(row.Attachments) != 1 || row.Attachments[0].URL != remote {
		t.Fatalf("legacy image fallback was not extracted: %+v", row)
	}
	if row := rows[3]; row.Content != "" || len(row.Attachments) != 0 {
		t.Fatalf("unavailable image leaked payload: %+v", row)
	}
	if row := rows[4]; row.Content != "" || len(row.Attachments) != 1 || row.Attachments[0].Name != "hang.pdf" {
		t.Fatalf("file was not extracted: %+v", row)
	}
	if row := rows[5]; row.Content != "Em gửi danh sách ạ" {
		t.Fatalf("plain text changed: %+v", row)
	}
	if row := rows[6]; row.ContentType != "recalled" || row.Content != "" {
		t.Fatalf("recall in a different session leaked the original: %+v", row)
	}
}

func TestChatSessionTranscriptPersonalZaloVideoKeepsCaption(t *testing.T) {
	rows := chatSessionTranscript([]models.Message{{
		ID: "clip", ContentType: "video",
		Content: `{"videoUrl":"https://f4-zvc.zdn.vn/clip?sign=fixture","title":"Kiện hàng bị móp"}`,
	}}, true, nil)
	if len(rows) != 1 || rows[0].Content != "Kiện hàng bị móp" ||
		len(rows[0].Attachments) != 1 || rows[0].Attachments[0].Type != "video" {
		t.Fatalf("incorrect video transcript: %+v", rows)
	}
}
