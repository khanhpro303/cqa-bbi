package handlers

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func personalZaloTrackInternalWork(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, source, ref, history, action string, handover bool) {
	mentions := append([]engine.InternalWorkMention(nil), req.Mentions...)
	for _, message := range req.InternbotTurnMessages {
		if message.SenderID == req.SenderID && !message.FromAccount {
			mentions = append(mentions, message.Mentions...)
		}
	}
	if strings.TrimSpace(req.Text) == "" || ctx.Err() != nil {
		return
	}
	workCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	_, err := engine.TrackInternalWork(workCtx, engine.InternalWorkTurn{
		TenantID: req.TenantID, ChannelID: channel.ID, ThreadType: req.ThreadType, ThreadID: req.ThreadID,
		SenderID: req.SenderID, TurnID: req.MessageID, Source: source, Ref: ref,
		Text: redactPersonalZaloInternbotSecrets(req.Text), History: history, StaffAction: action, ReporterName: req.SenderName,
		Mentions: mentions, Handover: handover, EvaluateNew: req.ThreadType == personalZaloThreadGroup, At: time.Now(),
	})
	if err != nil {
		log.Printf("[internal-work] %s channel %s: %v", source, channel.ID, err)
	}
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
