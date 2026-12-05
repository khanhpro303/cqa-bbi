package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

func init() {
	salesmissions.SendPersonalZaloText = sendSalesPersonalZaloText
}

// sendSalesPersonalZaloText posts text into a personal Zalo thread through
// the gateway's chatbot notice route (as the idle-session notice does). The
// gateway skips it when staff have answered the thread by hand since
// idleSince.
func sendSalesPersonalZaloText(ctx context.Context, channel models.Channel, threadType, threadID, text string, idleSince time.Time) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	if cfg.PersonalZaloGatewayBaseURL == "" {
		return "", errors.New("PERSONAL_ZALO_GATEWAY_BASE_URL is not set")
	}
	if threadType != "user" && threadType != "group" || !personalZaloUIDPattern.MatchString(threadID) || threadID == channel.ExternalID {
		return "", errors.New("invalid personal Zalo thread")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return "", err
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.AccountExternalID != channel.ExternalID {
		return "", errors.New("no gateway account for this channel")
	}
	var resp struct {
		Status string `json:"status"`
	}
	err = personalZaloGatewayJSONContext(ctx, cfg.PersonalZaloGatewayBaseURL, http.MethodPost,
		"/api/v1/accounts/"+url.PathEscape(account.ID)+"/chatbot/session-notice", map[string]string{
			"threadType": threadType,
			"threadId":   threadID,
			"text":       strings.TrimSpace(text),
			"idleSince":  idleSince.UTC().Format(time.RFC3339),
		}, &resp)
	if err != nil {
		return "", err
	}
	return resp.Status, nil
}

// personalZaloSalesManagerReply hands a 1:1 message from linked staff to the
// sales missions: it is taken as the answer when the person has a question
// from the bot waiting.
func personalZaloSalesManagerReply(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity) salesmissions.ManagerReply {
	if req.ThreadType != personalZaloThreadUser || identity.AgentType != "private" || identity.ID == "" || db.DB == nil {
		return salesmissions.ManagerReply{}
	}
	var staff models.ZaloWhitelist
	if err := db.DB.WithContext(ctx).Select("user_id").Where("tenant_id = ? AND id = ? AND status = ?", req.TenantID, identity.ID, "active").
		Where("channel_id = ? OR channel_id = '' OR channel_id IS NULL", req.ChannelID).
		Take(&staff).Error; err != nil || strings.TrimSpace(staff.UserID) == "" {
		return salesmissions.ManagerReply{}
	}
	return salesmissions.HandleManagerReply(ctx, req.TenantID, staff.UserID, req.Text)
}
