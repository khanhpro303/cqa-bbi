package agentsession

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// staleAfter: a run still "running" this long after its last record lost
// its runtime (a restart, a runtime this package does not hook).
const staleAfter = 15 * time.Minute

// StatusInterrupted is how a stale running run reads.
const StatusInterrupted = "interrupted"

// maxEventsShown bounds one run's timeline.
const maxEventsShown = 500

// Recorded serves the runs this package records (chat and console turns).
type Recorded struct {
	DB *gorm.DB
	// Permission the viewer needs to read recorded runs.
	Permission string
	// KindPermissions: runs of an agent of this kind (ai_agents.kind) also
	// need this permission, as the agent pages do (sales -> the sales grant).
	// A viewer without one also misses runs of deleted agents, whose kind is
	// unknown.
	KindPermissions map[string]string
}

// Name is the id prefix of recorded runs.
func (Recorded) Name() string { return "run" }

// Sources: chat turns, test-console turns and runs on tasks.
func (r Recorded) Sources(_ context.Context, v Viewer) []SourceInfo {
	if r.DB == nil || !r.visible(v) {
		return nil
	}
	return []SourceInfo{{Key: SourceChat}, {Key: SourceConsole}, {Key: SourceTask}}
}

func (r Recorded) visible(v Viewer) bool {
	return r.Permission == "" || v.Allowed(r.Permission, "r")
}

// writable: the viewer may delete runs ("w", as the page's other actions).
func (r Recorded) writable(v Viewer) bool {
	return r.Permission == "" || v.Allowed(r.Permission, "w")
}

// hiddenKinds lists the agent kinds whose runs this viewer may not read
// (action "r") or delete ("w").
func (r Recorded) hiddenKinds(v Viewer, action string) []string {
	var kinds []string
	for kind, permission := range r.KindPermissions {
		if !v.Allowed(permission, action) {
			kinds = append(kinds, kind)
		}
	}
	sort.Strings(kinds)
	return kinds
}

// scope keeps the runs of agents the viewer may read ("r") or delete
// ("w"): runs with no agent, and runs of a live agent whose kind is not
// hidden. A run is judged by the agent id it recorded (the writer resolves
// a Langflow run's key to it), so an agent that reuses a deleted agent's
// key never opens its runs.
func (r Recorded) scope(ctx context.Context, db *gorm.DB, v Viewer, action string) *gorm.DB {
	kinds := r.hiddenKinds(v, action)
	if len(kinds) == 0 {
		return db
	}
	allowed := r.DB.WithContext(ctx).Model(&models.AIAgent{}).Select("id").
		Where("tenant_id = ? AND kind NOT IN ?", v.TenantID, kinds)
	return db.Where("(agent_id = '' AND agent_key = '') OR agent_id IN (?)", allowed)
}

// deleteCheck tells which runs the viewer may delete now: nil when it may
// not delete any. A run still at work is kept (the writer would recreate
// it); a stale one (interrupted) may go.
func (r Recorded) deleteCheck(ctx context.Context, v Viewer) (func(models.AgentSession) bool, error) {
	if !r.writable(v) {
		return nil, nil
	}
	var agents map[string]bool
	if kinds := r.hiddenKinds(v, "w"); len(kinds) > 0 {
		var ids []string
		if err := r.DB.WithContext(ctx).Model(&models.AIAgent{}).Where("tenant_id = ? AND kind NOT IN ?", v.TenantID, kinds).
			Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		agents = make(map[string]bool, len(ids))
		for _, id := range ids {
			agents[id] = true
		}
	}
	return func(row models.AgentSession) bool {
		if row.Status == StatusRunning && time.Since(row.UpdatedAt) <= staleAfter {
			return false
		}
		return agents == nil || (row.AgentID == "" && row.AgentKey == "") || agents[row.AgentID]
	}, nil
}

func (r Recorded) List(ctx context.Context, v Viewer, q Query) ([]Session, error) {
	if r.DB == nil || !r.visible(v) {
		return nil, nil
	}
	db := r.DB.WithContext(ctx).Model(&models.AgentSession{}).
		Omit("brief", "answer").Where("tenant_id = ?", v.TenantID)
	db = r.scope(ctx, db, v, "r")
	switch q.Source {
	case "":
	case SourceChat:
		// A lone tool call records no source: it reads as chat.
		db = db.Where("source IN ?", []string{SourceChat, ""})
	default:
		db = db.Where("source = ?", q.Source)
	}
	stale := time.Now().Add(-staleAfter)
	switch q.State {
	case StateActive:
		db = db.Where("status = ? AND updated_at >= ?", StatusRunning, stale)
	case StateAttention:
		// Recorded runs never wait for a person.
		return nil, nil
	case StateDone:
		db = db.Where("status = ?", StatusSucceeded)
	case StateFailed:
		db = db.Where("status = ? OR (status = ? AND updated_at < ?)", StatusFailed, StatusRunning, stale)
	}
	if q.AgentID != "" {
		var agent models.AIAgent
		if err := r.DB.WithContext(ctx).Select("id", "key").Where("tenant_id = ? AND id = ?", v.TenantID, q.AgentID).Take(&agent).Error; err == nil {
			db = db.Where("agent_id = ? OR agent_key = ?", agent.ID, agent.Key)
		} else {
			db = db.Where("agent_id = ?", q.AgentID)
		}
	}
	if text := strings.TrimSpace(q.Text); text != "" {
		like := "%" + escapeLike(text) + "%"
		// The title is a name: the words of the request are in the brief.
		db = db.Where("title LIKE ? OR brief LIKE ? OR requester_name LIKE ? OR group_name LIKE ? OR customer_code LIKE ? OR agent_key LIKE ?",
			like, like, like, like, like, like)
	}
	db = q.Before.After(db, r.Name())
	var rows []models.AgentSession
	if err := db.Order("updated_at DESC, id DESC").Limit(max(1, q.Limit)).Find(&rows).Error; err != nil {
		return nil, err
	}
	links, err := r.links(ctx, v.TenantID, rows)
	if err != nil {
		return nil, err
	}
	deletable, err := r.deleteCheck(ctx, v)
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(rows))
	for _, row := range rows {
		s := recordedSession(row)
		s.CaseIDs = links[row.ID]
		s.Deletable = deletable != nil && deletable(row)
		out = append(out, s)
	}
	return out, nil
}

func (r Recorded) Get(ctx context.Context, v Viewer, id string) (*Session, []EventView, error) {
	if r.DB == nil || !r.visible(v) {
		return nil, nil, ErrNotFound
	}
	var row models.AgentSession
	err := r.scope(ctx, r.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", v.TenantID, id), v, "r").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	links, err := r.links(ctx, v.TenantID, []models.AgentSession{row})
	if err != nil {
		return nil, nil, err
	}
	var rows []models.AgentSessionEvent
	if err := r.DB.WithContext(ctx).Where("tenant_id = ? AND session_id = ?", v.TenantID, id).
		Order("at, id").Limit(maxEventsShown).Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	deletable, err := r.deleteCheck(ctx, v)
	if err != nil {
		return nil, nil, err
	}
	s := recordedSession(row)
	s.Brief, s.Answer = row.Brief, row.Answer
	s.CaseIDs = links[row.ID]
	s.Deletable = deletable != nil && deletable(row)
	events := make([]EventView, 0, len(rows))
	for _, e := range rows {
		events = append(events, EventView{
			ID: strconv.FormatUint(e.ID, 10), At: e.At, Kind: e.Kind, Name: e.Name, Tool: e.Tool, Status: e.Status,
			DurationMS: e.DurationMS, Text: e.Text, Input: DecodeInput(e.Input), Output: e.Output,
		})
	}
	return &s, events, nil
}

func (r Recorded) links(ctx context.Context, tenantID string, rows []models.AgentSession) (map[string][]string, error) {
	out := map[string][]string{}
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	var links []models.AgentSessionLink
	if err := r.DB.WithContext(ctx).Where("tenant_id = ? AND session_id IN ? AND kind = ?", tenantID, ids, LinkCase).
		Order("created_at").Find(&links).Error; err != nil {
		return nil, err
	}
	for _, link := range links {
		out[link.SessionID] = append(out[link.SessionID], link.RefID)
	}
	return out, nil
}

func recordedSession(row models.AgentSession) Session {
	status := row.Status
	if status == StatusRunning && time.Since(row.UpdatedAt) > staleAfter {
		status = StatusInterrupted
	}
	s := Session{
		ID: row.ID, Source: row.Source, Runtime: row.Runtime, Status: status, Title: row.Title, Error: row.Error,
		Agent:        AgentRef{ID: row.AgentID, Key: row.AgentKey, Model: row.Model, Tier: row.Tier, Setup: row.SetupID},
		CustomerCode: row.CustomerCode, Works: []Work{}, ToolCalls: row.ToolCalls, ToolErrors: row.ToolErrors,
		StartedAt: row.StartedAt, UpdatedAt: row.UpdatedAt, EndedAt: row.EndedAt, ZaloGroupID: row.ZaloGroupID,
		InGroup:     row.ZaloGroupID != "",
		StepsPruned: row.StepsPrunedAt != nil,
	}
	if s.Title == "" {
		s.Title = TitleOf(row.Brief)
	}
	if s.Source == "" {
		s.Source = SourceChat
	}
	if row.RequesterID != "" || row.RequesterName != "" {
		kind := "customer"
		if row.Tier == "private" {
			kind = "staff"
		}
		s.Requester = &Person{ID: row.RequesterID, Name: row.RequesterName, Kind: kind}
	}
	if row.GroupID != "" || row.GroupName != "" {
		s.Group = &Ref{ID: row.GroupID, Name: row.GroupName}
	}
	if row.ChannelID != "" {
		s.Channel = &Ref{ID: row.ChannelID}
	}
	if row.InputTokens > 0 || row.OutputTokens > 0 || row.CostUSD != nil {
		s.Usage = &Usage{InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CostUSD: row.CostUSD}
	}
	return s
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
