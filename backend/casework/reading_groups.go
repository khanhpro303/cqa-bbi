package casework

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// InternalGroupChat is the Zalo chat of an internal group.
type InternalGroupChat struct {
	Group   models.CRMGroup
	Channel models.Channel
}

// ThreadID is the group as its channel numbers it.
func (c InternalGroupChat) ThreadID() string { return strings.TrimSpace(c.Group.ZaloGroupID) }

// ExternalConversationID is how the channel's conversations name the chat.
func (c InternalGroupChat) ExternalConversationID() string {
	if c.Channel.ChannelType == managedDeliveryPersonal {
		return "group:" + c.ThreadID()
	}
	return c.ThreadID()
}

// CheckInternalGroup reads a group by the rule that work is sent to groups by:
// only the workspace's own, verified staff are in it. problem says why it does
// not hold, InternalGroupOther too when the group is gone.
func CheckInternalGroup(ctx context.Context, tenantID, groupID string) (chat InternalGroupChat, problem string, err error) {
	tx := db.DB.WithContext(ctx)
	err = tx.Where("tenant_id = ? AND id = ? AND archived_at IS NULL", tenantID, groupID).Take(&chat.Group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return chat, InternalGroupOther, nil
	}
	if err != nil {
		return chat, "", err
	}
	var passes int64
	if err := internalManagedWorkGroups(tx, tenantID).Where("crm_groups.id = ?", groupID).Count(&passes).Error; err != nil {
		return chat, "", err
	}
	if passes > 0 {
		if chat.Channel, err = managedGroupChannel(tx, chat.Group, false); err == nil {
			return chat, "", nil
		}
	}
	problem, err = internalGroupProblem(tx, chat.Group)
	return chat, problem, err
}

// InternalGroupChatsOf lists by ID the internal groups userID is in, every one
// for an owner or admin.
func InternalGroupChatsOf(ctx context.Context, tenantID, userID string) (map[string]InternalGroupChat, error) {
	tx := db.DB.WithContext(ctx)
	actor, err := managedMember(tx, tenantID, userID, false)
	if err != nil {
		return nil, err
	}
	var groups []models.CRMGroup
	if err := visibleManagedWorkGroups(tx, actor).Select("crm_groups.*").Find(&groups).Error; err != nil {
		return nil, err
	}
	chats := make(map[string]InternalGroupChat, len(groups))
	for _, group := range groups {
		if channel, err := managedGroupChannel(tx, group, false); err == nil {
			chats[group.ID] = InternalGroupChat{group, channel}
		}
	}
	return chats, nil
}

// OpenWorks lists the workspace's open internal work, latest first: what people
// assigned, and what a bot recorded in one of the CRM groups groupIDs. What was
// recorded in a customer's chat is left out. It does not ask who may see the
// work: what is read must not be shown to anyone.
func OpenWorks(ctx context.Context, tenantID string, groupIDs []string, limit int) ([]ManagedWorkView, error) {
	rows := []ManagedWorkView{}
	err := managedBoardRows(db.DB.WithContext(ctx), tenantID).Where("customer_cases.status IN ?", []string{"open", "in_progress"}).
		Where(`(m.case_id IS NOT NULL OR (customer_cases.subject_type = 'group' AND EXISTS (SELECT 1 FROM crm_groups g
			WHERE g.tenant_id = customer_cases.tenant_id AND g.id IN ? AND g.channel_id = customer_cases.channel_id AND g.zalo_group_id = customer_cases.subject_id)))`, groupIDs).
		Order("customer_cases.updated_at DESC, customer_cases.id").Limit(limit).Scan(&rows).Error
	return rows, err
}

// SeenWorks are those of the works ids that userID may see.
func SeenWorks(ctx context.Context, tenantID, userID string, ids []string) (map[string]ManagedWorkView, error) {
	seen := map[string]ManagedWorkView{}
	if len(ids) == 0 {
		return seen, nil
	}
	query, _, err := scopedManagedBoard(db.DB.WithContext(ctx), ManagedWorkScope{TenantID: tenantID, UserID: userID}, true)
	if err != nil {
		return nil, err
	}
	var rows []ManagedWorkView
	if err := query.Where("customer_cases.id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		seen[row.ID] = row
	}
	return seen, nil
}
