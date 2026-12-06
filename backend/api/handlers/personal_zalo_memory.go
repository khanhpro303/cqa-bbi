package handlers

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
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
	code, sharedCodes, err := personalZaloChatScope(ctx, channel, req, identity)
	if err != nil {
		return ""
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
	chatmemory.TouchPersonalSession(ctx, chatmemory.PersonalTurn{
		TenantID: req.TenantID, ChannelID: req.ChannelID, Source: source,
		ThreadType: req.ThreadType, ThreadID: req.ThreadID, SenderID: req.SenderID,
		Name: name, CustomerCode: code, CustomerCodes: sharedCodes, AgentType: agentType, At: req.SentAt,
	})
	if agentType == "private" || (source != models.ChatSessionSourceInternbot && !chatmemory.ChannelSettingsFrom(channel.Metadata).ProfileInPrompt) {
		return ""
	}
	subjectType := "user"
	if req.ThreadType == personalZaloThreadGroup {
		subjectType = "group"
	}
	return chatmemory.PersonalPromptContext(ctx, req.TenantID, req.ChannelID, subjectType, req.ThreadID, code, sharedCodes...)
}

// personalZaloChatScope is the chat's mã KH scope: the verified customer's
// code in a 1:1 chat (none for a guest), and in a group chat the codes of the
// CRM group linked to it, whoever writes (chatmemory.GroupMemoryScope). Any
// sender in a linked group already gets that group's data from the bot
// (personalZaloGroupIdentity), so the group's memory follows the same rule:
// with one mã KH a group with no memory of its own starts from earlier
// groups of that code; a group serving several codes reads only its own.
func personalZaloChatScope(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity) (string, []string, error) {
	if req.ThreadType != personalZaloThreadGroup {
		if identity.AgentType == "public" {
			return strings.TrimSpace(identity.Customer.CustomerCode), nil, nil
		}
		return "", nil, nil
	}
	codes, err := chatmemory.PersonalGroupCustomerCodes(ctx, channel.TenantID, channel.ID, req.ThreadID)
	if err != nil {
		return "", nil, err
	}
	code, shared := chatmemory.GroupMemoryScope(codes)
	return code, shared, nil
}
