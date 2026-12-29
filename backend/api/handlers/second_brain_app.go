package handlers

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Training the second brain from the in-app chat, on the web and on Telegram:
// the draft is a card, and a press on it saves exactly what it shows.

// appSaveWait is how long a press waits for Google Drive. Saving goes on
// without it.
const appSaveWait = 75 * time.Second

func appChatSecondBrainTools(texts engine.ToolTexts) []ai.ToolSpec {
	var out []ai.ToolSpec
	for _, tool := range wordTools(texts, secondBrainTools(false)) {
		out = append(out, ai.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema})
	}
	return out
}

func appChatSecondBrain(person workspacePerson) (secondBrain, error) {
	vault, err := openNoteVault()
	return secondBrain{vault: vault, person: person}, err
}

func readAppChatSecondBrain(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) native.ToolResult {
	b, err := appChatSecondBrain(person)
	var body any
	if err == nil {
		body, err = b.read(ctx, args)
	}
	if err != nil {
		return appChatResult(secondBrainError(person.tenantID, err), true)
	}
	return native.ToolResult{Text: vaultJSON(body)}
}

func prepareAppChatNote(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, error) {
	b, err := appChatSecondBrain(person)
	if err != nil {
		return appChatDraft{}, err
	}
	d, err := b.draft(ctx, args)
	if err != nil {
		return appChatDraft{}, err
	}
	return appChatDraft{Arguments: json.RawMessage(`{}`), RefID: d.ID, Card: appChatNoteCard(d)}, nil
}

// appChatNoteCard shows all that saving d will do.
func appChatNoteCard(d drivekb.Draft) appChatCard {
	card := appChatCard{Subject: d.Path, Body: d.Preview}
	card.code("note_action", map[bool]string{true: "create", false: "edit"}[d.IsNew])
	if !d.IsNew && !slices.Equal(d.TagsBefore, d.Tags) {
		card.readers("note_readers_before", d.Before)
	}
	card.readers("note_readers", d.After)
	for _, warning := range draftWarnings(d) {
		card.code("note_warning", warning)
	}
	card.add("index_line", tableLine(d.IndexHeading, d.IndexLine))
	card.add("moc_line", tableLine(d.MapHeading, d.MapLine))
	card.add("log_line", d.LogLine)
	return card
}

func tableLine(heading, line string) string {
	if line == "" {
		return ""
	}
	if heading == "" {
		heading = "File này không có mục dạng danh sách nên app không tự thêm được. Sau khi lưu, cần thêm tay dòng:"
	}
	return heading + "\n" + line
}

// readers says who may read a note, in words the app has for each audience.
func (c *appChatCard) readers(key string, rights []models.KnowledgeAccessTag) {
	var departments []string
	for _, right := range rights {
		switch right.Audience {
		case models.AccessDepartment:
			departments = append(departments, right.Departments...)
		default:
			c.code(key, right.Audience)
		}
	}
	slices.Sort(departments)
	c.add(key+"_departments", strings.Join(slices.Compact(departments), ", "))
	if len(rights) == 0 {
		c.code(key, "nobody")
	}
}

// draftWarnings are what a person should notice before they agree.
func draftWarnings(d drivekb.Draft) (out []string) {
	if slices.ContainsFunc(d.After, func(right models.KnowledgeAccessTag) bool { return right.Audience == models.AccessExternal }) {
		out = append(out, "customers")
	}
	if d.Wider && !d.IsNew {
		out = append(out, "wider")
	}
	if d.Locked {
		out = append(out, "locked")
	}
	return out
}

func runAppChatNote(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	b, err := appChatSecondBrain(person)
	if err != nil {
		log.Printf("[second-brain] action %s: %v", action.ID, err)
		return appChatAgain()
	}
	d, err := b.vault.SaveDraft(ctx, person.tenantID, person.userID, action.RefID, appSaveWait)
	if err != nil {
		log.Printf("[second-brain] action %s: %v", action.ID, err)
		return appChatAgain() // a second press goes on with the same draft
	}
	switch state := noteState(d, time.Now()); state.name {
	case noteSaved:
		return appChatDone(state.text)
	case noteSaving:
		return appChatOutcome{Status: appchat.Unknown, Text: state.text}
	default:
		return appChatRefused(state.text)
	}
}

// appChatNoteDismissed forgets the draft of a card that was turned down.
func appChatNoteDismissed(ctx context.Context, action models.AppChatAction) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if _, err := drivekb.DropDraft(ctx, action.TenantID, action.UserID, action.RefID); err != nil {
		log.Printf("[second-brain] action %s: drop its draft: %v", action.ID, err)
	}
}

// withCards leaves out the drafts that wait on a card which is gone, with the
// question that was asked again or the chat that was deleted: nobody can agree
// to them any more. Those made on Zalo wait there, without a card.
func (b secondBrain) withCards(ctx context.Context, drafts []models.DriveNoteDraft) ([]models.DriveNoteDraft, error) {
	onCard := func(d models.DriveNoteDraft) bool { return d.Status == models.NoteDraft && d.Code == "" }
	var ids, asked []string
	for _, d := range drafts {
		if onCard(d) {
			ids = append(ids, d.ID)
		}
	}
	if len(ids) == 0 || db.DB == nil {
		return drafts, nil
	}
	err := db.DB.WithContext(ctx).Model(&models.AppChatAction{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND ref_id IN ?",
		b.person.tenantID, b.person.userID, appchat.Pending, ids).Pluck("ref_id", &asked).Error
	return slices.DeleteFunc(drafts, func(d models.DriveNoteDraft) bool { return onCard(d) && !slices.Contains(asked, d.ID) }), err
}
