package handlers

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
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
	code := personalZaloChatCustomerCode(ctx, channel, req, identity)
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
		Name: name, CustomerCode: code, AgentType: agentType, At: req.SentAt,
	})
	if source != models.ChatSessionSourceInternbot && !chatmemory.ChannelSettingsFrom(channel.Metadata).ProfileInPrompt {
		return ""
	}
	subjectType := "user"
	if req.ThreadType == personalZaloThreadGroup {
		subjectType = "group"
	}
	return chatmemory.PromptContext(ctx, req.TenantID, req.ChannelID, subjectType, req.ThreadID, code)
}

// personalZaloChatCustomerCode is the chat's mã KH: the verified customer's
// in a 1:1 chat, the linked CRM group's in a group chat. A group with no
// memory of its own then starts from earlier groups of the same mã KH.
func personalZaloChatCustomerCode(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, identity personalZaloERPIdentity) string {
	if req.ThreadType != personalZaloThreadGroup {
		if identity.AgentType == "public" {
			return strings.TrimSpace(identity.Customer.CustomerCode)
		}
		return ""
	}
	if db.DB == nil {
		return ""
	}
	var groups []models.CRMGroup
	if db.DB.WithContext(ctx).Select("id", "customer_code").
		Where("tenant_id = ? AND zalo_group_id = ? AND channel_id = ?", channel.TenantID, req.ThreadID, channel.ID).
		Limit(2).Find(&groups).Error != nil || len(groups) != 1 {
		return ""
	}
	if code := strings.TrimSpace(groups[0].CustomerCode); code != "" {
		return code
	}
	var codes []string
	db.DB.WithContext(ctx).Model(&models.CRMGroupCustomerCode{}).
		Where("tenant_id = ? AND group_id = ? AND TRIM(customer_code) <> ''", channel.TenantID, groups[0].ID).
		Order("is_primary DESC, customer_code").Limit(1).Pluck("customer_code", &codes)
	if len(codes) == 1 {
		return strings.TrimSpace(codes[0])
	}
	return ""
}
