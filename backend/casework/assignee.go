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
// people in message order, without repeats, keeping at most limit of them.
func assigneeCandidates(zaloID, name string, rest []AssigneeCandidate, limit int) []AssigneeCandidate {
	out := make([]AssigneeCandidate, 0, len(rest)+1)
	seen := make(map[string]bool, len(rest)+1)
	add := func(candidate AssigneeCandidate) {
		candidate.ZaloID = clip(strings.TrimSpace(candidate.ZaloID), 128)
		candidate.Name = clip(strings.TrimSpace(candidate.Name), 250)
		if candidate.ZaloID == "" || seen[candidate.ZaloID] || len(out) == limit {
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

// maxAssigneeCandidates bounds the verified staff kept for one message, and
// maxMentionLookups the distinct tags checked to find them.
const (
	maxAssigneeCandidates = 12
	maxMentionLookups     = 40
)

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
	candidates = assigneeCandidates("", "", candidates, maxMentionLookups)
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
			if len(staff) == maxAssigneeCandidates {
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return staff, nil
}

// AssignFromTurn records a message whose only effect on verified open work is
// to tag staff: the work gets its first person in charge, with an "assign"
// event that carries the turn, so a replay of the turn changes nothing.
// Work that already has a person in charge is left as it is.
func AssignFromTurn(ctx context.Context, input Input) (Result, error) {
	input = normalize(input)
	if err := validate(input); err != nil {
		return Result{}, err
	}
	if input.ExistingID == "" || len(input.AssigneeCandidates) == 0 {
		return Result{}, nil
	}
	unlock, err := lock(ctx, input.TenantID+"\x00"+input.ChannelID+"\x00"+input.ThreadType+"\x00"+input.ThreadID)
	if err != nil {
		return Result{}, err
	}
	defer unlock()

	var outcome Result
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prior, err := priorWorkOutcome(tx, input)
		if err != nil || prior.Work.ID != "" {
			outcome = prior
			return err
		}
		assignee, err := firstVerifiedAssignee(tx, input, input.AssigneeCandidates)
		if err != nil || assignee.empty() {
			return err
		}
		var current models.CustomerCase
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND case_kind = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND id = ?",
				input.TenantID, Kind, input.ChannelID, input.ThreadType, input.ThreadID, input.ExistingID).
			First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		outcome.Work = current
		if (current.Status != "open" && current.Status != "in_progress") || !unassigned(current) {
			return nil
		}
		if err := saveMessageLinks(tx, current, input.MessageIDs, input.At); err != nil {
			return err
		}
		event, err := assignWork(tx, &current, assignee, input.Source, input.TurnID, input.At)
		if err != nil || event.ID == "" {
			return err
		}
		outcome.Event = event
		return tx.Where("tenant_id = ? AND id = ?", input.TenantID, current.ID).First(&outcome.Work).Error
	})
	if err != nil {
		return Result{}, err
	}
	return outcome, nil
}

// setAssignee fills the person in charge of work that still has none and
// notes it in the work history. A staff member who assigned someone
// meanwhile keeps their choice.
func setAssignee(tx *gorm.DB, work *models.CustomerCase, assignee workAssignee, source, turnID string, at time.Time) error {
	_, err := assignWork(tx, work, assignee, source, turnID, at)
	return err
}

// assignWork is setAssignee returning the "assign" event, if one was written.
// A follow-up passes no turn ID, so a replay of that turn finds its follow-up
// event; an assignment-only turn passes its own.
func assignWork(tx *gorm.DB, work *models.CustomerCase, assignee workAssignee, source, turnID string, at time.Time) (models.CustomerCaseEvent, error) {
	result := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
		Where("assignee_id = '' AND assignee_whitelist_id = '' AND assignee_zalo_id = '' AND assignee_name = ''").
		UpdateColumns(map[string]any{
			"assignee_id": assignee.userID, "assignee_whitelist_id": assignee.whitelistID,
			"assignee_zalo_id": assignee.zaloID, "assignee_name": assignee.name,
		})
	if result.Error != nil || result.RowsAffected == 0 {
		return models.CustomerCaseEvent{}, result.Error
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
	event := models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "assign",
		Actor: "bot", ActorName: source, Text: "Người phụ trách: " + name + " (được tag trong tin nhắn)",
		TurnID: turnID, Images: "[]", CreatedAt: at,
	}
	return event, tx.Create(&event).Error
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

// linkedAssignee resolves a tagged Zalo ID to staff of the receiving channel.
// Only a verified staff identity counts: an active whitelist row (Zalo OA),
// a whitelist row or verified staff link of the receiving personal Zalo
// account, one of the channel's own personal Zalo accounts, or a colleague's
// own Zalo (db.StaffZaloSenders). A CQA user
// mapping then names the person but never verifies an identity by itself.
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
	mapping := assigneeMappings(channel, item)
	if whitelist.ID == "" && mapping.ownerUserID == "" && item.Source != "zalo_oa" && hasModelTable(tx, &models.PersonalZaloIdentityLink{}) {
		theirs, err := db.StaffZaloSenders(tx, channel, item.AssigneeZaloID)
		if err != nil {
			return workAssignee{}, err
		}
		mapping.ownerUserID = theirs[item.AssigneeZaloID]
	}
	if whitelist.ID == "" && mapping.ownerUserID == "" {
		return workAssignee{}, nil
	}
	assignee.whitelistID = whitelist.ID

	userID := mapping.userID
	if userID == "" {
		userID = mapping.ownerUserID
	}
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
	// An account owner is verified through its CQA user, which has left the tenant.
	if whitelist.ID == "" {
		return workAssignee{}, nil
	}
	return assignee, nil
}

type assigneeMapping struct {
	userID      string // internal_work_assignees: names the CQA user of verified staff
	ownerUserID string // the owner of a personal Zalo: the channel's own account, or a colleague's
}

func assigneeMappings(channel models.Channel, item Input) assigneeMapping {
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
	var out assigneeMapping
	if err := json.Unmarshal([]byte(channel.Metadata), &config); err != nil {
		return out
	}
	for _, mapping := range config.Assignees {
		if mapping.ZaloUserID == item.AssigneeZaloID && mapping.UserID != "" {
			out.userID = mapping.UserID
			break
		}
	}
	if item.Source != "zalo_oa" && channel.ChannelType == "personal_zalo_import" {
		for _, mapping := range config.Owners {
			if mapping.ZaloUserID == item.AssigneeZaloID && mapping.UserID != "" {
				out.ownerUserID = mapping.UserID
				break
			}
		}
	}
	return out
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
