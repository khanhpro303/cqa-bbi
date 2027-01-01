package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// SourceBrowser is the session source of browser tasks.
const SourceBrowser = "browser"

// browserSessions shows browser tasks as agent sessions: their plan as the
// session's checklist, their log as its steps, and approval and review as
// the actions a manager can take there.
type browserSessions struct{ api BrowserTaskAPI }

// SessionProvider serves browser tasks to the agent sessions page.
func (a BrowserTaskAPI) SessionProvider() agentsession.Provider { return browserSessions{a} }

func (browserSessions) Name() string { return SourceBrowser }

func (p browserSessions) Sources(ctx context.Context, v agentsession.Viewer) []agentsession.SourceInfo {
	if !v.Allowed(models.PermAIAgentManagement, "r") {
		return nil
	}
	return []agentsession.SourceInfo{{Key: SourceBrowser, CanCreate: v.Allowed(models.PermAIAgentManagement, "w") && p.api.canOpen(ctx, v.TenantID)}}
}

// visibleAgents is nil when every task is visible; otherwise the agents
// whose tasks the viewer may see (sales agents need their own grant, and
// tasks of deleted agents need both).
func (p browserSessions) visibleAgents(ctx context.Context, v agentsession.Viewer) ([]string, map[string]agents.Agent, error) {
	list, err := agents.ListAgents(ctx, v.TenantID)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]agents.Agent, len(list))
	var ids []string
	for _, agent := range list {
		byID[agent.ID] = agent
		if !agent.IsSales() || v.Allowed(models.PermSalesAgentManagement, "r") {
			ids = append(ids, agent.ID)
		}
	}
	if v.Allowed(models.PermSalesAgentManagement, "r") {
		return nil, byID, nil
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, byID, nil
}

func (p browserSessions) List(ctx context.Context, v agentsession.Viewer, q agentsession.Query) ([]agentsession.Session, error) {
	if !v.Allowed(models.PermAIAgentManagement, "r") || (q.Source != "" && q.Source != SourceBrowser) {
		return nil, nil
	}
	visible, byID, err := p.visibleAgents(ctx, v)
	if err != nil {
		return nil, err
	}
	db := p.api.Store.DB.WithContext(ctx).Model(&models.BrowserTask{}).
		Select("id", "agent_id", "created_by", "runtime", "title", "goal", "status", "entry_url", "error_code", "tokens", "created_at", "updated_at").
		Where("tenant_id = ?", v.TenantID)
	if visible != nil {
		db = db.Where("agent_id IN ?", visible)
	}
	switch q.State {
	case agentsession.StateActive:
		db = db.Where("status IN ?", []string{browseragent.Queued, browseragent.Running, browseragent.WaitingForHuman})
	case agentsession.StateAttention:
		db = db.Where("status IN ?", []string{browseragent.WaitingForHuman, browseragent.NeedsReview})
	case agentsession.StateDone:
		db = db.Where("status IN ?", []string{browseragent.Succeeded, "reviewed"})
	case agentsession.StateFailed:
		db = db.Where("status = ?", browseragent.Failed)
	}
	if q.AgentID != "" {
		db = db.Where("agent_id = ?", q.AgentID)
	}
	if text := strings.TrimSpace(q.Text); text != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text) + "%"
		db = db.Where("title LIKE ? OR goal LIKE ? OR entry_url LIKE ?", like, like, like)
	}
	db = q.Before.After(db, SourceBrowser)
	var rows []models.BrowserTask
	if err := db.Order("updated_at DESC, id DESC").Limit(max(1, q.Limit)).Find(&rows).Error; err != nil {
		return nil, err
	}
	calls := map[string]int{}
	if len(rows) > 0 {
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		var sums []struct {
			TaskID string
			Calls  int
		}
		if err := p.api.Store.DB.WithContext(ctx).Model(&models.BrowserTaskStep{}).Select("task_id, SUM(calls) AS calls").
			Where("tenant_id = ? AND task_id IN ?", v.TenantID, ids).Group("task_id").Scan(&sums).Error; err != nil {
			return nil, err
		}
		for _, row := range sums {
			calls[row.TaskID] = row.Calls
		}
	}
	out := make([]agentsession.Session, 0, len(rows))
	for _, row := range rows {
		s := browserSession(row)
		s.ToolCalls = calls[row.ID]
		agent, known := byID[row.AgentID]
		s.Deletable = browserTaskEnded(row.Status) && browserTaskWritable(v, agent, known)
		out = append(out, s)
	}
	return out, nil
}

// browserTaskWritable: as the task API decides, sales agents (and deleted
// agents, whose kind is unknown) need the sales grant too.
func browserTaskWritable(v agentsession.Viewer, agent agents.Agent, known bool) bool {
	return v.Allowed(models.PermAIAgentManagement, "w") &&
		(v.Allowed(models.PermSalesAgentManagement, "w") || (known && !agent.IsSales()))
}

func browserTaskEnded(status string) bool {
	return slices.Contains(browseragent.Ended, status)
}

// Delete removes ended tasks the viewer may manage (agentsession.Deleter).
func (p browserSessions) Delete(ctx context.Context, v agentsession.Viewer, ids []string) ([]string, error) {
	if !v.Allowed(models.PermAIAgentManagement, "w") {
		return nil, nil
	}
	var agentIDs []string
	if !v.Allowed(models.PermSalesAgentManagement, "w") {
		list, err := agents.ListAgents(ctx, v.TenantID)
		if err != nil {
			return nil, err
		}
		agentIDs = []string{}
		for _, agent := range list {
			if !agent.IsSales() {
				agentIDs = append(agentIDs, agent.ID)
			}
		}
	}
	return p.api.Store.Delete(ctx, v.TenantID, ids, agentIDs)
}

func (p browserSessions) Get(ctx context.Context, v agentsession.Viewer, id string) (*agentsession.Session, []agentsession.EventView, error) {
	if !v.Allowed(models.PermAIAgentManagement, "r") {
		return nil, nil, agentsession.ErrNotFound
	}
	task, err := p.api.Store.Get(ctx, v.TenantID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, agentsession.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	visible, byID, err := p.visibleAgents(ctx, v)
	if err != nil {
		return nil, nil, err
	}
	agent, known := byID[task.AgentID]
	if visible != nil && (!known || agent.IsSales()) {
		return nil, nil, agentsession.ErrNotFound
	}
	steps, err := p.api.Store.Steps(ctx, task.TenantID, task.ID)
	if err != nil {
		return nil, nil, err
	}
	var logs []models.BrowserTaskLog
	for after := uint64(0); len(logs) < 500; {
		page, err := p.api.Store.Logs(ctx, task.TenantID, task.ID, after, 100)
		if err != nil {
			return nil, nil, err
		}
		logs = append(logs, page...)
		if len(page) < 100 {
			break
		}
		after = page[len(page)-1].ID
	}
	approval, _ := browseragent.PendingApproval(task)
	s := browserSession(task)
	s.Brief = task.Goal
	s.Plan = browserPlan(task, steps)
	for _, step := range steps {
		s.ToolCalls += step.Calls
	}
	canWrite := browserTaskWritable(v, agent, known)
	if canWrite {
		s.Actions = browserActions(task, approval)
	}
	s.Deletable = canWrite && browserTaskEnded(task.Status)
	// Every task logs "created": no log at all means retention dropped it.
	s.StepsPruned = len(logs) == 0 && browserTaskEnded(task.Status)
	return &s, browserEvents(task, steps, logs, approval, canWrite), nil
}

func browserSession(t models.BrowserTask) agentsession.Session {
	s := agentsession.Session{
		ID: t.ID, Source: SourceBrowser, Runtime: t.Runtime, Status: browserStatus(t.Status), Title: agentsession.TitleOf(cmp.Or(t.Title, t.Goal)),
		Error: t.ErrorCode, Agent: agentsession.AgentRef{ID: t.AgentID}, Works: []agentsession.Work{},
		Target: &agentsession.Target{URL: t.EntryURL}, StartedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
	if t.CreatedBy != "" {
		s.Requester = &agentsession.Person{ID: t.CreatedBy, Kind: "user"}
	}
	if t.Tokens > 0 {
		s.Usage = &agentsession.Usage{TotalTokens: t.Tokens}
	}
	if browserTaskEnded(t.Status) {
		ended := t.UpdatedAt
		s.EndedAt = &ended
	}
	return s
}

func browserStatus(status string) string {
	switch status {
	case browseragent.WaitingForHuman:
		return "waiting"
	case "":
		return browseragent.Queued
	default:
		return status
	}
}

func browserStepKey(revision, position int) string {
	return fmt.Sprintf("r%dp%d", revision, position)
}

func browserStepGoal(step models.BrowserTaskStep) string {
	var definition browseragent.Step
	if json.Unmarshal(step.Definition, &definition) != nil || strings.TrimSpace(definition.Goal) == "" {
		return fmt.Sprintf("Bước %d", step.Position)
	}
	return definition.Goal
}

func browserPlan(task models.BrowserTask, steps []models.BrowserTaskStep) []agentsession.PlanItem {
	items := []agentsession.PlanItem{}
	active := task.Status == browseragent.Running || task.Status == browseragent.Queued || task.Status == browseragent.WaitingForHuman
	for _, step := range steps {
		// Replaced steps stay in the list (status "superseded") so the
		// timeline can still name the step its old calls served.
		item := agentsession.PlanItem{
			Key: browserStepKey(step.Revision, step.Position), Title: browserStepGoal(step), Status: step.Status,
			Attempts: step.Attempts, ToolCalls: step.Calls,
			Current: active && step.Revision == task.Revision && step.Position == task.Position,
		}
		if item.Current && step.Status == browseragent.Queued {
			item.Status = "in_progress"
		}
		var evidence struct {
			Source string          `json:"source"`
			Reason string          `json:"reason"`
			Data   json.RawMessage `json:"data"`
		}
		if len(step.Evidence) > 0 && json.Unmarshal(step.Evidence, &evidence) == nil {
			item.Detail = strings.TrimSpace(evidence.Reason)
			if len(evidence.Data) > 0 && string(evidence.Data) != "null" {
				item.Data = evidence.Data
			}
		}
		items = append(items, item)
	}
	return items
}

func browserActions(task models.BrowserTask, approval browseragent.Approval) []agentsession.Action {
	base := "/browser-tasks/" + task.ID
	switch {
	case task.Status == browseragent.WaitingForHuman && approval.State == "pending" && approval.ID != "":
		return []agentsession.Action{
			{Key: "approve", Style: "primary", Method: "POST", Path: base + "/approval", Body: map[string]any{"approval_id": approval.ID, "decision": "approve"}},
			{Key: "reject", Style: "danger", Method: "POST", Path: base + "/approval", Body: map[string]any{"approval_id": approval.ID, "decision": "reject"}},
		}
	case task.Status == browseragent.NeedsReview:
		return []agentsession.Action{{
			Key: "acknowledge", Style: "warning", Method: "POST", Path: base + "/review",
			Body: map[string]any{"decision": "acknowledge"}, Input: &agentsession.ActionInput{Field: "note", Max: 160, Required: true},
		}}
	}
	return nil
}

// browserEvents reads the task log as steps: each browser call, check and
// approval under the plan item it served.
func browserEvents(task models.BrowserTask, steps []models.BrowserTaskStep, logs []models.BrowserTaskLog, approval browseragent.Approval, showApproval bool) []agentsession.EventView {
	goals := map[string]string{}
	data := map[string]json.RawMessage{}
	plans := map[int][]map[string]string{}
	for _, step := range steps {
		key := browserStepKey(step.Revision, step.Position)
		goals[key] = browserStepGoal(step)
		plans[step.Revision] = append(plans[step.Revision], map[string]string{"goal": goals[key]})
		var evidence struct {
			Data json.RawMessage `json:"data"`
		}
		if len(step.Evidence) > 0 && json.Unmarshal(step.Evidence, &evidence) == nil && len(evidence.Data) > 0 && string(evidence.Data) != "null" {
			data[key] = evidence.Data
		}
	}
	lastRequest := -1
	for i, row := range logs {
		if row.Kind == "approval_requested" {
			lastRequest = i
		}
	}
	events := make([]agentsession.EventView, 0, len(logs))
	for i, row := range logs {
		e := agentsession.EventView{ID: strconv.FormatUint(row.ID, 10), At: row.CreatedAt, Name: row.Kind}
		key := ""
		if row.Revision > 0 && row.Position > 0 {
			key = browserStepKey(row.Revision, row.Position)
		}
		switch row.Kind {
		case "created":
			e.Kind, e.Text = agentsession.KindRequest, task.Goal
			if task.EntryURL != "" {
				e.Input = map[string]string{"entry_url": task.EntryURL}
			}
		case "planned":
			e.Kind, e.Input = agentsession.KindPlan, plans[row.Revision]
		case "tool":
			// Logged when the call is reserved, before it runs: it says the
			// call was made, not how it went (the step's check says that).
			e.Kind, e.Tool, e.Step = agentsession.KindTool, row.Detail, key
		case "checkpoint":
			e.Kind, e.Status, e.Step, e.Text = agentsession.KindCheck, agentsession.StatusOK, key, goals[key]
			e.Name = "verified_" + row.Detail
			if raw, ok := data[key]; ok {
				e.Output = string(raw)
			}
		case "attempt_failed":
			e.Kind, e.Status, e.Step, e.Text = agentsession.KindCheck, agentsession.StatusError, key, goals[key]
		case "approval_requested":
			e.Kind, e.Tool, e.Status, e.Step = agentsession.KindApproval, row.Detail, "waiting", key
			if i == lastRequest && approval.ID != "" && showApproval {
				e.Input = json.RawMessage(approval.Arguments)
				e.Text = approval.URL
				if len(approval.TargetLabels) > 0 {
					e.Output = strings.Join(approval.TargetLabels, ", ")
				} else if approval.Origin != "" {
					e.Output = approval.Origin
				}
				if approval.State != "pending" {
					e.Status = approval.State
				}
			}
		case "approval_approved", "approval_rejected", "approval_stale":
			e.Kind, e.Step = agentsession.KindApproval, key
			e.Status = map[string]string{"approval_approved": agentsession.StatusOK, "approval_rejected": agentsession.StatusBlocked, "approval_stale": agentsession.StatusError}[row.Kind]
		case "approved_action_started":
			e.Kind, e.Tool, e.Status, e.Step = agentsession.KindTool, row.Detail, "running", key
		case "approved_action_completed":
			e.Kind, e.Tool, e.Status, e.Step = agentsession.KindTool, row.Detail, agentsession.StatusOK, key
		case "reviewed":
			e.Kind = agentsession.KindStatus
			if _, note, ok := strings.Cut(row.Detail, " "); ok {
				e.Text = note
			}
		default:
			// succeeded, failed, needs_review, reconnecting, waiting_capacity...
			e.Kind, e.Text, e.Step = agentsession.KindStatus, row.Detail, key
		}
		events = append(events, e)
	}
	return events
}
