package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// search_drive in a staff member's own Zalo chat with the bot, on every kind of
// Zalo channel, for a staff agent it is ticked on: the search the in-app chat
// uses (app_chat_drive.go), kept to the notes that everyone who works here may
// read. What a chat on Zalo shows, colleagues may read, and nobody has proven on
// the app that the account is theirs; what only some may read stays in the app.
//
// Customers, senders nobody verified and groups have no such turn
// (staffDriveTurn), and each search asks the staff list again. A task has none
// either: it searches with the rights of who gave it (agenttask.Toolbox).

// staffDriveTurn reports whether the turn is signed as a staff member's own chat
// with an agent that has search_drive. An Internbot draft is one too: it only
// reads, and the draft goes to staff.
func staffDriveTurn(tenantID, agentType string, p *engine.GroupPermissionContext) bool {
	return staffChatTurn(tenantID, agentType, p, agents.ToolSearchDrive)
}

// staffChatTurn reports so for an agent that has tool.
func staffChatTurn(tenantID, agentType string, p *engine.GroupPermissionContext, tool string) bool {
	if p == nil || p.TenantID != tenantID || agentType != agents.TierPrivate || p.AgentType != agents.TierPrivate || p.AgentKey == "" ||
		p.NoChat() || p.GroupChat || p.ZaloGroupID != "" || !p.ToolAllowed(tool) {
		return false
	}
	switch {
	case p.DryRun: // the test console: whoever is signed in plays the staff member
		return p.ChannelID == "" && p.StaffUserID != ""
	case p.ChannelID == "" || p.ZaloUserID == "":
		return false
	case p.PersonalZalo: // the gateway signs what it passes on
		return true
	}
	// An OA message whose signature was checked names its staff record twice.
	return p.StaffID != "" && p.WebDealerPromotionOAStaffID == p.StaffID
}

// staffDriveAsker is what the staff member of a staffDriveTurn may read now.
func staffDriveAsker(ctx context.Context, p *engine.GroupPermissionContext) drivekb.Asker {
	return drivekb.OpenToStaff(func(tx *gorm.DB) (drivekb.Reader, error) {
		if p.DryRun {
			return drivekb.MemberReader(ctx, tx, p.TenantID, p.StaffUserID)
		}
		channelType := "zalo_oa"
		if p.PersonalZalo {
			channelType = "personal_zalo_import"
		}
		var channel models.Channel
		err := tx.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", p.ChannelID, p.TenantID, channelType, true).Take(&channel).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return drivekb.Reader{}, nil
		}
		if err != nil {
			return drivekb.Reader{}, err
		}
		staff, err := engine.ZaloStaffIDTx(tx, channel, p.ZaloUserID)
		return drivekb.Reader{Staff: staff != "" && (p.StaffID == "" || p.StaffID == staff)}, err
	})
}

func staffDriveMCPTool() erpMCPTool {
	return worded(toolWords(engine.PromptToolSearchDriveZalo, nil),
		erpMCPTool{Name: agents.ToolSearchDrive, InputSchema: appChatTaskTool(agents.ToolSearchDrive).Parameters})
}

// visibleStaffDriveMCPTools lists the tool while the company has a folder
// connected, as the in-app chat does.
func visibleStaffDriveMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.invalid || !staffDriveTurn(tenantID, agentType, turn.permissions) || db.DB == nil {
		return nil
	}
	src, err := drivekb.GetSource(ctx, tenantID)
	if err != nil {
		log.Printf("[staff-drive] tenant %s: list: %v", tenantID, err)
	}
	if err != nil || src == nil || !src.Enabled {
		return nil
	}
	return []erpMCPTool{staffDriveMCPTool()}
}

// askSearchDrive sends a member who may also train the vault to search_drive
// for what they only ask, as in the app: one store, one way to search it.
func askSearchDrive(secondBrain []erpMCPTool, listed bool) []erpMCPTool {
	for i, tool := range secondBrain {
		if listed && tool.Name == agents.ToolSecondBrainRead {
			secondBrain[i] = worded(toolWords(engine.PromptToolBrainRead, map[string]string{"chi_hoi": engine.ToolBrainAskApp}), tool)
		}
	}
	return secondBrain
}

var errStaffDriveClosed = errors.New("a note that not every staff member may read")

// handleStaffDriveTool answers search_drive for a staffDriveTurn.
func handleStaffDriveTool(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, args map[string]json.RawMessage) gin.H {
	if db.DB == nil {
		return erpMCPResult([]byte(`{"error":"tool_unavailable","message":"Chưa dùng được công cụ lúc này. Vui lòng thử lại sau."}`), true)
	}
	found := agenttask.DriveSearch{
		Drive: agentTaskToolbox.Drive, TenantID: tenantID, Asker: staffDriveAsker(ctx, p), Who: "mọi nhân viên",
		Elsewhere: engine.ToolDriveElsewhere,
		// The asker gets no such note. Should one come all the same, it is not told.
		Restricted: func(context.Context) (string, error) { return "", errStaffDriveClosed },
		Log:        "[staff-drive] channel " + p.ChannelID,
	}.Do(ctx, args)
	return erpMCPResult([]byte(found.Text), found.IsError)
}

// describeSearchDriveToo sends search_knowledge on to search_drive in the tools
// of a turn that has both.
func describeSearchDriveToo(texts engine.ToolTexts, tools []erpMCPTool) {
	for i, tool := range tools {
		if tool.Name == knowledgeMCPToolName {
			tools[i].Description += " " + searchDriveToo(texts)
		}
	}
}

// withSearchDriveToo does so with an answer of search_knowledge.
func withSearchDriveToo(ctx context.Context, tenantID, agentType string, turn mcpTurn, tool string, result gin.H) gin.H {
	if failed, _ := result["isError"].(bool); failed || tool != knowledgeMCPToolName || len(visibleStaffDriveMCPTools(ctx, tenantID, agentType, turn)) == 0 {
		return result
	}
	content, _ := result["content"].([]gin.H)
	return gin.H{"isError": false, "content": append(slices.Clone(content),
		gin.H{"type": "text", "text": searchDriveToo(engine.LoadToolTexts(ctx, tenantID))})}
}
