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
func personalZaloChatMemory(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	identity personalZaloERPIdentity, source string) string {
	if cfg == nil || !cfg.ChatMemory.Enabled {
		return ""
	}
	var code string
	var sharedCodes []string
	var err error
	if source == models.ChatSessionSourceInternbot && req.ThreadType == personalZaloThreadGroup {
		sharedCodes, err = chatmemory.PersonalGroupCustomerCodes(ctx, channel.TenantID, channel.ID, req.ThreadID)
		if len(sharedCodes) == 1 {
			code, sharedCodes = sharedCodes[0], nil
		}
	} else {
		code, err = personalZaloChatCustomerCode(ctx, channel, req, identity)
	}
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

// personalZaloChatCustomerCode is the chat's mã KH: the verified customer's
// in a 1:1 chat, the linked CRM group's in a group chat. A group with no
// memory of its own then starts from earlier groups of the same mã KH.
func personalZaloChatCustomerCode(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity) (string, error) {
	if req.ThreadType != personalZaloThreadGroup {
		if identity.AgentType == "public" {
			return strings.TrimSpace(identity.Customer.CustomerCode), nil
		}
		return "", nil
	}
	return chatmemory.PersonalGroupCustomerCode(ctx, channel.TenantID, channel.ID, req.ThreadID)
}
