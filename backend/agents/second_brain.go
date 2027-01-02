package agents

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/legalrag"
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
	for _, name := range []string{"file", "note_id", "draft_id", "discard", "from", "file_id", "page"} {
		if value, ok := args[name]; ok && len(value) <= 200 {
			kept[name] = value
		}
	}
	return kept
}

// trainsVault reports whether the user of c may train the vault now: they have
// the right to, the company's agents are switched on, and a folder is connected.
func (c PersonalChat) trainsVault(ctx context.Context) (bool, error) {
	// Nearly everyone stops here, before anything else is read.
	may, err := MemberRights(ctx, c.TenantID, c.UserID)
	if err != nil || !may(models.PermSecondBrain, "w") {
		return false, err
	}
	d, err := database(ctx)
	if err != nil {
		return false, err
	}
	if on, err := agentswitch.Enabled(d, c.TenantID); err != nil || !on {
		return false, err
	}
	var folders int64
	err = d.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ? AND enabled = ?", c.TenantID, true).Count(&folders).Error
	return err == nil && folders > 0, err
}

// TurnSecondBrain is the grant of a turn on Zalo to train the vault; nil
// without the right to, without a connected folder, or while the company has
// its agents switched off. texts are the messages of the turn as they were
// typed, the first of them sent at first and the last at last. As for
// TurnAssistants the caller has proven that they come from chat, and that its
// user is a current member.
func TurnSecondBrain(ctx context.Context, chat PersonalChat, texts []string, first, last time.Time) (*engine.SecondBrainGrant, error) {
	if chat.UserID == "" {
		return nil, nil
	}
	if trains, err := chat.trainsVault(ctx); err != nil || !trains {
		return nil, err
	}
	since, err := chat.linkedSince(ctx)
	if err != nil || first.Before(since) {
		return nil, err
	}
	all := strings.Join(texts, "\n")
	return &engine.SecondBrainGrant{UserID: chat.UserID, Codes: saveCodes(texts), Answered: len(ordersIn(all)) > 0, OnlyNote: onlyNotes(all), Turn: uuid.NewString(), At: first, Last: last}, nil
}

// AnswersNoteDraft reports whether text has the code of a draft that waits for
// the person grant names. The app showed it here and said until when, so the
// answer needs no opening keyword. Nearly every message stops at its words,
// before grant is asked for.
func AnswersNoteDraft(ctx context.Context, tenantID, text string, grant func() *engine.SecondBrainGrant) bool {
	codes := ordersIn(text)
	if len(codes) == 0 {
		return false
	}
	who := grant()
	if who == nil {
		return false
	}
	var waiting int64
	d, err := database(ctx)
	if err == nil {
		err = d.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND code IN ?", tenantID, who.UserID, models.NoteDraft, codes).
			Count(&waiting).Error
	}
	if err != nil {
		log.Printf("[second-brain] tenant %s: find the draft a message answers: %v", tenantID, err)
	}
	return waiting > 0
}

// SavesNoteNow reports whether text is nothing but the order to save a draft
// that waits for the person grant names. There is no more to come that the
// answer could need, so no channel waits for further messages before it works.
func SavesNoteNow(ctx context.Context, tenantID, text string, grant func() *engine.SecondBrainGrant) bool {
	return onlyNotes(text) && AnswersNoteDraft(ctx, tenantID, text, grant)
}

// SaveOrders are the words that save the drafts which wait for the person of
// grant, as each says at its end, for a chat that collects messages and has to
// know after which there are no more to come.
func SaveOrders(ctx context.Context, tenantID string, grant *engine.SecondBrainGrant) (orders []string) {
	if grant == nil {
		return nil
	}
	var codes []string
	d, err := database(ctx)
	if err == nil {
		err = d.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND code NOT IN ?", tenantID, grant.UserID, models.NoteDraft, []string{"", models.NoteOnPage}).
			Order("created_at DESC").Limit(10).Pluck("code", &codes).Error
	}
	if err != nil {
		log.Printf("[second-brain] tenant %s: find the drafts that wait: %v", tenantID, err)
	}
	for _, code := range codes {
		for _, order := range []string{"lưu " + code, "luu " + code} {
			orders = append(orders, order, "ok "+order, order+" nhé", order+" nha", order+" đi")
		}
	}
	return orders
}

// WithoutNoteAnswer splits off the lines of text that are about saving a note
// draft of userID, for whoever takes the rest as the answer to something else.
// It is wider than what saves: neither the exact words are needed, nor a draft
// that still waits or the right to save it.
func WithoutNoteAnswer(ctx context.Context, tenantID, userID, text string) (rest string, found bool) {
	var others, codes []string
	for line := range strings.Lines(text) {
		if of := savesNote(line); len(of) > 0 {
			codes = append(codes, of...)
		} else {
			others = append(others, line)
		}
	}
	if len(codes) == 0 {
		return text, false
	}
	var drafts int64
	d, err := database(ctx)
	if err == nil {
		err = d.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND code <> ?", tenantID, userID, "").
			Where("status = ? OR code IN ?", models.NoteDraft, codes).Count(&drafts).Error
	}
	if err != nil { // when in doubt it answers nothing else
		log.Printf("[second-brain] tenant %s: find the draft a message is about: %v", tenantID, err)
	} else if drafts == 0 {
		return text, false
	}
	return strings.TrimSpace(strings.Join(others, "")), true
}

// maxZaloReply is how long one message on Zalo may be, in UTF-16 units.
const maxZaloReply = 2000

// NoteDraftText is the draft that waits for the person's yes, as the app shows
// it under the reply of the turn that made it; "" for every other turn. The app
// does so and not the bot, so that what they agree to is word for word what
// will be saved. The code is only there: a draft that was never shown cannot be
// agreed to.
func NoteDraftText(ctx context.Context, tenantID string, grant *engine.SecondBrainGrant) string {
	if grant == nil {
		return ""
	}
	var shown []string
	d, err := database(ctx)
	if err == nil {
		err = d.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ? AND turn = ?", tenantID, grant.UserID, models.NoteDraft, grant.Turn).
			Order("updated_at DESC").Limit(1).Pluck("COALESCE(NULLIF(notice, ''), preview)", &shown).Error
	}
	if err != nil {
		log.Printf("[second-brain] tenant %s: read the draft to show: %v", tenantID, err)
	}
	if len(shown) == 0 {
		return ""
	}
	return shown[0]
}

// NoteTurnFailed is what a person who trains the vault is told when the agent
// did not get to an answer, in place of silence or of passing on what they
// wrote to a colleague. grant is that of the turn.
func NoteTurnFailed(grant *engine.SecondBrainGrant) string {
	if grant != nil && len(grant.Codes) > 0 {
		// The save may have gone through before the agent failed.
		return "Dạ, em chưa báo được kết quả lưu ghi chú vì hệ thống đang chậm. Anh/chị nhắn \"ghi chú vừa rồi lưu xong chưa\" để em xem lại, chưa cần soạn lại ạ."
	}
	return "Dạ, em chưa làm xong yêu cầu này vì quá thời gian chờ hoặc hệ thống đang lỗi. Anh/chị nhắn lại giúp em, nội dung dài thì chia thành từng phần nhỏ ạ."
}

// NoteTextTooLong is what they are told of a message that personal Zalo cannot
// hand on.
const NoteTextTooLong = "Dạ, tin này dài quá 2.000 ký tự nên em chưa đọc được. Anh/chị chia thành vài tin ngắn hơn, gửi hết rồi nhắn \"soạn giúp em\" ạ."

const (
	// replyWasCut ends a reply that gave way to the draft under it.
	replyWasCut = "…\n(Câu trả lời dài quá nên phải cắt ở đây. Nhắn lại câu hỏi để xem đủ.)"
	// NoteDraftWaits tells of a draft that a reply has no room for.
	NoteDraftWaits = "Bản ghi chú cũng đã soạn xong, chưa lưu. Nhắn \"xem bản ghi chú\" để xem và lưu."
)

// AddNoteDraft puts draft under reply in one message. The draft stays whole: a
// reply that leaves it too little room is cut.
func AddNoteDraft(reply, draft string) string {
	if draft == "" {
		return reply
	}
	units := func(text string) int { return len(utf16.Encode([]rune(text))) }
	reply = strings.TrimSpace(reply)
	if whole := strings.TrimSpace(reply + "\n\n" + draft); units(whole) <= maxZaloReply {
		return whole
	}
	room := maxZaloReply - units("\n\n"+draft) - units(replyWasCut)
	for i, r := range reply {
		if room -= utf16.RuneLen(r); room < 0 {
			reply = strings.TrimSpace(reply[:i])
			break
		}
	}
	if reply == "" {
		return draft
	}
	return reply + replyWasCut + "\n\n" + draft
}

// ShowNoteDraft is AddNoteDraft with the draft of the turn. Every other reply
// stays as it is.
func ShowNoteDraft(ctx context.Context, tenantID string, grant *engine.SecondBrainGrant, reply string) string {
	return AddNoteDraft(reply, NoteDraftText(ctx, tenantID, grant))
}

// yesWord is what people say before what they agree to.
const yesWord = `(?:ok|oke|okay|okie|oki|ừ|ừm|uh|um|à|dạ|vâng|vang|được|đồng ý|dong y|chốt|chot|em|bạn)`

// bareYes is a line of nothing but such words.
var bareYes = regexp.MustCompile(`^(?:` + yesWord + `[\s,.!:]*)+$`)

// saveOrder is a line that asks to save drafts and says nothing else, so that
// "đừng lưu 4821" and "lưu 4821 không?" never do. The words that may stand
// around the codes change nothing about that.
var saveOrder = regexp.MustCompile(`^(?:` + yesWord + `[\s,.!:]+)*` +
	`(?:lưu|luu)(?:[\s:]+(?:giúp|giup|hộ|cho|anh|chị|em|mình|minh|tôi|toi|cả|hai|bản|ban|ghi|chú|mã|ma|số|so))*[\s:]*` +
	`(\d{4}(?:(?:[\s,;&+]|và|va)+\d{4})*)` +
	`(?:[\s,]+(?:nha|nhá|nhé|nhe|ạ|đi|di|luôn|luon|ngay|giúp|giup|hộ|cho|với|voi|anh|chị|em|mình|minh|tôi|toi|bạn|ban|cảm ơn|cám ơn|cam on))*` +
	`[\s.!👍👌🙏👏💯✅❤😊🙂😀😄😁🥰😍\p{Sk}\x{FE0F}]*$`)

// takenBack is a line, down to its words, that stops what was just agreed to:
// it says so anywhere, or starts with a no. Without accents only what can hardly
// mean anything else counts: "cho" and "dung" are other words too. When in doubt
// nothing is saved, and the person is told how to agree.
var takenBack = regexp.MustCompile(` (?:đừng|dừng|khoan|chờ|đợi|thôi|huỷ|hủy|sửa|sua|nhầm|lộn|sai|khỏi|từ từ|bỏ đi|bỏ bản|đổi (?:ý|lại|thành|sang|giúp|chỗ)|doi y|` +
	`(?:không|khong|ko|k|hông|chưa|chua) (?:muốn|muon|đồng ý|dong y|cần|can)|` +
	`(?:không|khong|ko|k|hông|chưa|chua|dung|huy) (?:lưu|luu)|(?:được|đc|dc) (?:không|khong|ko|k|chưa|chua)) |` +
	`^ (?:(?:à|ờ|ừ|ủa|ơ|ấy|dạ|em|bạn|anh|chị|chi|mình|minh|tôi|toi) )*(?:không|khong|ko|hông|k|chưa|chua|đổi) |` +
	`^ (?:(?:à|ờ|ừ|ủa|ơ|ấy|dạ) )*(?:huy|thoi) `)

// refusal is a line that is no more than a no: what comes right after it is what
// the person does not want.
var refusal = regexp.MustCompile(`^ (?:(?:à|ờ|ừ) )*(?:đừng|đừng có|không|khong|ko|chưa|chua) $`)

// codesOf are the codes of the drafts that line asks to save.
func codesOf(line string) []string {
	found := saveOrder.FindStringSubmatch(strings.ToLower(norm.NFC.String(strings.TrimSpace(line))))
	if found == nil {
		return nil
	}
	return strings.FieldsFunc(found[1], func(r rune) bool { return r < '0' || r > '9' })
}

// ordersIn are the codes that text asks to save, taken back or not.
func ordersIn(text string) (codes []string) {
	for line := range strings.Lines(text) {
		codes = append(codes, codesOf(line)...)
	}
	return codes
}

// onlyNotes reports whether text is about saving drafts and says nothing else,
// a yes in a line of its own aside: that is no yes to anything but the drafts.
func onlyNotes(text string) bool {
	found := false
	for line := range strings.Lines(text) {
		switch line = strings.ToLower(norm.NFC.String(strings.TrimSpace(line))); {
		case len(savesNote(line)) > 0:
			found = true
		case line != "" && !bareYes.MatchString(line):
			return false
		}
	}
	return found
}

// saveWord is the word for saving, noteThat ("lưu ý") is another one.
var (
	saveWord = regexp.MustCompile(`(?:^|[^\pL])(?:lưu|luu)(?:[^\pL]|$)`)
	noteThat = regexp.MustCompile(`(?:lưu|luu)\s+(?:ý|y)(?:[^\pL]|$)`)
)

// savesNote are the numbers that may be codes of drafts, in a line that says
// anything about saving.
func savesNote(line string) (codes []string) {
	line = strings.ToLower(norm.NFC.String(line))
	if !saveWord.MatchString(noteThat.ReplaceAllString(line, " ")) {
		return nil
	}
	for _, digits := range strings.FieldsFunc(line, func(r rune) bool { return r < '0' || r > '9' }) {
		if len(digits) == 4 {
			codes = append(codes, digits)
		}
	}
	return codes
}

// saveCodes are the codes that the messages of a turn agree to. Those that a
// later line takes back are gone, and so are those right after a bare no.
func saveCodes(texts []string) (codes []string) {
	refused := false // by the line before
	for _, text := range texts {
		for line := range strings.Lines(text) {
			line = strings.ToLower(norm.NFC.String(line))
			words := " " + strings.Join(strings.FieldsFunc(line, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") + " "
			if words == "  " {
				continue
			}
			asked := codesOf(line)
			switch {
			case len(asked) > 0 && !refused:
				for _, code := range asked {
					if !slices.Contains(codes, code) {
						codes = append(codes, code)
					}
				}
			case len(asked) > 0, takenBack.MatchString(words):
				codes = nil
			}
			refused = refusal.MatchString(words)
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

// StaffDriveIntentRule adds to rule that the sender's questions about the
// company are for an agent of theirs that searches the vault. No agent that
// serves customers has that tool, so their turns keep rule as it is.
func (p Plan) StaffDriveIntentRule(tenantID, rule string) string {
	return p.staffToolIntentRule(tenantID, rule, ToolSearchDrive, engine.PromptStaffDriveIntent)
}

// StaffLawIntentRule does so for their questions about the law, while this
// server has the store of it.
func (p Plan) StaffLawIntentRule(tenantID, rule string) string {
	if !legalrag.Configured() {
		return rule
	}
	return p.staffToolIntentRule(tenantID, rule, ToolSearchLaw, engine.PromptStaffLawIntent)
}

func (p Plan) staffToolIntentRule(tenantID, rule, tool, prompt string) string {
	has := func(a Agent) bool { return a.HasTool(tool) }
	if p.Mode != ModeAgent || !has(p.Selection.Agent) && !slices.ContainsFunc(p.Selection.Candidates, has) {
		return rule
	}
	return strings.TrimSpace(rule + "\n\n" + engine.TaskPromptText(tenantID, prompt))
}
