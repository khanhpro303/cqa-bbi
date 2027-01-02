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
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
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
	askTimeout = 3 * time.Minute
	// maxReadings bounds what one run reads of one group; the next goes on.
	maxReadings = 8
	// maxFailures in a row end a run: the model, not the group, is at fault.
	maxFailures = 2
	// openWorks bounds what suggestions are compared with, matched how many of
	// them are.
	openWorks = 300
	matched   = 60
)

// Why a group was not read to the end. The casework.InternalGroup... reasons
// stand here too.
const (
	ProblemStranger = "stranger"    // someone who is no colleague writes there
	ProblemNoChat   = "no_chat"     // the app has no conversation of it yet
	ProblemAI       = "ai_failed"   // the model did not answer, or not usably
	ProblemQuota    = "ai_refused"  // no model, no key, or its quota is used up
	ProblemBudget   = "budget"      // the day's budget is used up
	ProblemBehind   = "behind"      // there was more than one run reads
	ProblemWaiting  = "not_reached" // the run ended before its turn
	ProblemApp      = "app_failed"  // the app's own fault; the log has it
	problemGone     = "gone"        // it is not chosen any more
	problemNone     = ""
)

// Runner runs the job. Its fields are replaced in tests.
type Runner struct {
	Ask   Ask
	Tools func(ctx context.Context, tenantID string) []Tool
	// Tell tells those who may see the suggestions a run wrote that there are
	// some.
	Tell func(ctx context.Context, run models.JobRun)
	Now  func() time.Time
}

// ErrRunning: another run of the company is under way.
var ErrRunning = errors.New("đang có một lượt đọc khác chạy")

// ErrOff: the AI Agents switch is off, which stops this too.
var ErrOff = errors.New("công tắc Agents AI đang tắt nên chưa đọc nhóm nào")

// summary is what a run says of itself. Whoever may see jobs reads it, so it
// has counts and nothing of what was read.
type summary struct {
	Message  string         `json:"message"`
	Groups   int            `json:"groups"`
	Read     int            `json:"read"`
	Messages int            `json:"messages"`
	New      int            `json:"new"`
	Again    int            `json:"again"`
	Settled  int            `json:"settled"`
	Dropped  int            `json:"dropped"`
	Problems map[string]int `json:"problems,omitempty"`
}

// Run reads every chosen group once, one after another.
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
	sum, err := rn.readAll(ctx, job.TenantID, run.ID)
	if sum.New > 0 && rn.Tell != nil {
		rn.Tell(context.WithoutCancel(ctx), run)
	}
	return rn.finish(job, run, sum, err)
}

func (rn *Runner) finish(job models.Job, run models.JobRun, sum summary, failed error) (*models.JobRun, error) {
	finished := rn.Now()
	run.Status, run.FinishedAt = "success", &finished
	sum.Message = fmt.Sprintf("Đọc %d/%d nhóm, %d tin: %d đề xuất mới", sum.Read, sum.Groups, sum.Messages, sum.New)
	if failed != nil {
		run.Status, run.ErrorMessage = "error", failed.Error()
	} else if left := sum.Groups - sum.Read; left > 0 {
		if run.Status = "error"; sum.Read > 0 {
			run.Status = "partial"
		}
		run.ErrorMessage = fmt.Sprintf("Chưa đọc hết %d/%d nhóm. Xem lý do từng nhóm ở Đề xuất hôm nay trong Hỏi CQA.", left, sum.Groups)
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

// reader is one run at work.
type reader struct {
	*Runner
	tenantID  string
	runID     string
	zone      *time.Location
	budget    float64
	zalos     db.CompanyZalos
	tools     []Tool
	teachings []string
	sum       summary
	// fresh are the suggestions this run wrote.
	fresh []string
}

func (rn *Runner) readAll(ctx context.Context, tenantID, runID string) (summary, error) {
	var none summary
	conn := db.DB.WithContext(ctx)
	if on, err := agentswitch.Enabled(conn, tenantID); err != nil || !on {
		if err == nil {
			err = ErrOff
		}
		return none, err
	}
	var groups []models.WorkSuggestionGroup
	if err := conn.Where("tenant_id = ?", tenantID).Order("read_at, group_id").Find(&groups).Error; err != nil {
		return none, err
	}
	if len(groups) == 0 {
		return none, errors.New("chưa chọn nhóm nào để đọc")
	}
	settings, err := LoadSettings(ctx, conn, tenantID)
	if err != nil {
		return none, err
	}
	r := &reader{Runner: rn, tenantID: tenantID, runID: runID, zone: zoneOf(tenantID), budget: settings.BudgetUSD, sum: summary{Groups: len(groups), Problems: map[string]int{}}}
	if r.zalos, err = db.LoadCompanyZalos(conn, tenantID); err != nil {
		return r.sum, err
	}
	if r.teachings, err = teachings(ctx, tenantID); err != nil {
		return r.sum, err
	}
	r.tools = rn.Tools(ctx, tenantID)

	failures, stop := 0, problemNone
	for _, group := range groups {
		if stop == problemNone && r.stopped(ctx) {
			stop = ProblemWaiting
		}
		problem := stop
		if problem == problemNone {
			problem = r.group(ctx, group.GroupID)
		}
		switch problem {
		case problemGone:
			r.sum.Groups--
			continue
		case ProblemAI:
			if failures++; failures >= maxFailures {
				stop = ProblemWaiting
			}
		case ProblemQuota, ProblemBudget:
			stop = problem
		default:
			failures = 0
		}
		if ctx.Err() != nil {
			stop = ProblemWaiting
		}
		if problem == problemNone {
			r.sum.Read++
		} else {
			r.sum.Problems[problem]++
		}
		// Who was not read keeps the place in the line that the last reading
		// gives, or the same groups would come last in every run.
		changes := map[string]any{"problem": problem}
		if !slices.Contains([]string{ProblemQuota, ProblemBudget, ProblemWaiting}, problem) {
			changes["read_at"] = rn.Now()
		}
		// The run may be out of time: how it went is saved all the same.
		if err := db.DB.WithContext(context.WithoutCancel(ctx)).Model(&models.WorkSuggestionGroup{}).Where("tenant_id = ? AND group_id = ?", tenantID, group.GroupID).
			Updates(changes).Error; err != nil {
			return r.sum, err
		}
	}
	if stop == problemNone {
		if err := r.match(ctx, groups); err != nil { // they are shown without it
			log.Printf("[work-suggestions] %s: compare with open work: %v", tenantID, err)
		}
	}
	return r.sum, nil
}

// stopped reports whether somebody stopped the run on the jobs page, or its
// time is over. Runs by the schedule hear of a stop in no other way.
func (r *reader) stopped(ctx context.Context) bool {
	var running int64
	err := db.DB.WithContext(ctx).Model(&models.JobRun{}).Where("id = ? AND status = 'running'", r.runID).Count(&running).Error
	return ctx.Err() != nil || err == nil && running == 0
}

// group reads what is new in one group and returns why it did not get through.
func (r *reader) group(ctx context.Context, groupID string) string {
	failed := func(what string, err error) string {
		if ctx.Err() != nil {
			return ProblemWaiting
		}
		if errors.Is(err, errGone) {
			return problemGone
		}
		log.Printf("[work-suggestions] %s: group %s: %s: %v", r.tenantID, groupID, what, err)
		return ProblemApp
	}
	conn := db.DB.WithContext(ctx)
	state, err := chosenGroup(conn, r.tenantID, groupID) // a run is long: it may have been left out since
	if err != nil {
		return failed("read how far it was read", err)
	}
	chat, problem, err := casework.CheckInternalGroup(ctx, r.tenantID, groupID)
	if err != nil {
		return failed("check", err)
	}
	if problem != "" {
		return problem
	}
	var conversation models.Conversation
	err = conn.Select("id").Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", r.tenantID, chat.Channel.ID, chat.ExternalConversationID()).Take(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ProblemNoChat
	}
	if err != nil {
		return failed("find its chat", err)
	}
	for range maxReadings {
		if r.stopped(ctx) {
			return ProblemWaiting
		}
		messages, err := unread(ctx, conn, conversation.ID, state, r.Now())
		if err != nil {
			return failed("read its messages", err)
		}
		if len(messages) == 0 {
			return problemNone
		}
		if hasStranger(r.zalos, chat.Channel.ID, messages) {
			return ProblemStranger
		}
		if problem, err := r.reading(ctx, &state, chat, conversation.ID, messages); err != nil {
			return failed("save a reading", err)
		} else if problem != problemNone {
			return problem
		}
	}
	return ProblemBehind
}

// reading has the AI read the next part of messages and saves what it found.
func (r *reader) reading(ctx context.Context, state *models.WorkSuggestionGroup, chat casework.InternalGroupChat, conversationID string, messages []models.Message) (string, error) {
	conn, now := db.DB.WithContext(ctx), r.Now()
	hasWork, err := linked(ctx, conn, r.tenantID, chat, messages)
	if err != nil {
		return "", err
	}
	in := input{Now: now.In(r.zone).Format(whenLayout + " (Monday)"), Group: clip(chat.Group.Name, 160), Messages: []line{}, Notes: []note{}, Tools: r.tools, Teachings: r.teachings}
	_ = json.Unmarshal(state.Notes, &in.Notes)
	codes, runes, taken := map[string]string{}, 0, 0
	type dated struct {
		line
		at time.Time
	}
	var lines []dated
	for i, m := range messages {
		code := fmt.Sprintf("M%d", i+1)
		l, ok := read(m, code, r.zone)
		size := utf8.RuneCountInString(l.Text)
		if runes > 0 && runes+size > readRunes {
			break
		}
		if taken++; !ok {
			continue
		}
		runes += size
		l.HasWork = hasWork[m.ExternalMessageID]
		codes[code] = m.ID
		lines = append(lines, dated{l, m.SentAt})
	}
	slices.SortStableFunc(lines, func(a, b dated) int { return a.at.Compare(b.at) })
	for _, l := range lines {
		in.Messages = append(in.Messages, l.line)
	}
	last := messages[taken-1]
	var out answer
	var rows []models.WorkSuggestion
	if len(in.Messages) > 0 {
		if in.Suggested, rows, err = pastOf(ctx, conn, r.tenantID, state.GroupID, now, r.zone); err != nil {
			return "", err
		}
		earlier := map[string]string{}
		for i, row := range rows {
			earlier[in.Suggested[i].ID] = row.ID
		}
		problem := problemNone
		if out, problem = r.ask(ctx, in, codes, earlier); problem != problemNone {
			return problem, nil
		}
	}
	return "", r.save(ctx, state, conversationID, last, out, len(in.Messages))
}

// ask asks for suggestions, and once more when the answer cannot be used or
// leaves some without a message to rest on. The second answer counts, unless
// it has fewer that can be used.
func (r *reader) ask(ctx context.Context, in input, codes, earlier map[string]string) (answer, string) {
	raw, err := json.Marshal(in)
	if err != nil {
		log.Printf("[work-suggestions] %s: write the input: %v", r.tenantID, err)
		return answer{}, ProblemApp
	}
	system := engine.BuildTaskPrompt(r.tenantID, engine.PromptWorkSuggestions, nil)
	var out answer
	var unusable error
	for try := range 2 {
		text := system
		if try > 0 {
			why := strings.Join(out.dropped, "; ")
			if unusable != nil {
				why = unusable.Error()
			}
			text += "\n\nLần trả lời trước chưa dùng được: " + why + ". Trả lời lại đầy đủ, đúng định dạng JSON."
		}
		answered, problem := r.call(ctx, engine.PromptWorkSuggestions, text, string(raw))
		if problem != problemNone {
			if try > 0 && unusable == nil { // the first answer had some that can be used
				break
			}
			return answer{}, problem
		}
		next, err := check(answered, codes, earlier, r.tools, r.zone)
		if try == 0 || unusable != nil || err == nil && len(next.found) >= len(out.found) {
			out, unusable = next, err
		}
		if unusable == nil && len(out.dropped) == 0 {
			break
		}
	}
	if unusable != nil {
		log.Printf("[work-suggestions] %s: unusable answer: %v", r.tenantID, unusable)
		return answer{}, ProblemAI
	}
	if len(out.dropped) > 0 {
		r.sum.Dropped += len(out.dropped)
		log.Printf("[work-suggestions] %s: %d suggestions without a message or words", r.tenantID, len(out.dropped))
	}
	return out, problemNone
}

// call is one call of the model, within the day's budget.
func (r *reader) call(ctx context.Context, task, system, in string) (string, string) {
	spent, err := spentToday(ctx, db.DB, r.tenantID, r.Now(), r.zone)
	if err != nil {
		log.Printf("[work-suggestions] %s: read the cost of today: %v", r.tenantID, err)
		return "", ProblemApp
	}
	if spent >= r.budget {
		return "", ProblemBudget
	}
	asking, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	out, err := r.Ask(asking, r.tenantID, task, system, in)
	switch {
	case err == nil:
		return out, problemNone
	case ctx.Err() != nil: // the run is over, which is no fault of the model
		return "", ProblemWaiting
	case errors.Is(err, ErrNoAI), engine.IsPermanentAIError(err):
		return "", ProblemQuota
	}
	return "", ProblemAI
}

// save writes what a reading found together with how far it got, so that a
// message is either read and answered for or still to read.
func (r *reader) save(ctx context.Context, state *models.WorkSuggestionGroup, conversationID string, last models.Message, out answer, messages int) error {
	now := r.Now()
	var fresh []string
	again := 0
	notes := []note{}
	_ = json.Unmarshal(state.Notes, &notes)
	if out.note != "" {
		notes = append(notes, note{now.In(r.zone).Format(whenLayout), out.note})
	}
	oldest := now.In(r.zone).AddDate(0, 0, -noteDays).Format(whenLayout)
	notes = slices.DeleteFunc(notes, func(n note) bool { return n.Day < oldest })
	notes = notes[max(0, len(notes)-notesMax):]
	kept, err := json.Marshal(notes)
	if err != nil {
		return err
	}
	err = db.TransactionRetryingDeadlock(db.DB.WithContext(context.WithoutCancel(ctx)), func(tx *gorm.DB) error {
		fresh, again = nil, 0
		if _, err := chosenGroup(tx.Clauses(clause.Locking{Strength: "UPDATE"}), r.tenantID, state.GroupID); err != nil {
			return err
		}
		for rank, s := range out.found {
			if s.same != "" {
				if open, err := goOn(tx, s, rank, now); err != nil {
					return err
				} else if open {
					again++
					continue
				}
			}
			evidence, _ := json.Marshal(s.evidence)
			row := models.WorkSuggestion{ID: uuid.NewString(), TenantID: r.tenantID, GroupID: state.GroupID, ConversationID: conversationID,
				Title: s.title, Reason: s.why, Todo: s.todo, Tool: s.tool, Evidence: evidence, At: s.at, Unsure: s.unsure, Rank: rank, SeenAt: now, CreatedAt: now}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			fresh = append(fresh, row.ID)
		}
		if len(out.settled) > 0 {
			if err := tx.Model(&models.WorkSuggestion{}).Where("tenant_id = ? AND id IN ? AND done_at IS NULL", r.tenantID, out.settled).
				Updates(map[string]any{"done_at": now, "done_by": ""}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&models.WorkSuggestionGroup{}).Where("tenant_id = ? AND group_id = ?", r.tenantID, state.GroupID).
			Updates(map[string]any{"read_to": last.CreatedAt, "read_to_id": last.ID, "notes": kept}).Error
	})
	if err != nil {
		return err
	}
	state.ReadTo, state.ReadToID, state.Notes = &last.CreatedAt, last.ID, kept
	r.fresh = append(r.fresh, fresh...)
	r.sum.Messages += messages
	r.sum.New += len(fresh)
	r.sum.Again += again
	r.sum.Settled += len(out.settled)
	return nil
}

// goOn brings an earlier suggestion up to date with what was read now. It
// reports false when that one is closed: what comes up after all is a new one,
// or nobody would see it.
func goOn(tx *gorm.DB, s suggestion, rank int, now time.Time) (bool, error) {
	var row models.WorkSuggestion
	if err := tx.Where("id = ?", s.same).Take(&row).Error; err != nil || row.DoneAt != nil {
		return false, err
	}
	evidence := []string{}
	_ = json.Unmarshal(row.Evidence, &evidence)
	evidence = without(append(evidence, s.evidence...))
	raw, _ := json.Marshal(evidence[max(0, len(evidence)-maxEvidence):])
	changes := map[string]any{"reason": s.why, "todo": s.todo, "evidence": raw, "unsure": s.unsure, "rank_no": rank, "seen_at": now}
	if s.at != nil {
		changes["at"] = s.at
	}
	if s.tool != "" {
		changes["tool"] = s.tool
	}
	return true, tx.Model(&row).Updates(changes).Error
}

// errGone: the company left the group out while it was being read.
var errGone = errors.New("the group is not chosen any more")

func chosenGroup(tx *gorm.DB, tenantID, groupID string) (models.WorkSuggestionGroup, error) {
	var row models.WorkSuggestionGroup
	err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errGone
	}
	return row, err
}

// match has the AI say which suggestions are open internal work already: when
// there are new ones, or new work that may be an older one done from a chat.
// Work has readers of its own, so what comes back is an ID and no words of it.
func (r *reader) match(ctx context.Context, groups []models.WorkSuggestionGroup) error {
	conn := db.DB.WithContext(ctx)
	ids := make([]string, len(groups))
	for i, group := range groups {
		ids[i] = group.GroupID
	}
	works, err := casework.OpenWorks(ctx, r.tenantID, ids, openWorks)
	if err != nil || len(works) == 0 {
		return err
	}
	since := func(at time.Time) bool { // of the run before this one
		return slices.ContainsFunc(groups, func(g models.WorkSuggestionGroup) bool { return g.ReadAt != nil && at.After(*g.ReadAt) })
	}
	if len(r.fresh) == 0 && !slices.ContainsFunc(works, func(w casework.ManagedWorkView) bool { return since(w.CreatedAt) }) {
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
		in.Suggestions = append(in.Suggestions, item{code, row.Title, clip(row.Todo, 300), names[row.GroupID], when(row.At)})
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
