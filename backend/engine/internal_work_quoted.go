package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/casework"
)

// QuotedWork is the work that a private message replies to, by quoting what
// the bot sent about it. Đồng nghiệp gets it with the message, so the agent
// updates that work without having to find it.
type QuotedWork struct {
	Work casework.ManagedWorkView
	Text string // the message
	// Files counts the files of the message that are now on the work.
	Files int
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
// work the person sees on the board; the message then goes where it goes
// without an agent (AnswerInternalWorkAlert).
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
	scope := casework.ManagedWorkScope{TenantID: reply.TenantID, UserID: userID}
	quoted := &QuotedWork{Text: reply.Text}
	quoted.Work, err = casework.GetBoardWork(ctx, scope, caseID)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, casework.ErrManagedForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the quoted work: %w", err)
	}
	if !quoted.Work.Recorded() {
		quoted.Files, err = casework.SaveReplyAttachments(ctx, scope, caseID, reply.Attachments, reply.At)
		return quoted, err
	}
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

// AppendQuotedWorkGuide adds to a staff agent's prompt the works that the
// turn's messages reply to, with how to handle them (AI Engine › Việc nội bộ).
func AppendQuotedWorkGuide(prompt, tenantID string, works []QuotedWork) string {
	if len(works) == 0 {
		return prompt
	}
	lines := make([]string, len(works))
	for i, quoted := range works {
		lines[i] = quoted.line(tenantID)
	}
	guide := BuildTaskPrompt(tenantID, PromptInternalWorkQuoted, map[string]string{"works": strings.Join(lines, "\n")})
	return strings.TrimSpace(strings.TrimSpace(prompt) + "\n\n" + guide)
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
