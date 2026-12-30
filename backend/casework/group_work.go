package casework

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ErrWorkGroupClosed: the Zalo group is no longer one where staff may update
// work by talking to the bot (see WorkGroup).
var ErrWorkGroupClosed = errors.New("the group does not take work updates")

// WorkGroup is an internal Zalo group, by its CRM row, whose owner or admin
// let staff update the group's work by talking to the bot there
// (models.CRMGroup.BotWorkUpdates). Everyone in the group reads what the bot
// answers, so a turn there only sees the work of this group.
type WorkGroup struct {
	ID, ChannelID, ZaloGroupID string
}

// OpenWorkGroup returns the Zalo group of a channel when it takes work updates,
// else nil. A group that any CRM row links to a customer never does, whatever
// the switch says. With lock the CRM row stays as it is until tx ends.
func OpenWorkGroup(tx *gorm.DB, tenantID, channelID, zaloGroupID string, lock bool) (*WorkGroup, error) {
	if tx == nil || tenantID == "" || channelID == "" || zaloGroupID == "" {
		return nil, nil
	}
	query := tx.Select("id", "bot_internal", "bot_work_updates").
		Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", tenantID, channelID, zaloGroupID)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var groups []models.CRMGroup
	if err := query.Limit(2).Find(&groups).Error; err != nil {
		return nil, err
	}
	if len(groups) != 1 || !groups[0].BotInternal || !groups[0].BotWorkUpdates {
		return nil, nil
	}
	err := db.CheckInternalZaloGroup(tx, tenantID, zaloGroupID)
	if errors.Is(err, db.ErrZaloGroupNotInternal) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &WorkGroup{ID: groups[0].ID, ChannelID: channelID, ZaloGroupID: zaloGroupID}, nil
}

// confirm checks inside a write that the group still takes updates.
func (g *WorkGroup) confirm(tx *gorm.DB, tenantID string) error {
	if g == nil {
		return nil
	}
	current, err := OpenWorkGroup(tx, tenantID, g.ChannelID, g.ZaloGroupID, true)
	if err != nil {
		return err
	}
	if current == nil || current.ID != g.ID {
		return ErrWorkGroupClosed
	}
	return nil
}

// only narrows a board query to the work of the group: sent to it, recorded
// from it, or announced in it.
func (g *WorkGroup) only(query *gorm.DB) *gorm.DB {
	return query.Where(`((m.delivery_group_oa_id = ? AND m.delivery_group_zalo_id = ?)
		OR (m.case_id IS NULL AND customer_cases.channel_id = ? AND customer_cases.subject_type = 'group' AND customer_cases.subject_id = ?)
		OR EXISTS (SELECT 1 FROM internal_work_alert_messages told WHERE told.tenant_id = customer_cases.tenant_id
			AND told.case_id = customer_cases.id AND told.channel_id = ? AND told.recipient_id = ?))`,
		g.ChannelID, g.ZaloGroupID, g.ChannelID, g.ZaloGroupID, g.ChannelID, g.ZaloGroupID)
}
