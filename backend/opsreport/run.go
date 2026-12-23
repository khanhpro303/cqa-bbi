package opsreport

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

// runTimeout bounds one report run, AI calls included.
const runTimeout = 20 * time.Minute

// Runner runs the report job. ask is replaced in tests.
type Runner struct {
	Ask AskFunc
	Now func() time.Time
	// Deliver sends to the job outputs; nil uses the real outputs.
	Deliver func(ctx context.Context, job models.Job, runID string, r *Report, reportID string) Delivery
}

// NewRunner builds the production runner.
func NewRunner(cfg *config.Config) *Runner {
	return &Runner{Ask: TaskAsker(cfg), Now: time.Now}
}

// Delivery counts output sends.
type Delivery struct {
	Sent   int      `json:"sent"`
	Failed int      `json:"failed"`
	Errors []string `json:"errors,omitempty"`
}

// Run builds, stores and sends one report for job. date (YYYY-MM-DD, may be
// empty) overrides the job's day setting; send=false only stores it (preview).
func (rn *Runner) Run(ctx context.Context, job models.Job, date string, send bool) (*models.JobRun, *models.OpsReport, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	now := rn.Now()
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: job.TenantID, StartedAt: now, Status: "running", Summary: "{}", CreatedAt: now}
	if err := db.DB.Create(&run).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to create job run: %w", err)
	}
	db.LogActivity(job.TenantID, "", "system", "job.run.started", "job", job.ID, fmt.Sprintf("Job '%s': bắt đầu báo cáo vận hành", job.Name), "", "")

	var channelIDs []string
	_ = json.Unmarshal([]byte(job.InputChannelIDs), &channelIDs)
	opts := ParseOptions(job.RulesConfig)
	report, err := Build(ctx, db.DB, rn.Ask, job.TenantID, channelIDs, opts, now, date)
	if err != nil {
		return rn.fail(job, &run, err)
	}
	data, err := json.Marshal(report)
	if err != nil {
		return rn.fail(job, &run, err)
	}
	stored := models.OpsReport{ID: pkg.NewUUID(), TenantID: job.TenantID, JobID: job.ID, JobRunID: run.ID, ReportDate: report.Date, Data: string(data), CreatedAt: rn.Now()}
	if err := db.DB.Create(&stored).Error; err != nil {
		return rn.fail(job, &run, fmt.Errorf("lưu báo cáo: %w", err))
	}

	var delivery Delivery
	if send {
		deliver := rn.Deliver
		if deliver == nil {
			deliver = DeliverToOutputs
		}
		delivery = deliver(ctx, job, run.ID, report, stored.ID)
	}

	status := "success"
	msg := fmt.Sprintf("Báo cáo ngày %s: %d hội thoại Zalo, %d Fanpage", report.Date, report.Zalo.Totals.Chats, activePages(report))
	if send {
		msg += fmt.Sprintf(", gửi %d/%d nơi nhận", delivery.Sent, delivery.Sent+delivery.Failed)
		if delivery.Sent == 0 && delivery.Failed > 0 {
			status = "error"
		}
	}
	summary, _ := json.Marshal(map[string]interface{}{
		"message":                msg,
		"report_id":              stored.ID,
		"report_date":            report.Date,
		"conversations_found":    report.Zalo.Totals.Chats,
		"conversations_analyzed": report.Zalo.Totals.AISummarized,
		"conversations_passed":   report.Zalo.Totals.Chats,
		"issues_found":           report.Zalo.Totals.OpenIssues + report.Zalo.Totals.ComplaintsOpen,
		"delivery":               delivery,
		"warnings":               report.Warnings,
	})
	finished := rn.Now()
	updates := map[string]interface{}{"status": status, "finished_at": &finished, "summary": string(summary)}
	if status == "error" {
		updates["error_message"] = "Không gửi được báo cáo: " + strings.Join(delivery.Errors, "; ")
		run.ErrorMessage = updates["error_message"].(string)
	}
	db.DB.Model(&run).Updates(updates)
	run.Status, run.FinishedAt, run.Summary = status, &finished, string(summary)
	db.DB.Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"last_run_at": &finished, "last_run_status": status, "updated_at": finished})
	db.LogActivity(job.TenantID, "", "system", "job.run.completed", "job", job.ID, fmt.Sprintf("Job '%s': %s", job.Name, msg), "", "")
	if status == "error" {
		return &run, &stored, fmt.Errorf("%s", run.ErrorMessage)
	}
	return &run, &stored, nil
}

func (rn *Runner) fail(job models.Job, run *models.JobRun, err error) (*models.JobRun, *models.OpsReport, error) {
	finished := rn.Now()
	db.DB.Model(run).Updates(map[string]interface{}{"status": "error", "finished_at": &finished, "error_message": err.Error()})
	run.Status, run.FinishedAt, run.ErrorMessage = "error", &finished, err.Error()
	db.DB.Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"last_run_at": &finished, "last_run_status": "error", "updated_at": finished})
	log.Printf("[opsreport] job %s failed: %v", job.ID, err)
	return run, nil, err
}

func activePages(r *Report) int {
	n := 0
	for _, p := range r.Messenger.Pages {
		if p.Conversations > 0 {
			n++
		}
	}
	return n
}

// ReportLink is the report page address for a stored report.
func ReportLink(tenantID, reportID string) string {
	base := strings.TrimRight(notifications.AppBaseURL(tenantID), "/")
	return fmt.Sprintf("%s/%s/ops-reports?id=%s", base, tenantpath.For(tenantID), reportID)
}

// imageSender is implemented by the Zalo group notifier.
type imageSender interface {
	SendImage(ctx context.Context, image []byte, filename string) error
}

// DeliverToOutputs sends the report to every output of the job: Zalo groups
// get each part as a message plus the Messenger chart image; Telegram gets
// the parts as messages; email gets one message. Every send is logged in the
// notification logs.
func DeliverToOutputs(ctx context.Context, job models.Job, runID string, r *Report, reportID string) Delivery {
	var d Delivery
	outputs, err := notifications.ParseOutputs(job.Outputs)
	if err != nil {
		d.Failed++
		d.Errors = append(d.Errors, "cấu hình nơi nhận lỗi: "+err.Error())
		return d
	}
	opts := ParseOptions(job.RulesConfig)
	reportLink := ReportLink(job.TenantID, reportID)
	parts := Messages(r, opts, reportLink)
	subject := "[CQA] Báo cáo vận hành ngày " + r.Date
	var chart []byte
	chartTried := false
	for _, out := range outputs {
		dest, err := notifications.ResolveDestination(ctx, job.TenantID, out)
		if err != nil {
			d.Failed++
			d.Errors = append(d.Errors, fmt.Sprintf("%s: %v", out.Type, err))
			notifications.LogJobNotification(job, runID, notifications.OutputChannelType(ctx, job.TenantID, out), dest.Recipient, subject, "", "failed", err.Error())
			continue
		}
		var sendErr error
		if out.Type == "email" {
			sendErr = dest.Notifier.Send(ctx, subject, ForOutput("email", strings.Join(parts, "\n\n")))
		} else {
			for _, part := range parts {
				if sendErr = dest.Notifier.Send(ctx, "", ForOutput(out.Type, part)); sendErr != nil {
					break
				}
			}
			if sendErr == nil && opts.chartImage() && r.Messenger.Included {
				if img, ok := dest.Notifier.(imageSender); ok {
					if !chartTried {
						chartTried = true
						chart, err = MessengerChart(r)
						if err != nil && err != ErrNoChartData {
							r.Warnings = append(r.Warnings, "không vẽ được biểu đồ: "+err.Error())
						}
					}
					if len(chart) > 0 {
						if err := img.SendImage(ctx, chart, "bao-cao-messenger-"+r.Date+".png"); err != nil {
							log.Printf("[opsreport] sending the Messenger chart for report %s failed: %s", reportID, personalzaloalerts.LogReason(err))
						}
					}
				}
			}
		}
		status, errMsg := "sent", ""
		if sendErr != nil {
			status, errMsg = "failed", sendErr.Error()
			d.Failed++
			d.Errors = append(d.Errors, fmt.Sprintf("%s %s: %v", out.Type, dest.Recipient, sendErr))
		} else {
			d.Sent++
		}
		notifications.LogJobNotification(job, runID, notifications.OutputChannelType(ctx, job.TenantID, out), dest.Recipient, subject, reportLink, status, errMsg)
	}
	return d
}
