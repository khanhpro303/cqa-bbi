package workers

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// chatMemoryTurn describes the chat a webhook belongs to for chat memory.
// staff: the sender is whitelisted staff. agentType follows the routing rule
// used for the Langflow call: "private" only for staff outside a GMF group; in
// one, what they write is kept apart from its customers' words. customerCode
// and customerCodes are the chat's memory scope (zaloOAMemoryScope).
func chatMemoryTurn(tenantID, channelID, sessionID, zaloUserID, zaloGroupID, groupName, customerName, customerCode string,
	customerCodes []string, staff bool) chatmemory.Turn {
	agentType := "public"
	if staff && zaloGroupID == "" {
		agentType = "private"
	}
	return chatmemory.Turn{
		TenantID:      tenantID,
		ChannelID:     channelID,
		SessionID:     sessionID,
		ZaloUserID:    zaloUserID,
		ZaloGroupID:   zaloGroupID,
		GroupName:     groupName,
		CustomerName:  customerName,
		CustomerCode:  customerCode,
		CustomerCodes: customerCodes,
		AgentType:     agentType,
		StaffInGroup:  staff && zaloGroupID != "",
	}
}

// Keep the scope authorized at ingress. Looking it up again here could
// associate a message with a different customer after a concurrent edit.
func zaloOAMemoryScope(customerCode, zaloGroupID string, codes []string) (string, []string) {
	if zaloGroupID == "" {
		return customerCode, nil
	}
	return chatmemory.GroupMemoryScope(codes)
}

// startChatMemoryTurn records the received message and returns ctx carrying
// the turn, so the replies sent with it are recorded in the same session.
// images are the pictures the customer sent with it, with what the AI read in
// them; the message is then stored as an image so cases can attach them.
func startChatMemoryTurn(ctx context.Context, turn chatmemory.Turn, payload ZaloWebhookPayload, text, senderName string, images ...customercases.ImageAttachment) context.Context {
	if !chatmemory.Enabled() {
		return ctx
	}
	contentType := "text"
	if strings.TrimSpace(payload.Message.Text) == "" && len(payload.Message.Attachments) > 0 {
		contentType = payload.Message.Attachments[0].Type
	}
	var attachments interface{}
	if len(images) > 0 {
		contentType = "image"
		attachments = images
	}
	replyMessageID := ""
	if payload.SignatureVerified {
		replyMessageID = payload.Message.QuoteMsgID
	}
	chatmemory.RecordInbound(ctx, turn, chatmemory.Inbound{
		MessageID:      payload.Message.MsgID,
		ReplyMessageID: replyMessageID,
		Text:           text,
		ContentType:    contentType,
		Attachments:    attachments,
		SenderName:     senderName,
		SentAt:         webhookTime(payload.Timestamp),
		Raw:            withoutForeignImages(payload),
	})
	return chatmemory.WithTurn(ctx, turn)
}

// webhookTime parses Zalo's millisecond timestamp, falling back to now.
func webhookTime(ts string) time.Time {
	ms, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil || ms <= 0 {
		return time.Now()
	}
	t := time.UnixMilli(ms)
	// Reject clocks far off from ours (bad payloads, replays of old events).
	if d := time.Since(t); d > 24*time.Hour || d < -time.Hour {
		return time.Now()
	}
	return t
}

// sentTime is Zalo's own time of a webhook message, however old: ingestion has
// already refused stale ones, so an old time means the task waited. Zero when
// there is none.
func sentTime(ts string) time.Time {
	ms, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// appendChatMemoryContext adds what earlier sessions taught about this chat to
// the system prompt, when the channel turns on "bot uses customer profiles".
// An empty base prompt means the flow uses its own prompt, which this tweak
// would replace, so nothing is added then.
//
// A group chat reads memory only under its CRM codes (chatmemory.PromptContext
// returns nothing for a group without them, e.g. an internal group).
func appendChatMemoryContext(ctx context.Context, cfg *config.Config, channelMetadata, systemPrompt string, turn chatmemory.Turn) string {
	if cfg == nil || !cfg.ChatMemory.Enabled || strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	if turn.AgentType == "private" {
		return systemPrompt // staff in their own chat are nobody's customer
	}
	if !chatmemory.ChannelSettingsFrom(channelMetadata).ProfileInPrompt {
		return systemPrompt
	}
	subjectType, subjectID := turn.Subject()
	memo := chatmemory.PromptContext(ctx, turn.TenantID, turn.ChannelID, subjectType, subjectID, turn.CustomerCode, turn.CustomerCodes...)
	if memo == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + memo
}

// startZaloOAGuestMemory records an activated guest session under its own chat,
// with no CRM customer code or access to other chats' profiles.
func startZaloOAGuestMemory(ctx context.Context, cfg *config.Config, channel models.Channel, payload ZaloWebhookPayload, sessionID, text string) (context.Context, chatmemory.Turn, bool) {
	if cfg == nil || !cfg.ChatMemory.Enabled || !chatmemory.Enabled() || sessionID == "" ||
		!payload.SignatureVerified || payload.Sender.ID == "" {
		return ctx, chatmemory.Turn{}, false
	}
	turn := chatMemoryTurn(channel.TenantID, channel.ID, sessionID, payload.Sender.ID, "", "", "", "", nil, false)
	if payload.CollectedTurn { // its messages were recorded as they came
		return chatmemory.WithTurn(ctx, turn), turn, true
	}
	return startChatMemoryTurn(ctx, turn, payload, text, ""), turn, true
}

// zaloOAGuestMemoryContext is what earlier guest sessions of this sender's own
// 1:1 chat taught (none from when they were verified or staff), when the
// channel turns on "Bot dùng hồ sơ khách", as for a personal Zalo guest. The
// guest prompt is always built by CQA, so unlike appendChatMemoryContext no AI
// Engine system prompt is needed.
func zaloOAGuestMemoryContext(ctx context.Context, channelMetadata string, turn chatmemory.Turn) string {
	if !chatmemory.ChannelSettingsFrom(channelMetadata).ProfileInPrompt {
		return ""
	}
	return chatmemory.OAGuestPromptContext(ctx, turn.TenantID, turn.ChannelID, turn.ZaloUserID)
}

// appendComplaintContext adds the complaint guide (editable in AI Engine,
// complaint_bot_guide) and the chat's open cases to the system prompt, so
// the bot records complaints with complaint_record and knows what is still
// being handled. Skipped when no system prompt is set, like the other
// blocks, so the flow's own prompt is never replaced by this block alone.
func appendComplaintContext(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, systemPrompt string) string {
	if strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	block := customercases.BotContext(ctx, tenantID, channelID, subjectType, subjectID, customerCode, func(cases string) string {
		return engine.BuildTaskPrompt(tenantID, engine.PromptComplaintBot, map[string]string{"cases": cases})
	})
	if strings.TrimSpace(block) == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + block
}

// withoutForeignImages is the payload as stored: image and video URLs that are
// not on Zalo's CDN are blanked, so no stored copy points elsewhere.
func withoutForeignImages(payload ZaloWebhookPayload) ZaloWebhookPayload {
	atts := make([]ZaloWebhookAttachment, len(payload.Message.Attachments))
	for i, a := range payload.Message.Attachments {
		if a.Type == "video" {
			if a.Payload.URL != "" && !channels.AllowedZaloVideoURL(a.Payload.URL) {
				a.Payload.URL = ""
			}
			if a.Payload.Thumbnail != "" && !allowedImageURL(a.Payload.Thumbnail) {
				a.Payload.Thumbnail = ""
			}
			atts[i] = a
			continue
		}
		if a.Type != "image" {
			atts[i] = a
			continue
		}
		if a.Payload.URL != "" && !allowedImageURL(a.Payload.URL) {
			a.Payload.URL = ""
		}
		if a.Payload.Thumbnail != "" && !allowedImageURL(a.Payload.Thumbnail) {
			a.Payload.Thumbnail = ""
		}
		atts[i] = a
	}
	payload.Message.Attachments = atts
	return payload
}

// recordGroupLineOutsideSession keeps a Zalo OA group message that no
// chatbot session took (staff and customer talking among themselves) in the
// conversation of record, so the daily operations report sees the whole
// group. Only signed webhooks are stored; no AI runs and no session is
// opened or touched.
func recordGroupLineOutsideSession(ctx context.Context, tenantID, channelID string, payload ZaloWebhookPayload, zaloGroupID, groupName, text, senderName string, staff bool) {
	if !chatmemory.Enabled() || !payload.SignatureVerified || zaloGroupID == "" {
		return
	}
	if payload.EventName != "user_send_group_text" && payload.EventName != "user_send_group_image" &&
		payload.EventName != "user_send_group_video" && payload.EventName != "user_send_group_file" {
		return
	}
	stored := withoutForeignImages(payload)
	contentType := "text"
	var attachments interface{}
	if len(stored.Message.Attachments) > 0 {
		attachments = stored.Message.Attachments
		if strings.TrimSpace(payload.Message.Text) == "" {
			contentType = stored.Message.Attachments[0].Type
		}
	}
	chatmemory.RecordGroupLine(ctx, chatmemory.GroupLine{
		TenantID:    tenantID,
		ChannelID:   channelID,
		ZaloGroupID: zaloGroupID,
		GroupName:   groupName,
		SenderID:    payload.Sender.ID,
		SenderName:  senderName,
		Staff:       staff,
		Inbound: chatmemory.Inbound{
			MessageID:      payload.Message.MsgID,
			ReplyMessageID: payload.Message.QuoteMsgID,
			Text:           text,
			ContentType:    contentType,
			Attachments:    attachments,
			SentAt:         webhookTime(payload.Timestamp),
			Raw:            stored,
		},
	})
}
