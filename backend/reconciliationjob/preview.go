package reconciliationjob

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

// RecipientCheck says whether one recipient can receive a file now.
type RecipientCheck struct {
	Key        string `json:"key"`
	Code       string `json:"code"`
	OK         bool   `json:"ok"`
	ReasonCode string `json:"reason_code,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// SenderCheck validates the sending channel or email route of cfg, as a
// run would. It returns the reconciliation mode for Zalo senders.
func (rn *Runner) SenderCheck(ctx context.Context, tenantID string, sender Sender) (string, error) {
	rn.withDefaults()
	r := &round{rn: rn, ctx: ctx, job: models.Job{TenantID: tenantID}, cfg: Config{Sender: sender}}
	if err := r.prepareSender(); err != nil {
		return "", err
	}
	return r.senderMode, nil
}

// CheckRecipient checks one recipient's rights (no Drive access).
func (rn *Runner) CheckRecipient(ctx context.Context, tenantID string, sender Sender, rc Recipient) RecipientCheck {
	rn.withDefaults()
	out := RecipientCheck{Key: rc.Key(), Code: rc.Code}
	var err error
	if sender.Kind == SenderEmail {
		err = rn.codeManaged(ctx, rn.db(), tenantID, rc.Code)
	} else {
		_, err = rn.authorize(ctx, rn.db(), tenantID, sender.ChannelID,
			reconciliation.ScheduledRecipient{Via: rc.Via, CustomerID: rc.CustomerID, CRMGroupID: rc.GroupID, CustomerCode: rc.Code})
	}
	if err != nil {
		out.ReasonCode, out.Reason = reconciliation.ScheduledReason(err)
		return out
	}
	out.OK = true
	return out
}

// Preview is what one customer would receive on sendDate.
type Preview struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Period      string `json:"period"`
	SendDate    string `json:"send_date"`
	Filename    string `json:"filename,omitempty"`
	FileProblem string `json:"file_problem,omitempty"`
	Subject     string `json:"subject,omitempty"`
	Message     string `json:"message"`
	Source      string `json:"source"`
	Warning     string `json:"warning,omitempty"`
	Blocked     string `json:"blocked,omitempty"`
}

// PreviewRecipient finds the file and writes the message for one recipient
// without sending anything. AI mode calls the model (and logs its cost).
func (rn *Runner) PreviewRecipient(ctx context.Context, tenantID string, cfg Config, index int, sendDate time.Time) (Preview, error) {
	rn.withDefaults()
	if index < 0 || index >= len(cfg.Recipients) {
		return Preview{}, errors.New("chọn khách để xem thử")
	}
	rc := cfg.Recipients[index]
	year, month := cfg.Period.FileMonth(sendDate)
	r := &round{rn: rn, ctx: ctx, job: models.Job{TenantID: tenantID}, cfg: cfg, mode: ModeCheck,
		sendDate: sendDate, year: year, month: month}
	p := Preview{Code: rc.Code, Period: r.period(), SendDate: sendDate.Format("02/01/2006")}
	if check := rn.CheckRecipient(ctx, tenantID, cfg.Sender, rc); !check.OK {
		p.Blocked = check.Reason
	}
	if rn.sourceReady(tenantID) {
		if info, problem := r.lookupFile(rc.Code); problem != nil {
			p.FileProblem = problem.reason
		} else {
			p.Filename = info.Filename
		}
	} else {
		p.FileProblem = "Máy chủ chưa bật nguồn file đối soát trên Google Drive."
	}
	email := cfg.Sender.Kind == SenderEmail
	l := r.letter(rc, email)
	p.Name = l.Name
	msg := rn.compose(ctx, cfg.Message.Mode, cfg.Message.ExtraInstructions, l)
	p.Subject, p.Message, p.Source, p.Warning = msg.Subject, msg.Text, msg.Source, msg.Warning
	return p, nil
}

// RunPlan lists the next sends with the month of their file.
type RunPlan struct {
	At     time.Time `json:"at"`
	Period string    `json:"period"`
}

// Plan returns the next n sends of cfg in loc.
func Plan(cfg Config, now time.Time, n int) []RunPlan {
	out := []RunPlan{}
	for _, at := range cfg.Schedule.NextRuns(now, n) {
		y, m := cfg.Period.FileMonth(at)
		out = append(out, RunPlan{At: at, Period: fmt.Sprintf("%02d/%d", m, y)})
	}
	return out
}

// Location is the tenant's time zone.
func (rn *Runner) Location(tenantID string) *time.Location {
	rn.withDefaults()
	return rn.location(tenantID)
}

// Today is now in the tenant's time zone.
func (rn *Runner) Today(tenantID string) time.Time {
	rn.withDefaults()
	return rn.Now().In(rn.location(tenantID))
}
