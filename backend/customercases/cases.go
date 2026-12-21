// Package customercases keeps the problems customers report (complaints,
// defects, wrong deliveries, payment mistakes...) as cases staff follow up
// until they are done.
//
// Cases are opened by the chatbot (MCP tool complaint_record) and by the
// chat-memory summarizer (a session issue marked needs_case). Each report is
// semantically compared with an authorized case identified by the original
// message or receipt code. An actionable report without an established match
// opens a new case.
// Staff manage cases on the Insights khách page.
package customercases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Case statuses.
const (
	CaseKindComplaint = "complaint"
	StatusOpen        = "open"
	StatusInProgress  = "in_progress"
	StatusResolved    = "resolved"
	StatusCancelled   = "cancelled"
)

// Report sources (also event actors).
const (
	SourceBot     = "bot"
	SourceSummary = "summary"
	SourceStaff   = "staff"
)

// Report outcomes.
const (
	ActionCreated  = "created"
	ActionFollowup = "followup"
	ActionReopened = "reopened"
	// ActionLinked: the summarizer found a problem the case already holds
	// (usually one the bot recorded during the same session).
	ActionLinked = "linked"
)

// Types are the problem types a case can have (the chat-memory issue types
// without bot_failure, which is about the bot, not the customer).
var Types = []string{"complaint", "delivery", "product_defect", "price", "payment", "staff_request", "other"}

// Statuses lists every case status.
var Statuses = []string{StatusOpen, StatusInProgress, StatusResolved, StatusCancelled}

const (
	maxCandidates = 8
	// followupAlertGap: a customer chasing the same case is reported to
	// staff at most once in this window.
	followupAlertGap = 2 * time.Hour
	maxImagesPerCase = 20
)

// Report is one problem report from the bot, the summarizer or staff.
type Report struct {
	TenantID     string
	ChannelID    string
	SubjectType  string // user | group
	SubjectID    string
	ZaloUserID   string
	ZaloGroupID  string
	ReporterName string
	CustomerName string
	CustomerCode string
	// ChatGroup is the Zalo group's name for a group chat (alerts only).
	ChatGroup string
	SessionID string
	// TurnID: the chat turn that made the report (bot reports).
	TurnID string
	// MatchCustomerOnly keeps a staff report on the configured customer even
	// if the group has tickets from before its customer mapping changed.
	MatchCustomerOnly bool
	// Retry: the turn is a retried message. If it already recorded a
	// report, that report stands and nothing new is written.
	Retry bool
	// SkipStaffAlert is for a trusted backend caller delivering its own staff notice.
	SkipStaffAlert bool
	Source         string
	Type           string
	Severity       string
	Title          string
	Detail         string
	Evidence       string
	Images         []models.CaseImage
	// Mentions are native Zalo identities supplied by the authenticated ingress.
	Mentions []engine.InternalWorkMention
	// LinkEvidence is populated only by the authenticated message ingress.
	LinkEvidence caselink.Evidence

	// settings are the channel's complaint settings and stream the stream
	// the decision model chose (both set by decideAndWrite).
	settings       Settings
	stream         string
	materialUpdate bool
	// groupAccess is the sender's group access the report was filed under
	// (FileUnderGroup), and groupServing the surface's own check that its
	// bot still serves the group; Record checks both again where it writes.
	groupAccess  *engine.ZaloGroupAccess
	groupServing func(context.Context) (bool, error)
}

// ErrGroupScopeChanged: the access names no CRM customer group (any more):
// the group, the sender's role in it or its codes changed, before or after
// the report was filed under the group, so nothing is written.
var ErrGroupScopeChanged = errors.New("the group's access changed before the report was saved")

// FileUnderGroup files a report made in a CRM customer group the same way on
// every surface and path (bot tool, product-defect shortcut; Zalo OA and
// personal Zalo): the group is the subject and the customer, named as in CRM,
// under the primary mã KH of the sender's shared group access, and only
// cases of that mã KH match. The sender stays the reporter. Record saves or
// replays it only while serving (the surface's own check that the bot which
// took the turn still serves the group; a database error is returned as an
// error, never as "no") holds, the channel's cases are on and the shared
// policy still gives the sender that same access. An access that names no
// customer group, or a CRM group that no longer holds the chat, is
// ErrGroupScopeChanged; a database error is returned as such, for the caller
// to retry.
func (r *Report) FileUnderGroup(ctx context.Context, access engine.ZaloGroupAccess, zaloGroupID string, serving func(context.Context) (bool, error)) error {
	if db.DB == nil || serving == nil {
		return errors.New("filing a group report needs the database and the surface's serving check")
	}
	if !access.Allowed || access.Internal || access.CRMGroupID == "" || len(access.CustomerCodes) == 0 || zaloGroupID == "" {
		return ErrGroupScopeChanged
	}
	var group models.CRMGroup
	err := db.DB.WithContext(ctx).Select("name").Where("id = ? AND tenant_id = ? AND zalo_group_id = ?", access.CRMGroupID, r.TenantID, zaloGroupID).
		Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrGroupScopeChanged
	}
	if err != nil {
		return fmt.Errorf("read the report's CRM group: %w", err)
	}
	r.SubjectType, r.SubjectID, r.ZaloGroupID = "group", zaloGroupID, zaloGroupID
	r.ChatGroup, r.CustomerName = group.Name, group.Name
	r.CustomerCode, r.MatchCustomerOnly = access.CustomerCodes[0], true
	r.groupAccess, r.groupServing = &access, serving
	return nil
}

// checkGroupScope: a report filed under a group is written only while the
// surface still serves the group, the channel's cases are on and the shared
// policy gives the sender the same access (group, role, codes) it was filed
// under; otherwise ErrGroupScopeChanged. A database error is returned as
// such, for the caller to retry. The model calls before the write take
// seconds. The whole channel is loaded: personal Zalo account owners are
// staff through its metadata.
func (r Report) checkGroupScope(ctx context.Context) error {
	if r.groupAccess == nil {
		return nil
	}
	var ch models.Channel
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", r.ChannelID, r.TenantID).Take(&ch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrGroupScopeChanged
	}
	if err != nil {
		return fmt.Errorf("reload the report's channel: %w", err)
	}
	if !EnabledFor(ch.Metadata) {
		return ErrGroupScopeChanged
	}
	serving, err := r.groupServing(ctx)
	if err != nil {
		return fmt.Errorf("check the bot still serves the group: %w", err)
	}
	if !serving {
		return ErrGroupScopeChanged
	}
	current, err := engine.ResolveZaloGroupAccess(ctx, ch, r.ZaloGroupID, r.ZaloUserID)
	if err != nil {
		return fmt.Errorf("resolve the group's access: %w", err)
	}
	if !r.groupAccess.Matches(current) {
		return ErrGroupScopeChanged
	}
	return nil
}

// Outcome is what Report did.
type Outcome struct {
	Action string
	Case   models.CustomerCase
	// Reason is the decision model's reason (empty for a first case).
	Reason string
	// Stream is the name of the stream a Preview would file the report
	// under ("" when none).
	Stream string
	// StaffNotified: staff were alerted about this report, or about the
	// case recently enough that no new alert was needed.
	StaffNotified bool
	// DeliveryStatus distinguishes an actual send from a policy-suppressed
	// reminder, a pending external delivery, or a failed attempt.
	DeliveryStatus string
	// EventID is the saved history event, including a replay of that event.
	EventID string
	// MaterialUpdate marks new actionable content on an existing complaint.
	MaterialUpdate bool
	savedDetail    string
	// linkedNotified: for a summary link, staff know about the case's
	// current opening (or this session's earlier report).
	linkedNotified bool
	// repeated: the same turn already reported this on the case (a retry).
	repeated bool
}

// IsOpen reports whether a status still needs staff.
func IsOpen(status string) bool { return status == StatusOpen || status == StatusInProgress }

// ValidType returns t when it is a known type, else "other".
func ValidType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	for _, known := range Types {
		if t == known {
			return t
		}
	}
	return "other"
}

// ValidSeverity returns s when it is low, medium or high, else medium.
func ValidSeverity(s string) string {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "low", "medium", "high":
		return s
	}
	return "medium"
}

func severityRank(s string) int {
	switch s {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

// ErrInvalid is returned for a report without the fields a case needs.
var ErrInvalid = errors.New("report needs a tenant, a chat and a description")

// Record records a problem: it joins the matching earlier case or opens a
// new one, and alerts staff. Alert failures never fail the report.
func Record(ctx context.Context, r Report) (Outcome, error) {
	r, err := normalizeReport(r)
	if err != nil {
		return Outcome{}, err
	}
	retried := r.Retry && r.TurnID != ""
	saved := false
	if retried {
		if _, saved, err = priorTurnOutcome(ctx, r.TenantID, r.TurnID); err != nil {
			return Outcome{}, fmt.Errorf("read the turn's saved report: %w", err)
		}
	}
	if !saved {
		// Named before the lock: the model call must not hold other
		// reports of the same chat. A replay keeps what it saved.
		r = nameReport(ctx, r)
	}
	// The lock is held through the alert, so two reports cannot both find
	// the follow-up cooldown expired and alert twice.
	unlock, err := lockReport(ctx, r)
	if err != nil {
		return Outcome{}, err
	}
	defer unlock()
	var out Outcome
	var replayed bool
	if retried {
		// A turn whose saved report cannot be read is retried, never
		// written a second time.
		if out, replayed, err = priorTurnOutcome(ctx, r.TenantID, r.TurnID); err != nil {
			return Outcome{}, fmt.Errorf("read the turn's saved report: %w", err)
		}
	}
	if replayed {
		// A failed check is an error to retry, never a scope change.
		inScope, err := replayInScope(ctx, r, out.Case.ID)
		if err != nil {
			return Outcome{}, fmt.Errorf("check the replayed case's scope: %w", err)
		}
		if !inScope && r.groupAccess != nil {
			// The saved case is from the group's earlier scope (another
			// customer, or another group reusing the turn id): every
			// surface treats it as the group's scope having changed.
			return Outcome{}, fmt.Errorf("%w: %w", ErrGroupScopeChanged, errReplayOutOfScope)
		}
		if !inScope {
			return Outcome{}, errReplayOutOfScope
		}
		if err := r.checkGroupScope(ctx); err != nil {
			return Outcome{}, err
		}
	}
	if !replayed {
		out, err = decideAndWrite(ctx, r)
		if err != nil {
			return Outcome{}, err
		}
		if out.Action == ActionCreated && engine.ComplaintTitleNeedsAI(out.Case.Title, out.Case.Detail, out.Case.Evidence) {
			// The background naming pass retries what naming missed now.
			engine.TriggerInternalWorkRefinement()
		}
	}
	if out.StaffNotified {
		out.DeliveryStatus = "covered"
	} else if r.SkipStaffAlert {
		out.DeliveryStatus = "pending"
	} else {
		out.StaffNotified = alertStaff(ctx, &out, r)
		if out.StaffNotified && out.EventID != "" && !out.linkedNotified {
			rememberComplaintAlert(ctx, r.TenantID, out.EventID)
		}
	}
	if replayed {
		if !r.SkipStaffAlert {
			replayPendingComplaintAlerts(ctx, r, out.EventID)
		}
		_, out.StaffNotified = TurnCaseState(context.WithoutCancel(ctx), r.TenantID, r.TurnID)
	}
	return out, nil
}

// Preview is what Record would do with r, without writing a case or event or
// alerting anyone: the same candidates and the same decision model. Internbot
// shows it to the supervisors instead of recording. A new problem returns an
// unsaved case (no ID) holding the report's fields; Stream is the stream's
// name the report would be filed under.
func Preview(ctx context.Context, r Report) (Outcome, error) {
	r, err := normalizeReport(r)
	if err != nil {
		return Outcome{}, err
	}
	r = nameReport(ctx, r)
	r.settings = channelSettings(ctx, r.TenantID, r.ChannelID)
	candidates, err := verifiedComplaintCandidates(db.DB.WithContext(ctx), r)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Action: ActionCreated, Case: models.CustomerCase{
		TenantID: r.TenantID, ChannelID: r.ChannelID, CustomerCode: r.CustomerCode, Type: r.Type,
		Severity: r.Severity, Title: r.Title, Status: StatusOpen, CreatedAt: time.Now(),
	}}
	matched := -1
	if len(candidates) > 0 || len(r.settings.Streams) > 0 {
		d, err := Decide(ctx, r, candidates, r.settings.Streams)
		if err != nil {
			log.Printf("[cases] preview decision failed for %s/%s (%v); showing a new case", r.SubjectType, r.SubjectID, err)
		}
		matched, out.Reason = d.Index, d.Reason
		if st, ok := r.settings.Stream(d.Stream); ok {
			out.Stream = st.Name
		}
	}
	if matched >= 0 && matched < len(candidates) {
		out.Case, out.Action = candidates[matched], ActionFollowup
		if !IsOpen(out.Case.Status) {
			out.Action = ActionReopened
		}
		if out.Case.Stream != "" {
			out.Stream = out.Case.Stream
			if stream, ok := r.settings.Stream(out.Case.Stream); ok {
				out.Stream = stream.Name
			}
		}
	}
	return out, nil
}

// normalizeReport trims and validates r as Record stores it.
func normalizeReport(r Report) (Report, error) {
	r.Type = ValidType(r.Type)
	r.Severity = ValidSeverity(r.Severity)
	r.Title = truncate(strings.TrimSpace(r.Title), 200)
	r.Detail = truncate(strings.TrimSpace(r.Detail), 4000)
	r.Evidence = truncate(strings.TrimSpace(r.Evidence), 1000)
	r.CustomerCode = strings.TrimSpace(r.CustomerCode)
	if r.Source == "" {
		r.Source = SourceBot
	}
	if r.Title == "" {
		r.Title = truncate(firstLine(r.Detail), 200)
	}
	if r.TenantID == "" || r.SubjectID == "" || (r.Title == "" && r.Detail == "") {
		return r, ErrInvalid
	}
	if db.DB == nil {
		return r, errors.New("database not initialised")
	}
	return r, nil
}

// nameComplaintTitle is engine.NameComplaintTitle; replaced in tests.
var nameComplaintTitle = engine.NameComplaintTitle

// nameReport gives the report a short name written by the model (prompt
// complaint_title in AI Engine) when its title is missing or is only the
// customer's words. Every path (complaint_record from Langflow or the native
// agent, product defects on Zalo OA and personal Zalo, Internbot previews and
// session summaries) goes through Record or Preview, so all get the same
// names. Without an answer the provisional title stays.
func nameReport(ctx context.Context, r Report) Report {
	if ctx.Err() != nil || !engine.ComplaintTitleNeedsAI(r.Title, r.Detail, r.Evidence) {
		return r
	}
	if title := strings.TrimSpace(nameComplaintTitle(ctx, engine.ComplaintTitleInput{
		TenantID: r.TenantID, Title: r.Title, Detail: r.Detail, Evidence: r.Evidence,
	})); title != "" {
		r.Title = truncate(title, 200)
	}
	return r
}

// decideAndWrite matches the report against the candidates and writes it,
// under the report's lock.
func decideAndWrite(ctx context.Context, r Report) (Outcome, error) {
	r.settings = channelSettings(ctx, r.TenantID, r.ChannelID)
	candidates, err := verifiedComplaintCandidates(db.DB.WithContext(ctx), r)
	if err != nil {
		return Outcome{}, err
	}
	var out Outcome
	matched := -1
	// The model also files the report under a stream, so it runs for a
	// first report too when the channel has streams.
	if len(candidates) > 0 || len(r.settings.Streams) > 0 {
		d, err := Decide(ctx, r, candidates, r.settings.Streams)
		if err != nil {
			// A duplicate case is easier to fix than a lost complaint.
			log.Printf("[cases] decision model failed for %s/%s (%v); opening a new case", r.SubjectType, r.SubjectID, err)
		}
		matched, out.Reason, r.stream = d.Index, d.Reason, d.Stream
		r.materialUpdate = d.MaterialUpdate
	}
	// After the naming and decision models, right before the write.
	if err := r.checkGroupScope(ctx); err != nil {
		return Outcome{}, err
	}
	if matched >= 0 {
		saved, err := join(ctx, candidates[matched].ID, r)
		if err == nil {
			saved.Reason = out.Reason
			return saved, nil
		}
		if !errors.Is(err, errNoCase) {
			return Outcome{}, err
		}
	}
	c, eventID, err := create(ctx, r)
	if err != nil {
		return Outcome{}, err
	}
	out.Action, out.Case, out.EventID = ActionCreated, c, eventID
	return out, nil
}

// Candidates returns the cases a new report may belong to: the chat's (or
// the customer code's) open cases and the ones resolved within window,
// newest first.
func Candidates(ctx context.Context, tenantID, subjectType, subjectID, customerCode string, window time.Duration) ([]models.CustomerCase, error) {
	return candidateCases(ctx, tenantID, "", subjectType, subjectID, customerCode, window, false)
}

func candidateCases(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, window time.Duration, matchCustomerOnly bool) ([]models.CustomerCase, error) {
	var rows []models.CustomerCase
	err := scopedComplaintCandidates(db.DB.WithContext(ctx), tenantID, channelID, subjectType, subjectID, customerCode, window, matchCustomerOnly).
		Order("updated_at DESC").Limit(maxCandidates).Find(&rows).Error
	return rows, err
}

func scopedComplaintCandidates(tx *gorm.DB, tenantID, channelID, subjectType, subjectID, customerCode string, window time.Duration, matchCustomerOnly bool) *gorm.DB {
	return complaintScope(tx, tenantID, channelID, subjectType, subjectID, customerCode, matchCustomerOnly).
		Where("(status IN ? OR (status = ? AND resolved_at > ?))",
			[]string{StatusOpen, StatusInProgress}, StatusResolved, time.Now().Add(-window))
}

// complaintScope is every case a chat's report may see or join, whatever
// its status: the bot's case list, the candidates and a replayed turn all
// stay inside it.
func complaintScope(tx *gorm.DB, tenantID, channelID, subjectType, subjectID, customerCode string, matchCustomerOnly bool) *gorm.DB {
	q := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ?", tenantID, CaseKindComplaint)
	if subjectType == "group" && channelID != "" {
		// Zalo group IDs are channel scoped. A group report can only update
		// a case opened for that group, even if another group serves the
		// same customer. Ignore older cases linked to a different customer.
		q = q.Where("subject_type = ? AND subject_id = ? AND channel_id = ?", subjectType, subjectID, channelID)
		if matchCustomerOnly {
			q = q.Where("customer_code <> '' AND customer_code = ? AND private = ?", customerCode, false)
		} else if customerCode != "" {
			q = q.Where("customer_code IN ?", []string{customerCode, ""})
		}
	} else if matchCustomerOnly {
		q = q.Where("customer_code <> '' AND customer_code = ? AND private = ?", customerCode, false)
	} else if customerCode != "" {
		q = q.Where("((subject_type = ? AND subject_id = ?) OR (customer_code = ? AND private = ?))", subjectType, subjectID, customerCode, false)
	} else {
		q = q.Where("subject_type = ? AND subject_id = ?", subjectType, subjectID)
	}
	return q
}

// errReplayOutOfScope: a retried turn's saved case is not the chat's
// any more (its customer changed, or it predates the chat's current scope).
var errReplayOutOfScope = errors.New("retried complaint turn is outside the chat's scope")

// replayInScope reports whether a retried turn's saved case is still one the
// report's chat may see. A replay never shows another chat's or customer's case.
func replayInScope(ctx context.Context, r Report, caseID string) (bool, error) {
	var n int64
	err := complaintScope(db.DB.WithContext(ctx), r.TenantID, r.ChannelID, r.SubjectType, r.SubjectID, r.CustomerCode, r.MatchCustomerOnly).
		Where("id = ?", caseID).Count(&n).Error
	return n == 1, err
}

// OpenCases returns the chat's (or the customer code's) cases that still
// need staff, newest first.
func OpenCases(ctx context.Context, tenantID, subjectType, subjectID, customerCode string) []models.CustomerCase {
	if db.DB == nil || tenantID == "" || subjectID == "" {
		return nil
	}
	q := db.DB.WithContext(ctx).Where("tenant_id = ? AND case_kind = ? AND status IN ?", tenantID, CaseKindComplaint, []string{StatusOpen, StatusInProgress})
	if customerCode != "" {
		q = q.Where("((subject_type = ? AND subject_id = ?) OR (customer_code = ? AND private = ?))", subjectType, subjectID, customerCode, false)
	} else {
		q = q.Where("subject_type = ? AND subject_id = ?", subjectType, subjectID)
	}
	var rows []models.CustomerCase
	if err := q.Order("updated_at DESC").Limit(maxCandidates).Find(&rows).Error; err != nil {
		log.Printf("[cases] open cases for %s/%s: %v", subjectType, subjectID, err)
		return nil
	}
	return rows
}

// TurnCaseState reports what the bot recorded in one chat turn: whether it
// recorded any report, and whether staff know about every one of them.
func TurnCaseState(ctx context.Context, tenantID, turnID string) (recorded, notified bool) {
	state, _ := LookupComplaintTurn(ctx, tenantID, turnID)
	return state.Recorded, state.Notified
}

type ComplaintTurn struct {
	Recorded bool
	Notified bool
}

// LookupComplaintTurn distinguishes an unrecorded turn from a failed lookup.
// The latter must never authorize a general handover.
func LookupComplaintTurn(ctx context.Context, tenantID, turnID string) (ComplaintTurn, error) {
	if db.DB == nil || turnID == "" {
		return ComplaintTurn{}, errors.New("complaint turn unavailable")
	}
	var rows []struct{ StaffNotified bool }
	err := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).Select("customer_case_events.staff_notified").
		Joins("JOIN customer_cases ON customer_cases.id = customer_case_events.case_id AND customer_cases.tenant_id = customer_case_events.tenant_id").
		Where("customer_case_events.tenant_id = ? AND customer_case_events.turn_id = ? AND customer_case_events.actor = ? AND customer_cases.case_kind = ?",
			tenantID, turnID, SourceBot, CaseKindComplaint).Find(&rows).Error
	if err != nil {
		return ComplaintTurn{}, err
	}
	state := ComplaintTurn{Recorded: len(rows) > 0, Notified: len(rows) > 0}
	for _, row := range rows {
		state.Notified = state.Notified && row.StaffNotified
	}
	return state, nil
}

// priorTurnOutcome is what a turn already recorded (its latest report), for
// a retried message: the retry must not open or follow up a case again.
func priorTurnOutcome(ctx context.Context, tenantID, turnID string) (Outcome, bool, error) {
	var ev models.CustomerCaseEvent
	err := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Select("customer_case_events.*").
		Joins("JOIN customer_cases ON customer_cases.id = customer_case_events.case_id").
		Where("customer_case_events.tenant_id = ? AND customer_case_events.turn_id = ? AND customer_case_events.actor = ? AND customer_cases.case_kind = ?",
			tenantID, turnID, SourceBot, CaseKindComplaint).
		Order("customer_case_events.created_at DESC").First(&ev).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Outcome{}, false, nil
	}
	if err != nil {
		return Outcome{}, false, err
	}
	var c models.CustomerCase
	err = db.DB.WithContext(ctx).Where("id = ? AND case_kind = ?", ev.CaseID, CaseKindComplaint).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Outcome{}, false, nil
	}
	if err != nil {
		return Outcome{}, false, err
	}
	return complaintEventOutcome(c, ev, true), true, nil
}

// caseNotified reports whether staff were told about the case's current
// opening: an event since its latest opened/reopened event was delivered.
func caseNotified(tx *gorm.DB, caseID string) bool {
	var since models.CustomerCaseEvent
	if err := tx.Select("created_at").Where("case_id = ? AND kind IN ?", caseID, []string{"opened", "reopened"}).
		Order("created_at DESC").First(&since).Error; err != nil {
		return false
	}
	var n int64
	tx.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND staff_notified = ? AND created_at >= ?", caseID, true, since.CreatedAt).Count(&n)
	return n > 0
}

// sessionNotified reports whether staff were told about what this session
// already reported on the case.
func sessionNotified(tx *gorm.DB, caseID, sessionID string) bool {
	var n int64
	tx.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND session_id = ? AND staff_notified = ?", caseID, sessionID, true).Count(&n)
	return n > 0
}

func create(ctx context.Context, r Report) (models.CustomerCase, string, error) {
	now := time.Now()
	c := models.CustomerCase{
		ID: pkg.NewUUID(), TenantID: r.TenantID, ChannelID: r.ChannelID,
		CaseKind: CaseKindComplaint, ReceiptCode: caselink.NewReceiptCode(CaseKindComplaint),
		SubjectType: r.SubjectType, SubjectID: r.SubjectID, ZaloUserID: r.ZaloUserID, ZaloGroupID: r.ZaloGroupID,
		ReporterName: truncate(r.ReporterName, 250), CustomerName: truncate(r.CustomerName, 250), CustomerCode: truncate(r.CustomerCode, 60),
		Type: r.Type, Severity: r.Severity, Title: r.Title, Detail: r.Detail, Evidence: r.Evidence,
		Images: "[]", Status: StatusOpen, Source: r.Source, OpenedSessionID: r.SessionID,
		Stream:    r.stream,
		CreatedAt: now, UpdatedAt: now,
	}
	var eventID string
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := assignMentionedStaff(tx, &c, r); err != nil {
			return err
		}
		if err := tx.Create(&c).Error; err != nil {
			return err
		}
		images, err := linkCaseImagesTx(tx, c.ID, r)
		if err != nil {
			return err
		}
		if len(images) > 0 {
			imagesJSON, _ := json.Marshal(mergeImages(nil, images))
			c.Images = string(imagesJSON)
			if err := tx.Model(&c).UpdateColumn("images", c.Images).Error; err != nil {
				return err
			}
		}
		ev := newEvent(c, "opened", r.Source, r.ReporterName, r.SessionID, eventText(r), images)
		ev.ZaloUserID, ev.TurnID = r.ZaloUserID, r.TurnID
		eventID = ev.ID
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		return saveComplaintMessageLinks(tx, c, r, ev.CreatedAt)
	})
	return c, eventID, err
}

// join adds a report to an earlier case. The case is re-read and locked
// inside the transaction, so a status change or another report that landed
// after the candidates were read is not overwritten.
func join(ctx context.Context, caseID string, r Report) (Outcome, error) {
	var out Outcome
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		candidates, err := verifiedComplaintCandidates(tx, r)
		if err != nil {
			return err
		}
		if len(candidates) != 1 || candidates[0].ID != caseID {
			return errNoCase
		}
		staff, err := mentionedStaff(tx, r)
		if err != nil {
			return err
		}
		var c models.CustomerCase
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", r.TenantID, caseID).First(&c).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errNoCase
			}
			return err
		}
		// Staff may have closed it while the model was deciding: a case
		// that is no longer a candidate is not joined (a new one opens).
		if !candidate(c, time.Now(), r.settings.ResolvedWindow()) {
			return errNoCase
		}
		// A retried turn must not append a second event or attach more images.
		if r.TurnID != "" {
			var prior models.CustomerCaseEvent
			err := tx.Where("case_id = ? AND turn_id = ?", c.ID, r.TurnID).First(&prior).Error
			if err == nil {
				out = complaintEventOutcome(c, prior, true)
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		r.Images = complaintFollowupImages(r)
		reportImages, err := linkCaseImagesTx(tx, c.ID, r)
		if err != nil {
			return err
		}
		now := time.Now()
		material := r.materialUpdate
		updates := map[string]interface{}{"updated_at": now}
		if applyMentionedStaff(&c, r, staff) {
			material = true
			updates["assignee_id"] = c.AssigneeID
			updates["assignee_whitelist_id"] = c.AssigneeWhitelistID
			updates["assignee_zalo_id"] = c.AssigneeZaloID
			updates["assignee_name"] = c.AssigneeName
		}
		images := mergeImages(parseImages(c.Images), reportImages)
		if imagesJSON, _ := json.Marshal(images); string(imagesJSON) != c.Images {
			material = material || len(reportImages) != 0
			updates["images"] = string(imagesJSON)
			c.Images = string(imagesJSON)
		}
		if severityRank(r.Severity) > severityRank(c.Severity) {
			material = true
			updates["severity"] = r.Severity
			c.Severity = r.Severity
		}
		if c.Stream == "" && r.stream != "" {
			updates["stream"] = r.stream
			c.Stream = r.stream
		}
		if c.CustomerCode == "" && r.CustomerCode != "" {
			updates["customer_code"] = r.CustomerCode
			c.CustomerCode = r.CustomerCode
		}

		kind, action := "followup", ActionFollowup
		var linkedNotified bool
		switch {
		case r.Source == SourceSummary:
			// The summarizer reads the session after the fact: it never
			// counts as the customer asking again and never reopens a case.
			action, kind = ActionLinked, "linked"
			if sessionAlreadyOnCase(tx, c.ID, r.SessionID) {
				// The bot already recorded this session's report on the case:
				// staff know if that report reached them.
				out = Outcome{Action: action, Case: c, linkedNotified: sessionNotified(tx, c.ID, r.SessionID)}
				if len(updates) > 1 {
					return tx.Model(&models.CustomerCase{}).Where("id = ?", c.ID).Updates(updates).Error
				}
				return nil
			}
			linkedNotified = caseNotified(tx, c.ID)
		case !IsOpen(c.Status):
			action, kind = ActionReopened, "reopened"
			updates["status"] = StatusOpen
			updates["resolved_at"] = nil
			// The follow-up cooldown starts again with the new opening: an
			// alert about the earlier opening says nothing about this one.
			updates["last_alert_at"] = nil
			c.LastAlertAt = nil
			updates["followup_count"] = gorm.Expr("followup_count + 1")
			updates["last_followup_at"] = now
			c.Status, c.ResolvedAt = StatusOpen, nil
			c.FollowupCount++
			c.LastFollowupAt = &now
		default:
			updates["followup_count"] = gorm.Expr("followup_count + 1")
			updates["last_followup_at"] = now
			c.FollowupCount++
			c.LastFollowupAt = &now
		}
		c.UpdatedAt = now
		if err := tx.Model(&models.CustomerCase{}).Where("id = ?", c.ID).Updates(updates).Error; err != nil {
			return err
		}
		ev := newEvent(c, kind, r.Source, r.ReporterName, r.SessionID, eventText(r), reportImages)
		ev.ZaloUserID, ev.TurnID = r.ZaloUserID, r.TurnID
		ev.MaterialUpdate = action == ActionFollowup && material
		if action == ActionLinked {
			ev.StaffNotified = linkedNotified
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		if err := saveComplaintMessageLinks(tx, c, r, ev.CreatedAt); err != nil {
			return err
		}
		out = complaintEventOutcome(c, *ev, false)
		out.linkedNotified = linkedNotified
		return nil
	})
	return out, err
}

// candidate reports whether c may still take a new report: open, or
// resolved within window (the Candidates query, re-checked under the row
// lock).
func candidate(c models.CustomerCase, now time.Time, window time.Duration) bool {
	if IsOpen(c.Status) {
		return true
	}
	return c.Status == StatusResolved && c.ResolvedAt != nil && c.ResolvedAt.After(now.Add(-window))
}

func sessionAlreadyOnCase(tx *gorm.DB, caseID, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	var n int64
	tx.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND session_id = ?", caseID, sessionID).Count(&n)
	return n > 0
}

func newEvent(c models.CustomerCase, kind, actor, actorName, sessionID, text string, images []models.CaseImage) *models.CustomerCaseEvent {
	imagesJSON := "[]"
	if len(images) > 0 {
		b, _ := json.Marshal(images)
		imagesJSON = string(b)
	}
	return &models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: c.TenantID, CaseID: c.ID, Kind: kind, Actor: actor,
		ActorName: truncate(actorName, 250), SessionID: sessionID, Text: truncate(text, 6000),
		Images: imagesJSON, CreatedAt: time.Now(),
	}
}

// AddEventTx appends a history line written by staff, inside tx.
func AddEventTx(tx *gorm.DB, c models.CustomerCase, kind, actorName, text string) error {
	return tx.Create(newEvent(c, kind, SourceStaff, actorName, "", text, nil)).Error
}

func eventText(r Report) string {
	var parts []string
	if r.Title != "" {
		parts = append(parts, r.Title)
	}
	if r.Detail != "" && r.Detail != r.Title {
		parts = append(parts, r.Detail)
	}
	if r.Evidence != "" {
		parts = append(parts, fmt.Sprintf("Khách nói: \"%s\"", r.Evidence))
	}
	return strings.Join(parts, "\n")
}

// ParseImages reads a case's image list.
func ParseImages(raw string) []models.CaseImage { return parseImages(raw) }

func parseImages(raw string) []models.CaseImage {
	var out []models.CaseImage
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// mergeImages appends the images not already on the case, oldest kept
// first, up to maxImagesPerCase. It always returns a non-nil list.
func mergeImages(have, add []models.CaseImage) []models.CaseImage {
	out := append([]models.CaseImage{}, have...)
	seen := make(map[string]bool, len(have))
	for _, im := range have {
		key := im.URL
		if key == "" {
			key = im.ImageID
		}
		seen[key] = true
	}
	for _, im := range add {
		key := im.URL
		if key == "" {
			key = im.ImageID
		}
		if key == "" || seen[key] || len(out) >= maxImagesPerCase {
			continue
		}
		seen[key] = true
		out = append(out, im)
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
