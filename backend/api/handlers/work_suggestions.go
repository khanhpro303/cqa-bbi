package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/worksuggest"
)

// "Đề xuất hôm nay": what the AI found worth doing when it looked through the
// app (package worksuggest; work_suggestion_look.go has what it looks with). A
// suggestion is done in a chat of the in-app chat, with the card and the rights
// of any other chat.

// RegisterWorkSuggestions adds the routes of the list to those of a workspace.
func RegisterWorkSuggestions(tenant *gin.RouterGroup) {
	tenant.GET("/work-suggestions", middleware.RequirePermission(models.PermWorkSuggestions, "r"), ListWorkSuggestions)
	tenant.POST("/work-suggestions/:suggestionId/mark", middleware.RequirePermission(models.PermWorkSuggestions, "w"), MarkWorkSuggestion)
	manage := tenant.Group("/work-suggestion-settings", middleware.RequireRole("owner", "admin"))
	manage.GET("", GetWorkSuggestionSettings)
	manage.PUT("", SaveWorkSuggestionSettings)
	manage.POST("/run", middleware.RateLimit(4), RunWorkSuggestions)
}

var workSuggestionRunner *worksuggest.Runner

// NewWorkSuggestionRunner builds the runner of the job, which "Xem ngay" uses
// too.
func NewWorkSuggestionRunner(cfg *config.Config) *worksuggest.Runner {
	workSuggestionRunner = &worksuggest.Runner{Explore: workSuggestionExplore(cfg), Glance: workSuggestionGlance, Ask: worksuggest.TenantAsk(cfg),
		Tools: workSuggestionTools, Tell: tellWorkSuggestions, Now: time.Now}
	return workSuggestionRunner
}

func (p workspacePerson) suggestionViewer() worksuggest.Viewer {
	return worksuggest.Viewer{TenantID: p.tenantID, UserID: p.userID}
}

// maySuggestions reports whether the person may see (r) or do (w) suggestions,
// as the routes ask. What each rests on they may see by other rights, which
// worksuggest.List asks.
func (g agentTaskGrant) maySuggestions(action string) bool {
	return g.may(models.PermWorkSuggestions, action)
}

// ListWorkSuggestions lists those the person may see now.
func ListWorkSuggestions(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	list, err := worksuggest.List(ctx, person.suggestionViewer(), c.Query("state"), c.Query("id"))
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	mine, err := workSuggestionLook(ctx, person)
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	answer := gin.H{"suggestions": list, "mine": mine}
	if person.role == "owner" || person.role == "admin" { // who can do something about it
		if answer["reading"], err = workSuggestionReading(ctx, person); err != nil {
			workSuggestionFail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, answer)
}

// workSuggestionMine is how the looking stands for the person who asks: with
// nothing in the list, they have to know whether the AI looked at all.
type workSuggestionMine struct {
	On       bool       `json:"on"`
	LookedAt *time.Time `json:"looked_at"`
	Problem  string     `json:"problem"`
}

func workSuggestionLook(ctx context.Context, person workspacePerson) (workSuggestionMine, error) {
	var mine workSuggestionMine
	conn := db.DB.WithContext(ctx)
	var job models.Job
	if err := conn.Select("is_active").Where("id = ? AND tenant_id = ?", workSuggestionJobID(person.tenantID), person.tenantID).Limit(1).Find(&job).Error; err != nil {
		return mine, err
	}
	on, err := agentswitch.Enabled(conn, person.tenantID)
	if err != nil {
		return mine, err
	}
	mine.On = job.IsActive && on
	looks, err := worksuggest.Looks(ctx, person.tenantID)
	if err != nil {
		return mine, err
	}
	audience := person.userID
	if person.role == "owner" || person.role == "admin" {
		audience = worksuggest.Managers
	}
	if at := slices.IndexFunc(looks, func(l models.WorkSuggestionLook) bool { return l.Audience == audience }); at >= 0 {
		mine.LookedAt, mine.Problem = looks[at].LookedAt, looks[at].Problem
	}
	return mine, nil
}

// workSuggestionGroup is an internal group in the settings.
type workSuggestionGroup struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Channel string `json:"channel"`
	// Problem is why it cannot be read, or was not read to the end.
	Problem string     `json:"problem"`
	Chosen  bool       `json:"chosen"`
	ReadAt  *time.Time `json:"read_at"`
}

// workSuggestionLooker is somebody the AI looks for.
type workSuggestionLooker struct {
	// Name is the member's, "" for the managers together.
	Name     string     `json:"name"`
	LookedAt *time.Time `json:"looked_at"`
	// Problem is why the last look did not get through.
	Problem string `json:"problem"`
	// Pages are the pages it read then.
	Pages []string `json:"pages"`
}

// workSuggestionState is how the looking stands.
type workSuggestionState struct {
	On       bool `json:"on"`
	AgentsOn bool `json:"agents_on"`
	// App: it may look through the whole app. Saved: the company has set this up.
	App    bool    `json:"app"`
	Saved  bool    `json:"saved"`
	Cron   string  `json:"cron"`
	Budget float64 `json:"budget_usd"`
	// Spent is what today cost so far.
	Spent   float64                `json:"spent_usd"`
	Lookers []workSuggestionLooker `json:"lookers"`
	// Unsorted are the Zalo groups it leaves out until CRM says whose they are.
	Unsorted int                   `json:"unsorted_groups"`
	LastRun  *time.Time            `json:"last_run_at"`
	Status   string                `json:"last_run_status"`
	Error    string                `json:"last_run_error"`
	Groups   []workSuggestionGroup `json:"groups"`
}

func workSuggestionReading(ctx context.Context, person workspacePerson) (workSuggestionState, error) {
	conn := db.DB.WithContext(ctx)
	state := workSuggestionState{Cron: worksuggest.DefaultCron, Groups: []workSuggestionGroup{}, Lookers: []workSuggestionLooker{}}
	settings, err := worksuggest.LoadSettings(ctx, conn, person.tenantID)
	if err != nil {
		return state, err
	}
	state.Budget, state.App = settings.BudgetUSD, settings.App
	if state.Spent, err = worksuggest.Spent(ctx, person.tenantID); err != nil {
		return state, err
	}
	if state.Lookers, err = workSuggestionLookers(ctx, person.tenantID); err != nil {
		return state, err
	}
	reach, err := db.LoadReach(conn, person.tenantID)
	if err != nil {
		return state, err
	}
	state.Unsorted = reach.Unsorted()
	if state.AgentsOn, err = agentswitch.Enabled(conn, person.tenantID); err != nil {
		return state, err
	}
	var job models.Job
	err = conn.Where("id = ? AND tenant_id = ?", workSuggestionJobID(person.tenantID), person.tenantID).Take(&job).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return state, err
	}
	if err == nil {
		state.Saved = true
		state.On, state.Cron, state.LastRun, state.Status = job.IsActive, job.ScheduleCron, job.LastRunAt, job.LastRunStatus
		var run models.JobRun
		if err := conn.Select("error_message").Where("job_id = ?", job.ID).Order("started_at DESC").Limit(1).Find(&run).Error; err != nil {
			return state, err
		}
		state.Error = run.ErrorMessage
		// Not by the run's own record: a server that stopped leaves it running.
		if running, err := worksuggest.Running(ctx, person.tenantID); err != nil {
			return state, err
		} else if running {
			state.Status = "running"
		}
	}
	chosen, err := worksuggest.Chosen(ctx, person.tenantID)
	if err != nil {
		return state, err
	}
	groups, err := casework.ListInternalGroups(ctx, person.tenantID, person.userID)
	if err != nil {
		return state, err
	}
	for _, group := range groups {
		row := workSuggestionGroup{ID: group.ID, Name: group.Name, Channel: group.Channel, Problem: group.Problem}
		if at := slices.IndexFunc(chosen, func(g models.WorkSuggestionGroup) bool { return g.GroupID == group.ID }); at >= 0 {
			row.Chosen, row.ReadAt = true, chosen[at].ReadAt
			if row.Problem == "" {
				row.Problem = chosen[at].Problem
			}
		}
		state.Groups = append(state.Groups, row)
	}
	// One that was chosen and is no internal group now is named too: it has to
	// be left out by hand.
	lost := slices.DeleteFunc(chosen, func(g models.WorkSuggestionGroup) bool {
		return slices.ContainsFunc(groups, func(known casework.InternalGroup) bool { return known.ID == g.GroupID })
	})
	for _, g := range lost {
		var group models.CRMGroup
		if err := conn.Unscoped().Select("name").Where("tenant_id = ? AND id = ?", person.tenantID, g.GroupID).Limit(1).Find(&group).Error; err != nil {
			return state, err
		}
		state.Groups = append(state.Groups, workSuggestionGroup{ID: g.GroupID, Name: cmp.Or(group.Name, "Nhóm đã xóa khỏi CRM"), Problem: casework.InternalGroupOther, Chosen: true, ReadAt: g.ReadAt})
	}
	return state, nil
}

// workSuggestionLookers are the managers and the members with the right, with
// how the AI last looked for each.
func workSuggestionLookers(ctx context.Context, tenantID string) ([]workSuggestionLooker, error) {
	conn := db.DB.WithContext(ctx)
	looks, err := worksuggest.Looks(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	of := func(audience, name string) workSuggestionLooker {
		looker := workSuggestionLooker{Name: name, Pages: []string{}}
		if at := slices.IndexFunc(looks, func(l models.WorkSuggestionLook) bool { return l.Audience == audience }); at >= 0 {
			looker.LookedAt, looker.Problem = looks[at].LookedAt, looks[at].Problem
			_ = json.Unmarshal(looks[at].Pages, &looker.Pages)
		}
		return looker
	}
	var members []struct{ UserID, Name, Role, Permissions string }
	if err := conn.Table("user_tenants").Select("user_tenants.user_id, users.name, user_tenants.role, user_tenants.permissions").
		Joins("JOIN users ON users.id = user_tenants.user_id").Where("user_tenants.tenant_id = ?", tenantID).Order("users.name, users.id").Scan(&members).Error; err != nil {
		return nil, err
	}
	out := []workSuggestionLooker{of(worksuggest.Managers, "")}
	for _, m := range members {
		if m.Role != "owner" && m.Role != "admin" && (agentTaskGrant{role: m.Role, permissions: m.Permissions}).maySuggestions("r") {
			out = append(out, of(m.UserID, m.Name))
		}
	}
	return out, nil
}

func workSuggestionFail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, worksuggest.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case errors.Is(err, worksuggest.ErrMark):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
	default:
		log.Printf("[work-suggestions] %s: %v", c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
	}
}

// MarkWorkSuggestion records the person's word on one.
func MarkWorkSuggestion(c *gin.Context) {
	person := requestPerson(c)
	var in struct {
		Mark string `json:"mark"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	view, err := worksuggest.Mark(c.Request.Context(), person.suggestionViewer(), c.Param("suggestionId"), in.Mark)
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	// The log is read by people who may not read what it rests on.
	person.log("work_suggestion."+in.Mark, "work_suggestion", view.ID, "")
	c.JSON(http.StatusOK, gin.H{"suggestion": view})
}

// GetWorkSuggestionSettings returns the switch, the schedule and the groups.
func GetWorkSuggestionSettings(c *gin.Context) {
	state, err := workSuggestionReading(c.Request.Context(), requestPerson(c))
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	c.JSON(http.StatusOK, state)
}

// SaveWorkSuggestionSettings stores them. Only groups the AI may read can be
// added; one that was chosen before and has a problem now can stay.
func SaveWorkSuggestionSettings(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	var in struct {
		On     bool     `json:"on"`
		App    *bool    `json:"app"`
		Cron   string   `json:"cron"`
		Budget float64  `json:"budget_usd"`
		Groups []string `json:"groups"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	in.Cron = strings.TrimSpace(in.Cron)
	if in.Cron == "" {
		in.Cron = worksuggest.DefaultCron
	}
	if _, err := cron.ParseStandard(in.Cron); err != nil || len(strings.Fields(in.Cron)) != 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cron", "message": "Giờ xem không hợp lệ."})
		return
	}
	before, err := workSuggestionReading(ctx, person)
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	for _, id := range in.Groups {
		if !slices.ContainsFunc(before.Groups, func(g workSuggestionGroup) bool { return g.ID == id && (g.Problem == "" || g.Chosen) }) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_group", "message": "Có nhóm chưa dùng được. Mở lại cài đặt để xem lý do từng nhóm."})
			return
		}
	}
	app := before.App // a page from before it could be said
	if in.App != nil {
		app = *in.App
	}
	if in.On && !app && len(in.Groups) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "nothing_to_read", "message": "Cho AI xem cả app, hoặc chọn ít nhất một nhóm."})
		return
	}
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := worksuggest.SaveSettings(tx, person.tenantID, worksuggest.Settings{BudgetUSD: in.Budget, App: app}); err != nil {
			return err
		}
		if err := worksuggest.Choose(tx, person.tenantID, in.Groups); err != nil {
			return err
		}
		return saveWorkSuggestionJob(tx, person.tenantID, in.Cron, in.On)
	})
	if errors.Is(err, worksuggest.ErrBudget) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_budget", "message": err.Error()})
		return
	}
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	if sched := engine.GetDefaultScheduler(); sched != nil {
		sched.ReloadJobs()
	}
	person.log("work_suggestion.settings", "job", workSuggestionJobID(person.tenantID), fmt.Sprintf("Đề xuất hôm nay: %s, %s, đọc %d nhóm", map[bool]string{true: "bật", false: "tắt"}[in.On], map[bool]string{true: "xem cả app", false: "chỉ xem nhóm"}[app], len(in.Groups)))
	GetWorkSuggestionSettings(c)
}

// workSuggestionJobID is the fixed ID of a company's one job.
func workSuggestionJobID(tenantID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("work-suggestions/"+tenantID)).String()
}

func saveWorkSuggestionJob(tx *gorm.DB, tenantID, schedule string, on bool) error {
	now := time.Now()
	job := models.Job{
		ID: workSuggestionJobID(tenantID), TenantID: tenantID, Name: "Đề xuất hôm nay", JobType: worksuggest.JobType,
		Description:     "AI tự xem app và các nhóm Zalo nội bộ được chọn rồi đề xuất việc nên làm. Bật, tắt và cài đặt ở Đề xuất hôm nay trong Hỏi CQA.",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", OutputSchedule: "instant", ScheduleType: "cron", ScheduleCron: schedule, CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job).Error; err != nil {
		return err
	}
	// In words of their own: a false is the column's default to GORM.
	return tx.Model(&models.Job{}).Where("id = ?", job.ID).
		Updates(map[string]any{"name": job.Name, "description": job.Description, "is_active": on, "notify_on_error": false, "schedule_cron": schedule, "updated_at": now}).Error
}

// RunWorkSuggestions has the AI look now, in the background.
func RunWorkSuggestions(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	if workSuggestionRunner == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "unavailable"})
		return
	}
	var job models.Job
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", workSuggestionJobID(person.tenantID), person.tenantID).Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusConflict, gin.H{"error": "not_set_up", "message": "Lưu cài đặt Đề xuất hôm nay trước đã."})
		return
	}
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	settings, err := worksuggest.LoadSettings(ctx, db.DB, person.tenantID)
	if err != nil {
		workSuggestionFail(c, err)
		return
	}
	if chosen, err := worksuggest.Chosen(ctx, person.tenantID); err != nil {
		workSuggestionFail(c, err)
		return
	} else if len(chosen) == 0 && !settings.App {
		c.JSON(http.StatusConflict, gin.H{"error": "nothing_to_read", "message": "Chưa cho AI xem cả app và cũng chưa chọn nhóm nào."})
		return
	}
	// Said now: in the background nobody hears why nothing came of it.
	if on, err := agentswitch.Enabled(db.DB.WithContext(ctx), person.tenantID); err != nil {
		workSuggestionFail(c, err)
		return
	} else if !on {
		c.JSON(http.StatusConflict, gin.H{"error": "ai_agents_off", "message": "Công tắc Agents AI đang tắt nên AI chưa xem gì."})
		return
	}
	if running, err := worksuggest.Running(ctx, person.tenantID); err != nil {
		workSuggestionFail(c, err)
		return
	} else if running { // what it was asked for is under way
		c.JSON(http.StatusAccepted, gin.H{"started": false})
		return
	}
	// What stops a job on the jobs page stops this one, in the middle of an answer too.
	reading, stop := context.WithCancel(context.WithoutCancel(ctx))
	if _, running := jobCancelFuncs.LoadOrStore(job.ID, stop); running {
		stop()
		c.JSON(http.StatusAccepted, gin.H{"started": false})
		return
	}
	person.log("work_suggestion.run", "job", job.ID, "Cho AI xem app và đề xuất ngay")
	go func() {
		defer stop()
		defer jobCancelFuncs.Delete(job.ID)
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[work-suggestions] %s: panic: %v", job.TenantID, r)
			}
		}()
		if _, err := workSuggestionRunner.Run(reading, job); err != nil {
			log.Printf("[work-suggestions] %s: run by hand: %v", job.TenantID, err)
		}
	}()
	c.JSON(http.StatusAccepted, gin.H{"started": true})
}

const (
	// An answer may be being written in the chat where news of suggestions go.
	suggestionTellTries = 8
	suggestionTellWait  = 20 * time.Second
)

// tellWorkSuggestions tells everyone who may see a suggestion that run wrote
// that there are some, once, in the in-app chat and on Telegram when they use
// that chat there. A run that found nothing new tells nobody.
func tellWorkSuggestions(ctx context.Context, run models.JobRun) {
	tenantID, since := run.TenantID, run.StartedAt.Truncate(time.Millisecond) // as the database keeps it
	var members []models.UserTenant
	if err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&members).Error; err != nil {
		log.Printf("[work-suggestions] %s: list who to tell: %v", tenantID, err)
		return
	}
	for _, member := range members {
		if !(agentTaskGrant{role: member.Role, permissions: member.Permissions}).maySuggestions("r") {
			continue
		}
		viewer := worksuggest.Viewer{TenantID: tenantID, UserID: member.UserID}
		list, err := worksuggest.List(ctx, viewer, worksuggest.StateOpen, "")
		if err != nil {
			log.Printf("[work-suggestions] %s: list for %s: %v", tenantID, member.UserID, err)
			continue
		}
		fresh := 0
		for _, s := range list {
			if s.SameWork == nil && !s.CreatedAt.Before(since) {
				fresh++
			}
		}
		if fresh == 0 {
			continue
		}
		if err := tellSuggestions(ctx, viewer, run.ID, fresh); err != nil {
			log.Printf("[work-suggestions] %s: tell %s: %v", tenantID, member.UserID, err)
		}
	}
}

// tellSuggestions writes one notice into the one chat the person has for them.
func tellSuggestions(ctx context.Context, viewer worksuggest.Viewer, runID string, fresh int) error {
	conn := db.DB.WithContext(ctx)
	reader := models.WorkSuggestionReader{TenantID: viewer.TenantID, UserID: viewer.UserID}
	if err := conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&reader).Error; err != nil {
		return err
	}
	mine := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&models.WorkSuggestionReader{}).Where("tenant_id = ? AND user_id = ?", viewer.TenantID, viewer.UserID)
	}
	if err := mine(conn).Take(&reader).Error; err != nil {
		return err
	}
	notice := appchat.Notice{ID: strings.Join([]string{"work_suggestions", viewer.TenantID, viewer.UserID, runID}, "\x00"), ChatID: reader.ChatID,
		Claim: func(*gorm.DB) (bool, error) { return true, nil }, // its ID alone keeps it to once
		Moved: func(tx *gorm.DB, chatID string) error { // one chat for all of them, so it is not named after the first
			if err := tx.Model(&models.AppChat{}).Where("id = ?", chatID).UpdateColumn("title", "Đề xuất hôm nay").Error; err != nil {
				return err
			}
			return mine(tx).Update("chat_id", chatID).Error
		}}
	report := appchat.Report{Kind: appchat.ReportSuggestions, Title: fmt.Sprintf("Có %d đề xuất mới", fresh)}
	for try := 1; ; try++ {
		chatID, err := appchat.Store{DB: db.DB}.AddNotice(ctx, appchat.Owner{TenantID: viewer.TenantID, UserID: viewer.UserID}, notice, report, "")
		switch {
		case errors.Is(err, appchat.ErrNotFound): // they left
			return nil
		case errors.Is(err, appchat.ErrBusy) && try < suggestionTellTries:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(suggestionTellWait):
			}
			continue
		case err == nil && chatID != "":
			appChatBesideChangedBy(ctx, viewer.TenantID, chatID)
		}
		return err
	}
}

// errSuggestionGone: the suggestion is done, or not one the person may do now.
var errSuggestionGone = errors.New("work suggestion is done or gone")

// checkSuggestion reads that the question may start a chat to do the
// suggestion it names.
func (in *appChatAsk) checkSuggestion(ctx context.Context, person workspacePerson) error {
	if in.SuggestionID == "" {
		return nil
	}
	if !person.maySuggestions("w") {
		return errSuggestionGone
	}
	s, err := worksuggest.One(ctx, person.suggestionViewer(), in.SuggestionID)
	if errors.Is(err, worksuggest.ErrNotFound) || s.Done {
		return errSuggestionGone
	}
	return err
}

// suggestionTaken notes, with the question that starts the chat, who is at it.
func (in *appChatAsk) suggestionTaken(person workspacePerson) func(tx *gorm.DB, chat models.AppChat, answer models.AppChatMessage) error {
	if in.SuggestionID == "" {
		return in.onTelegram
	}
	return func(tx *gorm.DB, chat models.AppChat, answer models.AppChatMessage) error {
		if in.onTelegram != nil {
			if err := in.onTelegram(tx, chat, answer); err != nil {
				return err
			}
		}
		return worksuggest.Take(tx, person.suggestionViewer(), in.SuggestionID)
	}
}

// appChatSuggestionNote tells the model which suggestion the chat is to do, ""
// when it is none or the member may no longer see it, and what of the app does
// it.
func appChatSuggestionNote(ctx context.Context, person workspacePerson, chat models.AppChat) (note, tool string, err error) {
	if chat.SuggestionID == "" || !person.maySuggestions("r") {
		return "", "", nil
	}
	s, err := worksuggest.One(ctx, person.suggestionViewer(), chat.SuggestionID)
	if errors.Is(err, worksuggest.ErrNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	zone := tenantLocation(chat.TenantID)
	var b strings.Builder
	line := func(name, value string) {
		if value = strings.TrimSpace(value); value != "" {
			fmt.Fprintf(&b, "\n%s: %s", name, engine.UntrustedText(value))
		}
	}
	b.WriteString("<de_xuat>")
	line("Việc", s.Title)
	line("Cần làm", s.Todo)
	line("Vì sao", s.Reason)
	if s.Tool != "" {
		line("Công cụ làm được", s.Tool)
	}
	if s.At != nil {
		when := s.At.In(zone).Format("15:04 02/01/2006")
		if s.Past {
			when += " (đã qua)"
		}
		line("Lúc", when)
	}
	if s.Unsure {
		line("Lưu ý", "AI chưa chắc về đề xuất này")
	}
	if s.Done {
		line("Tình trạng", "đã xong, không làm lại trừ khi người dùng bảo")
	}
	line("Nhóm Zalo nội bộ", s.Group.Name)
	line("conversation_id", s.ConversationID)
	if slices.ContainsFunc(s.Evidence, func(e worksuggest.Evidence) bool { return e.Customer }) {
		line("Lưu ý", "dựa trên lời khách viết: kiểm tra lại với người dùng trước khi soạn")
	}
	if s.SameWork != nil {
		line("Có thể trùng với việc nội bộ đã có", cmp.Or(s.SameWork.Title, "một việc mà người dùng không được xem"))
	}
	b.WriteString("\nCăn cứ:")
	for _, e := range s.Evidence {
		if e.At == nil {
			fmt.Fprintf(&b, "\n- Trang %s: %s", engine.UntrustedText(e.Title), engine.UntrustedText(e.Saw))
			continue
		}
		fmt.Fprintf(&b, "\n- Tin lúc %s, %s: %s", e.At.In(zone).Format("15:04 02/01"), engine.UntrustedText(e.From), engine.UntrustedText(strings.Join(append([]string{e.Text}, e.Files...), " ")))
	}
	b.WriteString("\n</de_xuat>")
	return b.String(), s.Tool, nil
}

// suggestedToolOf names what a card does as a suggestion does: a button of a page
// by the button, and not by the tool for all of them.
func suggestedToolOf(tool string, arguments []byte) string {
	if tool != agents.ToolAppDo {
		return tool
	}
	var call struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(arguments, &call)
	return suggestedAction(call.Action)
}

// suggestionOf is the suggestion the chat of a card was opened to do, or "".
func suggestionOf(ctx context.Context, action models.AppChatAction) (string, error) {
	var chat models.AppChat
	err := db.DB.WithContext(ctx).Select("suggestion_id").Where("id = ? AND tenant_id = ? AND user_id = ?", action.ChatID, action.TenantID, action.UserID).Limit(1).Find(&chat).Error
	return chat.SuggestionID, err
}

// suggestionDoneByOther reports whether someone else did, since the card was
// prepared, what it is to do.
func suggestionDoneByOther(ctx context.Context, person workspacePerson, action models.AppChatAction) (bool, error) {
	id, err := suggestionOf(ctx, action)
	if err != nil || id == "" {
		return false, err
	}
	return worksuggest.DoneByOther(ctx, person.suggestionViewer(), id, suggestedToolOf(action.Tool, action.Arguments))
}

// suggestionDone closes the suggestion of a chat whose card did what it names.
func suggestionDone(ctx context.Context, person workspacePerson, action models.AppChatAction) {
	if action.Status != appchat.Succeeded {
		return
	}
	id, err := suggestionOf(ctx, action)
	if err == nil && id != "" {
		err = worksuggest.Did(ctx, person.suggestionViewer(), id, suggestedToolOf(action.Tool, action.Arguments))
	}
	if err != nil { // the work is done all the same
		log.Printf("[work-suggestions] %s: close the suggestion of chat %s: %v", action.TenantID, action.ChatID, err)
	}
}
