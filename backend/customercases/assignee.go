package customercases

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func assignMentionedStaff(tx *gorm.DB, c *models.CustomerCase, r Report) (bool, error) {
	if r.Source != SourceBot || r.ChannelID == "" || c.ChannelID != r.ChannelID ||
		c.AssigneeID != "" || c.AssigneeZaloID != "" || c.AssigneeWhitelistID != "" || c.AssigneeName != "" ||
		len(r.Mentions) == 0 || len(r.Mentions) > 20 {
		return false, nil
	}
	seen := make(map[string]bool, len(r.Mentions))
	var resolved models.CustomerCase
	for _, mention := range r.Mentions {
		id := mention.UserID
		if !engine.ValidInternalWorkZaloID(id) || id == r.ZaloUserID || id == r.ZaloGroupID || seen[id] {
			continue
		}
		seen[id] = true
		staff, err := casework.VerifiedMentionAssignee(tx, r.TenantID, r.ChannelID, id, strings.TrimSpace(mention.DisplayName))
		if err != nil {
			return false, err
		}
		if staff.AssigneeZaloID == "" {
			continue
		}
		// The first verified staff tag in the message is the person in
		// charge; staff can still change it on the case.
		resolved = staff
		break
	}
	if resolved.AssigneeZaloID == "" {
		return false, nil
	}
	c.AssigneeID, c.AssigneeWhitelistID = resolved.AssigneeID, resolved.AssigneeWhitelistID
	c.AssigneeZaloID, c.AssigneeName = resolved.AssigneeZaloID, resolved.AssigneeName
	return true, nil
}
