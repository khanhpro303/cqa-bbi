package reconciliationjob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/reconciliation"
	"github.com/vietbui/chat-quality-agent/tenantpath"
	"gorm.io/gorm"
)

// Run modes.
const (
	// ModeScheduled is the cron: it sends only on the schedule's days.
	ModeScheduled = "scheduled"
	// ModeNow ("Gửi ngay") sends today's round now. Customers already sent
	// today are skipped, so the cron does not send them twice.
	ModeNow = "now"
	// ModeRetry sends again the customers of one round that failed or were
	// skipped. A send Zalo may have received is never retried.
	ModeRetry = "retry"
	// ModeCheck checks every customer (rights, file) and sends nothing.
	ModeCheck = "check"
)

// Row statuses.
const (
	StatusSending     = "sending"
	StatusSent        = OutcomeSent
	StatusUnconfirmed = OutcomeUnconfirmed
	StatusFailed      = OutcomeFailed
	StatusSkipped     = "skipped"
	StatusReady       = "ready"
	StatusProblem     = "problem"
)

// runTimeout fits the scheduler's 30 minute window.
const runTimeout = 29 * time.Minute

// staleSending marks rows left "sending" by a crash.
const staleSending = 35 * time.Minute

var errBusy = errors.New("tác vụ đang chạy, đợi lượt này xong rồi thử lại")

// ErrBusy reports a run refused because another run of the job is going.
func ErrBusy(err error) bool { return errors.Is(err, errBusy) }

// RunOptions say what one run does.
type RunOptions struct {
	Mode string
	// Occurrence (YYYY-MM-DD) is the round ModeRetry repeats.
	Occurrence string
	// Codes limits the run to these customers (empty: all).
	Codes []string
	// Held makes ModeRetry send only what the AI held back in that round
	// (engine.HeldReasonCode), without asking it again: a person decided.
	// Without it a retry leaves those customers alone.
	Held bool
	// Actor is who started a manual run, for the activity log.
	Actor string
}

// Runner runs "Gửi đối soát định kỳ" jobs.
type Runner struct {
	DB       *gorm.DB
	Cfg      *config.Config
	Ask      AskFunc
	Now      func() time.Time
	Personal PersonalSender

	// Dependencies, replaced in tests.
	senderMode  func(context.Context, *gorm.DB, models.Channel) (string, error)
	authorize   func(context.Context, *gorm.DB, string, string, reconciliation.ScheduledRecipient) (reconciliation.ScheduledDestination, error)
	codeManaged func(context.Context, *gorm.DB, string, string) error
	sourceReady func(string) bool
	lookup      func(context.Context, string, int, int) (reconciliation.DocumentInfo, error)
	fetch       func(context.Context, string, int, int) (reconciliation.Document, error)
	summary     func(context.Context, string, int, int) (string, error)
	sendOA      func(context.Context, *config.Config, ZaloDelivery) SendResult
	sendEmail   EmailSender
	emailFrom   func(context.Context, string, string) (string, error)
	location    func(string) *time.Location
	notify      func(context.Context, models.Job, string, string)
	check       func(context.Context, engine.ActionCheck) engine.ActionDecision
	warnHeld    func(context.Context, models.Channel, []engine.HeldAction) bool

	locks sync.Map // job id -> chan struct{}
}

// NewRunner builds the production runner. personal may be nil when the
// deployment has no personal Zalo gateway.
func NewRunner(cfg *config.Config, personal PersonalSender) *Runner {
	return &Runner{Cfg: cfg, Ask: TaskAsker(cfg), Now: time.Now, Personal: personal}
}

func (rn *Runner) db() *gorm.DB {
	if rn.DB != nil {
		return rn.DB
	}
	return db.DB
}

func (rn *Runner) withDefaults() {
	if rn.Now == nil {
		rn.Now = time.Now
	}
	if rn.senderMode == nil {
		rn.senderMode = reconciliation.ScheduledSenderMode
	}
	if rn.authorize == nil {
		rn.authorize = reconciliation.AuthorizeScheduled
	}
	if rn.codeManaged == nil {
		rn.codeManaged = reconciliation.ScheduledCodeManaged
	}
	if rn.sourceReady == nil {
		rn.sourceReady = reconciliation.SourceReady
	}
	if rn.lookup == nil {
		rn.lookup = reconciliation.LookupScheduledDocument
	}
	if rn.fetch == nil {
		rn.fetch = reconciliation.FetchScheduledDocument
	}
	if rn.summary == nil {
		rn.summary = reconciliation.ScheduledSummaryLines
	}
	if rn.sendOA == nil {
		rn.sendOA = sendOA
	}
	if rn.sendEmail == nil {
		rn.sendEmail = notifications.SendRouteEmailWithAttachment
	}
	if rn.emailFrom == nil {
		rn.emailFrom = notifications.EmailRouteSender
	}
	if rn.location == nil {
		rn.location = func(tenantID string) *time.Location {
			loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
			if err != nil {
				loc, _ = time.LoadLocation("Asia/Ho_Chi_Minh")
			}
			if loc == nil {
				loc = time.FixedZone("ICT", 7*3600)
			}
			return loc
		}
	}
	if rn.notify == nil {
		rn.notify = notifyOutputs
	}
	if rn.check == nil {
		rn.check = engine.CheckAction
	}
	if rn.warnHeld == nil {
		rn.warnHeld = engine.NotifyActionsHeld
	}
}

// lock serializes runs of one job. The cron waits for a manual run to end;
// manual runs give up at once.
func (rn *Runner) lock(ctx context.Context, jobID string, wait bool) (func(), error) {
	v, _ := rn.locks.LoadOrStore(jobID, make(chan struct{}, 1))
	ch := v.(chan struct{})
	if wait {
		select {
		case ch <- struct{}{}:
		case <-ctx.Done():
			return nil, errBusy
		}
	} else {
		select {
		case ch <- struct{}{}:
		default:
			return nil, errBusy
		}
	}
	return func() { <-ch }, nil
}

// Running reports whether a run of the job is going on in this process.
func (rn *Runner) Running(jobID string) bool {
	v, ok := rn.locks.Load(jobID)
	return ok && len(v.(chan struct{})) > 0
}

// RunScheduled is the engine job runner: the cron of the job fired.
func (rn *Runner) RunScheduled(ctx context.Context, job models.Job) (*models.JobRun, error) {
	return rn.Run(ctx, job, RunOptions{Mode: ModeScheduled})
}

// Run runs the job once. A scheduled run on a day the schedule skips (every
// other week, last day of the month) returns no run and no error.
func (rn *Runner) Run(ctx context.Context, stale models.Job, opts RunOptions) (*models.JobRun, error) {
	rn.withDefaults()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	unlock, err := rn.lock(ctx, stale.ID, opts.Mode == ModeScheduled)
	if err != nil {
		return nil, err
	}
	defer unlock()

	// The scheduler keeps the job as it was when the cron was loaded.
	var job models.Job
	if err := rn.db().WithContext(ctx).Where("id = ? AND tenant_id = ?", stale.ID, stale.TenantID).Take(&job).Error; err != nil {
		return nil, fmt.Errorf("không đọc được tác vụ: %w", err)
	}
	if job.JobType != JobType {
		return nil, errors.New("không phải tác vụ gửi đối soát")
	}
	if opts.Mode == ModeScheduled && !job.IsActive {
		return nil, nil
	}
	loc := rn.location(job.TenantID)
	now := rn.Now().In(loc)

	cfg, cfgErr := ParseConfig(job.RulesConfig)
	if opts.Mode == ModeScheduled && cfgErr == nil && !cfg.Schedule.DueOn(now) {
		return nil, nil
	}

	sendDate := now
	occurrence := now.Format("2006-01-02")
	switch opts.Mode {
	case ModeScheduled, ModeNow:
	case ModeRetry:
		day, err := time.ParseInLocation("2006-01-02", opts.Occurrence, loc)
		if err != nil {
			return nil, errors.New("chọn lượt gửi cần gửi lại")
		}
		sendDate, occurrence = day, opts.Occurrence
	case ModeCheck:
	default:
		return nil, errors.New("cách chạy không hợp lệ")
	}

	started := rn.Now()
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: job.TenantID, StartedAt: started, Status: "running", Summary: "{}", CreatedAt: started}
	if err := rn.db().Create(&run).Error; err != nil {
		return nil, fmt.Errorf("failed to create job run: %w", err)
	}
	if opts.Mode == ModeCheck {
		occurrence = "check:" + run.ID
	}
	db.LogActivity(job.TenantID, "", nonEmpty(opts.Actor, "system"), "job.run.started", "job", job.ID,
		fmt.Sprintf("Job '%s': bắt đầu %s", job.Name, modeLabel(opts.Mode)), "", "")
	if cfgErr != nil {
		return rn.fail(job, &run, cfgErr)
	}
	rn.expireSending(job)

	year, month := cfg.Period.FileMonth(sendDate)
	r := &round{
		rn: rn, ctx: ctx, job: job, cfg: cfg, mode: opts.Mode, run: &run,
		occurrence: occurrence, sendDate: sendDate, year: year, month: month,
		onlyHeld: opts.Mode == ModeRetry && opts.Held,
	}
	if err := r.prepareSender(); err != nil {
		return rn.fail(job, &run, err)
	}
	if !rn.sourceReady(job.TenantID) {
		return rn.fail(job, &run, errors.New("máy chủ chưa bật nguồn file đối soát trên Google Drive cho hệ thống này (nhờ quản trị kỹ thuật bật như với tool gửi đối soát của chatbot)"))
	}

	only := map[string]bool{}
	for _, code := range opts.Codes {
		only[strings.ToUpper(strings.TrimSpace(code))] = true
	}
	for _, recipient := range cfg.Recipients {
		if len(only) > 0 && !only[recipient.Code] {
			continue
		}
		if ctx.Err() != nil {
			r.interrupted = true
			break
		}
		r.handle(recipient)
	}
	return r.finish()
}

// round is one run of one job.
type round struct {
	rn         *Runner
	ctx        context.Context
	job        models.Job
	cfg        Config
	mode       string
	run        *models.JobRun
	occurrence string
	sendDate   time.Time
	year       int
	month      int
	// onlyHeld: RunOptions.Held.
	onlyHeld bool

	channel    models.Channel
	senderMode string
	emailFrom  string

	counts      map[string]int
	problems    []string
	warnings    []string
	interrupted bool
	// held are the sends the action guard held in this run.
	held []engine.HeldAction
}

func (r *round) period() string { return fmt.Sprintf("%02d/%d", r.month, r.year) }

func (r *round) prepareSender() error {
	switch r.cfg.Sender.Kind {
	case SenderEmail:
		from, err := r.rn.emailFrom(r.ctx, r.job.TenantID, r.cfg.Sender.RouteID)
		if err != nil {
			return errors.New("email gửi đi không dùng được: hãy kiểm tra lại trong Cài đặt › Thông báo")
		}
		r.emailFrom = from
		return nil
	default:
		if err := r.rn.db().WithContext(r.ctx).Where("id = ? AND tenant_id = ?", r.cfg.Sender.ChannelID, r.job.TenantID).Take(&r.channel).Error; err != nil {
			return errors.New("không tìm thấy kênh Zalo gửi đi (có thể đã bị xoá)")
		}
		want := map[string]string{SenderPersonalZalo: "personal_zalo_import", SenderZaloOA: "zalo_oa"}[r.cfg.Sender.Kind]
		if r.channel.ChannelType != want {
			return errors.New("kênh gửi đi không đúng loại Zalo đã chọn")
		}
		mode, err := r.rn.senderMode(r.ctx, r.rn.db(), r.channel)
		if err != nil {
			_, text := reconciliation.ScheduledReason(err)
			return errors.New("kênh gửi đi chưa sẵn sàng: " + text)
		}
		if (mode == reconciliation.ModeChatbot || mode == reconciliation.ModeInternbot) && r.rn.Personal == nil {
			return errors.New("máy chủ chưa kết nối cổng Zalo cá nhân")
		}
		r.senderMode = mode
		return nil
	}
}

// RecipientKeyHash is the stored recipient_key of a recipient.
func RecipientKeyHash(rc Recipient) string {
	sum := sha256.Sum256([]byte(rc.Key()))
	return hex.EncodeToString(sum[:])
}

func deliveryID(jobID, occurrence, keyHash string) string {
	sum := sha256.Sum256([]byte("recsend\x00" + jobID + "\x00" + occurrence + "\x00" + keyHash))
	return hex.EncodeToString(sum[:])
}

// outcome is the final state of one row.
type outcome struct {
	status, code, reason     string
	destination, filename    string
	message, source, warning string
	sentAt                   *time.Time
}

// handle claims the customer's row for this round, works it out and saves it.
func (r *round) handle(rc Recipient) {
	keyHash := RecipientKeyHash(rc)
	row, ok := r.claim(rc, keyHash)
	if !ok {
		return
	}
	var out outcome
	if rc.Via == ViaEmail {
		out = r.viaEmail(rc)
	} else {
		out = r.viaZalo(rc, keyHash)
	}
	if out.destination == "" {
		out.destination = rc.Label
	}
	r.save(row, out)
}

// claim creates or takes over the row of rc. It refuses rows already sent
// (or maybe sent) in this round.
func (r *round) claim(rc Recipient, keyHash string) (models.ReconciliationSend, bool) {
	tx := r.rn.db().WithContext(r.ctx)
	now := r.rn.Now()
	if r.mode == ModeRetry {
		var before models.ReconciliationSend
		err := tx.Select("id", "reason_code").Where("job_id = ? AND occurrence = ? AND recipient_key = ?", r.job.ID, r.occurrence, keyHash).
			Limit(1).Find(&before).Error
		if err != nil {
			r.count(StatusFailed)
			r.problems = append(r.problems, rc.Code+": không đọc được trạng thái gửi")
			return before, false
		}
		if (before.ReasonCode == engine.HeldReasonCode) != r.onlyHeld {
			return before, false
		}
	}
	status := StatusSending
	if r.mode == ModeCheck {
		status = StatusProblem
	}
	row := models.ReconciliationSend{
		ID: pkg.NewUUID(), TenantID: r.job.TenantID, JobID: r.job.ID, JobRunID: r.run.ID,
		Occurrence: r.occurrence, RecipientKey: keyHash, CustomerCode: rc.Code, CustomerName: rc.Name,
		Via: rc.Via, Destination: clipRunes(rc.Label, 255), Period: fmt.Sprintf("%d-%02d", r.year, r.month),
		Status: status, CreatedAt: now, UpdatedAt: now,
	}
	err := tx.Create(&row).Error
	if err == nil {
		return row, true
	}
	var duplicate *mysql.MySQLError
	if !errors.Is(err, gorm.ErrDuplicatedKey) && !(errors.As(err, &duplicate) && duplicate.Number == 1062) {
		r.count(StatusFailed)
		r.problems = append(r.problems, rc.Code+": không lưu được trạng thái gửi")
		return row, false
	}
	if r.mode == ModeScheduled || r.mode == ModeCheck {
		// The round already ran for this customer (server restart, or the
		// customer was sent with "Gửi ngay" today).
		r.count("already")
		return row, false
	}
	var existing models.ReconciliationSend
	if err := tx.Where("job_id = ? AND occurrence = ? AND recipient_key = ?", r.job.ID, r.occurrence, keyHash).Take(&existing).Error; err != nil {
		r.count(StatusFailed)
		return row, false
	}
	if existing.Status != StatusFailed && existing.Status != StatusSkipped {
		r.count("already")
		return existing, false
	}
	res := tx.Model(&models.ReconciliationSend{}).
		Where("id = ? AND status IN ?", existing.ID, []string{StatusFailed, StatusSkipped}).
		Updates(map[string]any{"status": StatusSending, "job_run_id": r.run.ID, "updated_at": now})
	if res.Error != nil || res.RowsAffected != 1 {
		r.count("already")
		return existing, false
	}
	existing.JobRunID, existing.Status = r.run.ID, StatusSending
	return existing, true
}

func (r *round) save(row models.ReconciliationSend, out outcome) {
	reason := out.reason
	if out.warning != "" {
		reason = strings.TrimSpace(reason + " " + out.warning)
	}
	updates := map[string]any{
		"status": out.status, "reason_code": out.code, "reason": clipRunes(reason, 500),
		"destination": clipRunes(out.destination, 255), "filename": clipRunes(out.filename, 255),
		"message": out.message, "message_source": out.source, "sent_at": out.sentAt,
		"customer_name": row.CustomerName, "updated_at": r.rn.Now(),
	}
	// A context cut short must not leave the row "sending".
	if err := r.rn.db().Model(&models.ReconciliationSend{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
		log.Printf("[reconciliation-send] saving row %s failed: %v", row.ID, err)
	}
	r.count(out.status)
	if out.status != StatusSent && out.status != StatusReady {
		r.problems = append(r.problems, fmt.Sprintf("%s: %s", row.CustomerCode, clipRunes(reason, 160)))
	}
	if out.warning != "" {
		r.warnings = append(r.warnings, row.CustomerCode+": "+out.warning)
	}
}

func (r *round) count(status string) {
	if r.counts == nil {
		r.counts = map[string]int{}
	}
	r.counts[status]++
}

func (r *round) notReady(code, text string) outcome {
	if r.mode == ModeCheck {
		return outcome{status: StatusProblem, code: code, reason: text}
	}
	return outcome{status: StatusSkipped, code: code, reason: text}
}

// guard asks the action guard (engine.CheckAction) before the file goes to the
// customer. What staff taught the AI can hold it: the customer is then
// skipped, staff hear about it (finish) and can still send it (Held).
func (r *round) guard(rc Recipient, groupID, zaloGroupID, text string) *outcome {
	if r.onlyHeld {
		return nil
	}
	check := engine.ActionCheck{
		TenantID: r.job.TenantID, Kind: engine.ActionReconciliation, Label: r.job.Name, RefID: r.job.ID, ChannelID: r.channel.ID,
		CRMGroupID: groupID, ZaloGroupID: zaloGroupID, CustomerCodes: []string{rc.Code}, At: r.rn.Now(), Text: text,
	}
	// The end of the run must not read as "could not check": that holds.
	decision := r.rn.check(context.WithoutCancel(r.ctx), check)
	if !decision.Hold {
		return nil
	}
	r.held = append(r.held, engine.HeldAction{Check: check, Decision: decision})
	out := r.notReady(engine.HeldReasonCode, decision.HeldText())
	return &out
}

// lookupFile finds the file without exporting it.
func (r *round) lookupFile(code string) (reconciliation.DocumentInfo, *outcome) {
	info, err := r.rn.lookup(r.ctx, code, r.year, r.month)
	if err == nil {
		return info, nil
	}
	out := r.fileProblem(code, err)
	return info, &out
}

// fileProblem explains a Drive lookup or export error.
func (r *round) fileProblem(code string, err error) outcome {
	var out outcome
	switch {
	case reconciliation.MissingDocument(err):
		out = r.notReady("no_file", fmt.Sprintf("Chưa có file đối soát tháng %s trong thư mục \"Đối soát %s\" trên Drive.", r.period(), code))
	case reconciliation.GoogleUnavailable(err):
		out = outcome{status: StatusFailed, code: "drive_unavailable", reason: "Không đăng nhập được Google Drive đối soát."}
	default:
		out = outcome{status: StatusFailed, code: "drive_error", reason: "Đọc Google Drive lỗi, thử lại sau."}
	}
	if r.mode == ModeCheck {
		out.status = StatusProblem
	}
	return out
}

func (r *round) customerName(rc Recipient) string {
	if rc.Name != "" {
		return rc.Name
	}
	var cached models.CachedCustomer
	if r.rn.db().WithContext(r.ctx).Select("ho_va_ten").Where("tenant_id = ? AND ma = ?", r.job.TenantID, rc.Code).Take(&cached).Error == nil {
		return strings.TrimSpace(cached.HO_VA_TEN)
	}
	return ""
}

func (r *round) letter(rc Recipient, email bool) letter {
	l := letter{
		TenantID: r.job.TenantID, Code: rc.Code, Name: r.customerName(rc), Via: rc.Via,
		Year: r.year, Month: r.month, SendDate: r.sendDate, Email: email,
	}
	if r.cfg.Message.IncludeSummary && r.cfg.Message.Mode != MessageNone {
		if lines, err := r.rn.summary(r.ctx, rc.Code, r.year, r.month); err == nil {
			l.Summary = lines
		}
	}
	return l
}

func (r *round) viaZalo(rc Recipient, keyHash string) outcome {
	target := reconciliation.ScheduledRecipient{Via: rc.Via, CustomerID: rc.CustomerID, CRMGroupID: rc.GroupID, CustomerCode: rc.Code}
	dest, err := r.rn.authorize(r.ctx, r.rn.db(), r.job.TenantID, r.channel.ID, target)
	if err != nil {
		code, text := reconciliation.ScheduledReason(err)
		return r.notReady(code, text)
	}
	if dest.Mode != r.senderMode {
		return r.notReady("channel_changed", "Kênh gửi vừa đổi chế độ, hãy chạy lại.")
	}
	info, problem := r.lookupFile(rc.Code)
	if problem != nil {
		return *problem
	}
	if r.mode == ModeCheck {
		return outcome{status: StatusReady, filename: info.Filename}
	}
	l := r.letter(rc, false)
	msg := r.rn.compose(r.ctx, r.cfg.Message.Mode, r.cfg.Message.ExtraInstructions, l)
	if dest.SupervisorDraft {
		// Internbot: the supervisors get the file with a draft to pass on,
		// framed even without a customer message so they know whose it is.
		msg.Text = internbotDraftMessage(l, dest.CustomerIsGroup, msg.Text)
	}
	doc, err := r.rn.fetch(r.ctx, rc.Code, r.year, r.month)
	if err != nil {
		out := r.fileProblem(rc.Code, err)
		out.message, out.source = msg.Text, msg.Source
		return out
	}
	zaloGroupID := ""
	switch {
	case dest.SupervisorDraft && dest.CustomerIsGroup:
		zaloGroupID = dest.CustomerThreadID
	case !dest.SupervisorDraft && dest.IsGroup:
		zaloGroupID = dest.ThreadID
	}
	if held := r.guard(rc, rc.GroupID, zaloGroupID, msg.Text); held != nil {
		held.filename, held.message, held.source = doc.Filename, msg.Text, msg.Source
		return *held
	}
	delivery := ZaloDelivery{
		TenantID: r.job.TenantID, Destination: dest, DeliveryID: deliveryID(r.job.ID, r.occurrence, keyHash),
		Filename: doc.Filename, PDF: doc.PDF, Message: msg.Text,
		Recheck: func(ctx context.Context) error {
			again, err := r.rn.authorize(ctx, r.rn.db(), r.job.TenantID, r.channel.ID, target)
			if err != nil {
				return err
			}
			if again.ThreadID != dest.ThreadID || again.IsGroup != dest.IsGroup || again.Mode != dest.Mode {
				return errors.New("destination changed")
			}
			return nil
		},
	}
	var res SendResult
	if dest.Mode == reconciliation.ModeOA {
		res = r.rn.sendOA(r.ctx, r.rn.Cfg, delivery)
	} else {
		res = r.rn.Personal(r.ctx, delivery)
	}
	out := outcome{status: res.Outcome, reason: res.Reason, filename: doc.Filename, message: msg.Text, source: msg.Source, warning: msg.Warning}
	switch res.Outcome {
	case OutcomeSent:
		at := r.rn.Now()
		out.sentAt = &at
	case OutcomeUnconfirmed:
		out.code = "unconfirmed"
	default:
		out.status, out.code = StatusFailed, "send_failed"
	}
	return out
}

func (r *round) viaEmail(rc Recipient) outcome {
	if err := r.rn.codeManaged(r.ctx, r.rn.db(), r.job.TenantID, rc.Code); err != nil {
		code, text := reconciliation.ScheduledReason(err)
		return r.notReady(code, text)
	}
	dest := "Email: " + rc.Email
	info, problem := r.lookupFile(rc.Code)
	if problem != nil {
		problem.destination = dest
		return *problem
	}
	if r.mode == ModeCheck {
		return outcome{status: StatusReady, filename: info.Filename, destination: dest}
	}
	msg := r.rn.compose(r.ctx, r.cfg.Message.Mode, r.cfg.Message.ExtraInstructions, r.letter(rc, true))
	doc, err := r.rn.fetch(r.ctx, rc.Code, r.year, r.month)
	if err != nil {
		out := r.fileProblem(rc.Code, err)
		out.destination = dest
		return out
	}
	if held := r.guard(rc, "", "", msg.Subject+"\n"+msg.Text); held != nil {
		held.destination, held.filename, held.message, held.source = dest, doc.Filename, msg.Subject+"\n\n"+msg.Text, msg.Source
		return *held
	}
	err = r.rn.sendEmail(r.ctx, r.job.TenantID, r.cfg.Sender.RouteID, []string{rc.Email}, msg.Subject, emailHTML(msg.Text),
		notifications.EmailAttachment{Filename: doc.Filename, ContentType: "application/pdf", Data: doc.PDF})
	res := emailResult(err)
	out := outcome{status: res.Outcome, reason: res.Reason, destination: dest, filename: doc.Filename,
		message: msg.Subject + "\n\n" + msg.Text, source: msg.Source, warning: msg.Warning}
	if res.Outcome == OutcomeSent {
		at := r.rn.Now()
		out.sentAt = &at
	} else {
		out.code = "send_failed"
	}
	return out
}

// expireSending closes rows a crash left "sending": Zalo may have them.
func (rn *Runner) expireSending(job models.Job) {
	rn.db().Model(&models.ReconciliationSend{}).
		Where("job_id = ? AND status = ? AND updated_at < ?", job.ID, StatusSending, rn.Now().Add(-staleSending)).
		Updates(map[string]any{"status": StatusUnconfirmed, "reason_code": "interrupted",
			"reason": "Lượt gửi bị gián đoạn giữa chừng. Kiểm tra trên Zalo/email trước khi gửi tay.", "updated_at": rn.Now()})
}

// Summary is job_runs.summary of this job.
type Summary struct {
	Message     string         `json:"message"`
	Mode        string         `json:"mode"`
	Occurrence  string         `json:"occurrence"`
	Period      string         `json:"period"`
	Counts      map[string]int `json:"counts"`
	Problems    []string       `json:"problems,omitempty"`
	Warnings    []string       `json:"warnings,omitempty"`
	Interrupted bool           `json:"interrupted,omitempty"`
}

func (r *round) finish() (*models.JobRun, error) {
	rn, job, run := r.rn, r.job, r.run
	c := r.counts
	if c == nil {
		c = map[string]int{}
	}
	var msg, status string
	if r.mode == ModeCheck {
		total := c[StatusReady] + c[StatusProblem]
		msg = fmt.Sprintf("Kiểm tra file tháng %s: %d/%d khách sẵn sàng", r.period(), c[StatusReady], total)
		status = "success"
		if c[StatusProblem] > 0 {
			status = "partial"
		}
	} else {
		total := c[StatusSent] + c[StatusUnconfirmed] + c[StatusFailed] + c[StatusSkipped]
		msg = fmt.Sprintf("Gửi đối soát tháng %s: đã gửi %d/%d khách", r.period(), c[StatusSent], total)
		if n := c[StatusUnconfirmed]; n > 0 {
			msg += fmt.Sprintf(", %d chưa xác nhận", n)
		}
		if n := c[StatusFailed]; n > 0 {
			msg += fmt.Sprintf(", %d lỗi", n)
		}
		if n := c[StatusSkipped]; n > 0 {
			msg += fmt.Sprintf(", %d bỏ qua", n)
			if h := len(r.held); h > 0 {
				msg += fmt.Sprintf(" (AI giữ lại %d)", h)
			}
		}
		if n := c["already"]; n > 0 {
			msg += fmt.Sprintf(" (%d khách đã gửi trước đó trong lượt này)", n)
		}
		switch {
		case total == 0 || c[StatusSent] == total:
			status = "success"
		case c[StatusSent] == 0 && c[StatusFailed]+c[StatusUnconfirmed] > 0:
			status = "error"
		default:
			status = "partial"
		}
	}
	if r.interrupted {
		msg += ". Dừng giữa chừng do hết thời gian hoặc bị huỷ"
		if status == "success" {
			status = "partial"
		}
	}
	summary := Summary{Message: msg, Mode: r.mode, Occurrence: r.occurrence, Period: fmt.Sprintf("%d-%02d", r.year, r.month),
		Counts: c, Problems: limitList(r.problems, 30), Warnings: limitList(r.warnings, 10), Interrupted: r.interrupted}
	data, _ := json.Marshal(summary)
	finished := rn.Now()
	updates := map[string]any{"status": status, "finished_at": &finished, "summary": string(data)}
	if status == "error" {
		updates["error_message"] = clipRunes(msg, 1000)
		run.ErrorMessage = msg
	}
	rn.db().Model(run).Updates(updates)
	run.Status, run.FinishedAt, run.Summary = status, &finished, string(data)
	if r.mode != ModeCheck {
		rn.db().Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]any{"last_run_at": &finished, "last_run_status": status, "updated_at": finished})
		total := c[StatusSent] + c[StatusUnconfirmed] + c[StatusFailed] + c[StatusSkipped]
		if total > 0 {
			rn.notify(context.WithoutCancel(r.ctx), job, run.ID, reportText(summary, JobLink(job)))
		}
		// The report above is optional. An email job has no channel to warn on:
		// its report and the job page tell.
		if len(r.held) > 0 && r.channel.ID != "" {
			rn.warnHeld(context.WithoutCancel(r.ctx), r.channel, r.held)
		}
	}
	db.LogActivity(job.TenantID, "", "system", "job.run.completed", "job", job.ID, fmt.Sprintf("Job '%s': %s", job.Name, msg), "", "")
	if status == "error" {
		return run, errors.New(msg)
	}
	return run, nil
}

func (rn *Runner) fail(job models.Job, run *models.JobRun, err error) (*models.JobRun, error) {
	finished := rn.Now()
	rn.db().Model(run).Updates(map[string]any{"status": "error", "finished_at": &finished, "error_message": err.Error()})
	run.Status, run.FinishedAt, run.ErrorMessage = "error", &finished, err.Error()
	rn.db().Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]any{"last_run_at": &finished, "last_run_status": "error", "updated_at": finished})
	log.Printf("[reconciliation-send] job %s failed: %v", job.ID, err)
	return run, err
}

// JobLink is the job page address.
func JobLink(job models.Job) string {
	base := strings.TrimRight(notifications.AppBaseURL(job.TenantID), "/")
	return fmt.Sprintf("%s/%s/jobs/%s", base, tenantpath.For(job.TenantID), job.ID)
}

func reportText(s Summary, link string) string {
	var b strings.Builder
	b.WriteString("[CQA] " + s.Message + ".")
	if len(s.Problems) > 0 {
		b.WriteString("\nCần xem lại:")
		for i, p := range s.Problems {
			if i == 10 {
				fmt.Fprintf(&b, "\n… và %d khách khác", len(s.Problems)-10)
				break
			}
			b.WriteString("\n- " + p)
		}
	}
	b.WriteString("\nChi tiết: " + link)
	return b.String()
}

// notifyOutputs sends the run report to the job outputs (optional).
func notifyOutputs(ctx context.Context, job models.Job, runID, text string) {
	outputs, err := notifications.ParseOutputs(job.Outputs)
	if err != nil || len(outputs) == 0 {
		return
	}
	subject := "[CQA] Kết quả gửi đối soát - " + job.Name
	for _, out := range outputs {
		dest, err := notifications.ResolveDestination(ctx, job.TenantID, out)
		if err != nil {
			notifications.LogJobNotification(job, runID, notifications.OutputChannelType(ctx, job.TenantID, out), dest.Recipient, subject, "", "failed", err.Error())
			continue
		}
		status, errMsg := "sent", ""
		if err := dest.Notifier.Send(ctx, subject, text); err != nil {
			status, errMsg = "failed", err.Error()
		}
		notifications.LogJobNotification(job, runID, notifications.OutputChannelType(ctx, job.TenantID, out), dest.Recipient, subject, text, status, errMsg)
	}
}

func modeLabel(mode string) string {
	switch mode {
	case ModeNow:
		return "gửi đối soát (gửi ngay)"
	case ModeRetry:
		return "gửi lại đối soát cho khách lỗi"
	case ModeCheck:
		return "kiểm tra file đối soát (không gửi)"
	default:
		return "gửi đối soát theo lịch"
	}
}

func limitList(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return list[:n]
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
