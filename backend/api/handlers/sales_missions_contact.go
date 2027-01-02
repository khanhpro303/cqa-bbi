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
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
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
	personalzaloalerts.RememberSaid(ctx, personalzaloalerts.Chat{TenantID: channel.TenantID, ChannelID: channel.ID,
		AccountExternalID: channel.ExternalID, ThreadType: threadType, ThreadID: threadID}, text)
	var resp struct {
		Status string `json:"status"`
	}
	err = personalZaloGatewayJSONContext(ctx, cfg.PersonalZaloGatewayBaseURL, http.MethodPost,
		"/api/v1/accounts/"+url.PathEscape(account.ID)+"/chatbot/session-notice", personalZaloSessionNotice{
			ThreadType: threadType, ThreadID: threadID, Text: strings.TrimSpace(text),
			IdleSince: idleSince.UTC().Format(time.RFC3339), WhileCollecting: true,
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
	// The resolved identity already names the CQA user, whether the person is
	// on this channel's whitelist or linked from an OA's.
	// A reply about a work is no answer to a mission's question.
	if req.ThreadType != personalZaloThreadUser || identity.AgentType != "private" || identity.StaffUserID == "" || len(req.quotedWorks) > 0 || db.DB == nil {
		return salesmissions.ManagerReply{}
	}
	return salesmissions.HandleManagerReply(ctx, req.TenantID, identity.StaffUserID, req.Text, salesmissions.Chat{ChannelID: req.ChannelID, SenderID: req.SenderID})
}
