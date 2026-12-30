package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/casework"
)

// QuotedWork is the work that a message replies to, by quoting what the bot
// sent about it, or names by its code in a group. Đồng nghiệp gets it with the
// message, so the agent updates that work without having to find it.
type QuotedWork struct {
	Work casework.ManagedWorkView
	Text string // the message
	// Files counts the files of the message that are now on the work.
	Files int
	// Unkept: the message has files that are not on the work.
	Unkept bool
	// Noted: the message is already in the history of the work, and Giver,
	// when someone else gave it, was Told.
	Noted bool
	Giver string
	Told  bool
}

// QuotedWorkNoted is what to answer when no agent could: that the messages of
// works a bot recorded were noted. It is empty when none was.
func QuotedWorkNoted(works []QuotedWork) string {
	var noted []string
	for _, quoted := range works {
		if quoted.Noted {
			noted = append(noted, workNotedAnswer(quoted.Work.CustomerCase, "", quoted.Giver, quoted.Told))
		}
	}
	return strings.Join(noted, "\n")
}

// ReadQuotedWork finds the work that reply, a message of userID to their
// Đồng nghiệp agent, answers. It is nil when the quoted message is not about a
// work the person sees on the board, or in a group about one of its works; the
// message then goes where it goes without an agent (AnswerInternalWorkAlert).
//
// The agent writes what the person reports; the files of the message, which no
// tool takes, are kept here. On work a bot recorded, the message is also noted
// here and the giver told, as everywhere else (AnswerInternalWorkAlert): such
// work has no assigner who gets reports.
func ReadQuotedWork(ctx context.Context, reply casework.AlertReply, userID string) (*QuotedWork, error) {
	reply.Text = strings.TrimSpace(RedactPersonalZaloSecrets(reply.Text))
	if userID == "" || reply.Text == "" && len(casework.NormalizeAttachments(reply.Attachments)) == 0 {
		return nil, nil
	}
	caseID, err := casework.AlertedWork(ctx, reply)
	if err != nil || caseID == "" {
		return nil, err
	}
	work, err := casework.GetBoardWork(ctx, casework.ManagedWorkScope{TenantID: reply.TenantID, UserID: userID, Group: reply.Group}, caseID)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, casework.ErrManagedForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the quoted work: %w", err)
	}
	if !work.Recorded() {
		return answerAssignedWork(ctx, reply, userID, work)
	}
	quoted := &QuotedWork{Work: work, Text: reply.Text}
	out, err := casework.RecordAlertReply(ctx, reply)
	if err != nil {
		return nil, err
	}
	if out.Status == casework.AlertReplyNoted {
		quoted.Noted, quoted.Files = true, len(casework.NormalizeAttachments(reply.Attachments))
		quoted.Giver, quoted.Told = informWorkGiver(ctx, out)
	}
	return quoted, nil
}

// ReadNamedWork is ReadQuotedWork for a work of the reply's group that the
// message, or the bot's message it quotes, names by its code.
func ReadNamedWork(ctx context.Context, reply casework.AlertReply, userID, code string) (*QuotedWork, error) {
	reply.Text = strings.TrimSpace(RedactPersonalZaloSecrets(reply.Text))
	if userID == "" || code == "" || reply.Group == nil {
		return nil, nil
	}
	found, err := casework.SearchManagedWork(ctx, casework.ManagedWorkScope{TenantID: reply.TenantID, UserID: userID, Group: reply.Group},
		casework.ManagedWorkQuery{Text: code, Limit: 50})
	if errors.Is(err, casework.ErrManagedForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the named work: %w", err)
	}
	for _, work := range found {
		if strings.EqualFold(work.DisplayRef(), code) {
			if work.Recorded() {
				return &QuotedWork{Work: work, Text: reply.Text, Unkept: len(casework.NormalizeAttachments(reply.Attachments)) > 0}, nil
			}
			return answerAssignedWork(ctx, reply, userID, work)
		}
	}
	return nil, nil
}

func answerAssignedWork(ctx context.Context, reply casework.AlertReply, userID string, work casework.ManagedWorkView) (*QuotedWork, error) {
	files, err := casework.SaveReplyAttachments(ctx, casework.ManagedWorkScope{TenantID: reply.TenantID, UserID: userID, Group: reply.Group},
		work.ID, reply.Attachments, reply.At)
	return &QuotedWork{Work: work, Text: reply.Text, Files: files}, err
}

// AppendQuotedWorkGuide adds to a staff agent's prompt the works that the
// turn's messages reply to, with how to handle them (AI Engine › Việc nội bộ).
func AppendQuotedWorkGuide(prompt, tenantID string, works []QuotedWork) string {
	if len(works) == 0 {
		return prompt
	}
	guide := BuildTaskPrompt(tenantID, PromptInternalWorkQuoted, map[string]string{"works": quotedWorkLines(tenantID, works)})
	return strings.TrimSpace(strings.TrimSpace(prompt) + "\n\n" + guide)
}

// AppendGroupWorkGuide adds to the agent's prompt what it does in a turn of an
// internal group that takes work updates: works are what sender's message is
// about (AI Engine › Việc nội bộ).
func AppendGroupWorkGuide(prompt, tenantID, sender string, works []QuotedWork, now time.Time) string {
	current, zone := DongNghiepNow(tenantID, now)
	sender = strings.Join(strings.Fields(sender), " ")
	if sender == "" {
		sender = "nhân viên đã xác thực"
	}
	guide := BuildTaskPrompt(tenantID, PromptInternalWorkGroup, map[string]string{
		"now": current, "timezone": zone, "sender": UntrustedText(sender), "works": quotedWorkLines(tenantID, works)})
	return strings.TrimSpace(strings.TrimSpace(prompt) + "\n\n" + guide)
}

func quotedWorkLines(tenantID string, works []QuotedWork) string {
	lines := make([]string, len(works))
	for i, quoted := range works {
		lines[i] = quoted.line(tenantID)
	}
	return strings.Join(lines, "\n")
}

func (q QuotedWork) line(tenantID string) string {
	work := q.Work
	parts := []string{"ref: " + work.DisplayRef(), "việc: " + UntrustedText(clipRunes(work.Title, 160)),
		"trạng thái: " + firstNonEmpty(dongNghiepStatusLabels[work.Status], work.Status)}
	if work.AssigneeName != "" {
		parts = append(parts, "phụ trách: "+UntrustedText(work.AssigneeName))
	}
	if work.DueAt != nil {
		location, _ := dongNghiepLocation(tenantID)
		parts = append(parts, "hạn: "+work.DueAt.In(location).Format("15:04 02/01/2006"))
	}
	if work.Recorded() {
		parts = append(parts, "bot tự ghi từ chat")
	}
	if q.Text != "" {
		parts = append(parts, "tin trả lời: "+UntrustedText(clipRunes(q.Text, 300)))
	}
	if q.Files > 0 {
		parts = append(parts, fmt.Sprintf("đã lưu %d tệp gửi kèm vào việc", q.Files))
	}
	if q.Unkept {
		parts = append(parts, "tệp gửi kèm chưa được lưu vào việc")
	}
	if q.Noted {
		note := "đã ghi chú tin này vào việc"
		switch {
		case q.Told:
			note += " và đã báo " + UntrustedText(q.Giver)
		case q.Giver != "":
			note += ", chưa nhắn được cho " + UntrustedText(q.Giver)
		}
		parts = append(parts, note)
	}
	return "- " + strings.Join(parts, " | ")
}
