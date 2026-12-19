package handlers

import (
	"context"
	"slices"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// An in-flight tool can outlive membership, group classification or channel
// approval. Reject a stale grant instead of falling back to the sender's DM.
// It also returns the sender's live access, so a caller takes the sender's
// role from the shared policy rather than from the token.
func liveZaloGroupGrant(ctx context.Context, p *engine.GroupPermissionContext, complaint bool) (engine.ZaloGroupAccess, bool) {
	var deny engine.ZaloGroupAccess
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND is_active = ?", p.TenantID, p.ChannelID, true).Take(&ch).Error; err != nil || p.PersonalZalo != (ch.ChannelType == "personal_zalo_import") {
		return deny, false
	}
	if p.Simulate {
		mode, err := decodePersonalZaloInternbotConfig(ch.Metadata)
		if err != nil || !p.PersonalZalo || ch.PersonalZaloAutoReplyEnabled || mode.Mode != personalZaloInternbotMode || !mode.Enabled {
			return deny, false
		}
	} else {
		if _, ok := engine.CurrentZaloGroupChannel(ctx, ch, p.ZaloGroupID); !ok {
			return deny, false
		}
	}
	a, err := engine.ResolveZaloGroupAccess(ctx, ch, p.ZaloGroupID, p.ZaloUserID)
	if err != nil || !a.Allowed || (a.Internal && (complaint || p.Complaints || p.CustomerCode != "" || len(p.CustomerCodes) > 0)) {
		return deny, false
	}
	if p.AgentType != "public" {
		return deny, false
	}
	if a.Internal && (p.AgentKey == "" || p.PersonalZaloOrderScope != "" || p.ComplaintCRMGroupID != "") {
		return deny, false
	}
	if a.Internal {
		for _, tool := range p.AgentTools {
			if tool != knowledgeMCPToolName {
				return deny, false
			}
		}
	}
	if p.ComplaintCustomerCode != "" && !slices.Contains(a.CustomerCodes, p.ComplaintCustomerCode) {
		return deny, false
	}
	if p.CustomerCode != "" && !slices.Contains(a.CustomerCodes, p.CustomerCode) {
		return deny, false
	}
	for _, code := range p.CustomerCodes {
		if !slices.Contains(a.CustomerCodes, code) {
			return deny, false
		}
	}
	for _, g := range p.Groups {
		for _, resource := range g.Resources {
			if resource.IsEnabled && !engine.ZaloGroupResource(resource.Resource) {
				return deny, false
			}
		}
		if g.GroupID != a.CRMGroupID || a.Internal {
			return deny, false
		}
	}
	if p.ComplaintCRMGroupID != "" && p.ComplaintCRMGroupID != a.CRMGroupID {
		return deny, false
	}
	// Every surface signs a group complaint with the CRM group and primary
	// mã KH the turn was answered for. A relinked group or a new primary
	// refuses it, even while the old code stays on as a secondary one.
	if complaint && (p.ComplaintCRMGroupID != a.CRMGroupID || len(a.CustomerCodes) == 0 || p.ComplaintCustomerCode != a.CustomerCodes[0]) {
		return deny, false
	}
	if len(p.Groups) > 0 && !engine.CurrentZaloGroupERPGrant(ctx, p, a.CRMGroupID) {
		return deny, false
	}
	return a, true
}
