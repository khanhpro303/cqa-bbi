package handlers

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func loadConversationWorkMessageIDs(c *gin.Context, conn *gorm.DB, conv models.Conversation, workID string, messages []models.Message) ([]string, error) {
	ids := make([]string, 0)
	if len(messages) == 0 {
		return ids, nil
	}
	var work models.CustomerCase
	err := caseAccessQuery(c, conn.Where("tenant_id = ? AND channel_id = ? AND id = ? AND case_kind = ?",
		conv.TenantID, conv.ChannelID, workID, casework.Kind)).Take(&work).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ids, nil
	}
	if err != nil {
		return ids, err
	}
	var channel models.Channel
	err = conn.Select("channel_type").Where("tenant_id = ? AND id = ?", conv.TenantID, conv.ChannelID).Take(&channel).Error
	if err != nil || customerCaseConversationRef(work, channel.ChannelType).externalID != conv.ExternalConversationID {
		return ids, err
	}
	var linkedIDs []string
	err = conn.Model(&models.InternalWorkMessageLink{}).
		Where("tenant_id = ? AND case_id = ? AND channel_id = ? AND thread_type = ? AND thread_id = ?",
			conv.TenantID, work.ID, work.ChannelID, work.SubjectType, work.SubjectID).
		Pluck("message_id", &linkedIDs).Error
	if err != nil {
		return ids, err
	}
	var events []models.CustomerCaseEvent
	err = conn.Select("turn_id, zalo_user_id").
		Where("tenant_id = ? AND case_id = ? AND actor = ? AND kind IN ? AND turn_id <> ''",
			conv.TenantID, work.ID, "bot", []string{"opened", "followup"}).Find(&events).Error
	if err != nil {
		return ids, err
	}
	return matchConversationWorkMessages(work, channel.ChannelType, messages, linkedIDs, events), nil
}

func matchConversationWorkMessages(work models.CustomerCase, channelType string, messages []models.Message, linkedIDs []string, events []models.CustomerCaseEvent) []string {
	providerIDs := make(map[string]bool, len(linkedIDs))
	for _, id := range linkedIDs {
		providerIDs[id] = true
	}
	turnsBySender := make(map[string]map[string]bool)
	for _, event := range events {
		if turnsBySender[event.ZaloUserID] == nil {
			turnsBySender[event.ZaloUserID] = make(map[string]bool)
		}
		turnsBySender[event.ZaloUserID][event.TurnID] = true
	}

	personal := channelType == "personal_zalo_import"
	oaPeer := ""
	if !personal && work.SubjectType == "user" {
		oaPeer = work.SubjectID
	}
	ids := make([]string, 0)
	for _, message := range messages {
		externalID := strings.TrimSpace(message.ExternalMessageID)
		if externalID == "" || message.SenderType == "system" {
			continue
		}
		if providerIDs[externalID] {
			ids = append(ids, message.ID)
			continue
		}
		if len(turnsBySender) == 0 {
			continue
		}
		// Older events stored just a deterministic turn key. Match only when an
		// archived message produces that exact key with the original chat scope.
		senderID := conversationMessageSenderID(message, personal, oaPeer)
		if matchesWorkMessageTurn(work, turnsBySender, senderID, externalID, channelType == "zalo_oa") {
			ids = append(ids, message.ID)
		}
	}
	return ids
}

func matchesWorkMessageTurn(work models.CustomerCase, turnsBySender map[string]map[string]bool, senderID, externalID string, zaloOA bool) bool {
	if senderID != "" {
		turns := turnsBySender[senderID]
		return len(turns) > 0 && turns[casework.LegacyMessageTurnID(work, senderID, externalID, zaloOA)]
	}
	// Some old sync rows lack a sender ID. The saved event still supplies an
	// exact candidate and the hash must match the archived provider ID.
	for sender, turns := range turnsBySender {
		if turns[casework.LegacyMessageTurnID(work, sender, externalID, zaloOA)] {
			return true
		}
	}
	return false
}
