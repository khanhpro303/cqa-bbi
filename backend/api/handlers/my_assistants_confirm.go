package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Before a chat on Zalo runs someone's assistants, or trains the second brain
// as them, they say once on the app that the Zalo account is theirs
// (models.AssistantChat): the bot sends the chat a link, and the person opens
// it signed in as themselves.

// assistantChatUser is the member the company's staff list says a Zalo account
// is, on the channel it writes to; "" when it is nobody's.
func assistantChatUser(ctx context.Context, tenantID, channelID, senderID string) (string, error) {
	if channelID == "" || senderID == "" {
		return "", nil
	}
	var channel models.Channel
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return dongNghiepStaffUser(db.DB.WithContext(ctx), channel, senderID, false)
}

type assistantChatView struct {
	models.AssistantChat
	Channel string `json:"channel"`
}

// chatToConfirm reads the chat a link names, for the signed-in person whose
// chat it may be; anyone else is told nothing of it.
func chatToConfirm(ctx context.Context, person workspacePerson, id string) (assistantChatView, error) {
	var out assistantChatView
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND user_id = ?", id, person.tenantID, person.userID).Take(&out.AssistantChat).Error
	if err != nil {
		return out, err
	}
	userID, err := assistantChatUser(ctx, person.tenantID, out.ChannelID, out.SenderID)
	if err == nil && userID != person.userID {
		err = gorm.ErrRecordNotFound // linked to someone else since
	}
	if err != nil {
		return out, err
	}
	err = db.DB.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", out.ChannelID).Pluck("name", &out.Channel).Error
	return out, err
}

func assistantChatError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "assistant_chat_not_found"})
		return
	}
	agentServerError(c, "confirm an assistants chat", err)
}

// chat shows the chat a link asks the person to confirm.
func (a personalAssistantsAPI) chat(c *gin.Context) {
	view, err := chatToConfirm(c.Request.Context(), requestPerson(c), c.Param("chatId"))
	if err != nil {
		assistantChatError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, view)
}

// confirmChat records that the Zalo account is the signed-in person's.
func (a personalAssistantsAPI) confirmChat(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	view, err := chatToConfirm(ctx, person, c.Param("chatId"))
	if err == nil && view.ConfirmedAt == nil {
		now := time.Now()
		err = db.DB.WithContext(ctx).Model(&models.AssistantChat{}).Where("id = ? AND confirmed_at IS NULL", view.ID).Update("confirmed_at", now).Error
		view.ConfirmedAt = &now
		if err == nil {
			person.log("my_assistants.confirm_zalo", "assistant_chat", view.ID, view.Channel)
		}
	}
	if err != nil {
		assistantChatError(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}
