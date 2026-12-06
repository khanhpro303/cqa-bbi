package workers

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// chatMemoryTurn describes the chat a webhook belongs to for chat memory.
// agentType follows the routing rule used for the Langflow call: "private"
// only for whitelisted staff outside a GMF group. customerCode and
// customerCodes are the chat's memory scope (zaloOAMemoryScope).
func chatMemoryTurn(tenantID, channelID, sessionID, zaloUserID, zaloGroupID, groupName, customerName, customerCode string,
	customerCodes []string, staffOutsideGroup bool) chatmemory.Turn {
	agentType := "public"
	if staffOutsideGroup {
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
	}
}

// zaloOAMemoryScope is the mã KH scope a Zalo OA chat's memory is kept and
// read under, the same rule as on personal Zalo: a 1:1 chat carries the
// verified customer's code; a group chat carries the codes of its CRM group
// whoever writes in it (none when the group is not in CRM). The sender's own
// code never tags a group: a customer writing in someone else's group would
// otherwise file that group's sessions under their shop, and a later group of
// theirs would inherit what was said there.
func zaloOAMemoryScope(tenantID, customerCode, zaloGroupID string, group *models.CRMGroup) (string, []string) {
	if zaloGroupID == "" {
		return customerCode, nil
	}
	if group == nil || group.ID == "" || !chatmemory.Enabled() {
		return "", nil
	}
	return chatmemory.GroupMemoryScope(db.GetGroupCustomerCodes(tenantID, []string{group.ID}))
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

// appendChatMemoryContext adds what earlier sessions taught about this chat to
// the system prompt, when the channel turns on "bot uses customer profiles".
// An empty base prompt means the flow uses its own prompt, which this tweak
// would replace, so nothing is added then.
//
// inherit lets a group chat with no memory of its own start from earlier
// groups of its mã KH. It follows the group's data permission: a customer
// who is not a CRM member of the group (a group guest) does not get the
// group's ERP data, so they read only what was said in this group.
func appendChatMemoryContext(ctx context.Context, cfg *config.Config, channelMetadata, systemPrompt string, turn chatmemory.Turn, inherit bool) string {
	if cfg == nil || !cfg.ChatMemory.Enabled || strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	if !chatmemory.ChannelSettingsFrom(channelMetadata).ProfileInPrompt {
		return systemPrompt
	}
	subjectType, subjectID := turn.Subject()
	code := turn.CustomerCode
	if !inherit {
		code = ""
	}
	memo := chatmemory.PromptContext(ctx, turn.TenantID, turn.ChannelID, subjectType, subjectID, code)
	if memo == "" {
		return systemPrompt
	}
	return systemPrompt + "\n\n" + memo
}

// zaloOAGuestMemoryKey holds the memory session of an unverified 1:1 chat.
// It is not the chatbot session key: a guest has no bot session, ERP state or
// timeout message, only a transcript the summarizer can learn from.
func zaloOAGuestMemoryKey(channelID, zaloUserID string) string {
	return "zalo_guest_memory:" + channelID + ":" + zaloUserID
}

// startZaloOAGuestMemory gives an unverified 1:1 chat on the Zalo OA the
// memory a personal Zalo guest has: the message and the bot's reply (sent
// with the returned ctx) are recorded in a session of this chat, which the
// summarizer turns into a summary and profile card once idle. A new session
// starts after the chatbot session timeout without a message. The session
// has no mã KH: a guest's memory is only ever read back in this same chat.
func startZaloOAGuestMemory(ctx context.Context, cfg *config.Config, channel models.Channel, payload ZaloWebhookPayload, text string) (context.Context, chatmemory.Turn, bool) {
	if cfg == nil || !cfg.ChatMemory.Enabled || !chatmemory.Enabled() || db.RedisClient == nil ||
		!payload.SignatureVerified || payload.Sender.ID == "" {
		return ctx, chatmemory.Turn{}, false
	}
	minutes := cfg.ChatbotSessionTimeout
	if minutes <= 0 {
		minutes = 30
	}
	ttl := time.Duration(minutes) * time.Minute
	key := zaloOAGuestMemoryKey(channel.ID, payload.Sender.ID)
	// SET NX keeps two messages arriving together in one session.
	if _, err := db.RedisClient.SetNX(ctx, key, uuid.NewString(), ttl).Result(); err != nil {
		log.Printf("[chat-memory] guest session for channel %s: %v", channel.ID, err)
		return ctx, chatmemory.Turn{}, false
	}
	sessionID, err := db.RedisClient.GetEx(ctx, key, ttl).Result()
	if err != nil || sessionID == "" {
		log.Printf("[chat-memory] guest session for channel %s: %v", channel.ID, err)
		return ctx, chatmemory.Turn{}, false
	}
	turn := chatMemoryTurn(channel.TenantID, channel.ID, sessionID, payload.Sender.ID, "", "", "", "", nil, false)
	return startChatMemoryTurn(ctx, turn, payload, text, ""), turn, true
}

// zaloOAGuestMemoryContext is what earlier sessions of this guest's own 1:1
// chat taught, when the channel turns on "Bot dùng hồ sơ khách", as for a
// personal Zalo guest. The guest prompt is always built by CQA, so unlike
// appendChatMemoryContext no AI Engine system prompt is needed.
func zaloOAGuestMemoryContext(ctx context.Context, channelMetadata string, turn chatmemory.Turn) string {
	if !chatmemory.ChannelSettingsFrom(channelMetadata).ProfileInPrompt {
		return ""
	}
	return chatmemory.PromptContext(ctx, turn.TenantID, turn.ChannelID, "user", turn.ZaloUserID, "")
}

// appendComplaintContext adds the complaint guide (editable in AI Engine,
// complaint_bot_guide) and the chat's open cases to the system prompt, so
// the bot records complaints with complaint_record and knows what is still
// being handled. Skipped when no system prompt is set, like the other
// blocks, so the flow's own prompt is never replaced by this block alone.
func appendComplaintContext(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, listCases bool, systemPrompt string) string {
	if strings.TrimSpace(systemPrompt) == "" {
		return systemPrompt
	}
	if !listCases {
		subjectID = "" // no cases listed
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
