package handlers

import (
	"context"
	"log"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const personalZaloWorkAttachmentLimit = 8

func normalizePersonalZaloWorkAttachments(attachments []models.WorkAttachmentSource, messageID string) ([]models.WorkAttachmentSource, bool) {
	if len(attachments) > personalZaloWorkAttachmentLimit {
		return nil, false
	}
	result := make([]models.WorkAttachmentSource, 0, len(attachments))
	for _, attachment := range attachments {
		attachment.Type = strings.TrimSpace(attachment.Type)
		attachment.URL = strings.TrimSpace(attachment.URL)
		attachment.Name = strings.TrimSpace(attachment.Name)
		if (attachment.Type != "image" && attachment.Type != "file") ||
			!channels.AllowedPersonalZaloAttachmentURL(attachment.URL) ||
			(attachment.MessageID != "" && attachment.MessageID != messageID) ||
			personalZaloTextBoundary(attachment.Name, 255) != len(attachment.Name) {
			return nil, false
		}
		attachment.MessageID = messageID
		attachment.Name = path.Base(strings.ReplaceAll(attachment.Name, "\\", "/"))
		if attachment.Name == "." || attachment.Name == "/" || attachment.Name == ".." {
			attachment.Name = ""
		}
		if slices.ContainsFunc(result, func(saved models.WorkAttachmentSource) bool {
			return saved.MessageID == attachment.MessageID && saved.Type == attachment.Type && saved.URL == attachment.URL
		}) {
			continue
		}
		result = append(result, attachment)
	}
	return result, true
}

func personalZaloWorkAttachments(req personalZaloChatbotRequest) []models.WorkAttachmentSource {
	var result []models.WorkAttachmentSource
	add := func(messageID string, attachments []models.WorkAttachmentSource, photos []personalZaloPhoto) {
		if len(attachments) == 0 {
			for _, photo := range photos {
				attachments = append(attachments, models.WorkAttachmentSource{MessageID: messageID, Type: "image", URL: photo.URL})
			}
		}
		for _, attachment := range attachments {
			if len(result) == personalZaloWorkAttachmentLimit {
				return
			}
			if !slices.ContainsFunc(result, func(saved models.WorkAttachmentSource) bool {
				return saved.MessageID == attachment.MessageID && saved.Type == attachment.Type && saved.URL == attachment.URL
			}) {
				result = append(result, attachment)
			}
		}
	}
	if len(req.InternbotTurnMessages) > 0 {
		for i, message := range req.InternbotTurnMessages {
			attachments, photos := message.SourceAttachments, message.ImageAttachments
			if i == len(req.InternbotTurnMessages)-1 {
				if len(attachments) == 0 {
					attachments = req.SourceAttachments
				}
				if len(photos) == 0 {
					photos = req.ImageAttachments
				}
			}
			add(message.MessageID, attachments, photos)
		}
		return result
	}
	add(req.MessageID, req.SourceAttachments, req.ImageAttachments)
	return result
}

func personalZaloTrackInternalWork(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, source, ref, history, action string, handover bool) models.CustomerCase {
	mentions := append([]engine.InternalWorkMention(nil), req.Mentions...)
	for _, message := range req.InternbotTurnMessages {
		if message.SenderID == req.SenderID && !message.FromAccount {
			mentions = append(mentions, message.Mentions...)
		}
	}
	attachments := personalZaloWorkAttachments(req)
	if (strings.TrimSpace(req.Text) == "" && len(attachments) == 0) || ctx.Err() != nil {
		return models.CustomerCase{}
	}
	text := redactPersonalZaloInternbotSecrets(req.Text)
	if strings.TrimSpace(text) == "" {
		text = "[Ảnh đính kèm]"
		if slices.ContainsFunc(attachments, func(attachment models.WorkAttachmentSource) bool { return attachment.Type == "file" }) {
			text = "[Tệp đính kèm]"
		}
	}
	workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 16*time.Second)
	defer cancel()
	work, err := engine.TrackInternalWork(workCtx, engine.InternalWorkTurn{
		TenantID: req.TenantID, ChannelID: channel.ID, ThreadType: req.ThreadType, ThreadID: req.ThreadID,
		SenderID: req.SenderID, TurnID: req.MessageID, Source: source, Ref: ref,
		Text: text, History: history, StaffAction: action, ReporterName: req.SenderName,
		Attachments: attachments,
		Mentions:    mentions, Handover: handover, EvaluateNew: req.ThreadType == personalZaloThreadGroup, At: time.Now(),
	})
	if err != nil {
		log.Printf("[internal-work] %s channel %s: %v", source, channel.ID, err)
		return models.CustomerCase{}
	}
	return work
}

func internbotNoticeReference(notice internbotWorkNotice) string {
	prefix := "Việc #"
	if notice.Update {
		prefix = "Cập nhật việc #"
	}
	text, ok := strings.CutPrefix(notice.Text, prefix)
	if !ok {
		return ""
	}
	ref, _, _ := strings.Cut(text, " — ")
	return ref
}
