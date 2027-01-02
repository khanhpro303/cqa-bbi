package handlers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type personalZaloOrderDraftSender struct {
	cfg      *config.Config
	database *gorm.DB
}

// NewPersonalZaloOrderDraftSender routes Cloudify receipts through personal
// Zalo in either Chatbot or Internbot mode.
func NewPersonalZaloOrderDraftSender(cfg *config.Config) cloudifyorders.InternbotDraftSender {
	if strings.TrimSpace(cfg.PersonalZaloGatewayBaseURL) == "" {
		return nil
	}
	return &personalZaloOrderDraftSender{cfg: cfg, database: db.DB}
}

func (s *personalZaloOrderDraftSender) Recipients(ctx context.Context, tenantID, customerCode string, detectedAt time.Time) ([]cloudifyorders.InternbotDraftRecipient, error) {
	if s == nil || s.cfg == nil || s.database == nil {
		return nil, errors.New("personal Zalo order drafts are not configured")
	}
	code := strings.TrimSpace(customerCode)
	if code == "" {
		return nil, nil
	}
	groups, err := personalZaloCustomerGroups(s.database.WithContext(ctx), tenantID, code)
	if err != nil || len(groups) == 0 {
		return nil, err
	}
	sourceGroups := personalZaloCustomerGroupIDs(groups)
	groupIDs := make([]string, 0, len(groups))
	for _, group := range groups {
		groupIDs = append(groupIDs, group.ID)
	}
	owned, err := cloudifyorders.GroupsWithOwners(ctx, s.database, tenantID, groupIDs)
	if err != nil {
		return nil, err
	}
	var channels []models.Channel
	if err := s.database.WithContext(ctx).
		Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "personal_zalo_import", true).
		Order("id").Find(&channels).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	recipients := make([]cloudifyorders.InternbotDraftRecipient, 0, len(channels))
	var drafts []cloudifyorders.InternbotDraftRecipient
	for _, channel := range channels {
		mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
		if err != nil || !personalZaloUIDPattern.MatchString(channel.ExternalID) {
			continue
		}
		if mode.Mode == personalZaloChatbotMode && channel.PersonalZaloAutoReplyEnabled {
			for _, group := range groups {
				if group.ChannelID != channel.ID || !personalZaloUIDPattern.MatchString(group.ZaloGroupID) || group.ZaloGroupID == channel.ExternalID {
					continue
				}
				allowed, err := personalZaloCustomerReceiptAllowed(ctx, channel, group.ZaloGroupID, detectedAt)
				if err != nil {
					return nil, err
				}
				if allowed {
					recipients = append(recipients, cloudifyorders.InternbotDraftRecipient{
						ChannelID: channel.ID, AccountExternalID: channel.ExternalID, GroupID: group.ZaloGroupID,
						CustomerDelivery: true,
						HidePrices:       crmowners.ChatHidesPrices(ctx, s.database, tenantID, channel.ID, group.ZaloGroupID),
					})
				}
			}
			continue
		}
		if !eligiblePersonalZaloOrderDraftChannel(channel, mode, detectedAt) {
			continue
		}
		roster, err := loadPersonalZaloInternbotRoster(s.database.WithContext(ctx), channel)
		if err != nil {
			return nil, err
		}
		if !roster.fresh(now) || roster.AccountExternalID != channel.ExternalID ||
			!roster.contains(mode.SupervisorGroupID) || !personalZaloRosterContainsAny(roster, sourceGroups) {
			continue
		}
		servesCustomer, err := personalZaloGroupServesAnyCustomer(s.database.WithContext(ctx), channel, mode.SupervisorGroupID)
		if err != nil {
			return nil, err
		}
		if servesCustomer {
			continue
		}
		// The supervisors forward the draft into the customer's group: keep
		// it priceless when a group this account serves has an owner.
		hide := false
		for _, group := range groups {
			hide = hide || (group.ChannelID == channel.ID && owned[group.ID])
		}
		drafts = append(drafts, cloudifyorders.InternbotDraftRecipient{
			ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			GroupID: mode.SupervisorGroupID, ConfigVersion: mode.Version, HidePrices: hide,
		})
	}
	return append(recipients, drafts...), nil
}

func (s *personalZaloOrderDraftSender) SendPage(ctx context.Context, tenantID, customerCode string, detectedAt time.Time,
	to cloudifyorders.InternbotDraftRecipient, deliveryID, filename string, png []byte, caption string) error {
	if len(png) == 0 || len(png) > 2<<20 {
		return errors.New("personal Zalo order draft image exceeds the gateway limit")
	}
	account, channel, err := s.checkOrderTarget(ctx, tenantID, customerCode, detectedAt, to, deliveryID)
	if err != nil {
		return err
	}
	payload := struct {
		TenantID          string `json:"tenantId"`
		ChannelID         string `json:"channelId"`
		AccountExternalID string `json:"accountExternalId"`
		GroupID           string `json:"groupId"`
		DeliveryID        string `json:"deliveryId"`
		Filename          string `json:"filename"`
		ImageBase64       string `json:"imageBase64"`
		Caption           string `json:"caption"`
	}{
		TenantID: tenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		GroupID: to.GroupID, DeliveryID: deliveryID, Filename: filename,
		ImageBase64: base64.StdEncoding.EncodeToString(png), Caption: caption,
	}
	path := "/api/v1/accounts/" + url.PathEscape(account) + "/orders/receipt"
	rememberPersonalZaloSaid(ctx, channel, personalZaloThreadGroup, to.GroupID, caption)
	return postPersonalZaloOrderDraft(ctx, s.cfg.PersonalZaloGatewayBaseURL, path, payload)
}

// SendNotice posts a text notice using the same destination checks as receipts.
func (s *personalZaloOrderDraftSender) SendNotice(ctx context.Context, tenantID, customerCode string, detectedAt time.Time,
	to cloudifyorders.InternbotDraftRecipient, deliveryID, text string) error {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > personalZaloNoticeMaxChars {
		return errors.New("personal Zalo notice is empty or too long")
	}
	account, channel, err := s.checkOrderTarget(ctx, tenantID, customerCode, detectedAt, to, deliveryID)
	if err != nil {
		return err
	}
	payload := struct {
		TenantID          string `json:"tenantId"`
		ChannelID         string `json:"channelId"`
		AccountExternalID string `json:"accountExternalId"`
		GroupID           string `json:"groupId"`
		DeliveryID        string `json:"deliveryId"`
		Text              string `json:"text"`
	}{
		TenantID: tenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		GroupID: to.GroupID, DeliveryID: deliveryID, Text: text,
	}
	path := "/api/v1/accounts/" + url.PathEscape(account) + "/orders/notice"
	rememberPersonalZaloSaid(ctx, channel, personalZaloThreadGroup, to.GroupID, text)
	return postPersonalZaloOrderDraft(ctx, s.cfg.PersonalZaloGatewayBaseURL, path, payload)
}

// personalZaloNoticeMaxChars matches the gateway's limit for order notices.
const personalZaloNoticeMaxChars = 4000

var _ cloudifyorders.PersonalNoticeSender = (*personalZaloOrderDraftSender)(nil)

// checkOrderTarget rechecks the channel, the customer's group and the
// connected gateway account right before a send, and returns the gateway
// account id.
func (s *personalZaloOrderDraftSender) checkOrderTarget(ctx context.Context, tenantID, customerCode string, detectedAt time.Time,
	to cloudifyorders.InternbotDraftRecipient, deliveryID string) (string, models.Channel, error) {
	var channel models.Channel
	if s == nil || s.cfg == nil || s.database == nil || strings.TrimSpace(s.cfg.PersonalZaloGatewayBaseURL) == "" {
		return "", channel, errors.New("personal Zalo order drafts are not configured")
	}
	decodedDeliveryID, err := hex.DecodeString(deliveryID)
	if len(deliveryID) != 64 || len(decodedDeliveryID) != 32 || err != nil {
		return "", channel, errors.New("invalid personal Zalo order draft delivery id")
	}
	err = s.database.WithContext(ctx).
		Where("tenant_id = ? AND id = ? AND channel_type = ?", tenantID, to.ChannelID, "personal_zalo_import").
		Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
	}
	if err != nil {
		return "", channel, err
	}
	if channel.ExternalID != to.AccountExternalID {
		return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
	}
	groups, err := personalZaloCustomerGroups(s.database.WithContext(ctx), tenantID, strings.TrimSpace(customerCode))
	if err != nil {
		return "", channel, err
	}
	if to.CustomerDelivery {
		linked := false
		for _, group := range groups {
			linked = linked || (group.ChannelID == channel.ID && group.ZaloGroupID == to.GroupID)
		}
		if !linked {
			return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
		}
		allowed, err := personalZaloCustomerReceiptAllowed(ctx, channel, to.GroupID, detectedAt)
		if err != nil {
			return "", channel, err
		}
		if !allowed {
			return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
		}
	} else if err := s.checkSupervisorReceiptTarget(ctx, channel, to, personalZaloCustomerGroupIDs(groups), detectedAt); err != nil {
		return "", channel, err
	}
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, s.cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return "", channel, err
	}
	account := findPersonalZaloGatewayAccount(accounts, tenantID, channel.ID)
	if account == nil || account.ID == "" || account.AccountExternalID != channel.ExternalID {
		return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
	}
	if account.Status != "connected" {
		return "", channel, errPersonalZaloGatewayDisconnected
	}
	if account.ZaloUID != channel.ExternalID {
		return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
	}
	// A previously priced payload may have been prepared before a CRM owner
	// was added. Drop it rather than sending prices to the protected group.
	if to.CustomerDelivery && !to.HidePrices && crmowners.ChatHidesPrices(ctx, s.database, tenantID, channel.ID, to.GroupID) {
		return "", channel, cloudifyorders.ErrInternbotDraftTargetChanged
	}
	return account.ID, channel, nil
}

func personalZaloCustomerReceiptAllowed(ctx context.Context, channel models.Channel, groupID string, detectedAt time.Time) (bool, error) {
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil || mode.Mode != personalZaloChatbotMode {
		return false, err
	}
	req := personalZaloChatbotRequest{
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: groupID, SentAt: detectedAt,
	}
	_, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil || !enabled {
		return false, err
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, channel.TenantID, agentswitch.SettingKey)
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return false, err
	}
	return personalZaloThreadApproved(ctx, req)
}

func (s *personalZaloOrderDraftSender) checkSupervisorReceiptTarget(ctx context.Context, channel models.Channel, to cloudifyorders.InternbotDraftRecipient, sourceGroups map[string]bool, detectedAt time.Time) error {
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil || !eligiblePersonalZaloOrderDraftChannel(channel, mode, detectedAt) ||
		mode.SupervisorGroupID != to.GroupID || mode.Version != to.ConfigVersion || len(sourceGroups) == 0 {
		return cloudifyorders.ErrInternbotDraftTargetChanged
	}
	database := s.database.WithContext(ctx)
	roster, err := loadPersonalZaloInternbotRoster(database, channel)
	if err != nil {
		return err
	}
	servesCustomer, err := personalZaloGroupServesAnyCustomer(database, channel, mode.SupervisorGroupID)
	if err != nil {
		return err
	}
	if servesCustomer {
		return cloudifyorders.ErrInternbotDraftTargetChanged
	}
	if !roster.fresh(time.Now()) {
		return errors.New("personal Zalo roster is stale")
	}
	if roster.AccountExternalID != channel.ExternalID || !roster.contains(mode.SupervisorGroupID) || !personalZaloRosterContainsAny(roster, sourceGroups) {
		return cloudifyorders.ErrInternbotDraftTargetChanged
	}
	return nil
}

func eligiblePersonalZaloOrderDraftChannel(channel models.Channel, mode personalZaloInternbotConfig, detectedAt time.Time) bool {
	return channel.IsActive && !channel.PersonalZaloAutoReplyEnabled &&
		mode.Mode == personalZaloInternbotMode && mode.Enabled && mode.Version != "" && !mode.ActivatedAt.IsZero() &&
		!detectedAt.Before(mode.ActivatedAt) && personalZaloUIDPattern.MatchString(channel.ExternalID) &&
		mode.SupervisorAccountID == channel.ExternalID && personalZaloUIDPattern.MatchString(mode.SupervisorGroupID) &&
		mode.SupervisorGroupID != channel.ExternalID
}

func personalZaloCustomerGroups(database *gorm.DB, tenantID, customerCode string) ([]models.CRMGroup, error) {
	if strings.TrimSpace(customerCode) == "" {
		return nil, nil
	}
	var groups []models.CRMGroup
	err := cloudifyorders.OrderCustomerGroups(database, tenantID, customerCode).
		Select("id", "zalo_group_id", "channel_id").
		Find(&groups).Error
	return groups, err
}

func personalZaloCustomerGroupIDs(groups []models.CRMGroup) map[string]bool {
	result := make(map[string]bool, len(groups))
	for _, group := range groups {
		result[strings.TrimSpace(group.ZaloGroupID)] = true
	}
	return result
}

// personalZaloGroupServesAnyCustomer tells whether the group that the channel's
// account knows as zaloGroupID is a customer's. Another account can be in
// charge of it in CRM, under its own number for the group.
func personalZaloGroupServesAnyCustomer(database *gorm.DB, channel models.Channel, zaloGroupID string) (bool, error) {
	roster, err := loadPersonalZaloInternbotRoster(database, channel)
	if err != nil {
		return false, err
	}
	group, _ := roster.find(zaloGroupID)
	tenantID := channel.TenantID
	var count int64
	subquery := database.Model(&models.CRMGroupCustomerCode{}).Select("group_id").
		Where("tenant_id = ? AND TRIM(customer_code) <> ''", tenantID)
	err = crmGroupOfPersonalZaloGroup(database, tenantID, zaloGroupID, group.GlobalID).
		Where("TRIM(customer_code) <> '' OR id IN (?)", subquery).
		Count(&count).Error
	return count > 0, err
}

func personalZaloRosterContainsAny(roster personalZaloInternbotGroupSnapshot, groupIDs map[string]bool) bool {
	for _, group := range roster.Groups {
		if groupIDs[group.ID] {
			return true
		}
	}
	return false
}

var _ cloudifyorders.InternbotDraftSender = (*personalZaloOrderDraftSender)(nil)

func postPersonalZaloOrderDraft(ctx context.Context, baseURL, path string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	adminSecret := strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET"))
	if len(adminSecret) < 32 {
		return errors.New("personal Zalo gateway admin authentication is not configured")
	}
	req.Header.Set("Authorization", "Bearer "+adminSecret)
	req.Header.Set("Content-Type", "application/json")
	client := *httpClientWithTimeout
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return &cloudifyorders.PersonalNoticeDeliveryUncertain{Err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return &cloudifyorders.PersonalNoticeDeliveryUncertain{Err: err}
	}
	var response struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &response)
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnprocessableEntity:
		return cloudifyorders.ErrInternbotDraftDeliveryUnknown
	case http.StatusConflict:
		if response.Error == "delivery_id_conflict" {
			return cloudifyorders.ErrInternbotDraftDeliveryUnknown
		}
		return cloudifyorders.ErrInternbotDraftTargetChanged
	case http.StatusNotFound:
		if response.Error == "account_not_found" {
			return cloudifyorders.ErrInternbotDraftTargetChanged
		}
	}
	statusErr := fmt.Errorf("personal Zalo order draft gateway returned HTTP %d", resp.StatusCode)
	switch response.Error {
	case "order_notice_transport_unavailable", "order_draft_transport_unavailable", "account_not_connected",
		"group_roster_unavailable", "supervisor_roster_unavailable":
		if resp.StatusCode == http.StatusServiceUnavailable {
			return statusErr
		}
	}
	if (resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices) ||
		resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= http.StatusInternalServerError {
		return &cloudifyorders.PersonalNoticeDeliveryUncertain{Err: statusErr}
	}
	return statusErr
}
