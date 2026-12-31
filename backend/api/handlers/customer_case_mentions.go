package handlers

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	caseDetailMentionKey   = "detail"
	caseEvidenceMentionKey = "evidence"
	// Tags are read from at most this many messages a work was made of.
	caseMentionSourceLimit = 50
)

// customerCaseMentions lists the people tagged in the words of a case, found the
// way the Messages page finds them: its detail and evidence under those names,
// each event under its ID.
func customerCaseMentions(ctx context.Context, conn *gorm.DB, view customerCaseView, events []models.CustomerCaseEvent) (map[string][]conversationMention, error) {
	texts := make([]models.Message, 0, len(events)+2)
	add := func(key, text string) {
		if strings.Contains(text, "@") {
			texts = append(texts, models.Message{ID: key, Content: text})
		}
	}
	add(caseDetailMentionKey, view.Detail)
	add(caseEvidenceMentionKey, view.Evidence)
	for _, event := range events {
		add(event.ID, event.Text)
	}
	if len(texts) == 0 || view.ConversationID == "" {
		return nil, nil
	}
	var conversation models.Conversation
	if err := conn.Where("tenant_id = ? AND id = ?", view.TenantID, view.ConversationID).Take(&conversation).Error; err != nil {
		return nil, err
	}
	// The messages the work was made of carry the Zalo IDs of the people tagged.
	var sources []models.Message
	linked := conn.Model(&models.InternalWorkMessageLink{}).Select("message_id").
		Where("tenant_id = ? AND case_id = ? AND channel_id = ?", view.TenantID, view.ID, view.ChannelID)
	if err := conn.Where("tenant_id = ? AND conversation_id = ? AND external_message_id IN (?)", view.TenantID, conversation.ID, linked).
		Order("sent_at DESC").Limit(caseMentionSourceLimit).Find(&sources).Error; err != nil {
		return nil, err
	}
	found, err := conversationMessageMentions(ctx, conn, conversation, append(sources, texts...))
	if err != nil {
		return nil, err
	}
	mentions := make(map[string][]conversationMention)
	for _, text := range texts {
		if tagged := found[text.ID]; len(tagged) > 0 {
			mentions[text.ID] = tagged
		}
	}
	return mentions, nil
}
