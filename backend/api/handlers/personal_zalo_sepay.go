package handlers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const personalZaloSePayImageSource = "sepay"

func personalZaloSePayImage(ctx context.Context, key string, req personalZaloChatbotRequest, role, agentID string, data []byte) (personalZaloKnowledgeImage, bool) {
	// Older gateways persist reply images. They receive the text summary only.
	if !req.EphemeralImages || len(data) == 0 || len(data) > channels.MaxZaloInternalWorkImageBytes ||
		!personalZaloSePayReportAllowed(ctx, key, req, role, agentID) {
		return personalZaloKnowledgeImage{}, false
	}
	image, err := channels.PrepareZaloImage(data)
	if err != nil || image.MediaType != "image/png" {
		return personalZaloKnowledgeImage{}, false
	}
	image.FileName = "bao-cao-sepay.png"
	return personalZaloKnowledgeImage{ID: agentID, ZaloImage: image, Ephemeral: true}, true
}

// Recheck the employee, capability and workspace connection before releasing
// the bytes and once more when the gateway actually sends them.
func personalZaloSePayReportAllowed(ctx context.Context, key string, req personalZaloChatbotRequest, role, agentID string) bool {
	if role != agents.TierPrivate || req.ThreadType != personalZaloThreadUser || req.SchemaVersion != personalZaloDirectProtocol ||
		req.SenderID == "" || req.SenderID != req.ThreadID || req.SenderID == req.AccountExternalID || agentID == "" || key == "" {
		return false
	}
	if !SePayMCPStaffAllowed(ctx, engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID, PersonalZalo: true,
	}) {
		return false
	}
	agent, err := agents.GetAgent(ctx, req.TenantID, agentID)
	if err != nil || !agent.IsActive || !agent.SePayLookupEnabled() {
		return false
	}
	status, err := sepay.NewConnectionStore(key).Status(ctx, req.TenantID)
	return err == nil && status.Connected
}
