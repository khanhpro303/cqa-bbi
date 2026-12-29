package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Training the second brain from a staff member's own Zalo chat with the bot.
// Zalo has no cards: the app puts the draft under the bot's reply and the
// person types the code at its end, "LƯU 4821". A draft that Zalo has no room
// for, or that needs a closer look, gets a link to the same card as in the app.
// The code reaches
// second_brain_save signed with the turn (agents.TurnSecondBrain), never as an
// argument, so the bot cannot agree in their place.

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
// things are now: the Zalo account is still theirs, they confirmed it, they
// have the right, and the company's agents work.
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
	// An admin says whose an account is, and could name the Owner for their own.
	chat := agents.PersonalChat{TenantID: p.TenantID, ChannelID: p.ChannelID, SenderID: p.ZaloUserID, UserID: person.userID}
	chatID, err := chat.Confirmed(ctx)
	if err == nil && chatID == "" {
		if chatID, err = chat.AskToConfirm(ctx); err == nil {
			err = confirmZaloToTrain(p.TenantID, chatID)
		}
	}
	return person, err
}

// confirmZaloToTrain sends the person to confirm their chat on the app.
func confirmZaloToTrain(tenantID, chatID string) error {
	link := agenttask.ConfirmZaloLink(tenantID, chatID)
	if link == "" {
		return appChatRefusal{"confirm_zalo", "Cần xác nhận Zalo này trên ứng dụng trước khi dùng second brain ở đây, nhưng công ty chưa đặt URL ứng dụng trong Cài đặt nên chưa có liên kết để gửi. Nhờ quản trị viên đặt rồi nhắn lại."}
	}
	return appChatRefusal{"confirm_zalo", "Chưa làm được, kho không thay đổi: người đang chat cần xác nhận một lần rằng Zalo này là của họ thì mới dùng được second brain ở đây. " +
		"Gửi họ nguyên văn liên kết này để mở, đăng nhập bằng tài khoản của chính họ và bấm xác nhận, xong nhắn lại yêu cầu: " + link}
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
		chat := agents.PersonalChat{TenantID: p.TenantID, ChannelID: p.ChannelID, SenderID: p.ZaloUserID, UserID: person.userID}
		b := secondBrain{vault: vault, person: person, inZalo: true, codes: p.SecondBrain.Codes, turn: p.SecondBrain.Turn,
			page:  agenttask.NoteDraftLink(p.TenantID, "") != "",
			told:  func(ctx context.Context) string { return agents.Told(ctx, chat, p.SecondBrain) },
			files: &zaloVaultFiles{chat: chat, p: p}}
		switch name {
		case agents.ToolSecondBrainRead:
			body, err = b.read(ctx, args)
		case agents.ToolSecondBrainDraft:
			body, err = b.draftOnZalo(ctx, args)
		case agents.ToolSecondBrainSave:
			body, err = b.saveOrDiscard(ctx, args)
		default:
			err = errSecondBrainArguments
		}
	}
	if errors.Is(err, drivekb.ErrNoNote) {
		err = errNotOnZalo
	}
	if err != nil {
		return erpMCPResult([]byte(vaultJSON(secondBrainError(tenantID, err))), true)
	}
	if read, ok := body.(agenttask.Result); ok { // a page of a sent file
		return erpMCPResult([]byte(read.Text), read.IsError)
	}
	return erpMCPResult([]byte(vaultJSON(body)), false)
}

// errNotOnZalo keeps the bot from writing again a note it was not shown. It says
// the same of one that does not exist.
var errNotOnZalo = appChatRefusal{"not_found", "Không có ghi chú này trong phần người dùng được xem ở đây. " +
	"Ghi chú chỉ dành cho một số người thì không hiện trên Zalo: mời họ nhắn ở Hỏi CQA, đừng tạo ghi chú mới thay thế."}

type zaloNoteDraft struct {
	Status  string `json:"status"`
	DraftID string `json:"draft_id"`
	Path    string `json:"path"`
	Readers string `json:"readers"`
	Next    string `json:"next"`
}

// zaloShowsDraft tells the bot what agents.ShowNoteDraft does. It never learns
// the code, which is of no use to it.
const zaloShowsDraft = "App tự gửi nguyên văn bản soạn này kèm mã để lưu ngay dưới câu trả lời của bạn. " +
	"Bạn chỉ viết một câu ngắn mời người dùng xem: không chép lại nội dung, không nhắc tới mã, không nói là đã lưu. Mỗi câu trả lời chỉ kèm được một bản, là bản sau cùng."

// zaloShowsLink is the same for a draft that is agreed to on a page.
const zaloShowsLink = "App tự gửi ngay dưới câu trả lời của bạn một liên kết để người dùng xem toàn bộ bản soạn và bấm Lưu trên trình duyệt. " +
	"Bạn chỉ viết một câu ngắn mời họ mở liên kết: không tự viết ra liên kết, không bảo họ nhắn LƯU, không nói là đã lưu. Mỗi câu trả lời chỉ kèm được một bản, là bản sau cùng."

func zaloShows(d models.DriveNoteDraft) string {
	if d.Code == models.NoteOnPage {
		return zaloShowsLink
	}
	return zaloShowsDraft
}

func (b secondBrain) draftOnZalo(ctx context.Context, args map[string]json.RawMessage) (any, error) {
	d, err := b.draft(ctx, args)
	if err != nil {
		return nil, err
	}
	return zaloNoteDraft{Status: noteWaiting, DraftID: d.ID, Path: d.Path, Readers: noteReaders(d.After),
		Next: "Chưa ghi gì vào kho. " + zaloShows(d.DriveNoteDraft) + " Người dùng muốn đổi thì gọi lại với draft_id."}, nil
}

// zaloNoteText shows all that saving d will do, as the card in the app does.
// How to agree comes last: a message that was cut short cannot be agreed to.
func (b secondBrain) zaloNoteText(d drivekb.Draft) string {
	head := "Sửa ghi chú: " + d.Path + "\nAi đọc được: " + noteReaders(d.After) + "\nDòng + là thêm, dòng - là bỏ:"
	if d.IsNew {
		head = "Ghi chú mới: " + d.Path + "\nAi đọc được: " + noteReaders(d.After)
	}
	parts := []string{head, strings.TrimSpace(d.Preview)}
	for _, table := range []struct{ file, heading, line string }{
		{drivekb.VaultIndex, d.IndexHeading, d.IndexLine}, {drivekb.VaultMap, d.MapHeading, d.MapLine},
	} {
		switch {
		case table.line == "":
		case table.heading == "":
			parts = append(parts, fmt.Sprintf("%s không có mục dạng danh sách nên app không tự thêm được. Sau khi lưu, cần thêm tay dòng:\n%s", table.file, table.line))
		default:
			parts = append(parts, fmt.Sprintf("Thêm vào %s, mục %s:\n%s", table.file, table.heading, table.line))
		}
	}
	until := d.ExpiresAt.In(agenttask.ScheduleZone(b.person.tenantID)).Format("15:04")
	return strings.Join(append(parts, "Ghi vào LOG.md:\n"+d.LogLine,
		fmt.Sprintf("Nhắn LƯU %s trước %s để lưu, hoặc nói chỗ cần đổi.", d.Code, until)), "\n\n")
}

// zaloNoteLink leads to the page that shows all that saving d will do.
func (b secondBrain) zaloNoteLink(d drivekb.Draft) string {
	head := "Sửa ghi chú: "
	if d.IsNew {
		head = "Ghi chú mới: "
	}
	head += d.Path + "\nAi đọc được: " + noteReaders(d.After)
	if !d.IsNew && !slices.Equal(d.TagsBefore, d.Tags) {
		head += "\nTrước đây: " + noteReaders(d.Before)
	}
	until := d.ExpiresAt.In(agenttask.ScheduleZone(b.person.tenantID)).Format("15:04")
	return head + "\n\n" + fmt.Sprintf("Bản này cần xem trên trình duyệt. Mở liên kết, đăng nhập bằng tài khoản của bạn, xem lại rồi bấm Lưu trước %s, hoặc nói chỗ cần đổi:\n%s",
		until, agenttask.NoteDraftLink(b.person.tenantID, d.ID))
}

// saveOrDiscard saves what the person typed the codes of, or drops the draft
// that they said they do not want.
func (b secondBrain) saveOrDiscard(ctx context.Context, args map[string]json.RawMessage) (any, error) {
	var in struct {
		Discard string `json:"discard"`
	}
	if !decodeToolArgs(args, &in) {
		return nil, errSecondBrainArguments
	}
	if in.Discard = strings.TrimSpace(in.Discard); in.Discard == "" {
		return b.save(ctx)
	}
	d, err := drivekb.GetDraft(ctx, b.person.tenantID, b.person.userID, in.Discard)
	// One made in the app is turned down there, on its card.
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && d.Code == "") {
		return nil, appChatRefusal{"not_found", "Không có bản soạn này. Lấy draft_id trong recent_drafts của second_brain_read."}
	}
	if err != nil {
		return nil, err
	}
	if slices.Contains(b.codes, d.Code) {
		return nil, appChatRefusal{"asked_to_save", "Chính tin này nhắn LƯU kèm mã của bản đó nên chưa bỏ. Hỏi lại người dùng muốn lưu hay bỏ."}
	}
	if d.Status == models.NoteDraft {
		dropped, err := drivekb.DropDraft(ctx, b.person.tenantID, b.person.userID, d.ID)
		if err != nil {
			return nil, err
		}
		if dropped {
			return gin.H{"status": "discarded", "path": d.Path, "result": "Đã bỏ bản soạn này, kho không thay đổi."}, nil
		}
		if d, err = drivekb.GetDraft(ctx, b.person.tenantID, b.person.userID, d.ID); err != nil {
			return nil, err
		}
	}
	// It was saved, replaced or out of time before: that is the answer.
	return b.draftState(d), nil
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
		var err error
		if d.Status == models.NoteDraft {
			var saved models.DriveNoteDraft
			if saved, err = b.vault.SaveDraft(ctx, b.person.tenantID, b.person.userID, d.ID, max(time.Second, time.Until(deadline))); err == nil {
				d = saved
			}
		}
		state := b.draftState(d)
		if err != nil {
			// It may have been written all the same, and those before it were.
			log.Printf("[second-brain] tenant %s: save draft %s: %v", b.person.tenantID, d.ID, err)
			state["status"], state["result"] = noteSaving, fmt.Sprintf("Chưa biết chắc %s đã lưu được chưa. Vài phút nữa hỏi lại để xem kết quả.", d.Path)
		}
		state["code"] = code
		results = append(results, state)
	}
	recent, err := b.vault.RecentDrafts(ctx, b.person.tenantID, b.person.userID, true, recentNoteDrafts)
	if err != nil {
		if len(results) == 0 {
			return nil, err
		}
		log.Printf("[second-brain] tenant %s: read the drafts that wait: %v", b.person.tenantID, err)
	}
	var waiting []gin.H
	for _, d := range recent {
		if state := b.draftState(d); state["status"] == noteWaiting && !slices.Contains(b.codes, d.Code) {
			waiting = append(waiting, state)
		}
	}
	if len(results) > 0 {
		out := gin.H{"results": results, "next": "Báo người dùng đúng status và result của từng bản, không nói đã lưu khi status khác saved."}
		if len(waiting) > 0 {
			out["waiting"], out["next"] = waiting, out["next"].(string)+" Còn bản đang chờ thì gọi second_brain_read với draft_id để app gửi cho họ xem."
		}
		return out, nil
	}
	return gin.H{"status": "nothing_saved", "waiting": waiting, "next": "Chưa lưu gì: app chỉ nhận dòng ghi đúng LƯU và mã số, không kèm chữ khác, và bỏ qua nó khi ngay trước đó là một câu không hoặc dòng sau có lời rút lại (khoan, đừng, sửa, nhầm, sai...). " +
		"Người dùng muốn lưu thì nhờ họ nhắn riêng một tin như vậy, với mã ghi ở cuối bản đó. Họ không còn thấy mã hoặc liên kết thì gọi second_brain_read với draft_id, app sẽ gửi lại. Chưa có bản nào đang chờ thì soạn bằng second_brain_draft trước."}, nil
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
