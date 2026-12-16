package handlers

import (
	"context"
	"slices"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The regular personal group token also uses GroupGuest for complaint
// ownership. Only the isolated public path has no ERP or customer scope.
func isLimitedGroupGuest(p *engine.GroupPermissionContext) bool {
	if !p.GroupChat || !p.GroupGuest || p.ZaloGroupID == "" || p.AgentType != "public" || p.AgentKey == "" ||
		p.CustomerCode != "" || len(p.CustomerCodes) != 0 || len(p.Groups) != 0 || p.ComplaintCRMGroupID != "" ||
		p.PersonalZaloOrderScope != "" || p.Simulate {
		return false
	}
	for _, name := range p.AgentTools {
		if name != knowledgeMCPToolName && name != complaintMCPToolName {
			return false
		}
	}
	return true
}

// An in-flight tool can outlive membership, group classification or channel
// approval. Reject a stale grant instead of falling back to the sender's DM.
func liveZaloGroupGrant(ctx context.Context, p *engine.GroupPermissionContext, complaint bool) bool {
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND is_active = ?", p.TenantID, p.ChannelID, true).Take(&ch).Error; err != nil || p.PersonalZalo != (ch.ChannelType == "personal_zalo_import") {
		return false
	}
	if p.Simulate {
		mode, err := decodePersonalZaloInternbotConfig(ch.Metadata)
		if err != nil || !p.PersonalZalo || ch.PersonalZaloAutoReplyEnabled || mode.Mode != personalZaloInternbotMode || !mode.Enabled {
			return false
		}
	} else {
		if _, ok := engine.CurrentZaloGroupChannel(ctx, ch, p.ZaloGroupID); !ok {
			return false
		}
	}
	a, err := engine.ResolveZaloGroupAccess(ctx, ch, p.ZaloGroupID, p.ZaloUserID)
	if err != nil || !a.Allowed || (a.Internal && (complaint || p.Complaints || p.CustomerCode != "" || len(p.CustomerCodes) > 0)) {
		return false
	}
	if a.Guest != isLimitedGroupGuest(p) || p.AgentType != "public" {
		return false
	}
	if a.Internal && (p.AgentKey == "" || p.PersonalZaloOrderScope != "" || p.ComplaintCRMGroupID != "") {
		return false
	}
	if a.Internal {
		for _, tool := range p.AgentTools {
			if tool != knowledgeMCPToolName {
				return false
			}
		}
	}
	if p.ComplaintCustomerCode != "" && !slices.Contains(a.CustomerCodes, p.ComplaintCustomerCode) {
		return false
	}
	if p.CustomerCode != "" && !slices.Contains(a.CustomerCodes, p.CustomerCode) {
		return false
	}
	for _, code := range p.CustomerCodes {
		if !slices.Contains(a.CustomerCodes, code) {
			return false
		}
	}
	for _, g := range p.Groups {
		for _, resource := range g.Resources {
			if resource.IsEnabled && !engine.ZaloGroupResource(resource.Resource) {
				return false
			}
		}
		if g.GroupID != a.CRMGroupID || a.Internal {
			return false
		}
	}
	if p.ComplaintCRMGroupID != "" && p.ComplaintCRMGroupID != a.CRMGroupID {
		return false
	}
	if len(p.Groups) > 0 && !engine.CurrentZaloGroupERPGrant(ctx, p, a.CRMGroupID) {
		return false
	}
	return true
}
