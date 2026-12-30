package handlers

import (
	"context"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// readsEveryAssistant is what agentSessionViewer asks for to show the runs of
// everyone's personal assistants. It is no grant: only the workspace owner has
// it.
const readsEveryAssistant = "every_personal_assistant"

// recordedRuns are the runs package agentsession records, without those on
// tasks whose content the tasks' page keeps from the viewer
// (agentTaskNames.sees): work of other people's personal assistants, and of the
// company's agents once it read what the viewer may not. A run holds what the
// agent found, in its answer and in what it handed on.
type recordedRuns struct{ agentsession.Recorded }

// personalRunsPage is how many runs are read at once to fill a page some of
// whose runs are left out.
const personalRunsPage = 500

func (r recordedRuns) List(ctx context.Context, v agentsession.Viewer, q agentsession.Query) ([]agentsession.Session, error) {
	q.Limit = max(1, q.Limit)
	want, out := q.Limit, []agentsession.Session{}
	for {
		rows, err := r.Recorded.List(ctx, v, q)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(rows))
		for i, s := range rows {
			ids[i] = s.ID
		}
		others, err := r.ofOthers(ctx, v, ids)
		if err != nil {
			return nil, err
		}
		for _, s := range rows {
			if !others[s.ID] {
				out = append(out, s)
			}
		}
		if len(out) >= want || len(rows) < q.Limit {
			return out[:min(len(out), want)], nil
		}
		last := rows[len(rows)-1]
		q.Before = &agentsession.Cursor{At: last.UpdatedAt, ID: r.Name() + ":" + last.ID}
		q.Limit = personalRunsPage
	}
}

func (r recordedRuns) Get(ctx context.Context, v agentsession.Viewer, id string) (*agentsession.Session, []agentsession.EventView, error) {
	others, err := r.ofOthers(ctx, v, []string{id})
	if err != nil {
		return nil, nil, err
	}
	if others[id] {
		return nil, nil, agentsession.ErrNotFound
	}
	session, events, err := r.Recorded.Get(ctx, v, id)
	if !v.Allowed(readsEveryAssistant, "r") {
		// A chat with the company's bot, which passed work on to someone's
		// assistants: the page tells that it did, not in which words.
		for i := range events {
			if agents.IsAssistantTool(events[i].Tool) {
				events[i].Input = nil
			}
		}
	}
	return session, events, err
}

func (r recordedRuns) Delete(ctx context.Context, v agentsession.Viewer, ids []string) ([]string, error) {
	others, err := r.ofOthers(ctx, v, ids)
	if err != nil {
		return nil, err
	}
	return r.Recorded.Delete(ctx, v, slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return others[id] }))
}

// ofOthers are the runs among ids that worked on a task of someone else which
// the viewer may not read (openTasks). An id not written as the recorder writes
// it counts as one: MySQL, which ignores case and accents, would still find its
// run.
func (r recordedRuns) ofOthers(ctx context.Context, v agentsession.Viewer, ids []string) (map[string]bool, error) {
	if r.DB == nil || len(ids) == 0 || v.Allowed(readsEveryAssistant, "r") {
		return nil, nil
	}
	others := map[string]bool{}
	for _, id := range ids {
		if strings.Trim(id, "0123456789abcdef") != "" {
			others[id] = true
		}
	}
	db := r.DB.WithContext(ctx)
	var runs []models.AgentSession
	if err := db.Select("id", "turn_id").
		Where("tenant_id = ? AND id IN ? AND source = ? AND requester_id <> ?", v.TenantID, ids, agentsession.SourceTask, v.UserID).
		Find(&runs).Error; err != nil || len(runs) == 0 {
		return others, err
	}
	taskIDs := make([]string, len(runs))
	for i, run := range runs {
		taskIDs[i] = agentTaskOfTurn(run.TurnID)
	}
	open, err := r.openTasks(ctx, v, taskIDs)
	if err != nil {
		return nil, err
	}
	for i, run := range runs {
		others[run.ID] = !open[taskIDs[i]]
	}
	return others, nil
}

// openTasks are the tasks among ids, given by someone else, whose content the
// viewer may read: the company's, by what their whole tree read. A deleted task
// is none of them, for nothing tells any more whose it was or what it read.
func (r recordedRuns) openTasks(ctx context.Context, v agentsession.Viewer, ids []string) (map[string]bool, error) {
	var tasks []models.AgentTask
	if err := r.DB.WithContext(ctx).Select("id", "root_id").
		Where("tenant_id = ? AND id IN ? AND owner_user_id = ''", v.TenantID, ids).Find(&tasks).Error; err != nil || len(tasks) == 0 {
		return nil, err
	}
	rootIDs := make([]string, len(tasks))
	for i, task := range tasks {
		rootIDs[i] = task.RootID
	}
	var roots []models.AgentTask
	if err := r.DB.WithContext(ctx).Select("id", "data_permissions").
		Where("tenant_id = ? AND id IN ?", v.TenantID, rootIDs).Find(&roots).Error; err != nil {
		return nil, err
	}
	readable := map[string]bool{}
	for _, root := range roots {
		readable[root.ID] = !agenttask.HoldsGivenFiles(root) && agenttask.DataVisible(root, v.Allowed)
	}
	open := map[string]bool{}
	for _, task := range tasks {
		open[task.ID] = readable[task.RootID]
	}
	return open, nil
}

// agentTaskOfTurn is the task in an agentTaskTurnID.
func agentTaskOfTurn(turnID string) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(turnID, "agent-task:"), ":")
	return id
}
