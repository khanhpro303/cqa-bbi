package handlers

import (
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestDongNghiepCanMergeLateAttachment(t *testing.T) {
	startedAt := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		change func(*personalZaloChatbotRequest, *dongNghiepDraft)
		want   bool
	}{
		{name: "valid file from this draft", want: true},
		{name: "mixed valid and invalid attachment", want: true, change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.SourceAttachments = append([]models.WorkAttachmentSource{{
				MessageID: "another-bubble", URL: "https://file.zalo.me/unrelated.pdf", Type: "file",
			}}, req.SourceAttachments...)
		}},
		{name: "file predating the draft", change: func(req *personalZaloChatbotRequest, draft *dongNghiepDraft) {
			req.SentAt = draft.StartedAt.Add(-time.Millisecond)
		}},
		{name: "file at the start timestamp", change: func(req *personalZaloChatbotRequest, draft *dongNghiepDraft) {
			req.SentAt = draft.StartedAt
		}},
		{name: "draft without an anchor", change: func(_ *personalZaloChatbotRequest, draft *dongNghiepDraft) {
			draft.StartedAt = time.Time{}
		}},
		{name: "file from another bubble", change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.SourceAttachments[0].MessageID = "another-bubble"
		}},
		{name: "unsupported source URL", change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.SourceAttachments[0].URL = "https://example.invalid/KM2702.pdf"
		}},
		{name: "no attachments", change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.SourceAttachments = nil
		}},
		{name: "text could change the draft", change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.Text = "Gửi vào nhóm: Khuyến mãi"
		}},
		{name: "mentions could change the assignees", change: func(req *personalZaloChatbotRequest, _ *dongNghiepDraft) {
			req.Mentions = []engine.InternalWorkMention{{UserID: "99112"}}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := personalZaloChatbotRequest{
				MessageID: "late-pdf", SentAt: startedAt.Add(time.Second),
				SourceAttachments: []models.WorkAttachmentSource{{
					MessageID: "late-pdf", Type: "file", Name: "KM2702.pdf", URL: "https://file.zalo.me/KM2702.pdf",
				}},
			}
			draft := dongNghiepDraft{StartedAt: startedAt}
			if tc.change != nil {
				tc.change(&req, &draft)
			}
			if got := dongNghiepCanMergeLateAttachment(req, draft); got != tc.want {
				t.Fatalf("dongNghiepCanMergeLateAttachment = %v, want %v", got, tc.want)
			}
		})
	}
}
