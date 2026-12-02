package workers

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

var prepareZaloOAHandoverWork = engine.PrepareZaloHandoverWork

func zaloOALiveWorkEligible(signed, isCustomer, isWhitelisted bool, groupID string, groupMember bool) bool {
	return signed && isCustomer && !isWhitelisted && (strings.TrimSpace(groupID) == "" || groupMember)
}

func zaloOAHandoverScope(channel models.Channel, groupID, senderID, turnID, route string) engine.ZaloHandoverScope {
	threadType := "user"
	threadID := strings.TrimSpace(senderID)
	if groupID = strings.TrimSpace(groupID); groupID != "" {
		threadType = "group"
		threadID = groupID
	}
	return engine.ZaloHandoverScope{
		TenantID:   channel.TenantID,
		ChannelID:  channel.ID,
		ThreadType: threadType,
		ThreadID:   threadID,
		SenderID:   strings.TrimSpace(senderID),
		TurnID:     strings.TrimSpace(turnID),
		Route:      strings.TrimSpace(route),
	}
}
