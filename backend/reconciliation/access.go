package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
	"gorm.io/gorm"
)

const (
	ModeOA        = "zalo_oa"
	ModeChatbot   = "personal_zalo"
	ModeInternbot = "internbot"
)

var (
	ErrAccessDenied         = errors.New("reconciliation access denied")
	ErrCustomerCodeRequired = errors.New("reconciliation customer code required")
	personalIDPattern       = regexp.MustCompile(`^[0-9]{1,64}$`)
)

// Target identifies the conversation and requester from an authenticated inbound event.
type Target struct {
	TenantID          string
	ChannelID         string
	AccountExternalID string
	SenderID          string
	GroupID           string
	Mode              string
	RequestedCode     string // Optional code from the authenticated current message.
	// SupervisorDraft marks a scheduled send through an Internbot channel:
	// the file goes to the supervisor group as a draft, never to the
	// customer, so the customer's chat need not accept bot replies.
	SupervisorDraft bool `json:",omitempty"`
}

type Access struct {
	Channel      models.Channel
	CustomerID   string
	CRMGroupID   string
	CustomerCode string
}

// Authorize resolves current CRM identities and permissions. Call again before
// handing the document to Zalo because a lookup can outlive a permission change.
func Authorize(ctx context.Context, database *gorm.DB, target Target) (Access, error) {
	if database == nil || target.TenantID == "" || target.ChannelID == "" || target.AccountExternalID == "" ||
		target.SenderID == "" || target.SenderID == target.AccountExternalID ||
		(target.GroupID != "" && (target.GroupID == target.SenderID || target.GroupID == target.AccountExternalID)) {
		return Access{}, ErrAccessDenied
	}
	channelType := "personal_zalo_import"
	switch target.Mode {
	case ModeOA:
		channelType = "zalo_oa"
	case ModeChatbot, ModeInternbot:
		if !personalIDPattern.MatchString(target.AccountExternalID) || !personalIDPattern.MatchString(target.SenderID) ||
			(target.GroupID != "" && !personalIDPattern.MatchString(target.GroupID)) {
			return Access{}, ErrAccessDenied
		}
	default:
		return Access{}, ErrAccessDenied
	}

	tx := database.WithContext(ctx)
	var channel models.Channel
	if err := tx.Where("id = ? AND tenant_id = ? AND external_id = ? AND channel_type = ? AND is_active = ?",
		target.ChannelID, target.TenantID, target.AccountExternalID, channelType, true).Take(&channel).Error; err != nil {
		return Access{}, accessReadError("channel", err)
	}
	if channel.ID != target.ChannelID || channel.TenantID != target.TenantID || channel.ExternalID != target.AccountExternalID ||
		channel.ChannelType != channelType || !channel.IsActive || !channelAllowsReconciliation(channel, target) {
		return Access{}, ErrAccessDenied
	}
	if err := checkReconciliationBotEnabled(tx, target.TenantID); err != nil {
		return Access{}, err
	}
	if target.Mode == ModeChatbot {
		if err := checkChatbotApproval(tx, target); err != nil {
			return Access{}, err
		}
	}

	customer, err := resolveReconciliationCustomer(tx, target)
	if err != nil {
		return Access{}, err
	}
	var group models.CRMGroup
	if target.GroupID != "" {
		group, err = resolveReconciliationGroup(tx, target, customer.ID)
		if err != nil {
			return Access{}, err
		}
	} else if !customer.NeedsManagement {
		managed, err := db.ManagedViaGroupCustomerIDs(tx, target.TenantID, []string{customer.ID})
		if err != nil {
			return Access{}, accessReadError("customer management label", err)
		}
		if !managed[customer.ID] {
			return Access{}, ErrAccessDenied
		}
	}
	customerQuery := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id = ?", target.TenantID, customer.ID)
	codes, err := readCurrentCodes(customerQuery, customer.CustomerCode)
	if err != nil {
		return Access{}, err
	}
	if group.ID != "" {
		groupQuery := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", target.TenantID, group.ID)
		groupCodes, err := readCurrentCodes(groupQuery, group.CustomerCode)
		if err != nil {
			return Access{}, err
		}
		for code := range codes {
			if _, assigned := groupCodes[code]; !assigned {
				delete(codes, code)
			}
		}
	}
	code, err := selectReconciliationCode(codes, target.RequestedCode)
	if err != nil && !errors.Is(err, ErrCustomerCodeRequired) {
		return Access{}, err
	}
	// An ambiguous selector identifies the authorized CRM scope and allows
	// the agent to ask the customer which code they want. It exposes no code.
	return Access{Channel: channel, CustomerID: customer.ID, CRMGroupID: group.ID, CustomerCode: code}, err
}

func checkReconciliationBotEnabled(tx *gorm.DB, tenantID string) error {
	var setting models.AppSetting
	err := tx.Where("tenant_id = ? AND setting_key = ?", tenantID, "chatbot_active").Take(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // Existing Zalo bot settings default to enabled when absent.
	}
	if err != nil {
		return accessReadError("tenant bot setting", err)
	}
	if setting.TenantID != tenantID || setting.SettingKey != "chatbot_active" || setting.ValuePlain != "true" {
		return ErrAccessDenied
	}
	return nil
}

func channelAllowsReconciliation(channel models.Channel, target Target) bool {
	if target.Mode == ModeOA {
		return channel.AutoReplyEnabled
	}
	var metadata struct {
		Mode                string `json:"chatbot_mode"`
		SyncScope           string `json:"sync_scope"`
		GroupReply          bool   `json:"personal_zalo_group_reply_enabled"`
		InternbotEnabled    bool   `json:"internbot_enabled"`
		InternbotVersion    string `json:"internbot_config_version"`
		SupervisorAccountID string `json:"internbot_supervisor_account_id"`
		SupervisorGroupID   string `json:"supervisor_group_id"`
	}
	if channel.Metadata != "" && json.Unmarshal([]byte(channel.Metadata), &metadata) != nil {
		return false
	}
	if target.Mode == ModeInternbot && target.SupervisorDraft {
		return internbotDraftReady(channel)
	}
	if target.Mode == ModeInternbot {
		// The reconciliation skill delivers to the source thread. Internbot
		// group turns use supervisor-only replies, so that delivery is denied.
		return target.GroupID == "" && !channel.PersonalZaloAutoReplyEnabled &&
			metadata.Mode == "internbot" && metadata.InternbotEnabled && metadata.InternbotVersion != "" &&
			metadata.SupervisorAccountID == target.AccountExternalID &&
			personalIDPattern.MatchString(metadata.SupervisorGroupID) && metadata.SupervisorGroupID != target.AccountExternalID
	}
	if !channel.PersonalZaloAutoReplyEnabled || (metadata.Mode != "" && metadata.Mode != "chatbot") {
		return false
	}
	if target.GroupID != "" {
		return metadata.GroupReply && metadata.SyncScope != "direct"
	}
	return metadata.SyncScope != "group"
}

// internbotSupervisorGroup is the supervisor group of a channel running
// Internbot, or "" when the channel does not run it or is not set up.
func internbotSupervisorGroup(channel models.Channel) string {
	var metadata struct {
		Mode              string `json:"chatbot_mode"`
		InternbotEnabled  bool   `json:"internbot_enabled"`
		InternbotVersion  string `json:"internbot_config_version"`
		SupervisorGroupID string `json:"supervisor_group_id"`
	}
	if channel.Metadata == "" || json.Unmarshal([]byte(channel.Metadata), &metadata) != nil ||
		metadata.Mode != "internbot" || !metadata.InternbotEnabled || metadata.InternbotVersion == "" ||
		!personalIDPattern.MatchString(metadata.SupervisorGroupID) || metadata.SupervisorGroupID == channel.ExternalID {
		return ""
	}
	return metadata.SupervisorGroupID
}

func internbotDraftReady(channel models.Channel) bool { return internbotSupervisorGroup(channel) != "" }

func checkChatbotApproval(tx *gorm.DB, target Target) error {
	threadType, threadID := "user", target.SenderID
	if target.GroupID != "" {
		threadType, threadID = "group", target.GroupID
	}
	var row models.PersonalZaloThreadApproval
	err := tx.Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ? AND status = ? AND present = ?",
		target.ChannelID, target.AccountExternalID, threadType, threadID, "approved", true).Take(&row).Error
	if err != nil {
		return accessReadError("thread approval", err)
	}
	if row.ChannelID != target.ChannelID || row.AccountExternalID != target.AccountExternalID || row.ThreadType != threadType ||
		row.ThreadID != threadID || row.Status != "approved" || !row.Present {
		return ErrAccessDenied
	}
	return nil
}

func resolveReconciliationCustomer(tx *gorm.DB, target Target) (models.ZaloCustomer, error) {
	query := tx.Where("tenant_id = ? AND status = ?", target.TenantID, "approved")
	var linkedCustomerID string
	if target.Mode == ModeOA {
		query = query.Where("zalo_user_id = ?", target.SenderID)
	} else {
		var link models.PersonalZaloIdentityLink
		err := tx.Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND sender_id = ? AND kind = ? AND verified_at IS NOT NULL",
			target.TenantID, target.ChannelID, target.AccountExternalID, target.SenderID, "customer").Take(&link).Error
		if err != nil {
			return models.ZaloCustomer{}, accessReadError("verified customer link", err)
		}
		if link.TenantID != target.TenantID || link.ChannelID != target.ChannelID || link.AccountExternalID != target.AccountExternalID ||
			link.SenderID == nil || *link.SenderID != target.SenderID || link.Kind != "customer" || link.VerifiedAt == nil || link.TargetID == "" {
			return models.ZaloCustomer{}, ErrAccessDenied
		}
		linkedCustomerID = link.TargetID
		query = query.Where("id = ?", linkedCustomerID)
	}
	var rows []models.ZaloCustomer
	if err := query.Limit(2).Find(&rows).Error; err != nil {
		return models.ZaloCustomer{}, accessReadError("approved customer", err)
	}
	if len(rows) != 1 || rows[0].ID == "" || rows[0].TenantID != target.TenantID || rows[0].Status != "approved" ||
		(target.Mode == ModeOA && rows[0].ZaloUserID != target.SenderID) ||
		(linkedCustomerID != "" && rows[0].ID != linkedCustomerID) {
		return models.ZaloCustomer{}, ErrAccessDenied
	}
	return rows[0], nil
}

func resolveReconciliationGroup(tx *gorm.DB, target Target, customerID string) (models.CRMGroup, error) {
	var groups []models.CRMGroup
	// Resolve the native group across the tenant so conflicting channel
	// bindings fail even if just one row matches the requested channel.
	if err := tx.Where("tenant_id = ? AND zalo_group_id = ?", target.TenantID, target.GroupID).
		Limit(2).Find(&groups).Error; err != nil {
		return models.CRMGroup{}, accessReadError("CRM group", err)
	}
	if len(groups) != 1 || groups[0].ID == "" || groups[0].TenantID != target.TenantID || groups[0].ChannelID != target.ChannelID ||
		groups[0].ZaloGroupID != target.GroupID || groups[0].ArchivedAt.Valid || !groups[0].NeedsManagementExplicit {
		return models.CRMGroup{}, ErrAccessDenied
	}
	var membership models.CRMGroupCustomer
	err := tx.Where("group_id = ? AND zalo_customer_id = ?", groups[0].ID, customerID).Take(&membership).Error
	if err == nil && membership.GroupID == groups[0].ID && membership.ZaloCustomerID == customerID {
		return groups[0], nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		if err == nil {
			return models.CRMGroup{}, ErrAccessDenied
		}
		return models.CRMGroup{}, accessReadError("CRM group membership", err)
	}
	// The signed group message supplies current membership evidence. This exact
	// CRM roster binding covers recipients recorded through Zalo roster imports.
	var member models.CRMGroupZaloMember
	err = tx.Where("group_id = ? AND zalo_group_id = ? AND channel_id = ? AND account_external_id = ? AND sender_id = ?",
		groups[0].ID, target.GroupID, target.ChannelID, target.AccountExternalID, target.SenderID).Take(&member).Error
	if err != nil {
		return models.CRMGroup{}, accessReadError("Zalo roster membership", err)
	}
	if member.GroupID != groups[0].ID || member.ZaloGroupID != target.GroupID || member.ChannelID != target.ChannelID ||
		member.AccountExternalID != target.AccountExternalID || member.SenderID != target.SenderID {
		return models.CRMGroup{}, ErrAccessDenied
	}
	return groups[0], nil
}

func readCurrentCodes(query *gorm.DB, legacyCode string) (map[string]struct{}, error) {
	var raw []string
	if err := query.Pluck("customer_code", &raw).Error; err != nil {
		return nil, accessReadError("customer codes", err)
	}
	if len(raw) == 0 {
		raw = []string{legacyCode}
	}
	codes := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		code := offerdata.NormalizeCustomerCode(value)
		if customerCodePattern.MatchString(code) {
			codes[code] = struct{}{}
		}
	}
	return codes, nil
}

func selectReconciliationCode(codes map[string]struct{}, requested string) (string, error) {
	requested = strings.ToUpper(requested)
	if requested != "" && !customerCodePattern.MatchString(requested) {
		return "", ErrAccessDenied
	}
	var selected string
	for code := range codes {
		if requested == "" || code == requested || (len(requested) == 4 && strings.HasPrefix(code, requested)) {
			if selected != "" {
				return "", ErrCustomerCodeRequired
			}
			selected = code
		}
	}
	if selected == "" {
		return "", ErrAccessDenied
	}
	return selected, nil
}

func accessReadError(source string, err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrAccessDenied
	}
	return fmt.Errorf("read reconciliation %s: %w", source, err)
}
