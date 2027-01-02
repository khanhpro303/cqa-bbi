package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// personalZaloChatMemory gives a personal Zalo chat the Zalo OA bot's memory
// across days: it marks this bot turn in the chat's memory session (the
// summarizer later turns the imported transcript into a summary and a
// profile card) and returns what earlier sessions taught about the chat, for
// the prompt, when the channel lets the bot use it ("Bot dùng hồ sơ khách").
// That switch is off unless turned on, as on the OA. Internbot always reads
// the memory: only supervisors see its drafts, and an Internbot channel has
// no chatbot replying for the switch to govern.
//
// Both bots keep and read a chat under the same scope (personalZaloChatScope),
// so a chat's sessions and profile are shared when a channel switches between
// them, and the chatbot reads in every chat Internbot reads in.
func personalZaloChatMemory(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	identity personalZaloERPIdentity, source string) string {
	if cfg == nil || !cfg.ChatMemory.Enabled {
		return ""
	}
	turn, err := personalZaloMemoryTurn(ctx, channel, req, identity, source)
	if err != nil {
		return ""
	}
	chatmemory.TouchPersonalSession(ctx, turn)
	if turn.AgentType == "private" || (source != models.ChatSessionSourceInternbot && !chatmemory.ChannelSettingsFrom(channel.Metadata).ProfileInPrompt) {
		return ""
	}
	subjectType := "user"
	if req.ThreadType == personalZaloThreadGroup {
		subjectType = "group"
	}
	return chatmemory.PersonalPromptContext(ctx, req.TenantID, req.ChannelID, subjectType, req.ThreadID, turn.CustomerCode, turn.CustomerCodes...)
}

// personalZaloMemoryTurn is the turn as chat memory keeps it: whose chat it is,
// and in which role.
func personalZaloMemoryTurn(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest,
	identity personalZaloERPIdentity, source string) (chatmemory.PersonalTurn, error) {
	code, sharedCodes, err := personalZaloChatScope(ctx, channel, req, identity)
	if err != nil {
		return chatmemory.PersonalTurn{}, err
	}
	name := strings.TrimSpace(req.SenderName)
	if req.ThreadType == personalZaloThreadGroup {
		name = strings.TrimSpace(req.SourceName)
	} else if identity.Customer.Name != "" {
		name = identity.Customer.Name
	}
	agentType := "public"
	if identity.AgentType == "private" && req.ThreadType == personalZaloThreadUser {
		agentType = "private"
	}
	return chatmemory.PersonalTurn{
		TenantID: req.TenantID, ChannelID: req.ChannelID, Source: source,
		ThreadType: req.ThreadType, ThreadID: req.ThreadID, SenderID: req.SenderID,
		Name: name, CustomerCode: code, CustomerCodes: sharedCodes, AgentType: agentType, At: req.SentAt,
	}, nil
}

func bindPersonalGroupHistory(req *personalZaloChatbotRequest, access *engine.ZaloGroupAccess) {
	req.groupAccess = access
	if access.GroupUpdatedMillis == 0 {
		return
	}
	since := time.UnixMilli(access.GroupUpdatedMillis)
	var scoped []personalZaloRecentMessage
	for _, message := range req.RecentMessages {
		if !message.SentAt.Before(since) {
			scoped = append(scoped, message)
		}
	}
	req.RecentMessages = scoped
}

// Use the original CRM scope, even if the group changes during the turn.
func personalZaloChatScope(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity) (string, []string, error) {
	if req.ThreadType != personalZaloThreadGroup {
		if identity.AgentType == "public" {
			return strings.TrimSpace(identity.Customer.CustomerCode), nil, nil
		}
		return "", nil, nil
	}
	if req.groupAccess != nil {
		code, shared := chatmemory.GroupMemoryScope(req.groupAccess.CustomerCodes)
		return code, shared, nil
	}
	codes, err := chatmemory.PersonalGroupCustomerCodes(ctx, channel.TenantID, channel.ID, req.ThreadID)
	if err != nil {
		return "", nil, err
	}
	code, shared := chatmemory.GroupMemoryScope(codes)
	return code, shared, nil
}
