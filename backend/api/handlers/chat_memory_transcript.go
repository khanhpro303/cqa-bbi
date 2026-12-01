package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type chatSessionLine struct {
	ID          string                `json:"id"`
	Speaker     string                `json:"speaker"`
	SenderName  string                `json:"sender_name"`
	Content     string                `json:"content"`
	ContentType string                `json:"content_type"`
	Attachments []channels.Attachment `json:"attachments,omitempty"`
	SentAt      time.Time             `json:"sent_at"`
}

// Find gateway recall events even when the original and its recall appear in
// different sessions. Limit the lookup to the IDs and conversation being read.
func chatSessionRecalls(ctx context.Context, session models.ChatSession, messages []models.Message) (map[string]bool, error) {
	prefix := "recall:" + session.SubjectID + ":"
	var eventIDs []string
	for _, message := range messages {
		if message.ExternalMessageID != "" && !strings.HasPrefix(message.ExternalMessageID, prefix) {
			eventIDs = append(eventIDs, prefix+message.ExternalMessageID)
		}
	}
	targets := make(map[string]bool)
	if len(eventIDs) == 0 {
		return targets, nil
	}
	var found []string
	err := db.DB.WithContext(ctx).Model(&models.Message{}).
		Where("tenant_id = ? AND conversation_id = ? AND external_message_id IN ?", session.TenantID, messages[0].ConversationID, eventIDs).
		Pluck("external_message_id", &found).Error
	for _, id := range found {
		targets[strings.TrimPrefix(id, prefix)] = true
	}
	return targets, err
}

func chatSessionTranscript(messages []models.Message, personal bool, laterRecalls map[string]bool) []chatSessionLine {
	recallEvents := make(map[string]string)
	recalled := make(map[string]bool)
	if personal {
		for _, message := range messages {
			if target := personalZaloRecallTarget(message); target != "" {
				recallEvents[message.ID] = target
			}
		}
		for _, target := range recallEvents {
			recalled[target] = true
		}
	}
	shownRecalls := make(map[string]bool)
	lines := make([]chatSessionLine, 0, len(messages))
	for _, message := range messages {
		target := recallEvents[message.ID]
		if target != "" {
			if shownRecalls[target] {
				continue
			}
			shownRecalls[target] = true
		} else if recalled[message.ExternalMessageID] {
			// Keep the notice at the time of the recall and hide the original.
			continue
		}

		line := chatSessionLine{
			ID: message.ID, Speaker: "staff", SenderName: message.SenderName,
			Content: message.Content, ContentType: message.ContentType, SentAt: message.SentAt,
		}
		if message.SenderType == "customer" {
			line.Speaker = "customer"
		} else if chatmemory.IsBotMessage(message) {
			line.Speaker = "bot"
		}

		if target != "" || laterRecalls[message.ExternalMessageID] || (personal && personalZaloMessageDeleted(message.RawData)) {
			line.Content, line.ContentType = "", "recalled"
		} else {
			if personal && (line.ContentType == "image" || line.ContentType == "file") {
				line.Attachments = engine.PersonalZaloMessageAttachments(message)
				if len(line.Attachments) == 0 && line.ContentType == "image" {
					line.Attachments = chatSessionImagePreview(line.Content)
				}
			} else {
				_ = json.Unmarshal([]byte(message.Attachments), &line.Attachments)
			}
			if line.ContentType == "image" || line.ContentType == "file" || (personal && line.ContentType == "rich") {
				line.Content = chatSessionMediaCaption(line.Content)
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func personalZaloRecallTarget(message models.Message) string {
	if message.ContentType != "rich" && message.ContentType != "recalled" {
		return ""
	}
	var event struct {
		GlobalID  json.Number `json:"globalMsgId"`
		DeleteMsg *int        `json:"deleteMsg"`
	}
	if json.Unmarshal([]byte(message.Content), &event) == nil && event.DeleteMsg != nil && event.GlobalID != "0" {
		return event.GlobalID.String()
	}
	return ""
}

func personalZaloMessageDeleted(raw string) bool {
	var data struct {
		Deleted bool `json:"deleted"`
	}
	return json.Unmarshal([]byte(raw), &data) == nil && data.Deleted
}

func chatSessionMediaCaption(content string) string {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		return content
	}
	for _, key := range []string{"description", "title"} {
		var value string
		_ = json.Unmarshal(payload[key], &value)
		value = strings.TrimSpace(value)
		if value != "" && !strings.HasPrefix(value, "https://") && !strings.HasPrefix(value, "http://") {
			return value
		}
	}
	return ""
}

func chatSessionImagePreview(content string) []channels.Attachment {
	var image struct {
		Thumb  string `json:"thumb"`
		Params string `json:"params"`
	}
	_ = json.Unmarshal([]byte(content), &image)
	var params struct {
		HD string `json:"hd"`
	}
	_ = json.Unmarshal([]byte(image.Params), &params)
	for _, candidate := range []string{params.HD, image.Thumb} {
		if channels.AllowedPersonalZaloAttachmentURL(candidate) {
			return []channels.Attachment{{Type: "image", URL: strings.TrimSpace(candidate)}}
		}
	}
	return nil
}
