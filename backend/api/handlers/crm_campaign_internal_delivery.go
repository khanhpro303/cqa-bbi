package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var errCampaignInternalRosterUnavailable = errors.New("personal Zalo group roster unavailable")

const campaignInternalGroupIDMax = 80

const campaignInternalCustomerLinks = `(
    COALESCE(TRIM(customer_code), '') <> ''
    OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)
    OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)
)`

type campaignInternalDeliveryGroupOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type campaignInternalDeliveryChannelOption struct {
	ID          string                                `json:"id"`
	Name        string                                `json:"name"`
	ChannelType string                                `json:"channelType"`
	Groups      []campaignInternalDeliveryGroupOption `json:"groups"`
}

// GetCampaignInternalDeliveryOptions exposes only Zalo frontiers that are
// currently dedicated to a staff assistant. Group IDs are the provider's raw
// thread IDs because the CRM campaign must keep working without fabricating a
// customer-linked CRM group.
func GetCampaignInternalDeliveryOptions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var channels []models.Channel
	if err := db.DB.WithContext(c.Request.Context()).
		Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", tenantID, true, agents.ChatChannelTypes).
		Order("name, id").Find(&channels).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_internal_options_unavailable"})
		return
	}

	options := make([]campaignInternalDeliveryChannelOption, 0, len(channels))
	rosterUnavailable := false
	for _, channel := range channels {
		// Personal account roster names are available to owners and admins.
		if channel.ChannelType == "personal_zalo_import" && !canManagePersonalZaloBotMode(c) {
			continue
		}
		eligible, err := campaignInternalAssistantChannel(c.Request.Context(), channel)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_internal_options_unavailable"})
			return
		}
		if !eligible {
			continue
		}
		groups, err := campaignInternalDeliveryGroups(c.Request.Context(), channel)
		if errors.Is(err, errCampaignInternalRosterUnavailable) {
			rosterUnavailable = true
			continue
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_internal_options_unavailable"})
			return
		}
		if len(groups) == 0 {
			continue
		}
		options = append(options, campaignInternalDeliveryChannelOption{
			ID: channel.ID, Name: channel.Name, ChannelType: channel.ChannelType, Groups: groups,
		})
	}
	if len(options) == 0 && rosterUnavailable {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "follow_up_internal_options_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"channels": options})
}

func campaignInternalAssistantChannel(ctx context.Context, channel models.Channel) (bool, error) {
	if !channel.IsActive {
		return false, nil
	}
	switch channel.ChannelType {
	case "zalo_oa":
		if !channel.AutoReplyEnabled {
			return false, nil
		}
	case "personal_zalo_import":
		if !channel.PersonalZaloAutoReplyEnabled || !personalZaloUIDPattern.MatchString(channel.ExternalID) {
			return false, nil
		}
		bot, err := decodePersonalZaloInternbotConfig(channel.Metadata)
		if err != nil || bot.Mode != personalZaloChatbotMode {
			return false, err
		}
	default:
		return false, nil
	}
	enabled, err := agents.Enabled(ctx, channel.TenantID)
	if err != nil || !enabled {
		return false, err
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, channel.TenantID, "chatbot_active")
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return false, err
	}
	team, ok, err := agents.TeamForChannel(ctx, channel.TenantID, channel.ID)
	if err != nil || !ok {
		return false, err
	}
	_, staff := team.Pick(agents.AudienceStaff)
	_, customer := team.Pick(agents.AudienceCustomer)
	return staff && !customer, nil
}

// A raw Zalo thread may have several CRM aliases. Any customer link in the
// tenant disqualifies that thread, even when an alias was archived in CRM.
func campaignInternalCustomerGroups(ctx context.Context, tenantID string) *gorm.DB {
	return db.DB.WithContext(ctx).Unscoped().Model(&models.CRMGroup{}).
		Where("tenant_id = ? AND COALESCE(TRIM(zalo_group_id), '') <> ''", tenantID).
		Where(campaignInternalCustomerLinks)
}

func campaignInternalPersonalRoster(ctx context.Context, channel models.Channel) (personalZaloInternbotGroupSnapshot, error) {
	roster, err := loadPersonalZaloInternbotRoster(db.DB.WithContext(ctx), channel)
	if err != nil {
		return roster, err
	}
	if roster.fresh(time.Now()) && roster.AccountExternalID == channel.ExternalID {
		return roster, nil
	}
	snapshot, err := loadFreshPersonalZaloRoster(ctx, channel)
	if err != nil {
		return roster, fmt.Errorf("%w: %v", errCampaignInternalRosterUnavailable, err)
	}
	return internbotGroupsFromRoster(snapshot), nil
}

func campaignInternalDeliveryGroups(ctx context.Context, channel models.Channel) ([]campaignInternalDeliveryGroupOption, error) {
	var candidates []campaignInternalDeliveryGroupOption
	switch channel.ChannelType {
	case "zalo_oa":
		var groups []models.CRMGroup
		err := db.DB.WithContext(ctx).Select("zalo_group_id", "name").
			Where("tenant_id = ? AND channel_id = ? AND COALESCE(TRIM(zalo_group_id), '') <> ''", channel.TenantID, channel.ID).
			Where("NOT " + campaignInternalCustomerLinks).Order("name, id").Find(&groups).Error
		if err != nil {
			return nil, err
		}
		candidates = make([]campaignInternalDeliveryGroupOption, 0, len(groups))
		for _, group := range groups {
			candidates = append(candidates, campaignInternalDeliveryGroupOption{ID: group.ZaloGroupID, Name: group.Name})
		}
	case "personal_zalo_import":
		roster, err := campaignInternalPersonalRoster(ctx, channel)
		if err != nil {
			return nil, err
		}
		candidates = make([]campaignInternalDeliveryGroupOption, 0, len(roster.Groups))
		for _, group := range roster.Groups {
			if personalZaloUIDPattern.MatchString(group.ID) && group.ID != channel.ExternalID {
				candidates = append(candidates, campaignInternalDeliveryGroupOption{ID: group.ID, Name: group.Name})
			}
		}
	}

	var customerThreads []string
	if err := campaignInternalCustomerGroups(ctx, channel.TenantID).Distinct("zalo_group_id").Pluck("zalo_group_id", &customerThreads).Error; err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(customerThreads)+len(candidates))
	for _, thread := range customerThreads {
		seen[strings.ToLower(strings.TrimSpace(thread))] = true
	}
	available := make([]campaignInternalDeliveryGroupOption, 0, len(candidates))
	for _, candidate := range candidates {
		candidate.ID = strings.TrimSpace(candidate.ID)
		key := strings.ToLower(candidate.ID)
		if !validCampaignInternalGroupID(candidate.ID) || seen[key] {
			continue
		}
		seen[key] = true
		candidate.Name = strings.TrimSpace(candidate.Name)
		if candidate.Name == "" {
			candidate.Name = candidate.ID
		}
		available = append(available, candidate)
	}
	return available, nil
}

func validCampaignInternalGroupID(id string) bool {
	return id != "" && strings.TrimSpace(id) == id && !strings.ContainsRune(id, '\x00') && utf8.RuneCountInString(id) <= campaignInternalGroupIDMax
}

// ValidateCampaignInternalDeliveryTarget rechecks both the staff-only
// frontier and its internal group. Callers must use the channel row loaded for
// the campaign's tenant.
func ValidateCampaignInternalDeliveryTarget(ctx context.Context, channel models.Channel, groupID string) (bool, error) {
	if !validCampaignInternalGroupID(groupID) || channel.TenantID == "" {
		return false, nil
	}
	eligible, err := campaignInternalAssistantChannel(ctx, channel)
	if err != nil || !eligible {
		return false, err
	}
	var customerAliases int64
	if err := campaignInternalCustomerGroups(ctx, channel.TenantID).
		Where("TRIM(zalo_group_id) = ?", groupID).Limit(1).Count(&customerAliases).Error; err != nil || customerAliases > 0 {
		return false, err
	}

	switch channel.ChannelType {
	case "zalo_oa":
		var group models.CRMGroup
		err := db.DB.WithContext(ctx).Select("id").
			Where("tenant_id = ? AND channel_id = ? AND CAST(TRIM(zalo_group_id) AS BINARY) = CAST(? AS BINARY)", channel.TenantID, channel.ID, groupID).
			Where("NOT " + campaignInternalCustomerLinks).Take(&group).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return err == nil, err
	case "personal_zalo_import":
		if !personalZaloUIDPattern.MatchString(groupID) || groupID == channel.ExternalID {
			return false, nil
		}
		roster, err := campaignInternalPersonalRoster(ctx, channel)
		return err == nil && roster.contains(groupID), err
	default:
		return false, nil
	}
}

// NewCampaignInternalDeliverySender sends one already-reserved CRM follow-up
// to its exact staff group. Target validation is repeated immediately before
// transport so channel/team/group edits fail closed.
func NewCampaignInternalDeliverySender(cfg *config.Config) func(context.Context, models.Channel, string, string, string) (string, error) {
	return func(ctx context.Context, channel models.Channel, groupID, deliveryID, text string) (string, error) {
		text = strings.TrimSpace(text)
		if text == "" || utf8.RuneCountInString(text) > 1800 {
			return "", errors.New("internal delivery requires one plain text message of up to 1800 characters")
		}
		// Load current flags, team binding and credentials before any outbound work.
		var current models.Channel
		err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", channel.ID, channel.TenantID).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", cloudifyorders.ErrInternalDeliveryDestination
		}
		if err != nil {
			return "", err
		}
		eligible, err := ValidateCampaignInternalDeliveryTarget(ctx, current, groupID)
		if err != nil {
			return "", err
		}
		if !eligible {
			return "", cloudifyorders.ErrInternalDeliveryDestination
		}
		switch current.ChannelType {
		case "zalo_oa":
			return sendCampaignInternalOA(ctx, cfg, current, groupID, text)
		case "personal_zalo_import":
			return "", sendCampaignInternalPersonalZalo(ctx, cfg, current, groupID, deliveryID, text)
		default:
			return "", cloudifyorders.ErrInternalDeliveryDestination
		}
	}
}

func sendCampaignInternalOA(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, text string) (string, error) {
	if cfg == nil {
		return "", errors.New("Zalo OA delivery is not configured")
	}
	adapter, err := oaAdapterFor(cfg, channel)
	if err != nil {
		return "", err
	}
	return campaignInternalOAOutcome(adapter.SendTrackedGroupTextMessage(ctx, groupID, text))
}

func campaignInternalOAOutcome(messageID string, err error) (string, error) {
	if err == nil && messageID != "" {
		return messageID, nil
	}
	var rejection *channels.ZaloAPIError
	if errors.As(err, &rejection) {
		return "", err
	}
	if err == nil {
		err = errors.New("Zalo OA did not confirm the internal group message")
	}
	// A timed out or unverifiable provider response may have reached the group.
	return "", &cloudifyorders.PersonalNoticeDeliveryUncertain{Err: err}
}

func sendCampaignInternalPersonalZalo(ctx context.Context, cfg *config.Config, channel models.Channel, groupID, deliveryID, text string) error {
	if cfg == nil || strings.TrimSpace(cfg.PersonalZaloGatewayBaseURL) == "" {
		return errors.New("personal Zalo gateway is not configured")
	}
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return err
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ID == "" || account.Status != "connected" {
		return errPersonalZaloGatewayDisconnected
	}
	if account.AccountExternalID != channel.ExternalID || account.ZaloUID != channel.ExternalID {
		return cloudifyorders.ErrInternalDeliveryDestination
	}
	payload := struct {
		TenantID          string `json:"tenantId"`
		ChannelID         string `json:"channelId"`
		AccountExternalID string `json:"accountExternalId"`
		GroupID           string `json:"groupId"`
		DeliveryID        string `json:"deliveryId"`
		Text              string `json:"text"`
	}{TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, GroupID: groupID, DeliveryID: deliveryID, Text: text}
	path := "/api/v1/accounts/" + url.PathEscape(account.ID) + "/orders/notice"
	err = postPersonalZaloOrderDraft(ctx, cfg.PersonalZaloGatewayBaseURL, path, payload)
	if errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged) {
		return cloudifyorders.ErrInternalDeliveryDestination
	}
	return err
}
