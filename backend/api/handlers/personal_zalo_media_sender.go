package handlers

import (
	"context"
	"fmt"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// fromStaff: staff of the channel sent this turn, in their own chat with the
// bot or in a group (engine.ResolveZaloGroupAccess). Their photos, clips and
// files are not a customer's.
func (req personalZaloChatbotRequest) fromStaff() bool {
	return req.staffSender || (req.groupAccess != nil && req.groupAccess.Staff)
}

// personalZaloGroupStaffAmong tells which of these members of the turn's group
// are staff, as the recent chat does. Nobody is in a 1:1 chat. Replaced in
// tests.
var personalZaloGroupStaffAmong = func(ctx context.Context, req personalZaloChatbotRequest, senderIDs []string) (map[string]bool, error) {
	staff := map[string]bool{}
	if req.ThreadType != personalZaloThreadGroup || len(senderIDs) == 0 {
		return staff, nil
	}
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", req.ChannelID, req.TenantID).Take(&channel).Error; err != nil {
		return nil, fmt.Errorf("read the group's channel: %w", err)
	}
	for _, id := range senderIDs {
		if _, known := staff[id]; known || id == "" {
			continue
		}
		ours, err := isInternbotGroupStaff(ctx, channel, id)
		if err != nil {
			return nil, fmt.Errorf("recognise a member of the group: %w", err)
		}
		staff[id] = ours
	}
	return staff, nil
}
