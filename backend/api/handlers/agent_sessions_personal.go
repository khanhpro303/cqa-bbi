package handlers

import (
	"context"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// readsEveryAssistant is what agentSessionViewer asks for to show the runs of
// everyone's personal assistants. It is no grant: only the workspace owner has
// it.
const readsEveryAssistant = "every_personal_assistant"

// recordedRuns are the runs package agentsession records, without those of
// other people's personal assistants: as on the tasks' page
// (agentTaskNames.sees), only their owner and the workspace owner read them.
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

// ofOthers are the runs among ids that worked for someone else as their
// personal assistant. Personal assistants run on tasks only. A run counts as
// one unless its agent or its task, whichever is left, is the company's. So
// does an id not written as the recorder writes it: MySQL, which ignores case
// and accents, would still find its run.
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
	if err := db.Select("id", "agent_id", "turn_id").
		Where("tenant_id = ? AND id IN ? AND source = ? AND requester_id <> ?", v.TenantID, ids, agentsession.SourceTask, v.UserID).
		Find(&runs).Error; err != nil || len(runs) == 0 {
		return others, err
	}
	agentIDs, taskIDs := make([]string, len(runs)), make([]string, len(runs))
	for i, run := range runs {
		agentIDs[i], taskIDs[i] = run.AgentID, agentTaskOfTurn(run.TurnID)
	}
	company := map[string]bool{}
	for _, from := range []struct {
		model any
		ids   []string
	}{{&models.AIAgent{}, agentIDs}, {&models.AgentTask{}, taskIDs}} {
		var found []string
		if err := db.Model(from.model).Where("tenant_id = ? AND id IN ? AND owner_user_id = ''", v.TenantID, from.ids).
			Pluck("id", &found).Error; err != nil {
			return nil, err
		}
		for _, id := range found {
			company[id] = true
		}
	}
	for i, run := range runs {
		others[run.ID] = !company[agentIDs[i]] && !company[taskIDs[i]]
	}
	return others, nil
}

// agentTaskOfTurn is the task in an agentTaskTurnID.
func agentTaskOfTurn(turnID string) string {
	id, _, _ := strings.Cut(strings.TrimPrefix(turnID, "agent-task:"), ":")
	return id
}
