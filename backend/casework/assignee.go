package casework

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type workAssignee struct {
	userID      string
	whitelistID string
	zaloID      string
	name        string
}

// AssigneeCandidate is a native Zalo mention that may name the person in charge.
// Candidates are tried in order; only a verified staff identity is assigned.
type AssigneeCandidate struct {
	ZaloID string
	Name   string
}

func (a workAssignee) empty() bool {
	return a.userID == "" && a.whitelistID == "" && a.zaloID == ""
}

func unassigned(work models.CustomerCase) bool {
	return work.AssigneeID == "" && work.AssigneeWhitelistID == "" && work.AssigneeZaloID == "" && work.AssigneeName == ""
}

// assigneeCandidates lists the explicit assignee first, then the other tagged
// people in message order, without repeats.
func assigneeCandidates(zaloID, name string, rest []AssigneeCandidate) []AssigneeCandidate {
	out := make([]AssigneeCandidate, 0, len(rest)+1)
	seen := make(map[string]bool, len(rest)+1)
	add := func(candidate AssigneeCandidate) {
		candidate.ZaloID = clip(strings.TrimSpace(candidate.ZaloID), 128)
		candidate.Name = clip(strings.TrimSpace(candidate.Name), 250)
		if candidate.ZaloID == "" || seen[candidate.ZaloID] || len(out) == maxAssigneeCandidates {
			return
		}
		seen[candidate.ZaloID] = true
		out = append(out, candidate)
	}
	add(AssigneeCandidate{ZaloID: zaloID, Name: name})
	for _, candidate := range rest {
		add(candidate)
	}
	return out
}

// maxAssigneeCandidates bounds the staff lookups made for one message.
const maxAssigneeCandidates = 12

// firstVerifiedAssignee returns the first candidate that resolves to staff of
// the receiving channel. An unverified tag (a customer, an unknown UID, or
// staff not linked to this personal Zalo account) is skipped, never assigned.
func firstVerifiedAssignee(tx *gorm.DB, item Input, candidates []AssigneeCandidate) (workAssignee, error) {
	for _, candidate := range candidates {
		item.AssigneeZaloID, item.AssigneeName = candidate.ZaloID, candidate.Name
		assignee, err := linkedAssignee(tx, item)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return workAssignee{}, nil
		}
		if err != nil {
			return workAssignee{}, err
		}
		if !assignee.empty() {
			return assignee, nil
		}
	}
	return workAssignee{}, nil
}

// VerifiedMentionStaff keeps the tagged people that resolve to staff of the
// receiving channel, in their original order, with the staff display name.
func VerifiedMentionStaff(ctx context.Context, tenantID, channelID, source string, candidates []AssigneeCandidate) ([]AssigneeCandidate, error) {
	candidates = assigneeCandidates("", "", candidates)
	if db.DB == nil || tenantID == "" || channelID == "" || len(candidates) == 0 {
		return nil, nil
	}
	var staff []AssigneeCandidate
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		staff = staff[:0]
		for _, candidate := range candidates {
			assignee, err := linkedAssignee(tx, Input{TenantID: tenantID, ChannelID: channelID, Source: source,
				AssigneeZaloID: candidate.ZaloID, AssigneeName: candidate.Name})
			if errors.Is(err, gorm.ErrRecordNotFound) {
				staff = staff[:0]
				return nil
			}
			if err != nil {
				return err
			}
			if assignee.empty() {
				continue
			}
			staff = append(staff, AssigneeCandidate{ZaloID: candidate.ZaloID, Name: candidate.Name})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return staff, nil
}

// assignIfUnassigned gives open work without a person in charge to the first
// verified tagged staff member of a later message. It reports the new name.
func assignIfUnassigned(tx *gorm.DB, work *models.CustomerCase, item Input, candidates []AssigneeCandidate) (string, error) {
	if !unassigned(*work) || len(candidates) == 0 {
		return "", nil
	}
	item.TenantID, item.ChannelID = work.TenantID, work.ChannelID
	assignee, err := firstVerifiedAssignee(tx, item, candidates)
	if err != nil || assignee.empty() {
		return "", err
	}
	if err := setAssignee(tx, work, assignee, item.Source, item.At); err != nil {
		return "", err
	}
	return work.AssigneeName, nil
}

// setAssignee fills the person in charge of work that still has none and
// notes it in the work history. A staff member who assigned someone
// meanwhile keeps their choice.
func setAssignee(tx *gorm.DB, work *models.CustomerCase, assignee workAssignee, source string, at time.Time) error {
	result := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
		Where("assignee_id = '' AND assignee_whitelist_id = '' AND assignee_zalo_id = '' AND assignee_name = ''").
		UpdateColumns(map[string]any{
			"assignee_id": assignee.userID, "assignee_whitelist_id": assignee.whitelistID,
			"assignee_zalo_id": assignee.zaloID, "assignee_name": assignee.name,
		})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	work.AssigneeID, work.AssigneeWhitelistID = assignee.userID, assignee.whitelistID
	work.AssigneeZaloID, work.AssigneeName = assignee.zaloID, assignee.name
	if at.IsZero() {
		at = time.Now()
	}
	name := assignee.name
	if name == "" {
		name = assignee.zaloID
	}
	// No turn ID: replays of the same turn find its followup event, not this one.
	return tx.Create(&models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "assign",
		Actor: "bot", ActorName: source, Text: "Người phụ trách: " + name + " (được tag trong tin nhắn)",
		Images: "[]", CreatedAt: at,
	}).Error
}

// VerifiedMentionAssignee resolves a native mention to staff in the receiving channel.
func VerifiedMentionAssignee(tx *gorm.DB, tenantID, channelID, zaloID, name string) (models.CustomerCase, error) {
	assignee, err := linkedAssignee(tx, Input{TenantID: tenantID, ChannelID: channelID, AssigneeZaloID: zaloID, AssigneeName: name})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.CustomerCase{}, nil
	}
	if err == nil && assignee.userID == "" && assignee.whitelistID == "" {
		return models.CustomerCase{}, nil
	}
	return models.CustomerCase{
		AssigneeID: assignee.userID, AssigneeWhitelistID: assignee.whitelistID,
		AssigneeZaloID: assignee.zaloID, AssigneeName: assignee.name,
	}, err
}

func linkedAssignee(tx *gorm.DB, item Input) (workAssignee, error) {
	if item.AssigneeZaloID == "" {
		return workAssignee{}, nil
	}
	var channel models.Channel
	if err := tx.Select("id", "tenant_id", "external_id", "channel_type", "metadata").Clauses(clause.Locking{Strength: "SHARE"}).
		Where("tenant_id = ? AND id = ?", item.TenantID, item.ChannelID).Take(&channel).Error; err != nil {
		return workAssignee{}, err
	}

	assignee := workAssignee{zaloID: item.AssigneeZaloID, name: item.AssigneeName}
	whitelist, err := findMentionedWhitelist(tx, channel, item)
	if err != nil {
		return workAssignee{}, err
	}
	assignee.whitelistID = whitelist.ID

	configuredUserID := configuredAssigneeUserID(channel.Metadata, item)
	userID := configuredUserID
	fromWhitelistMap := false
	if userID == "" && whitelist.UserID != "" {
		userID = whitelist.UserID
		fromWhitelistMap = true
	}
	if userID != "" {
		var user models.User
		err := tx.Model(&models.User{}).Select("users.id", "users.name", "users.email").
			Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", item.TenantID).
			Where("users.id = ?", userID).Take(&user).Error
		if err == nil {
			assignee.userID = user.ID
			if fromWhitelistMap && strings.TrimSpace(whitelist.Name) != "" {
				assignee.name = strings.TrimSpace(whitelist.Name)
			} else {
				assignee.name = strings.TrimSpace(user.Name)
				if assignee.name == "" {
					assignee.name = user.Email
				}
			}
			return assignee, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return workAssignee{}, err
		}
	}

	// OA resolves active whitelist mentions at ingestion. For Personal Zalo,
	// verify the AI-selected native UID here before persisting a Zalo-only assignee.
	if item.Source == "zalo_oa" || (channel.ChannelType == "zalo_oa" && whitelist.ID != "") {
		return assignee, nil
	}
	if channel.ChannelType != "personal_zalo_import" || whitelist.ID == "" {
		return workAssignee{}, nil
	}
	return assignee, nil
}

func configuredAssigneeUserID(metadata string, item Input) string {
	var config struct {
		Assignees []struct {
			ZaloUserID string `json:"zalo_user_id"`
			UserID     string `json:"user_id"`
		} `json:"internal_work_assignees"`
		Owners []struct {
			ZaloUserID string `json:"account_external_id"`
			UserID     string `json:"user_id"`
		} `json:"account_owners"`
	}
	if err := json.Unmarshal([]byte(metadata), &config); err != nil {
		return ""
	}
	for _, mapping := range config.Assignees {
		if mapping.ZaloUserID == item.AssigneeZaloID && mapping.UserID != "" {
			return mapping.UserID
		}
	}
	if item.Source != "zalo_oa" {
		for _, mapping := range config.Owners {
			if mapping.ZaloUserID == item.AssigneeZaloID {
				return mapping.UserID
			}
		}
	}
	return ""
}

func findMentionedWhitelist(tx *gorm.DB, channel models.Channel, item Input) (models.ZaloWhitelist, error) {
	if !hasModelTable(tx, &models.ZaloWhitelist{}) {
		return models.ZaloWhitelist{}, nil
	}
	var staff models.ZaloWhitelist
	if item.Source == "zalo_oa" || channel.ChannelType == "zalo_oa" {
		err := tx.Select("id", "user_id", "name").
			Where("tenant_id = ? AND status = ? AND zalo_user_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL)",
				channel.TenantID, "active", item.AssigneeZaloID, channel.ID).
			Order(clause.Expr{SQL: "CASE WHEN channel_id = ? THEN 0 ELSE 1 END, updated_at DESC, id ASC", Vars: []any{channel.ID}}).
			Take(&staff).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.ZaloWhitelist{}, nil
		}
		return staff, err
	}
	if channel.ChannelType != "personal_zalo_import" {
		return models.ZaloWhitelist{}, nil
	}
	if !hasModelTable(tx, &models.PersonalZaloIdentityLink{}) {
		err := tx.Select("id", "user_id", "name").
			Where("tenant_id = ? AND channel_id = ? AND status = ? AND zalo_user_id = ?",
				channel.TenantID, channel.ID, "active", item.AssigneeZaloID).
			Order("updated_at DESC, id ASC").
			Take(&staff).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.ZaloWhitelist{}, nil
		}
		return staff, err
	}
	// OA-scoped IDs can identify a Personal Zalo user only through an existing
	// verified link from the receiving personal account to the staff profile.
	staffLink := tx.Model(&models.PersonalZaloIdentityLink{}).Select("1").
		Where("tenant_id = ? AND channel_id = ? AND account_external_id = ?", channel.TenantID, channel.ID, channel.ExternalID).
		Where("kind = ? AND sender_id = ? AND verified_at IS NOT NULL AND target_id = zalo_whitelist.id", "staff", item.AssigneeZaloID)
	err := tx.Select("zalo_whitelist.id", "zalo_whitelist.user_id", "zalo_whitelist.name").
		Joins("JOIN channels AS source ON source.id = zalo_whitelist.channel_id AND source.tenant_id = zalo_whitelist.tenant_id").
		Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.zalo_user_id <> ''", channel.TenantID, "active").
		Where(`((source.id = ? AND zalo_whitelist.zalo_user_id = ?)
			OR ((source.id = ? OR source.channel_type = ?) AND EXISTS (?)))`, channel.ID, item.AssigneeZaloID, channel.ID, "zalo_oa", staffLink).
		Order(clause.Expr{SQL: "CASE WHEN zalo_whitelist.channel_id = ? THEN 0 ELSE 1 END, zalo_whitelist.updated_at DESC, zalo_whitelist.id ASC", Vars: []any{channel.ID}}).
		Take(&staff).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.ZaloWhitelist{}, nil
	}
	return staff, err
}

func hasModelTable(tx *gorm.DB, model any) bool {
	if tx == nil {
		return false
	}
	if tx.DryRun {
		return true
	}
	return tx.Migrator().HasTable(model)
}
