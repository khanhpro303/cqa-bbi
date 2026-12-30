package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	personalZaloReviewRosterOnEnableKey = "chatbot_review_roster_on_enable"

	personalZaloPending  = "pending"
	personalZaloApproved = "approved"
	personalZaloRejected = "rejected"

	maxPersonalZaloRosterEntries = 25000
)

var errPersonalZaloRosterConflict = errors.New("personal Zalo roster changed concurrently")

func personalZaloHasAlerts(raw string) bool {
	var config struct {
		Groups    []string `json:"personal_zalo_notification_groups"`
		Confirmed []string `json:"personal_zalo_alert_confirmed_groups"`
		Staff     string   `json:"personal_zalo_handover_staff_id"`
	}
	return json.Unmarshal([]byte(raw), &config) == nil && (len(config.Groups) > 0 || len(config.Confirmed) > 0 || config.Staff != "")
}

func personalZaloDiscoversCRMGroups(raw string) bool {
	var metadata struct {
		SyncScope string `json:"sync_scope"`
	}
	return (strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &metadata) == nil) &&
		metadata.SyncScope != "direct"
}

type personalZaloRosterEntry struct {
	ThreadType  string `json:"thread_type"`
	ThreadID    string `json:"thread_id"`
	DisplayName string `json:"display_name"`
	GlobalID    string `json:"global_id"` // The group's ID that every account shares; "" until the gateway has read it.
}

type personalZaloRosterSnapshot struct {
	AccountExternalID string                    `json:"account_external_id"`
	CapturedAt        time.Time                 `json:"captured_at"`
	Entries           []personalZaloRosterEntry `json:"entries"`
}

type personalZaloRosterEntryKey struct {
	threadType string
	threadID   string
}

type personalZaloRosterUpdate int

const (
	personalZaloRosterRefresh personalZaloRosterUpdate = iota
	personalZaloRosterBaseline
	personalZaloRosterResumeChatbot
	personalZaloRosterEnableInternbot
	personalZaloRosterRefreshInternbot
	personalZaloRosterRefreshSalesDirect
)

func (snapshot *personalZaloRosterSnapshot) validate(now time.Time) bool {
	if !personalZaloUIDPattern.MatchString(snapshot.AccountExternalID) || snapshot.Entries == nil ||
		len(snapshot.Entries) > maxPersonalZaloRosterEntries ||
		now.Sub(snapshot.CapturedAt) > 2*time.Minute || snapshot.CapturedAt.After(now.Add(30*time.Second)) {
		return false
	}
	snapshot.CapturedAt = snapshot.CapturedAt.UTC().Truncate(time.Millisecond)
	seen := make(map[personalZaloRosterEntryKey]struct{}, len(snapshot.Entries))
	for i := range snapshot.Entries {
		entry := &snapshot.Entries[i]
		if !validPersonalZaloApprovalThread(entry.ThreadType, entry.ThreadID) ||
			(entry.ThreadType == personalZaloThreadUser && entry.ThreadID == snapshot.AccountExternalID) {
			return false
		}
		key := personalZaloRosterEntryKey{entry.ThreadType, entry.ThreadID}
		if _, duplicate := seen[key]; duplicate {
			return false
		}
		seen[key] = struct{}{}
		name := []rune(strings.TrimSpace(entry.DisplayName))
		if len(name) > 255 {
			name = name[:255]
		}
		entry.DisplayName = string(name)
		if !personalZaloGlobalIDPattern.MatchString(entry.GlobalID) {
			entry.GlobalID = ""
		}
	}
	return true
}

func validPersonalZaloApprovalThread(threadType, threadID string) bool {
	return (threadType == personalZaloThreadUser || threadType == personalZaloThreadGroup) &&
		personalZaloUIDPattern.MatchString(threadID)
}

func IngestPersonalZaloRoster(c *gin.Context) {
	var req struct {
		RequestID string `json:"request_id" binding:"required,max=64"`
		TenantID  string `json:"tenant_id" binding:"required,max=36"`
		ChannelID string `json:"channel_id" binding:"required,max=36"`
		CheckOnly bool   `json:"check_only"`
		personalZaloRosterSnapshot
	}
	if c.ShouldBindJSON(&req) != nil || !personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
		(!req.CheckOnly && !req.validate(time.Now())) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_roster_snapshot"})
		return
	}
	if c.GetString("internal_request_id") != req.RequestID {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
		return
	}

	ctx := c.Request.Context()
	if req.CheckOnly {
		var channel models.Channel
		err := db.DB.WithContext(ctx).Select("external_id", "is_active", "personal_zalo_auto_reply_enabled", "metadata").
			Where("id = ? AND tenant_id = ? AND channel_type = ?", req.ChannelID, req.TenantID, "personal_zalo_import").
			Take(&channel).Error
		bot, configErr := decodePersonalZaloInternbotConfig(channel.Metadata)
		sales, _ := parsePersonalZaloSalesAssignmentConfig(channel)
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.Status(http.StatusNoContent)
		case err != nil || configErr != nil:
			c.Status(http.StatusServiceUnavailable)
		case channel.IsActive && (channel.PersonalZaloAutoReplyEnabled || bot.Mode == personalZaloInternbotMode || personalZaloDiscoversCRMGroups(channel.Metadata) || sales.Enabled || personalZaloHasAlerts(channel.Metadata)) &&
			(channel.ExternalID == "" || channel.ExternalID == req.AccountExternalID):
			c.Status(http.StatusOK)
		default:
			c.Status(http.StatusNoContent)
		}
		return
	}

	var changed, crmRosterUpdated bool
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockPersonalZaloRosterChannel(tx, req.TenantID, req.ChannelID)
		if err != nil || !channel.IsActive ||
			(channel.ExternalID != "" && channel.ExternalID != req.AccountExternalID) {
			return err
		}
		bot, err := decodePersonalZaloInternbotConfig(channel.Metadata)
		discoverCRMGroups := personalZaloDiscoversCRMGroups(channel.Metadata)
		refreshAlerts := personalZaloHasAlerts(channel.Metadata)
		sales, _ := parsePersonalZaloSalesAssignmentConfig(channel)
		if err != nil || (!channel.PersonalZaloAutoReplyEnabled && bot.Mode != personalZaloInternbotMode && !discoverCRMGroups && !sales.Enabled && !refreshAlerts) {
			return err
		}
		if channel.ExternalID == "" {
			if err := tx.Model(&channel).UpdateColumn("external_id", req.AccountExternalID).Error; err != nil {
				return err
			}
			channel.ExternalID = req.AccountExternalID
		}
		var groups, previousGroups personalZaloInternbotGroupSnapshot
		if discoverCRMGroups || bot.Mode == personalZaloInternbotMode {
			groups, previousGroups, err = savePersonalZaloInternbotRoster(tx, channel, internbotGroupsFromRoster(req.personalZaloRosterSnapshot))
			if err != nil {
				return err
			}
			crmRosterUpdated = discoverCRMGroups && groups.CapturedAt.Equal(req.CapturedAt)
		}
		refreshSales := func() error {
			if !sales.Enabled {
				return nil
			}
			refreshed, err := reconcilePersonalZaloRoster(tx, channel.ID, req.personalZaloRosterSnapshot, personalZaloRosterRefreshSalesDirect, personalZaloInternbotGroupSnapshot{})
			changed = changed || refreshed
			return err
		}
		if bot.Mode == personalZaloInternbotMode {
			if !bot.Enabled {
				return refreshSales()
			}
			if bot.SupervisorAccountID == channel.ExternalID && groups.contains(bot.SupervisorGroupID) {
				changed, err = reconcilePersonalZaloRoster(tx, channel.ID, req.personalZaloRosterSnapshot, personalZaloRosterRefreshInternbot, previousGroups)
				return err
			}
			metadata, err := decodeMetadataObject(channel.Metadata)
			if err != nil {
				return err
			}
			bot, err = planPersonalZaloInternbotUpdate(bot, personalZaloInternbotPatch{}, false, false)
			if err != nil {
				return err
			}
			writePersonalZaloInternbotConfig(metadata, bot)
			encoded, _ := json.Marshal(metadata)
			changed = true
			if err := tx.Model(&channel).Update("metadata", string(encoded)).Error; err != nil {
				return err
			}
			return refreshSales()
		}
		if channel.PersonalZaloAutoReplyEnabled || refreshAlerts {
			changed, err = reconcilePersonalZaloRoster(tx, channel.ID, req.personalZaloRosterSnapshot, personalZaloRosterRefresh, personalZaloInternbotGroupSnapshot{})
			return err
		}
		return refreshSales()
	})
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, errPersonalZaloRosterConflict) {
		log.Printf("[personal-zalo] failed to reconcile roster for channel %s: %v", req.ChannelID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_roster_unavailable"})
		return
	}
	if err == nil && changed {
		realtime.Publish(ctx, req.TenantID, realtime.EventPersonalZaloApprovalsUpdated)
	}
	if err == nil && crmRosterUpdated {
		realtime.Publish(ctx, req.TenantID, realtime.EventCRMPersonalZaloGroupsUpdated)
	}
	c.Status(http.StatusNoContent)
}

func lockPersonalZaloRosterChannel(tx *gorm.DB, tenantID, channelID string) (models.Channel, error) {
	var channel models.Channel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND tenant_id = ? AND channel_type = ?", channelID, tenantID, "personal_zalo_import").
		Take(&channel).Error
	return channel, err
}

func loadFreshPersonalZaloRoster(ctx context.Context, channel models.Channel) (personalZaloRosterSnapshot, error) {
	var snapshot personalZaloRosterSnapshot
	cfg, err := config.Load()
	if err != nil {
		return snapshot, err
	}
	if cfg.PersonalZaloGatewayBaseURL == "" {
		return snapshot, errors.New("personal Zalo gateway is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return snapshot, err
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ID == "" || account.Status != "connected" {
		return snapshot, errPersonalZaloGatewayDisconnected
	}

	path := "/api/v1/accounts/" + url.PathEscape(account.ID) + "/roster"
	if err := personalZaloGatewayJSONContext(ctx, cfg.PersonalZaloGatewayBaseURL, http.MethodGet, path, nil, &snapshot); err != nil {
		return snapshot, err
	}
	if !snapshot.validate(time.Now()) || snapshot.AccountExternalID != account.ZaloUID ||
		(account.AccountExternalID != "" && snapshot.AccountExternalID != account.AccountExternalID) ||
		(channel.ExternalID != "" && snapshot.AccountExternalID != channel.ExternalID) {
		return snapshot, errors.New("invalid personal Zalo gateway roster")
	}
	return snapshot, nil
}

// The channel row lock serializes snapshot commits with toggle and decision updates.
func reconcilePersonalZaloRoster(tx *gorm.DB, channelID string, snapshot personalZaloRosterSnapshot, update personalZaloRosterUpdate, previousGroups personalZaloInternbotGroupSnapshot) (bool, error) {
	state := models.PersonalZaloRosterState{ChannelID: channelID, AccountExternalID: snapshot.AccountExternalID}
	err := tx.Where("channel_id = ? AND account_external_id = ?", state.ChannelID, state.AccountExternalID).Take(&state).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	if !snapshot.CapturedAt.After(state.CapturedAt) {
		return false, errPersonalZaloRosterConflict
	}

	// Sales-only syncs share this state. If it exists, even an empty group
	// history cannot prove this is the first activation, so require review.
	firstRoster := errors.Is(err, gorm.ErrRecordNotFound)
	var skipNewGroup func(string) bool
	if (!firstRoster && update == personalZaloRosterEnableInternbot) || update == personalZaloRosterRefreshInternbot {
		// Enabling Internbot records existing groups as the starting membership.
		// Periodic captures can then distinguish a missed join from that starting set.
		skipNewGroup = func(string) bool { return true }
		if update == personalZaloRosterRefreshInternbot {
			if state.GroupIDs != "" {
				var groupIDs map[string]bool
				if err := json.Unmarshal([]byte(state.GroupIDs), &groupIDs); err != nil {
					return false, err
				}
				skipNewGroup = func(id string) bool { return groupIDs[id] }
			} else if !previousGroups.CapturedAt.IsZero() && snapshot.CapturedAt.After(previousGroups.CapturedAt) {
				// Channels already running at upgrade have the group catalog as their initial membership.
				skipNewGroup = previousGroups.contains
			}
		}
	}
	var existing []models.PersonalZaloThreadApproval
	approvals := tx.Where("channel_id = ? AND account_external_id = ?", channelID, snapshot.AccountExternalID)
	if update == personalZaloRosterRefreshSalesDirect {
		approvals = approvals.Where("thread_type = ?", personalZaloThreadUser)
		direct := make([]personalZaloRosterEntry, 0, len(snapshot.Entries))
		for _, entry := range snapshot.Entries {
			if entry.ThreadType == personalZaloThreadUser {
				direct = append(direct, entry)
			}
		}
		snapshot.Entries = direct
	}
	if err := approvals.Find(&existing).Error; err != nil {
		return false, err
	}
	changes := personalZaloRosterChanges(channelID, snapshot, update, firstRoster, skipNewGroup, existing)
	if len(changes) > 0 {
		if err := tx.Clauses(clause.OnConflict{
			DoUpdates: clause.AssignmentColumns([]string{"display_name", "status", "present", "first_seen_at", "decided_at", "decided_by"}),
		}).CreateInBatches(&changes, 250).Error; err != nil {
			return false, err
		}
	}
	state.CapturedAt = snapshot.CapturedAt
	if update == personalZaloRosterEnableInternbot || update == personalZaloRosterRefreshInternbot {
		groupIDs := make(map[string]bool)
		for _, entry := range snapshot.Entries {
			if entry.ThreadType == personalZaloThreadGroup {
				groupIDs[entry.ThreadID] = true
			}
		}
		encoded, _ := json.Marshal(groupIDs)
		state.GroupIDs = string(encoded)
	} else if update != personalZaloRosterRefreshSalesDirect {
		state.GroupIDs = ""
	}
	err = tx.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"captured_at", "group_ids"})}).Create(&state).Error
	return len(changes) > 0, err
}

func personalZaloRosterChanges(channelID string, snapshot personalZaloRosterSnapshot, update personalZaloRosterUpdate, firstRoster bool, skipNewGroup func(string) bool, existing []models.PersonalZaloThreadApproval) []models.PersonalZaloThreadApproval {
	byKey := make(map[personalZaloRosterEntryKey]models.PersonalZaloThreadApproval, len(existing))
	for _, row := range existing {
		byKey[personalZaloRosterEntryKey{row.ThreadType, row.ThreadID}] = row
	}
	// Only the first activation seeds access, for friends and groups alike.
	// Memberships are not watched while Chatbot is off, so a later re-enable
	// (by hand or on schedule) cannot tell old contacts from ones added meanwhile.
	autoApprove := firstRoster && (update == personalZaloRosterBaseline ||
		update == personalZaloRosterResumeChatbot || update == personalZaloRosterEnableInternbot)
	var changes []models.PersonalZaloThreadApproval
	for _, entry := range snapshot.Entries {
		key := personalZaloRosterEntryKey{entry.ThreadType, entry.ThreadID}
		row, known := byKey[key]
		delete(byKey, key)
		if !known {
			if entry.ThreadType == personalZaloThreadGroup && skipNewGroup != nil && skipNewGroup(entry.ThreadID) {
				continue
			}
			newStatus := personalZaloPending
			if autoApprove {
				newStatus = personalZaloApproved
			}
			row = models.PersonalZaloThreadApproval{
				ChannelID: channelID, AccountExternalID: snapshot.AccountExternalID,
				ThreadType: entry.ThreadType, ThreadID: entry.ThreadID, Status: newStatus,
				FirstSeenAt: snapshot.CapturedAt,
			}
		} else if !autoApprove && !row.Present && row.Status == personalZaloApproved {
			row.Status = personalZaloPending
			row.FirstSeenAt = snapshot.CapturedAt
			row.DecidedAt = nil
			row.DecidedBy = ""
		}
		if row.Present && (entry.DisplayName == "" || row.DisplayName == entry.DisplayName) {
			continue
		}
		row.Present = true
		if entry.DisplayName != "" {
			row.DisplayName = entry.DisplayName
		}
		changes = append(changes, row)
	}
	for _, row := range byKey {
		// An in-flight snapshot can predate a friend added by the live listener.
		if row.Present && row.FirstSeenAt.Before(snapshot.CapturedAt) {
			row.Present = false
			changes = append(changes, row)
		}
	}
	return changes
}

func updatePersonalZaloAutoReply(ctx context.Context, previous models.Channel, updates map[string]interface{}, patch personalZaloInternbotPatch) (bool, error) {
	enable, _ := updates["personal_zalo_auto_reply_enabled"].(bool)
	enablingChatbot := enable && !previous.PersonalZaloAutoReplyEnabled
	active := previous.IsActive
	if nextActive, exists := updates["is_active"].(bool); exists {
		active = nextActive
	}
	current, err := decodePersonalZaloInternbotConfig(previous.Metadata)
	if err != nil {
		return false, err
	}
	next, err := planPersonalZaloInternbotUpdate(current, patch, active, enable)
	if err != nil {
		return false, err
	}
	// The transaction below stops when the channel has changed since previous.
	if previous.StaffZalo() && (enable || next.Enabled || next.Mode == personalZaloInternbotMode) {
		return false, errStaffZaloNoBot
	}
	if next.Mode != current.Mode || next.Mode == personalZaloInternbotMode {
		updates["personal_zalo_auto_reply_enabled"] = false
	}
	verifyInternbot := next.SupervisorGroupID != "" &&
		(next.SupervisorGroupID != current.SupervisorGroupID || (next.Enabled && next.Version != current.Version))
	var baseline personalZaloRosterSnapshot
	if enablingChatbot || verifyInternbot {
		baseline, err = loadFreshPersonalZaloRoster(ctx, previous)
		if err != nil {
			return false, err
		}
	}
	var changed bool
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockPersonalZaloRosterChannel(tx, previous.TenantID, previous.ID)
		if err != nil {
			return err
		}
		if channel.PersonalZaloAutoReplyEnabled != previous.PersonalZaloAutoReplyEnabled || channel.ExternalID != previous.ExternalID ||
			channel.Metadata != previous.Metadata || channel.IsActive != previous.IsActive {
			return errPersonalZaloRosterConflict
		}
		if enable && !active {
			return errPersonalZaloRosterConflict
		}
		if verifyInternbot {
			if channel.ExternalID == "" {
				channel.ExternalID = baseline.AccountExternalID
				updates["external_id"] = channel.ExternalID
			}
			groups, _, err := savePersonalZaloInternbotRoster(tx, channel, internbotGroupsFromRoster(baseline))
			if err != nil {
				return err
			}
			if !groups.fresh(time.Now()) || !groups.contains(next.SupervisorGroupID) {
				return errPersonalZaloInternbotGroupUnavailable
			}
			if next.Enabled {
				next.ActivatedAt = time.Now().UTC()
				next.SupervisorAccountID = channel.ExternalID
				changed, err = reconcilePersonalZaloRoster(tx, channel.ID, baseline, personalZaloRosterEnableInternbot, personalZaloInternbotGroupSnapshot{})
				if err != nil && !errors.Is(err, errPersonalZaloRosterConflict) {
					return err
				}
			}
		}
		botConfigChanged := patch.present() || next.Version != current.Version
		var reviewRoster bool
		if botConfigChanged || enablingChatbot {
			raw := channel.Metadata
			if merged, ok := updates["metadata"].(string); ok {
				raw = merged
			}
			metadata, err := decodeMetadataObject(raw)
			if err != nil {
				return err
			}
			if botConfigChanged {
				writePersonalZaloInternbotConfig(metadata, next)
			}
			// Changing modes and enabling Chatbot are separate requests.
			if current.Mode == personalZaloInternbotMode && next.Mode == personalZaloChatbotMode {
				metadata[personalZaloReviewRosterOnEnableKey] = true
			}
			reviewRoster, _ = metadata[personalZaloReviewRosterOnEnableKey].(bool)
			if enablingChatbot && reviewRoster {
				delete(metadata, personalZaloReviewRosterOnEnableKey)
			}
			if botConfigChanged || (enablingChatbot && reviewRoster) {
				encoded, _ := json.Marshal(metadata)
				updates["metadata"] = string(encoded)
			}
		}
		if enablingChatbot {
			if channel.ExternalID != "" && channel.ExternalID != baseline.AccountExternalID {
				return errPersonalZaloRosterConflict
			}
			updates["external_id"] = baseline.AccountExternalID
			update := personalZaloRosterBaseline
			if reviewRoster {
				update = personalZaloRosterResumeChatbot
			}
			changed, err = reconcilePersonalZaloRoster(tx, channel.ID, baseline, update, personalZaloInternbotGroupSnapshot{})
			if err != nil {
				return err
			}
		}
		return tx.Model(&channel).Updates(updates).Error
	})
	return changed || current.Enabled != next.Enabled, err
}
