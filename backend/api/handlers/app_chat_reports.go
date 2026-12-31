package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// An agent given work in the in-app chat reports there. The task engine has no
// part in it, as with the notices on Zalo (agenttask.Store.DueNotices): what is
// news is read from the tasks as they are, and written to the chat once.

const (
	appChatReportPoll  = 5 * time.Second
	appChatReportBatch = 200
	appChatReportPrune = time.Hour
)

// RunAppChatReports writes the reports that are due. It returns when ctx ends.
func RunAppChatReports(ctx context.Context) {
	ticker := time.NewTicker(appChatReportPoll)
	defer ticker.Stop()
	var pruned time.Time
	for {
		now := time.Now()
		err := reportAppChatWork(ctx, now)
		if now.Sub(pruned) > appChatReportPrune {
			pruned = now
			err = errors.Join(err, appchat.Store{DB: db.DB}.PruneFollowed(ctx, now))
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("[app-chat] reports unavailable: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func reportAppChatWork(ctx context.Context, now time.Time) error {
	for skip := 0; ; skip += appChatReportBatch { // some stay due: they must not stand before the others
		due, err := appchat.Store{DB: db.DB}.Due(ctx, now, skip, appChatReportBatch)
		if err != nil {
			return err
		}
		for _, news := range due {
			// ErrBusy: an answer is being written there; it is due again soon.
			if err := reportAppChatNews(ctx, news); err != nil && !errors.Is(err, appchat.ErrBusy) && ctx.Err() == nil {
				log.Printf("[app-chat] report of task %s: %v", news.TaskID, err)
			}
		}
		if len(due) < appChatReportBatch {
			return nil
		}
	}
}

// reportAppChatNews writes one report, with what its member may read of the
// work now.
func reportAppChatNews(ctx context.Context, news appchat.News) error {
	tasks, chats := AgentTaskStore(), appchat.Store{DB: db.DB}
	person := workspacePerson{tenantID: news.TenantID, userID: news.UserID}
	var err error
	if person.agentTaskGrant, err = agentTaskPerson(ctx, person.tenantID, person.userID); err != nil {
		return err
	}
	task, err := tasks.Get(ctx, news.TenantID, news.TaskID)
	if errors.Is(err, agenttask.ErrNotFound) || err == nil && (task.Runs != news.Runs || task.Status != news.Status) {
		return nil // it went on: what comes next is the news
	}
	if err != nil {
		return err
	}
	question, _ := agenttask.ReadQuestion(task.Question)
	report := appchat.Report{Kind: appChatReportKind(task, question)}
	if report.Kind == appchat.ReportBudget {
		if asked, err := chats.AskedToRaise(ctx, news); err != nil || asked {
			return err
		}
	}
	files, err := tasks.Files(ctx, news.TenantID, news.RootID)
	if err != nil {
		return err
	}
	// Read last: a run marks the root before it reads customers' data, so
	// this row names the data behind all of the above.
	root, err := tasks.Get(ctx, news.TenantID, news.RootID)
	if errors.Is(err, agenttask.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	viewer := agentTaskNames{}.forPerson(person)
	if !viewer.may(root, agentTaskRead) || !viewer.sees(root) {
		report.Hidden = true
		return addAppChatReport(ctx, chats, news, report, "")
	}
	report.Title, report.Personal = root.Title, root.OwnerUserID != ""
	report.Private = !agenttask.DataVisible(root, noRights)
	if agent, err := agents.GetAnyAgent(ctx, news.TenantID, task.AgentID); err == nil {
		report.Agent = agent.Name
	} else if !errors.Is(err, agents.ErrNotFound) {
		return err
	}
	text := task.Result
	switch report.Kind {
	case appchat.ReportDone:
		for _, f := range files {
			if f.UploadedBy == "" { // what the agents made
				report.Files = append(report.Files, appchat.ReportFile{ID: f.ID, Name: f.Name, ContentType: f.ContentType, Size: f.Size})
			}
		}
	case appchat.ReportFailed, appchat.ReportCancelled:
		text = task.Error
	default:
		text, report.Options = question.Text, question.Options
	}
	return addAppChatReport(ctx, chats, news, report, strings.TrimSpace(text))
}

func addAppChatReport(ctx context.Context, chats appchat.Store, news appchat.News, report appchat.Report, text string) error {
	err := chats.AddReport(ctx, news, report, text)
	if err == nil {
		appChatBesideChangedBy(ctx, news.TenantID, news.ChatID)
	}
	return err
}

func appChatReportKind(task models.AgentTask, question agenttask.Question) string {
	switch {
	case task.Status == agenttask.Succeeded:
		return appchat.ReportDone
	case task.Status == agenttask.Failed:
		return appchat.ReportFailed
	case task.Status == agenttask.Cancelled:
		return appchat.ReportCancelled
	case question.Kind == agenttask.AskApproval:
		return appchat.ReportApproval
	case question.Kind == agenttask.AskBudget:
		return appchat.ReportBudget
	}
	return appchat.ReportQuestion
}

// appChatReportJSON is a report for the page.
type appChatReportJSON struct {
	appchat.Report
	TaskID string `json:"task_id"`
	RootID string `json:"root_id"`
	// Open: the agent still waits for the answer.
	Open bool `json:"open,omitempty"`
}

// appChatStillAsked lists, by ID, the reports among messages whose question
// still waits for an answer.
func appChatStillAsked(ctx context.Context, messages []models.AppChatMessage) (map[string]bool, error) {
	asked := map[string][]models.AppChatMessage{} // by task
	var ids []string
	for _, m := range messages {
		if m.TaskStatus == agenttask.WaitingHuman {
			asked[m.TaskID], ids = append(asked[m.TaskID], m), append(ids, m.TaskID)
		}
	}
	open := map[string]bool{}
	if len(ids) == 0 {
		return open, nil
	}
	var waiting []models.AgentTask
	err := db.DB.WithContext(ctx).Select("id", "runs").Where("tenant_id = ? AND id IN ? AND status = ?", messages[0].TenantID, ids, agenttask.WaitingHuman).Find(&waiting).Error
	for _, task := range waiting {
		for _, m := range asked[task.ID] {
			open[m.ID] = m.TaskRun == task.Runs
		}
	}
	return open, err
}

// news tells the page, wherever the member is in the app, which chats have a
// report they have not seen, and whether more may come.
func (a *AppChatAPI) news(c *gin.Context) {
	person := requestPerson(c)
	unseen, waiting, err := a.store().Unseen(c.Request.Context(), appChatOwner(person))
	if err == nil && inboxSender != nil { // a scheduled message has news when it does not go out
		var scheduled int64
		scheduled, err = inboxSender.Expected(c.Request.Context(), person.tenantID, person.userID)
		waiting += scheduled
	}
	if err != nil {
		appChatFail(c, err)
		return
	}
	chats := make([]gin.H, len(unseen))
	for i, chat := range unseen {
		report, _ := appchat.ReportOf(chat.Last)
		chats[i] = gin.H{"id": chat.ID, "title": chat.Title, "news_at": chat.NewsAt, "kind": report.Kind, "agent": report.Agent, "work": report.Title}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"chats": chats, "waiting": waiting})
}

// seen notes that the member read the chat's reports up to until, the time of
// the last one on their page.
func (a *AppChatAPI) seen(c *gin.Context) {
	var in struct {
		Until time.Time `json:"until"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if c.ShouldBindJSON(&in) != nil || in.Until.IsZero() {
		appChatFail(c, appchat.ErrInvalid)
		return
	}
	if err := a.store().Seen(c.Request.Context(), appChatOwner(requestPerson(c)), c.Param("chatId"), in.Until); err != nil {
		appChatFail(c, err)
		return
	}
	appChatBesideChangedBy(c.Request.Context(), c.Param("tenantId"), c.Param("chatId"))
	c.Status(http.StatusNoContent)
}
