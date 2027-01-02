package worksuggest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	// runTimeout stays under the 30 minutes the scheduler gives a job.
	runTimeout = 25 * time.Minute
	// maxFailures in a row end a run: the model, not what it reads, is at fault.
	maxFailures = 2
	// openWorks bounds what suggestions are compared with, matched how many of
	// them are.
	openWorks = 300
	matched   = 60
)

// Why a look did not get through, or a group was not read to the end. The
// casework.InternalGroup... reasons stand for groups too.
const (
	ProblemStranger = "stranger"    // someone who is no colleague writes there
	ProblemNoChat   = "no_chat"     // the app has no conversation of it yet
	ProblemAI       = "ai_failed"   // the model did not answer, or not usably
	ProblemQuota    = "ai_refused"  // no model, no key, or its quota is used up
	ProblemBudget   = "budget"      // the day's budget is used up
	ProblemBehind   = "behind"      // there was more than one run reads
	ProblemWaiting  = "not_reached" // the run ended before its turn
	ProblemApp      = "app_failed"  // the app's own fault; the log has it
	problemGone     = "gone"        // there is nobody to look for any more
	problemNone     = ""
)

// Runner runs the job. Its fields are replaced in tests.
type Runner struct {
	Explore Explore
	// Glance opens every page that has an overview for the person, so that a look
	// begins with the whole of the app before it. It adds what it shows to trail.
	Glance func(ctx context.Context, person Person, trail *Trail) []Page
	Ask    Ask
	// Tools are what the person could have the app do.
	Tools func(ctx context.Context, person Person) []Tool
	// Tell tells those who may see the suggestions a run wrote that there are
	// some.
	Tell func(ctx context.Context, run models.JobRun)
	Now  func() time.Time
}

// ErrRunning: another run of the company is under way.
var ErrRunning = errors.New("đang có một lượt xem khác chạy")

// ErrOff: the AI Agents switch is off, which stops this too.
var ErrOff = errors.New("công tắc Agents AI đang tắt nên AI chưa xem gì")

// ErrNothing: neither the app nor any group is there to be read.
var ErrNothing = errors.New("chưa cho AI xem cả app và cũng chưa chọn nhóm nào")

// summary is what a run says of itself. Whoever may see jobs reads it, so it
// has counts and nothing of what was read.
type summary struct {
	Message string `json:"message"`
	// Looks are whom the AI looked for, Looked those it got through with.
	Looks  int `json:"looks"`
	Looked int `json:"looked"`
	// Pages are the pages it opened, Groups the chosen ones, Read those without
	// anything left to read.
	Pages    int            `json:"pages"`
	Groups   int            `json:"groups"`
	Read     int            `json:"read"`
	Messages int            `json:"messages"`
	New      int            `json:"new"`
	Again    int            `json:"again"`
	Settled  int            `json:"settled"`
	Dropped  int            `json:"dropped"`
	Problems map[string]int `json:"problems,omitempty"`
}

// Run looks once for everybody there is to look for, one after another.
func (rn *Runner) Run(ctx context.Context, job models.Job) (*models.JobRun, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	release, err := lock(ctx, job.TenantID)
	if err != nil {
		return nil, err
	}
	defer release()
	started := rn.Now()
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: job.TenantID, StartedAt: started, Status: "running", Summary: "{}", CreatedAt: started}
	if err := db.DB.Create(&run).Error; err != nil {
		return nil, fmt.Errorf("record the run: %w", err)
	}
	sum, err := rn.lookAll(ctx, job.TenantID, run.ID)
	if sum.New > 0 && rn.Tell != nil {
		rn.Tell(context.WithoutCancel(ctx), run)
	}
	return rn.finish(job, run, sum, err)
}

func (rn *Runner) finish(job models.Job, run models.JobRun, sum summary, failed error) (*models.JobRun, error) {
	finished := rn.Now()
	run.Status, run.FinishedAt = "success", &finished
	sum.Message = fmt.Sprintf("Xem %d trang, đọc %d/%d nhóm (%d tin): %d đề xuất mới", sum.Pages, sum.Read, sum.Groups, sum.Messages, sum.New)
	if failed != nil {
		run.Status, run.ErrorMessage = "error", failed.Error()
	} else if sum.Looked < sum.Looks || sum.Read < sum.Groups {
		if run.Status = "error"; sum.Looked > 0 || sum.Read > 0 || sum.New > 0 {
			run.Status = "partial"
		}
		run.ErrorMessage = "AI chưa xem hết. Xem lý do ở Đề xuất hôm nay trong Hỏi CQA."
	}
	raw, _ := json.Marshal(sum)
	run.Summary = string(raw)
	// A run that somebody stopped stays as the jobs page noted it.
	err := db.DB.Model(&models.JobRun{}).Where("id = ? AND status = 'running'", run.ID).
		Updates(map[string]any{"status": run.Status, "finished_at": &finished, "summary": run.Summary, "error_message": run.ErrorMessage}).Error
	if err == nil {
		err = db.DB.Model(&models.Job{}).Where("id = ?", job.ID).
			Updates(map[string]any{"last_run_at": &finished, "last_run_status": run.Status, "updated_at": finished}).Error
	}
	if err != nil {
		log.Printf("[work-suggestions] %s: record the end of run %s: %v", job.TenantID, run.ID, err)
	}
	if run.ErrorMessage != "" {
		return &run, errors.New(run.ErrorMessage)
	}
	return &run, nil
}

func lockName(tenantID string) string { return "work_suggestions:" + tenantID }

// Running reports whether a run of the company is under way, on any server.
func Running(ctx context.Context, tenantID string) (bool, error) {
	var free *int
	err := db.DB.WithContext(ctx).Raw("SELECT IS_FREE_LOCK(?)", lockName(tenantID)).Row().Scan(&free)
	return free != nil && *free == 0, err
}

// lock keeps two runs of a company apart, on every server.
func lock(ctx context.Context, tenantID string) (release func(), err error) {
	pool, err := db.DB.DB()
	if err != nil {
		return nil, err
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	name := lockName(tenantID)
	var got *int
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 0)", name).Scan(&got); err != nil || got == nil || *got != 1 {
		_ = conn.Close()
		if err == nil {
			err = ErrRunning
		}
		return nil, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", name); err != nil {
			log.Printf("[work-suggestions] %s: release the lock: %v", tenantID, err)
		}
		_ = conn.Close()
	}, nil
}

// looker is one run at work.
type looker struct {
	*Runner
	tenantID  string
	runID     string
	zone      *time.Location
	settings  Settings
	zalos     db.CompanyZalos
	teachings []string
	sum       summary
	// fresh are the suggestions this run wrote, shown the pages it opened.
	fresh []string
	shown map[string]bool
}

func (rn *Runner) lookAll(ctx context.Context, tenantID, runID string) (summary, error) {
	var none summary
	conn := db.DB.WithContext(ctx)
	if on, err := agentswitch.Enabled(conn, tenantID); err != nil || !on {
		if err == nil {
			err = ErrOff
		}
		return none, err
	}
	settings, err := LoadSettings(ctx, conn, tenantID)
	if err != nil {
		return none, err
	}
	groups, err := Chosen(ctx, tenantID)
	if err != nil {
		return none, err
	}
	if !settings.App && len(groups) == 0 {
		return none, ErrNothing
	}
	r := &looker{Runner: rn, tenantID: tenantID, runID: runID, zone: zoneOf(tenantID), settings: settings, sum: summary{Problems: map[string]int{}}, shown: map[string]bool{}}
	if r.zalos, err = db.LoadCompanyZalos(conn, tenantID); err != nil {
		return r.sum, err
	}
	if r.teachings, err = teachings(ctx, tenantID); err != nil {
		return r.sum, err
	}
	audiences, err := r.audiences(ctx, groups)
	if err != nil {
		return r.sum, err
	}
	failures, stop, since := 0, "", time.Time{}
	for _, a := range audiences {
		r.sum.Looks++
		if stop == "" && r.stopped(ctx) {
			stop = ProblemWaiting
		}
		if stop != "" {
			r.sum.Problems[stop]++
			r.missed(context.WithoutCancel(ctx), a, stop)
			continue
		}
		problem := r.look(ctx, a)
		switch problem {
		case problemGone:
			r.sum.Looks--
			continue
		case problemNone, ProblemBehind:
			r.sum.Looked++
			failures = 0
		default:
			r.sum.Problems[problem]++
			if failures++; problem == ProblemQuota || problem == ProblemBudget || problem == ProblemWaiting {
				stop = problem
			} else if failures >= maxFailures {
				stop = ProblemWaiting
			}
		}
		if a.id == Managers && a.last != nil {
			since = *a.last
		}
	}
	if stop == "" {
		if err := r.match(ctx, groups, since); err != nil { // they are shown without it
			log.Printf("[work-suggestions] %s: compare with open work: %v", tenantID, err)
		}
	}
	return r.sum, nil
}

// stopped reports whether somebody stopped the run on the jobs page, or its
// time is over. Runs by the schedule hear of a stop in no other way.
func (r *looker) stopped(ctx context.Context) bool {
	if on, err := agentswitch.Enabled(db.DB.WithContext(ctx), r.tenantID); err == nil && !on {
		return true
	}
	var running int64
	err := db.DB.WithContext(ctx).Model(&models.JobRun{}).Where("id = ? AND status = 'running'", r.runID).Count(&running).Error
	return ctx.Err() != nil || err == nil && running == 0
}

// missed notes why an audience was not looked for. They keep their place in the
// line.
func (r *looker) missed(ctx context.Context, a audience, problem string) {
	row := models.WorkSuggestionLook{TenantID: r.tenantID, Audience: a.id, Problem: problem, CreatedAt: r.Now()}
	if err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"problem"})}).Create(&row).Error; err != nil {
		log.Printf("[work-suggestions] %s: note that %s was not looked for: %v", r.tenantID, a.id, err)
	}
}

// spent is Round.Budget.
func (r *looker) spent(ctx context.Context) (spent, budget float64, err error) {
	spent, err = spentToday(ctx, db.DB, r.tenantID, r.Now(), r.zone)
	return spent, r.settings.BudgetUSD, err
}

// affords says why the model is not to be asked now, "" when it is: that share of
// the day's budget is used.
func (r *looker) affords(ctx context.Context, share float64) string {
	spent, budget, err := r.spent(ctx)
	if err != nil {
		log.Printf("[work-suggestions] %s: read the cost of today: %v", r.tenantID, err)
		return ProblemApp
	}
	if spent >= budget*share {
		return ProblemBudget
	}
	return problemNone
}

// problemOf names why the model did not answer; ctx is the run's.
func (r *looker) problemOf(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return problemNone
	case ctx.Err() != nil: // the run is over, which is no fault of the model
		return ProblemWaiting
	case errors.Is(err, ErrSpent):
		return ProblemBudget
	case errors.Is(err, ErrNoAI), engine.IsPermanentAIError(err):
		return ProblemQuota
	}
	log.Printf("[work-suggestions] %s: the model did not answer: %v", r.tenantID, err)
	return ProblemAI
}

// call is one call of the model without tools, within the day's budget.
func (r *looker) call(ctx context.Context, task, system, in string) (string, string) {
	if problem := r.affords(ctx, 1); problem != problemNone {
		return "", problem
	}
	asking, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	out, err := r.Ask(asking, r.tenantID, task, system, in)
	return out, r.problemOf(ctx, err)
}

// match has the AI say which suggestions are open internal work already: when
// there are new ones, or new work that may be an older one done from a chat.
// Work has readers of its own, so what comes back is an ID and no words of it.
// since is when the managers were last looked for.
func (r *looker) match(ctx context.Context, groups []models.WorkSuggestionGroup, since time.Time) error {
	conn := db.DB.WithContext(ctx)
	ids := make([]string, len(groups))
	for i, group := range groups {
		ids[i] = group.GroupID
	}
	works, err := casework.OpenWorks(ctx, r.tenantID, ids, openWorks)
	if err != nil || len(works) == 0 {
		return err
	}
	if len(r.fresh) == 0 && !slices.ContainsFunc(works, func(w casework.ManagedWorkView) bool { return w.CreatedAt.After(since) }) {
		return nil
	}
	var rows []models.WorkSuggestion
	if err := conn.Where("tenant_id = ? AND done_at IS NULL AND NOT "+workStands+" AND seen_at > ?", r.tenantID, r.Now().AddDate(0, 0, -pastDays)).
		Order("created_at DESC, rank_no, id").Limit(matched).Find(&rows).Error; err != nil || len(rows) == 0 {
		return err
	}
	type item struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Detail string `json:"detail,omitempty"`
		Group  string `json:"group,omitempty"`
		At     string `json:"at,omitempty"`
	}
	var known []models.CRMGroup
	if err := conn.Select("id", "name").Where("tenant_id = ?", r.tenantID).Find(&known).Error; err != nil {
		return err
	}
	names := map[string]string{}
	for _, group := range known {
		names[group.ID] = group.Name
	}
	when := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return at.In(r.zone).Format(whenLayout)
	}
	in := struct {
		Suggestions []item `json:"suggestions"`
		Works       []item `json:"works"`
	}{}
	suggestions, cases := map[string]string{}, map[string]string{}
	for i, row := range rows {
		code := fmt.Sprintf("S%d", i+1)
		suggestions[code] = row.ID
		in.Suggestions = append(in.Suggestions, item{code, row.Title, clip(row.Todo, 300), names[groupOf(row)], when(row.At)})
	}
	for i, work := range works {
		code := fmt.Sprintf("W%d", i+1)
		cases[code] = work.ID
		in.Works = append(in.Works, item{code, clip(work.Title, 200), clip(engine.RedactPersonalZaloSecrets(work.Detail), 300), names[work.DeliveryGroupID], when(work.DueAt)})
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	answered, problem := r.call(ctx, engine.PromptWorkSuggestionMatch, engine.BuildTaskPrompt(r.tenantID, engine.PromptWorkSuggestionMatch, nil), string(raw))
	if problem != problemNone {
		return errors.New(problem)
	}
	var out struct {
		Same []struct{ Suggestion, Work string } `json:"same"`
	}
	if err := json.Unmarshal([]byte(engine.ExtractJSONObject(answered)), &out); err != nil {
		return fmt.Errorf("unusable answer: %w", err)
	}
	for _, pair := range out.Same {
		id, work := suggestions[strings.TrimSpace(pair.Suggestion)], cases[strings.TrimSpace(pair.Work)]
		if id == "" || work == "" {
			continue
		}
		if err := conn.Model(&models.WorkSuggestion{}).Where("id = ?", id).Update("work_id", work).Error; err != nil {
			return err
		}
	}
	return nil
}

// groupOf is the group a suggestion is about, "" when it rests on none.
func groupOf(row models.WorkSuggestion) string {
	if row.GroupID != "" {
		return row.GroupID
	}
	return append(list(row.GroupIDs), "")[0]
}
