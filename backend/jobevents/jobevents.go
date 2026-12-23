// Package jobevents runs "Tác vụ AI" jobs whose schedule is an event instead
// of a clock: when something happens (a SePay bank transfer arrives, …) every
// active job of the matching type that wants it sends a notice to the job's
// usual outputs (Zalo group, Telegram, email), the same outputs the analysis
// jobs already use.
//
// A source of events registers a Spec (which job type listens, how a job
// filters events, how the notice reads) and calls Fire for each event. Fire
// sends each event to each job at most once: a delivery row keyed by (job,
// event type, event key) is inserted before sending, and only the request
// that inserted it sends.
package jobevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ScheduleType is the job schedule_type of event-triggered jobs.
const ScheduleType = "event"

// Delivery statuses.
const (
	StatusSending = "sending" // inserted, outcome not recorded (crash or still running)
	StatusSent    = "sent"
	StatusPartial = "partial" // some outputs failed
	StatusFailed  = "failed"
)

// Event is one thing that happened in a tenant.
type Event struct {
	TenantID string
	Type     string // e.g. "sepay.transaction"
	Key      string // stable id of the event within its type (≤ 100 chars)
	Data     any
	// Test marks a sample event sent from the job page; it is never recorded.
	Test bool
}

// Message is the notice for one output.
type Message struct {
	Subject string
	Body    string
	// Data is for the spec's own Sent hook; it is not sent.
	Data any
}

// Spec connects one job type to one event type.
type Spec struct {
	JobType   string
	EventType string
	// Match reports whether the job's filters accept the event.
	Match func(job models.Job, ev Event) bool
	// Render builds the notice for an output type ("zalo", "telegram", "email").
	Render func(ctx context.Context, job models.Job, ev Event, outputType string) Message
	// Sent, when set, is told of every real notice that reached an output.
	Sent func(ctx context.Context, job models.Job, ev Event, output notifications.OutputConfig, msg Message, receipt Receipt)
	// Load rebuilds an event from its key, for a manual resend.
	Load func(ctx context.Context, database *gorm.DB, tenantID, key string) (Event, error)
}

var (
	specsMu sync.RWMutex
	specs   = map[string]Spec{} // by job type
)

// Register adds a spec. Called once at startup by each event source.
func Register(spec Spec) {
	specsMu.Lock()
	defer specsMu.Unlock()
	specs[spec.JobType] = spec
}

// SpecFor returns the spec of a job type.
func SpecFor(jobType string) (Spec, bool) {
	specsMu.RLock()
	defer specsMu.RUnlock()
	s, ok := specs[jobType]
	return s, ok
}

func jobTypesFor(eventType string) []string {
	specsMu.RLock()
	defer specsMu.RUnlock()
	var out []string
	for jobType, s := range specs {
		if s.EventType == eventType {
			out = append(out, jobType)
		}
	}
	sort.Strings(out)
	return out
}

// Receipt says where one message went. Recipient is what the notification log
// shows; SentMessage is empty for outputs that do not report their messages.
type Receipt struct {
	Recipient string
	notifications.SentMessage
}

// Sender sends one message to one output. Tests replace it.
type Sender func(ctx context.Context, tenantID string, output notifications.OutputConfig, msg Message) (Receipt, error)

// DefaultSender resolves the output like the job dispatcher does and sends.
func DefaultSender(ctx context.Context, tenantID string, output notifications.OutputConfig, msg Message) (Receipt, error) {
	destination, err := notifications.ResolveDestination(ctx, tenantID, output)
	if err != nil {
		return Receipt{Recipient: destination.Recipient}, err
	}
	receipt := Receipt{Recipient: destination.Recipient}
	if tracked, ok := destination.Notifier.(notifications.TrackedNotifier); ok {
		receipt.SentMessage, err = tracked.SendTracked(ctx, msg.Subject, msg.Body)
		return receipt, err
	}
	return receipt, destination.Notifier.Send(ctx, msg.Subject, msg.Body)
}

// Dispatcher fires events at jobs.
type Dispatcher struct {
	DB   *gorm.DB
	Send Sender
	Now  func() time.Time
	// Log records one output send (NotificationLog); nil skips it.
	Log func(job models.Job, deliveryID, channelType, recipient, subject, body, status, errMsg string)
}

// SendFunc is the Sender of NewDispatcher. Tests of other packages replace it.
var SendFunc Sender = DefaultSender

// NewDispatcher uses the real outputs and notification logs.
func NewDispatcher(database *gorm.DB) *Dispatcher {
	return &Dispatcher{DB: database, Send: SendFunc, Now: time.Now, Log: notifications.LogJobNotification}
}

// Outcome is what one job did with one event.
type Outcome struct {
	JobID    string
	JobName  string
	Status   string // sent | partial | failed | duplicate
	Sent     int
	Outputs  int
	Errors   []string
	Delivery string
}

// Fire hands ev to every active event job of the tenant that listens to its
// type and accepts it. An error means the jobs could not be read; per-output
// failures are reported in the outcomes and on the delivery rows.
func (d *Dispatcher) Fire(ctx context.Context, ev Event) ([]Outcome, error) {
	if ev.TenantID == "" || ev.Type == "" || ev.Key == "" {
		return nil, errors.New("jobevents: event needs tenant, type and key")
	}
	if len(ev.Key) > 100 {
		return nil, errors.New("jobevents: event key too long")
	}
	jobTypes := jobTypesFor(ev.Type)
	if len(jobTypes) == 0 {
		return nil, nil
	}
	var jobs []models.Job
	if err := d.DB.WithContext(ctx).
		Where("tenant_id = ? AND is_active = ? AND schedule_type = ? AND job_type IN ?", ev.TenantID, true, ScheduleType, jobTypes).
		Order("created_at, id").Find(&jobs).Error; err != nil {
		return nil, fmt.Errorf("jobevents: load jobs: %w", err)
	}
	var outcomes []Outcome
	changed := false
	for _, job := range jobs {
		spec, ok := SpecFor(job.JobType)
		if !ok || spec.Match == nil || !spec.Match(job, ev) {
			continue
		}
		outcome, err := d.deliver(ctx, spec, job, ev)
		if err != nil {
			return outcomes, err
		}
		if outcome.Status != "duplicate" {
			changed = true
		}
		outcomes = append(outcomes, outcome)
	}
	if changed {
		realtime.Publish(context.WithoutCancel(ctx), ev.TenantID, realtime.EventJobEventsUpdated)
	}
	return outcomes, nil
}

// ErrAlreadyDelivered is returned by FireJob for an event the job handled.
var ErrAlreadyDelivered = errors.New("giao dịch này đã được báo rồi; nếu gửi lỗi, dùng nút Gửi lại")

// FireJob hands ev to one job, skipping the job's filters. A person starts
// it from the job page for an event the job did not take (it arrived before
// the job existed, or the filters left it out). The event still reaches the
// job at most once.
func (d *Dispatcher) FireJob(ctx context.Context, job models.Job, ev Event) (Outcome, error) {
	spec, ok := SpecFor(job.JobType)
	if !ok || spec.EventType != ev.Type || job.TenantID != ev.TenantID {
		return Outcome{}, errors.New("tác vụ này không nhận loại sự kiện này")
	}
	outcome, err := d.deliver(ctx, spec, job, ev)
	if err != nil {
		return outcome, err
	}
	if outcome.Status == "duplicate" {
		return outcome, ErrAlreadyDelivered
	}
	realtime.Publish(context.WithoutCancel(ctx), ev.TenantID, realtime.EventJobEventsUpdated)
	return outcome, nil
}

func (d *Dispatcher) deliver(ctx context.Context, spec Spec, job models.Job, ev Event) (Outcome, error) {
	outcome := Outcome{JobID: job.ID, JobName: job.Name}
	outputs, err := notifications.ParseOutputs(job.Outputs)
	if err != nil {
		outputs = nil
	}
	now := d.Now()
	row := models.JobEventDelivery{
		ID: pkg.NewUUID(), TenantID: job.TenantID, JobID: job.ID,
		EventType: ev.Type, EventKey: ev.Key, Status: StatusSending,
		Outputs: len(outputs), Attempts: 1, CreatedAt: now, UpdatedAt: now,
	}
	res := d.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	if res.Error != nil {
		return outcome, fmt.Errorf("jobevents: record delivery: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		outcome.Status = "duplicate"
		return outcome, nil
	}
	outcome.Delivery = row.ID
	indexes := make([]int, len(outputs))
	for i := range outputs {
		indexes[i] = i
	}
	return d.sendTo(ctx, spec, job, ev, row, outputs, indexes), nil
}

// sendTo sends to the outputs at indexes and records the result on row.
func (d *Dispatcher) sendTo(ctx context.Context, spec Spec, job models.Job, ev Event, row models.JobEventDelivery, outputs []notifications.OutputConfig, indexes []int) Outcome {
	outcome := Outcome{JobID: job.ID, JobName: job.Name, Delivery: row.ID, Outputs: len(indexes)}
	var failed []int
	for _, i := range indexes {
		output := outputs[i]
		output.DeliveryKey = fmt.Sprintf("event:%s:%d", row.ID, i)
		msg := spec.Render(ctx, job, ev, output.Type)
		receipt, err := d.Send(ctx, job.TenantID, output, msg)
		status, errMsg := "sent", ""
		if err != nil {
			status, errMsg = "failed", err.Error()
			failed = append(failed, i)
			outcome.Errors = append(outcome.Errors, output.Type+": "+errMsg)
			log.Printf("[jobevents] job %s event %s/%s output %d (%s) failed: %s", job.ID, ev.Type, ev.Key, i, output.Type, personalzaloalerts.LogReason(err))
		} else {
			outcome.Sent++
			if spec.Sent != nil {
				spec.Sent(context.WithoutCancel(ctx), job, ev, output, msg, receipt)
			}
		}
		if d.Log != nil {
			d.Log(job, row.ID, notifications.OutputChannelType(ctx, job.TenantID, output), receipt.Recipient, msg.Subject, msg.Body, status, errMsg)
		}
	}
	switch {
	case len(indexes) == 0:
		outcome.Status = StatusFailed
		outcome.Errors = append(outcome.Errors, "Tác vụ chưa có nơi nhận thông báo.")
	case len(failed) == 0:
		outcome.Status = StatusSent
	case outcome.Sent > 0:
		outcome.Status = StatusPartial
	default:
		outcome.Status = StatusFailed
	}
	now := d.Now()
	failedJSON, _ := json.Marshal(failed)
	updates := map[string]any{
		"status": outcome.Status, "failed_outputs": string(failedJSON),
		"error": clip(strings.Join(outcome.Errors, "\n"), 2000), "updated_at": now,
	}
	if outcome.Sent > 0 {
		updates["sent"] = gorm.Expr("sent + ?", outcome.Sent)
		updates["sent_at"] = now
	}
	if err := d.DB.WithContext(context.WithoutCancel(ctx)).Model(&models.JobEventDelivery{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
		log.Printf("[jobevents] record outcome of delivery %s: %v", row.ID, err)
	}
	runStatus := "success"
	if outcome.Status != StatusSent {
		runStatus = "error"
	}
	d.DB.WithContext(context.WithoutCancel(ctx)).Model(&models.Job{}).Where("id = ?", job.ID).
		Updates(map[string]any{"last_run_at": now, "last_run_status": runStatus})
	return outcome
}

// ErrNotResendable is returned for a delivery that already reached every output.
var ErrNotResendable = errors.New("thông báo này đã gửi đủ, không cần gửi lại")

// ErrDeliveryUnconfirmed covers an ongoing send or a send interrupted before its outcome was recorded.
var ErrDeliveryUnconfirmed = errors.New("chưa xác nhận được lượt gửi trước, hãy kiểm tra nơi nhận trước khi báo lại")

// Resend retries the outputs of a failed or partly failed delivery.
// Only a person starts it, from the job page.
func (d *Dispatcher) Resend(ctx context.Context, tenantID, jobID, deliveryID string) (Outcome, error) {
	var row models.JobEventDelivery
	if err := d.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND job_id = ?", deliveryID, tenantID, jobID).First(&row).Error; err != nil {
		return Outcome{}, err
	}
	switch row.Status {
	case StatusSent:
		return Outcome{}, ErrNotResendable
	case StatusFailed, StatusPartial:
	default:
		return Outcome{}, ErrDeliveryUnconfirmed
	}
	var job models.Job
	if err := d.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", jobID, tenantID).First(&job).Error; err != nil {
		return Outcome{}, err
	}
	spec, ok := SpecFor(job.JobType)
	if !ok || spec.Load == nil {
		return Outcome{}, fmt.Errorf("loại tác vụ %s không gửi lại được", job.JobType)
	}
	ev, err := spec.Load(ctx, d.DB, tenantID, row.EventKey)
	if err != nil {
		return Outcome{}, err
	}
	outputs, err := notifications.ParseOutputs(job.Outputs)
	if err != nil {
		return Outcome{}, err
	}
	var indexes []int
	if row.FailedOutputs == "" {
		for i := range outputs {
			indexes = append(indexes, i)
		}
	} else {
		var failed []int
		_ = json.Unmarshal([]byte(row.FailedOutputs), &failed)
		for _, i := range failed {
			if i >= 0 && i < len(outputs) {
				indexes = append(indexes, i)
			}
		}
		if len(indexes) == 0 { // outputs changed since: send to all
			for i := range outputs {
				indexes = append(indexes, i)
			}
		}
	}
	// Claim the row so two clicks do not send twice.
	claim := d.DB.WithContext(ctx).Model(&models.JobEventDelivery{}).
		Where("id = ? AND status = ? AND attempts = ?", row.ID, row.Status, row.Attempts).
		Updates(map[string]any{"status": StatusSending, "attempts": row.Attempts + 1, "updated_at": d.Now()})
	if claim.Error != nil {
		return Outcome{}, claim.Error
	}
	if claim.RowsAffected == 0 {
		return Outcome{}, ErrDeliveryUnconfirmed
	}
	row.Attempts++
	outcome := d.sendTo(ctx, spec, job, ev, row, outputs, indexes)
	realtime.Publish(context.WithoutCancel(ctx), tenantID, realtime.EventJobEventsUpdated)
	return outcome, nil
}

// SendTest sends a sample event to the job's outputs without recording a
// delivery, so a person can see how the notice reads.
func (d *Dispatcher) SendTest(ctx context.Context, job models.Job, ev Event) Outcome {
	outcome := Outcome{JobID: job.ID, JobName: job.Name}
	spec, ok := SpecFor(job.JobType)
	if !ok {
		outcome.Status = StatusFailed
		outcome.Errors = []string{"loại tác vụ không hỗ trợ gửi thử"}
		return outcome
	}
	ev.Test = true
	outputs, _ := notifications.ParseOutputs(job.Outputs)
	outcome.Outputs = len(outputs)
	for _, output := range outputs {
		msg := spec.Render(ctx, job, ev, output.Type)
		if _, err := d.Send(ctx, job.TenantID, output, msg); err != nil {
			outcome.Errors = append(outcome.Errors, output.Type+": "+err.Error())
			continue
		}
		outcome.Sent++
	}
	switch {
	case len(outputs) == 0:
		outcome.Status = StatusFailed
		outcome.Errors = append(outcome.Errors, "Tác vụ chưa có nơi nhận thông báo.")
	case outcome.Sent == len(outputs):
		outcome.Status = StatusSent
	case outcome.Sent > 0:
		outcome.Status = StatusPartial
	default:
		outcome.Status = StatusFailed
	}
	return outcome
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
