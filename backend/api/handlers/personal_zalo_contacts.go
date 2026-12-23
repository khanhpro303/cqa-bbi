package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A synced message is not the only proof that a person is who the connected
// account sees: the gateway can also read the account's friends, its friend
// requests and the members of its groups. Listing them here only lets an admin
// link a person. It never approves a chat: see PersonalZaloThreadApproval.

var errPersonalZaloSenderIsStaff = errors.New("the personal Zalo sender is already staff")

// personalZaloContactScopes narrows the list to gateway sources.
var personalZaloContactScopes = map[string]string{
	"friends":  "friend",
	"requests": "request_received,request_sent",
}

type personalZaloContact struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	// Sources says how the account knows this person: friend,
	// request_received, request_sent or group_member.
	Sources []string `json:"sources"`
}

type personalZaloContactPage struct {
	AccountExternalID string `json:"account_external_id"`
	// Sources maps each source read to ready, partial or unavailable.
	Sources  map[string]string     `json:"sources"`
	Total    int                   `json:"total"`
	Contacts []personalZaloContact `json:"contacts"`
}

func loadPersonalZaloContacts(ctx context.Context, channel models.Channel, query url.Values) (personalZaloContactPage, error) {
	var page personalZaloContactPage
	cfg, err := config.Load()
	if err != nil {
		return page, err
	}
	if cfg.PersonalZaloGatewayBaseURL == "" {
		return page, errors.New("personal Zalo gateway is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return page, err
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ID == "" || account.Status != "connected" {
		return page, errPersonalZaloGatewayDisconnected
	}
	path := "/api/v1/accounts/" + url.PathEscape(account.ID) + "/contacts?" + query.Encode()
	if err := personalZaloGatewayJSONContext(ctx, cfg.PersonalZaloGatewayBaseURL, http.MethodGet, path, nil, &page); err != nil {
		return page, err
	}
	// Zalo IDs only mean something within the account that sees them.
	if page.AccountExternalID != channel.ExternalID {
		return page, errors.New("personal Zalo gateway answered for another account")
	}
	contacts := make([]personalZaloContact, 0, len(page.Contacts))
	for _, contact := range page.Contacts {
		if !personalZaloUIDPattern.MatchString(contact.ID) || contact.ID == channel.ExternalID || len(contact.Sources) == 0 {
			continue
		}
		contact.Avatar = personalZaloMemberAvatar(contact.Avatar)
		contacts = append(contacts, contact)
	}
	page.Contacts = contacts
	return page, nil
}

func ListPersonalZaloContacts(c *gin.Context) {
	query := struct {
		Search  string `form:"q"`
		GroupID string `form:"group_id"`
		Scope   string `form:"scope" binding:"omitempty,oneof=friends requests"`
		Refresh bool   `form:"refresh"`
	}{}
	if c.ShouldBindQuery(&query) != nil || (query.GroupID != "" && !personalZaloUIDPattern.MatchString(query.GroupID)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	params := url.Values{"limit": {"30"}}
	if search := strings.TrimSpace(query.Search); search != "" {
		if utf8.RuneCountInString(search) > 128 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		params.Set("q", search)
	}
	if query.GroupID != "" {
		params.Set("group_id", query.GroupID)
	}
	if sources := personalZaloContactScopes[query.Scope]; sources != "" {
		params.Set("sources", sources)
	}
	if query.Refresh {
		params.Set("refresh", "1")
	}
	channel, ok := personalZaloIdentityAdminChannel(c)
	if !ok {
		return
	}
	if !personalZaloUIDPattern.MatchString(channel.ExternalID) {
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_account_not_bound"})
		return
	}
	page, err := loadPersonalZaloContacts(c.Request.Context(), channel, params)
	if err != nil {
		writePersonalZaloContactsError(c, channel.ID, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"contacts": page.Contacts, "total": page.Total, "sources": page.Sources})
}

// personalZaloContactExists asks the gateway again, so a link never rests on an
// ID the browser made up.
func personalZaloContactExists(ctx context.Context, channel models.Channel, id, groupID string) (bool, error) {
	if !personalZaloUIDPattern.MatchString(id) || (groupID != "" && !personalZaloUIDPattern.MatchString(groupID)) {
		return false, nil
	}
	params := url.Values{"id": {id}, "limit": {"1"}}
	if groupID != "" {
		params.Set("group_id", groupID)
	}
	page, err := loadPersonalZaloContacts(ctx, channel, params)
	return len(page.Contacts) == 1 && page.Contacts[0].ID == id, err
}

func writePersonalZaloContactsError(c *gin.Context, channelID string, err error) {
	var status *personalZaloGatewayStatusError
	if errors.Is(err, errPersonalZaloGatewayDisconnected) || (errors.As(err, &status) && status.code == http.StatusConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_account_not_connected"})
		return
	}
	log.Printf("[personal-zalo] contacts unavailable for channel %s: %v", channelID, personalZaloGatewayErrorCause(err))
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_contacts_unavailable"})
}

// personalZaloGatewayErrorCause makes a gateway error safe to log: the error
// itself quotes the request, and the query can hold a person's name or Zalo ID.
func personalZaloGatewayErrorCause(err error) error {
	var status *personalZaloGatewayStatusError
	if errors.As(err, &status) {
		return fmt.Errorf("gateway status %d", status.code)
	}
	var request *url.Error
	if errors.As(err, &request) {
		return request.Err
	}
	return err
}
