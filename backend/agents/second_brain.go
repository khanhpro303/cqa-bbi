package agents

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"golang.org/x/text/unicode/norm"
)

// Training the second brain: a member writes the company's vault of notes on
// Google Drive (package drivekb) by chat, by the vault's own rules. On the app
// they confirm a card, on Zalo they type a code.

// SecondBrainTools train the vault. The in-app chat has no use for the last
// one: its card is confirmed by a press.
var SecondBrainTools = []string{ToolSecondBrainRead, ToolSecondBrainDraft, ToolSecondBrainSave}

// IsSecondBrainTool reports whether name is one of them.
func IsSecondBrainTool(name string) bool { return slices.Contains(SecondBrainTools, name) }

// LoggedToolArgs are the arguments a run log keeps of a call. What a member
// writes into the vault stays there: colleagues who may not read the note read
// the log.
func LoggedToolArgs(tool string, args map[string]json.RawMessage) map[string]json.RawMessage {
	if !IsSecondBrainTool(tool) {
		return args
	}
	kept := map[string]json.RawMessage{}
	for _, name := range []string{"file", "note_id", "draft_id", "from"} {
		if value, ok := args[name]; ok && len(value) <= 200 {
			kept[name] = value
		}
	}
	return kept
}

// TurnSecondBrain is the grant of a turn on Zalo to train the vault; nil
// without the right to, without a connected folder, or while the company has
// its agents switched off. texts are the messages of the turn as they were
// typed, the first of them sent at first. As for TurnAssistants the caller has
// proven that they come from chat, and that its user is a current member.
func TurnSecondBrain(ctx context.Context, chat PersonalChat, texts []string, first time.Time) (*engine.SecondBrainGrant, error) {
	if chat.UserID == "" {
		return nil, nil
	}
	// Nearly everyone stops here, before anything else is read.
	may, err := MemberRights(ctx, chat.TenantID, chat.UserID)
	if err != nil || !may(models.PermSecondBrain, "w") {
		return nil, err
	}
	d, err := database(ctx)
	if err != nil {
		return nil, err
	}
	if on, err := agentswitch.Enabled(d, chat.TenantID); err != nil || !on {
		return nil, err
	}
	var folders int64
	if err := d.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ? AND enabled = ?", chat.TenantID, true).Count(&folders).Error; err != nil || folders == 0 {
		return nil, err
	}
	since, err := chat.linkedSince(ctx)
	if err != nil || first.Before(since) {
		return nil, err
	}
	return &engine.SecondBrainGrant{UserID: chat.UserID, Codes: saveCodes(texts), Turn: uuid.NewString()}, nil
}

// maxZaloReply is how long one message on Zalo may be, in UTF-16 units.
const maxZaloReply = 2000

// ShowNoteDraft puts the draft that waits for the person's yes under the reply
// of the turn that made it. The app does so and not the bot, so that what they
// agree to is word for word what will be saved. The code is only there: a draft
// that was never shown cannot be agreed to. Every other reply stays as it is.
func ShowNoteDraft(ctx context.Context, tenantID string, grant *engine.SecondBrainGrant, reply string) string {
	if grant == nil {
		return reply
	}
	var shown []string
	d, err := database(ctx)
	if err == nil {
		err = d.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND turn = ?", tenantID, grant.UserID, models.NoteDraft, grant.Turn).
			Order("updated_at DESC").Limit(1).Pluck("preview", &shown).Error
	}
	if err != nil {
		log.Printf("[second-brain] tenant %s: read the draft to show: %v", tenantID, err)
	}
	if len(shown) == 0 {
		return reply
	}
	if whole := strings.TrimSpace(reply + "\n\n" + shown[0]); len(utf16.Encode([]rune(whole))) <= maxZaloReply {
		return whole
	}
	return shown[0]
}

// saveOrder is a line that asks to save drafts and says nothing else, so that
// "đừng lưu 4821" never does.
var saveOrder = regexp.MustCompile(`^(?:lưu|luu)(?:\s+(?:mã|ma))?((?:[\s,]+\d{4})+)(?:\s+(?:nha|nhé|nhe|ạ|đi|luôn))*\s*[.!]*$`)

func saveCodes(texts []string) (codes []string) {
	for _, text := range texts {
		for line := range strings.Lines(text) {
			line = strings.ToLower(norm.NFC.String(strings.TrimSpace(line)))
			found := saveOrder.FindStringSubmatch(line)
			if found == nil {
				continue
			}
			for _, code := range strings.FieldsFunc(found[1], func(r rune) bool { return r < '0' || r > '9' }) {
				if !slices.Contains(codes, code) {
					codes = append(codes, code)
				}
			}
		}
	}
	return codes
}

// SecondBrainIntentRule adds to rule, what the 1:1 classifier already reads
// about the sender, that they train the vault: what they teach and "LƯU 4821"
// then reach the agent. Every other turn keeps rule as it is.
func SecondBrainIntentRule(tenantID, rule string, grant *engine.SecondBrainGrant) string {
	if grant == nil {
		return rule
	}
	return strings.TrimSpace(rule + "\n\n" + engine.TaskPromptText(tenantID, engine.PromptSecondBrainIntent))
}
