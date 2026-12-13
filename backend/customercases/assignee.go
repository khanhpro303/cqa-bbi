package customercases

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// complaintMentionLookups bounds the distinct tags checked for one report.
const complaintMentionLookups = 20

func assignMentionedStaff(tx *gorm.DB, c *models.CustomerCase, r Report) (bool, error) {
	staff, err := mentionedStaff(tx, r)
	if err != nil {
		return false, err
	}
	return applyMentionedStaff(c, r, staff), nil
}

// mentionedStaff resolves the first tag of the report that is verified staff
// of the receiving channel. It locks no case row, so callers run it before
// they lock the case: the channel row is always locked first.
func mentionedStaff(tx *gorm.DB, r Report) (models.CustomerCase, error) {
	if r.Source != SourceBot || r.ChannelID == "" || len(r.Mentions) == 0 {
		return models.CustomerCase{}, nil
	}
	seen := make(map[string]bool, len(r.Mentions))
	for _, mention := range r.Mentions {
		id := mention.UserID
		if !engine.ValidInternalWorkZaloID(id) || id == r.ZaloUserID || id == r.ZaloGroupID || seen[id] {
			continue
		}
		if len(seen) == complaintMentionLookups {
			break
		}
		seen[id] = true
		staff, err := casework.VerifiedMentionAssignee(tx, r.TenantID, r.ChannelID, id, strings.TrimSpace(mention.DisplayName))
		if err != nil {
			return models.CustomerCase{}, err
		}
		// The first verified staff tag in the message is the person in
		// charge; staff can still change it on the case.
		if staff.AssigneeZaloID != "" {
			return staff, nil
		}
	}
	return models.CustomerCase{}, nil
}

// applyMentionedStaff fills the person in charge of a case that has none.
func applyMentionedStaff(c *models.CustomerCase, r Report, staff models.CustomerCase) bool {
	if staff.AssigneeZaloID == "" || c.ChannelID != r.ChannelID ||
		c.AssigneeID != "" || c.AssigneeZaloID != "" || c.AssigneeWhitelistID != "" || c.AssigneeName != "" {
		return false
	}
	c.AssigneeID, c.AssigneeWhitelistID = staff.AssigneeID, staff.AssigneeWhitelistID
	c.AssigneeZaloID, c.AssigneeName = staff.AssigneeZaloID, staff.AssigneeName
	return true
}
