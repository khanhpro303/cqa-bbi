package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Training the second brain from a staff member's own Zalo chat with the bot.
// Zalo has no cards: the bot shows the draft and the person types "LƯU 4821".
// That code reaches second_brain_save signed with the turn (agents.TurnSecondBrain),
// never as an argument, so the bot cannot agree in their place.

// zaloSaveWait is how long one call waits for Google Drive, whatever the
// number of drafts. Saving goes on without it.
const zaloSaveWait = 20 * time.Second

// visibleSecondBrainMCPTools are listed only to a turn signed to train the vault.
func visibleSecondBrainMCPTools(agentType string, turn mcpTurn) []erpMCPTool {
	if turn.invalid || !mayTrainSecondBrain(agentType, turn.permissions) {
		return nil
	}
	return slices.DeleteFunc(secondBrainTools(true), func(tool erpMCPTool) bool { return !turn.permissions.ToolAllowed(tool.Name) })
}

func mayTrainSecondBrain(agentType string, p *engine.GroupPermissionContext) bool {
	return p != nil && p.SecondBrain != nil && inOwnStaffChat(agentType, p)
}

// secondBrainPerson is the member behind a turn signed to train the vault, as
// things are now: the Zalo account is still theirs, they have the right, and
// the company's agents work.
func secondBrainPerson(ctx context.Context, p *engine.GroupPermissionContext) (workspacePerson, error) {
	person := workspacePerson{tenantID: p.TenantID, userID: p.SecondBrain.UserID, from: "zalo"}
	userID, err := assistantChatUser(ctx, p.TenantID, p.ChannelID, p.ZaloUserID)
	if err != nil {
		return person, err
	}
	if userID == "" || userID != person.userID {
		return person, errPermissionDenied
	}
	if err := agentswitch.Require(db.DB.WithContext(ctx), p.TenantID); err != nil {
		return person, err
	}
	if person.agentTaskGrant, err = agentTaskPerson(ctx, p.TenantID, person.userID); err != nil {
		return person, err
	}
	if !person.may(models.PermSecondBrain, "w") {
		return person, errPermissionDenied
	}
	return person, nil
}

func handleSecondBrainTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	if !mayTrainSecondBrain(agentType, p) || p.TenantID != tenantID || !p.ToolAllowed(name) || db.DB == nil {
		return erpMCPResult([]byte(`{"error":"forbidden_token"}`), true)
	}
	person, err := secondBrainPerson(ctx, p)
	var vault noteVault
	if err == nil {
		vault, err = openNoteVault()
	}
	var body any
	if err == nil {
		b := secondBrain{vault: vault, person: person, inZalo: true, codes: p.SecondBrain.Codes}
		switch name {
		case agents.ToolSecondBrainRead:
			body, err = b.read(ctx, args)
		case agents.ToolSecondBrainDraft:
			body, err = b.draftOnZalo(ctx, args)
		case agents.ToolSecondBrainSave:
			body, err = b.save(ctx)
		default:
			err = errSecondBrainArguments
		}
	}
	if err != nil {
		return erpMCPResult([]byte(vaultJSON(secondBrainError(tenantID, err))), true)
	}
	return erpMCPResult([]byte(vaultJSON(body)), false)
}

type zaloNoteDraft struct {
	Status  string `json:"status"`
	DraftID string `json:"draft_id"`
	Show    string `json:"show"`
	Reply   string `json:"reply_to_save"`
	Next    string `json:"next"`
}

func (b secondBrain) draftOnZalo(ctx context.Context, args map[string]json.RawMessage) (any, error) {
	d, err := b.draft(ctx, args)
	if err != nil {
		return nil, err
	}
	return zaloNoteDraft{Status: noteWaiting, DraftID: d.ID, Show: zaloNoteText(d, d.ExpiresAt.In(agenttask.ScheduleZone(b.person.tenantID))), Reply: saveOrder(d.DriveNoteDraft),
		Next: "Chưa ghi gì vào kho. Trả lời ngay bằng nguyên văn show, đủ từng dòng, không tóm tắt, không sửa chữ, không soạn thêm bản nào trong lượt này: người dùng chỉ đồng ý với những gì họ thấy. " +
			"Họ muốn đổi thì gọi lại với draft_id, mã sẽ khác. Không nói là đã lưu."}, nil
}

// zaloNoteText shows all that saving d will do, as the card in the app does.
// How to agree comes last: a message that was cut short cannot be agreed to.
func zaloNoteText(d drivekb.Draft, until time.Time) string {
	title := "Sửa ghi chú: "
	if d.IsNew {
		title = "Ghi chú mới: "
	}
	parts := []string{title + d.Path + "\nAi đọc được: " + noteReaders(d.After), strings.TrimSpace(d.Preview)}
	if !d.IsNew {
		parts[0] += "\nDòng + là thêm, dòng - là bỏ:"
	}
	for _, table := range []struct{ file, heading, line string }{
		{drivekb.VaultIndex, d.IndexHeading, d.IndexLine}, {drivekb.VaultMap, d.MapHeading, d.MapLine},
	} {
		if table.line != "" {
			parts = append(parts, fmt.Sprintf("Thêm vào %s, mục %s:\n%s", table.file, table.heading, table.line))
		}
	}
	return strings.Join(append(parts, "Ghi vào LOG.md:\n"+d.LogLine,
		fmt.Sprintf("Nhắn %s trước %s để lưu, hoặc nói chỗ cần đổi.", saveOrder(d.DriveNoteDraft), until.Format("15:04"))), "\n\n")
}

// save saves the drafts whose codes the person typed, and only those.
func (b secondBrain) save(ctx context.Context) (any, error) {
	drafts, err := b.vault.DraftsByCode(ctx, b.person.tenantID, b.person.userID, b.codes)
	if err != nil {
		return nil, err
	}
	results := []gin.H{}
	deadline := time.Now().Add(zaloSaveWait)
	for _, code := range b.codes {
		d, ok := draftOfCode(drafts, code)
		if !ok {
			results = append(results, gin.H{"code": code, "status": "not_found", "result": "Không có bản nào đang chờ với mã này, chưa lưu gì."})
			continue
		}
		if d.Status == models.NoteDraft {
			if d, err = b.vault.SaveDraft(ctx, b.person.tenantID, b.person.userID, d.ID, max(time.Second, time.Until(deadline))); err != nil {
				return nil, err
			}
		}
		state := b.draftState(d)
		state["code"] = code
		results = append(results, state)
	}
	if len(results) > 0 {
		return gin.H{"results": results, "next": "Báo người dùng đúng status và result của từng bản, không nói đã lưu khi status khác saved."}, nil
	}
	if drafts, err = b.vault.RecentDrafts(ctx, b.person.tenantID, b.person.userID, true, recentNoteDrafts); err != nil {
		return nil, err
	}
	var waiting []gin.H
	for _, d := range drafts {
		if state := b.draftState(d); state["status"] == noteWaiting {
			waiting = append(waiting, state)
		}
	}
	return gin.H{"status": "nothing_saved", "waiting": waiting, "next": "Tin này không có LƯU kèm mã số nên chưa lưu gì. " +
		"Muốn lưu bản nào thì người dùng phải tự nhắn reply_to_save của bản đó. Chưa có bản nào đang chờ thì soạn bằng second_brain_draft trước."}, nil
}

// draftOfCode finds the draft a code stands for: one that waits before one
// that is settled, then the newest.
func draftOfCode(drafts []models.DriveNoteDraft, code string) (found models.DriveNoteDraft, ok bool) {
	for _, d := range drafts {
		if d.Code == code && (!ok || (d.Status == models.NoteDraft && found.Status != models.NoteDraft)) {
			found, ok = d, true
		}
	}
	return found, ok
}
