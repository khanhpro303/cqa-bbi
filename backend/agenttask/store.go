// Package agenttask runs work given to AI agents on the app: a person gives
// a task to an agent; the agent works on it in the background, may give
// parts of it to teammates (sub-tasks), ask the person, wait, and report.
// Tasks form a tree under the task the person gave. The server enforces
// the tree's limits (depth, size, runs, cost); the agents only choose.
package agenttask

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Statuses of a task.
const (
	Queued          = "queued"
	Running         = "running"
	WaitingHuman    = "waiting_human"
	SendingAction   = "sending_action"
	WaitingChildren = "waiting_children"
	Succeeded       = "succeeded"
	Failed          = "failed"
	Cancelled       = "cancelled"
)

// Ended are the statuses a task never leaves.
var Ended = []string{Succeeded, Failed, Cancelled}

// Open are the statuses of a task still to be done.
var Open = []string{Queued, Running, WaitingHuman, SendingAction, WaitingChildren}

// IsEnded reports whether status is final.
func IsEnded(status string) bool { return slices.Contains(Ended, status) }

// Who gives a task.
const (
	AssignerUser  = "user"
	AssignerAgent = "agent"
)

// Kinds of what a task waits for from a person.
const (
	AskQuestion = "question"
	AskApproval = "approval"
	AskBudget   = "budget"
)

// Event kinds.
const (
	EventAssigned     = "assigned"
	EventStarted      = "started"
	EventRun          = "run"
	EventDelegated    = "delegated"
	EventChildDone    = "child_done"
	EventWaiting      = "waiting"
	EventAsked        = "asked"
	EventAnswered     = "answered"
	EventFile         = "file"
	EventFinished     = "finished"
	EventFailed       = "failed"
	EventCancelled    = "cancelled"
	EventActionResult = "action_result"
)

// Limits of text a task keeps.
const (
	maxTitleRunes  = 160
	maxGoalRunes   = 8000
	maxResultRunes = 20000
	maxErrorRunes  = 600
	maxInputsBytes = 32 << 10
)

// Errors a give or a change is refused with. Their text is what the agent
// (or the page) reads.
var (
	ErrNotFound     = errors.New("không tìm thấy việc")
	ErrNotRunning   = errors.New("việc không còn đang chạy")
	ErrNotWaiting   = errors.New("việc không chờ người trả lời")
	ErrEnded        = errors.New("việc đã kết thúc")
	ErrInvalid      = errors.New("thiếu mục tiêu hoặc dữ liệu không hợp lệ")
	ErrDepth        = errors.New("đã tới số tầng việc con tối đa: hãy tự làm hoặc hỏi người giao việc")
	ErrChildren     = errors.New("việc này đã giao đủ số việc con tối đa")
	ErrTree         = errors.New("cây việc đã đủ số việc tối đa")
	ErrLoop         = errors.New("việc này đã được giao cho agent đó trong cùng nhánh (vòng lặp)")
	ErrBudget       = errors.New("đã hết ngân sách chi phí của cây việc")
	ErrAgentRefused = errors.New("agent này không nhận việc giao")
	ErrGiven        = errors.New("việc này đã được giao")
	ErrFilesRefused = errors.New("chỉ trợ lý riêng nhận file kèm việc")
	ErrTooManyOpen  = errors.New("bạn đang có đủ số việc mở với trợ lý riêng: chờ một việc xong hoặc dừng bớt")
)

// Question is what a task waits for from a person.
type Question struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	// Action is the gated action an approval decides (send_email...).
	Action *Action    `json:"action,omitempty"`
	At     time.Time  `json:"at"`
	Until  *time.Time `json:"until,omitempty"`
	// BudgetUSD and SpentUSD are the tree's, when it asks for more budget.
	BudgetUSD float64 `json:"budget_usd,omitempty"`
	SpentUSD  float64 `json:"spent_usd,omitempty"`
}

// Action is a tool call held until a person approves it.
type Action struct {
	ID      string          `json:"id"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"`
	Summary string          `json:"summary"`
	// Items are what one approval covers when that is several things, each as
	// the approver reads it.
	Items []ActionItem `json:"items,omitempty"`
	// Chosen is what the approver made of Items: the ones to do, in their
	// words. nil is all of them as drafted. It comes with the approval and is
	// not kept.
	Chosen []ItemChoice `json:"-"`
}

// NewTask is a task to give.
type NewTask struct {
	// ID, when set, is the ID of a task for a personal assistant: giving it
	// again returns the task that was given, with ErrGiven.
	ID       string
	TenantID string
	AgentID  string
	// OwnerUserID is the agent's owner ("" for the company's agents). A
	// sub-task takes its parent's instead.
	OwnerUserID string
	Title       string
	Goal        string
	Expected    string
	Inputs      json.RawMessage
	BudgetUSD   float64
	// Files come with a task given to a personal assistant (CheckGivenFiles).
	Files []models.AgentTaskFile
	// ConversationID is the conversation the task is about, "" for none. Who
	// gives it checked that the person may read it. A sub-task without one
	// takes its parent's.
	ConversationID string
}

// Store keeps tasks in MySQL.
type Store struct {
	DB *gorm.DB
	// Changed, when set, hears every committed change (the page refreshes).
	Changed func(tenantID string)
}

func (s Store) changed(tenantID string) {
	if s.Changed != nil && tenantID != "" {
		s.Changed(tenantID)
	}
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func titleOf(title, goal string) string {
	if t := strings.TrimSpace(title); t != "" {
		return clip(strings.ReplaceAll(t, "\n", " "), maxTitleRunes)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(goal), "\n")
	return clip(first, maxTitleRunes)
}

// goalHash is the same for the same goal given to the same agent about the
// same conversation.
func goalHash(agentID, goal, conversationID string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(goal)), " ")
	if conversationID != "" {
		norm += "\x00" + conversationID
	}
	sum := sha256.Sum256([]byte(agentID + "\x00" + norm))
	return hex.EncodeToString(sum[:])
}

func (n NewTask) validate() error {
	goal := strings.TrimSpace(n.Goal)
	if n.TenantID == "" || n.AgentID == "" || goal == "" || utf8.RuneCountInString(goal) > maxGoalRunes ||
		utf8.RuneCountInString(n.Expected) > maxGoalRunes || len(n.Inputs) > maxInputsBytes || n.BudgetUSD < 0 {
		return ErrInvalid
	}
	if len(n.Inputs) > 0 && !json.Valid(n.Inputs) {
		return ErrInvalid
	}
	return nil
}

func (n NewTask) row(now time.Time) models.AgentTask {
	var inputs []byte
	if len(n.Inputs) > 0 && string(n.Inputs) != "null" {
		inputs = n.Inputs
	}
	if n.ID == "" {
		n.ID = uuid.NewString()
	}
	return models.AgentTask{
		ID: n.ID, TenantID: n.TenantID, AgentID: n.AgentID, OwnerUserID: n.OwnerUserID,
		Title: titleOf(n.Title, n.Goal), Goal: strings.TrimSpace(n.Goal), Expected: strings.TrimSpace(n.Expected),
		ConversationID: n.ConversationID,
		Inputs:         inputs, GoalHash: goalHash(n.AgentID, n.Goal, n.ConversationID), Status: Queued, CreatedAt: now, UpdatedAt: now,
	}
}

func event(tx *gorm.DB, t models.AgentTask, kind, actor, text string, data any, at time.Time) error {
	var raw []byte
	if data != nil {
		raw, _ = json.Marshal(data)
	}
	return tx.Create(&models.AgentTaskEvent{TenantID: t.TenantID, TaskID: t.ID, Kind: kind, Actor: actor,
		Text: clip(text, maxResultRunes), Data: raw, At: at}).Error
}

// UserActor and AgentActor name who did something in the history.
func UserActor(id string) string  { return "user:" + id }
func AgentActor(id string) string { return "agent:" + id }

const systemActor = "system"

// CreateRoot gives a task to an agent on behalf of a person.
func (s Store) CreateRoot(ctx context.Context, n NewTask, userID string, limits Limits) (models.AgentTask, error) {
	if err := n.validate(); err != nil || userID == "" {
		return models.AgentTask{}, ErrInvalid
	}
	if n.OwnerUserID != "" && n.OwnerUserID != userID {
		return models.AgentTask{}, ErrAgentRefused
	}
	if len(n.Files) > 0 && n.OwnerUserID == "" {
		return models.AgentTask{}, ErrFilesRefused
	}
	now := time.Now()
	t := n.row(now)
	t.RootID = t.ID
	t.AssignerKind, t.AssignerID, t.CreatedBy = AssignerUser, userID, userID
	t.BudgetUSD = n.BudgetUSD
	if t.BudgetUSD <= 0 {
		t.BudgetUSD = limits.BudgetUSD
	}
	if len(n.Files) > 0 {
		t.DataPermissions = GivenFiles
	}
	if n.ConversationID != "" { // what is asked is about a customer already
		t.DataPermissions = strings.Join(append(strings.Fields(t.DataPermissions), models.PermMessages), ",")
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if t.OwnerUserID != "" {
			if err := checkPersonalOpen(tx, &t, limits.PersonalOpen); err != nil {
				return err
			}
		}
		if err := tx.Create(&t).Error; err != nil {
			return err
		}
		for i, f := range n.Files {
			f.ID, f.TenantID, f.TaskID, f.UploadedBy = uuid.NewString(), t.TenantID, t.ID, userID
			f.CreatedAt = now.Add(time.Duration(i) * time.Millisecond) // listed in the order they were sent
			if err := tx.Create(&f).Error; err != nil {
				return err
			}
		}
		return event(tx, t, EventAssigned, UserActor(userID), t.Goal, nil, now)
	})
	if err == nil {
		s.changed(t.TenantID)
	}
	return t, err
}

// checkPersonalOpen refuses a tree beyond the open ones its owner may have,
// or already given (t is then that one). The lock on the owner's assistants
// serializes both.
func checkPersonalOpen(tx *gorm.DB, t *models.AgentTask, limit int) error {
	var own []models.AIAgent
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
		Where("tenant_id = ? AND owner_user_id = ?", t.TenantID, t.OwnerUserID).Order("id").Find(&own).Error; err != nil {
		return err
	}
	var given models.AgentTask
	switch err := tx.Where("tenant_id = ? AND id = ?", t.TenantID, t.ID).Take(&given).Error; {
	case err == nil:
		*t = given
		return ErrGiven
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return err
	}
	var open int64
	if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND owner_user_id = ? AND parent_id = '' AND status IN ?",
		t.TenantID, t.OwnerUserID, Open).Count(&open).Error; err != nil {
		return err
	}
	if open >= int64(limit) {
		return ErrTooManyOpen
	}
	return nil
}

// Delegate gives part of parent's work to another agent, within limits.
// parent must be running (its agent gives during a run).
func (s Store) Delegate(ctx context.Context, parentID string, n NewTask, limits Limits) (models.AgentTask, error) {
	if err := n.validate(); err != nil {
		return models.AgentTask{}, err
	}
	now := time.Now()
	var child models.AgentTask
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var parent models.AgentTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", n.TenantID, parentID).Take(&parent).Error; err != nil {
			return ErrNotFound
		}
		if parent.Status != Running {
			return ErrNotRunning
		}
		// The root's lock serializes the counts of one tree.
		var root models.AgentTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", n.TenantID, parent.RootID).Take(&root).Error; err != nil {
			return ErrNotFound
		}
		if parent.Depth+1 > limits.MaxDepth {
			return ErrDepth
		}
		if root.BudgetUSD > 0 && root.SpentUSD >= root.BudgetUSD {
			return ErrBudget
		}
		var tree []models.AgentTask
		if err := tx.Select("id", "parent_id", "goal_hash").Where("tenant_id = ? AND root_id = ?", n.TenantID, parent.RootID).Find(&tree).Error; err != nil {
			return err
		}
		if len(tree) >= limits.MaxTree {
			return ErrTree
		}
		n.ConversationID = cmp.Or(n.ConversationID, parent.ConversationID)
		hash := goalHash(n.AgentID, n.Goal, n.ConversationID)
		byID := make(map[string]models.AgentTask, len(tree))
		children := 0
		for _, t := range tree {
			byID[t.ID] = t
			if t.ParentID == parent.ID {
				children++
				if t.GoalHash == hash {
					return ErrLoop
				}
			}
		}
		if children >= limits.MaxChildren {
			return ErrChildren
		}
		for id := parent.ID; id != ""; id = byID[id].ParentID {
			if byID[id].GoalHash == hash {
				return ErrLoop
			}
		}
		child = n.row(now)
		child.RootID, child.ParentID, child.Depth = parent.RootID, parent.ID, parent.Depth+1
		child.AssignerKind, child.AssignerID, child.CreatedBy = AssignerAgent, parent.AgentID, parent.CreatedBy
		child.OwnerUserID = parent.OwnerUserID
		if err := tx.Create(&child).Error; err != nil {
			return err
		}
		if err := event(tx, child, EventAssigned, AgentActor(parent.AgentID), child.Goal, nil, now); err != nil {
			return err
		}
		return event(tx, parent, EventDelegated, AgentActor(parent.AgentID), child.Title, map[string]string{"task_id": child.ID, "agent_id": child.AgentID}, now)
	})
	if err == nil {
		s.changed(n.TenantID)
	}
	return child, err
}

// Get reads one task of the tenant.
func (s Store) Get(ctx context.Context, tenantID, id string) (models.AgentTask, error) {
	var t models.AgentTask
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return t, ErrNotFound
	}
	return t, err
}

// NoteDataRead records on the task's tree that a run reads data which takes
// perms to see. It comes before the read, so no answer is ever unmarked.
func (s Store) NoteDataRead(ctx context.Context, tenantID, id string, perms []string) error {
	t, err := s.Get(ctx, tenantID, id)
	if err != nil {
		return err
	}
	for _, perm := range perms {
		// One statement per permission: runs of one tree may read at once.
		err := s.DB.WithContext(ctx).Model(&models.AgentTask{}).
			Where("tenant_id = ? AND id = ? AND FIND_IN_SET(?, data_permissions) = 0", tenantID, t.RootID, perm).
			UpdateColumn("data_permissions", gorm.Expr("TRIM(LEADING ',' FROM CONCAT(data_permissions, ',', ?))", perm)).Error
		if err != nil {
			return err
		}
	}
	return nil
}

// Tree reads every task under root, oldest first.
func (s Store) Tree(ctx context.Context, tenantID, rootID string) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	err := s.DB.WithContext(ctx).Omit("result").Where("tenant_id = ? AND root_id = ?", tenantID, rootID).Order("created_at, id").Find(&tasks).Error
	return tasks, err
}

// Children reads the sub-tasks parent gave, with their results.
func (s Store) Children(ctx context.Context, tenantID, parentID string) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND parent_id = ?", tenantID, parentID).Order("created_at, id").Find(&tasks).Error
	return tasks, err
}

// Events reads the history of tasks, oldest first.
func (s Store) Events(ctx context.Context, tenantID string, taskIDs []string, limit int) ([]models.AgentTaskEvent, error) {
	var events []models.AgentTaskEvent
	if len(taskIDs) == 0 {
		return events, nil
	}
	q := s.DB.WithContext(ctx).Where("tenant_id = ? AND task_id IN ?", tenantID, taskIDs).Order("id DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&events).Error; err != nil {
		return nil, err
	}
	slices.Reverse(events)
	return events, nil
}

// Query filters the list of tasks people gave.
type Query struct {
	Status string // "open", "attention", "done" or a status
	// Scope is whose trees: the company's (zero), one person's own or
	// everyone's own with their personal assistants.
	Scope   Scope
	AgentID string
	Before  *time.Time
	Limit   int
}

// Scope is whose task trees a list shows.
type Scope struct {
	// OwnerUserID: the trees this person gave their own assistants.
	OwnerUserID string
	// Personal: the trees of every personal assistant.
	Personal bool
}

func (s Scope) where(db *gorm.DB) *gorm.DB {
	if s.Personal {
		return db.Where("owner_user_id <> ''")
	}
	return db.Where("owner_user_id = ?", s.OwnerUserID)
}

// Waiting lists the tasks that wait for a person, oldest first.
func (s Store) Waiting(ctx context.Context, tenantID string, scope Scope) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	err := scope.where(s.DB.WithContext(ctx).Omit("result").Where("tenant_id = ? AND status = ?", tenantID, WaitingHuman)).
		Order("updated_at, id").Limit(50).Find(&tasks).Error
	return tasks, err
}

// OpenOf lists what a person's assistants are on now, sub-tasks too, newest
// change first.
func (s Store) OpenOf(ctx context.Context, tenantID, ownerUserID string) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	if ownerUserID == "" {
		return tasks, nil
	}
	err := s.DB.WithContext(ctx).Select("id", "root_id", "agent_id", "title", "status").
		Where("tenant_id = ? AND owner_user_id = ? AND status IN ?", tenantID, ownerUserID, Open).
		Order("updated_at DESC, id").Limit(200).Find(&tasks).Error
	return tasks, err
}

// ListRoots lists the tasks people gave, newest change first.
func (s Store) ListRoots(ctx context.Context, tenantID string, q Query) ([]models.AgentTask, error) {
	db := q.Scope.where(s.DB.WithContext(ctx).Omit("result").Where("tenant_id = ? AND parent_id = ''", tenantID))
	switch q.Status {
	case "":
	case "open":
		db = db.Where("status IN ?", Open)
	case "done":
		db = db.Where("status IN ?", Ended)
	case "attention":
		// A person is needed somewhere in the tree.
		db = db.Where("id IN (?)", s.DB.Model(&models.AgentTask{}).Select("root_id").Where("tenant_id = ? AND status = ?", tenantID, WaitingHuman))
	default:
		db = db.Where("status = ?", q.Status)
	}
	if q.AgentID != "" {
		db = db.Where("agent_id = ?", q.AgentID)
	}
	if q.Before != nil {
		db = db.Where("updated_at < ?", *q.Before)
	}
	limit := q.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var tasks []models.AgentTask
	err := db.Order("updated_at DESC, id DESC").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// Ready lists tasks to run: queued, or running with a lapsed lease (the
// worker that held it stopped). The tasks of a tenant whose AI Agents switch
// is off wait until it is on again. personal picks the work given to personal
// assistants, or else the company's: neither fills the other's page.
func (s Store) Ready(ctx context.Context, now time.Time, personal bool, limit int) ([]models.AgentTask, error) {
	var tasks []models.AgentTask
	err := s.DB.WithContext(ctx).Select("tenant_id", "id", "owner_user_id").
		Where("status = ? OR (status = ? AND lease_until <= ?)", Queued, Running, now).
		Where("(owner_user_id <> '') = ?", personal).
		Where("tenant_id IN (?)", agentswitch.Tenants(s.DB)).
		Order("updated_at, id").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// Claim takes a ready task (see Ready) for one run, until now+lease.
func (s Store) Claim(ctx context.Context, tenantID, id string, now time.Time, lease time.Duration) (models.AgentTask, bool, error) {
	until := now.Add(lease)
	res := s.DB.WithContext(ctx).Model(&models.AgentTask{}).
		Where("tenant_id = ? AND id = ? AND (status = ? OR (status = ? AND lease_until <= ?))", tenantID, id, Queued, Running, now).
		Where("tenant_id IN (?)", agentswitch.Tenants(s.DB)).
		Updates(map[string]any{"status": Running, "lease_until": until, "runs": gorm.Expr("runs + 1"), "updated_at": now})
	if res.Error != nil || res.RowsAffected == 0 {
		return models.AgentTask{}, false, res.Error
	}
	t, err := s.Get(ctx, tenantID, id)
	if err != nil {
		return t, false, err
	}
	s.changed(tenantID)
	return t, true, nil
}

// update moves the task from one of from to the values of set, with an
// event, under a row lock. It returns the task as it was before.
func (s Store) update(ctx context.Context, tenantID, id string, from []string, set map[string]any, ev func(models.AgentTask) (kind, actor, text string, data any), after func(tx *gorm.DB, t models.AgentTask) error) (models.AgentTask, error) {
	now := time.Now()
	var before models.AgentTask
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&before).Error; err != nil {
			return ErrNotFound
		}
		if !slices.Contains(from, before.Status) {
			if IsEnded(before.Status) {
				return ErrEnded
			}
			return ErrNotRunning
		}
		set["updated_at"] = now
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(set).Error; err != nil {
			return err
		}
		if ev != nil {
			kind, actor, text, data := ev(before)
			if err := event(tx, before, kind, actor, text, data, now); err != nil {
				return err
			}
		}
		if after != nil {
			return after(tx, before)
		}
		return nil
	})
	if err == nil {
		s.changed(tenantID)
	}
	return before, err
}

// wakeParent tells the parent a sub-task ended; a parent that waits for
// its sub-tasks runs again once none is open.
func wakeParent(tx *gorm.DB, child models.AgentTask, status string, now time.Time) error {
	if child.ParentID == "" {
		return nil
	}
	var parent models.AgentTask
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", child.TenantID, child.ParentID).Take(&parent).Error; err != nil {
		return nil // the parent is gone (deleted tree)
	}
	if IsEnded(parent.Status) {
		return nil
	}
	if err := event(tx, parent, EventChildDone, AgentActor(child.AgentID), child.Title, map[string]string{"task_id": child.ID, "status": status}, now); err != nil {
		return err
	}
	if parent.Status != WaitingChildren {
		return nil
	}
	var open int64
	if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND parent_id = ? AND status IN ?", child.TenantID, parent.ID, Open).Count(&open).Error; err != nil {
		return err
	}
	if open > 0 {
		return nil
	}
	return tx.Model(&models.AgentTask{}).Where("id = ?", parent.ID).Updates(map[string]any{"status": Queued, "updated_at": now}).Error
}

// Finish ends a running task with its result (status Succeeded or Failed).
func (s Store) Finish(ctx context.Context, tenantID, id, status, result, actor string) (models.AgentTask, error) {
	if status != Succeeded && status != Failed {
		return models.AgentTask{}, ErrInvalid
	}
	now := time.Now()
	set := map[string]any{"status": status, "ended_at": now, "lease_until": nil, "wait_until": nil, "question": nil}
	kind := EventFinished
	if status == Succeeded {
		set["result"] = clip(result, maxResultRunes)
	} else {
		set["error"] = clip(result, maxErrorRunes)
		kind = EventFailed
	}
	return s.update(ctx, tenantID, id, []string{Running, Queued, WaitingHuman, WaitingChildren}, set,
		func(models.AgentTask) (string, string, string, any) { return kind, actor, result, nil },
		func(tx *gorm.DB, t models.AgentTask) error { return wakeParent(tx, t, status, now) })
}

// Ask parks a running task until a person answers q (or until expires).
func (s Store) Ask(ctx context.Context, tenantID, id, actor string, q Question, wait time.Duration) (models.AgentTask, error) {
	now := time.Now()
	until := now.Add(wait)
	q.At, q.Until = now, &until
	if q.Action != nil {
		action := *q.Action
		action.ID = uuid.NewString()
		q.Action = &action
	}
	raw, _ := json.Marshal(q)
	return s.update(ctx, tenantID, id, []string{Running}, map[string]any{"status": WaitingHuman, "question": raw, "wait_until": until, "lease_until": nil},
		func(models.AgentTask) (string, string, string, any) { return EventAsked, actor, q.Text, q }, nil)
}

// WaitChildren parks a running task until its open sub-tasks end. With
// none open it stays running and says so.
func (s Store) WaitChildren(ctx context.Context, tenantID, id, actor string) (waiting bool, err error) {
	_, err = s.update(ctx, tenantID, id, []string{Running}, map[string]any{},
		func(models.AgentTask) (string, string, string, any) { return EventWaiting, actor, "", nil },
		func(tx *gorm.DB, t models.AgentTask) error {
			var open int64
			if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND parent_id = ? AND status IN ?", tenantID, id, Open).Count(&open).Error; err != nil {
				return err
			}
			if open == 0 {
				return nil
			}
			waiting = true
			return tx.Model(&models.AgentTask{}).Where("id = ?", id).Updates(map[string]any{"status": WaitingChildren, "lease_until": nil}).Error
		})
	return waiting, err
}

// Decide validates and applies an answer's database changes under the task row lock.
type Decide func(tx Store, t models.AgentTask, q Question) (text string, data any, err error)

// Answer applies a person's answer and lets the task run again.
func (s Store) Answer(ctx context.Context, tenantID, id, userID string, decide Decide) (models.AgentTask, error) {
	t, _, err := s.answer(ctx, tenantID, id, userID, "", "", decide)
	return t, err
}

const actionTimeout = 45 * time.Second
const actionWait = 2 * time.Minute

// ApproveAction consumes the displayed approval before invoking the sender.
// An interrupted attempt expires without retrying the external action.
func (s Store) ApproveAction(ctx context.Context, tenantID, id, userID, approvalID, note string, run func(context.Context, models.AgentTask, Action) (string, error)) error {
	if approvalID == "" {
		return ErrNotWaiting
	}
	t, q, err := s.answer(ctx, tenantID, id, userID, approvalID, note, nil)
	if err != nil {
		return err
	}

	deadline := t.WaitUntil.Add(-actionWait + actionTimeout)
	sendCtx, cancelSend := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancelSend()
	current, err := s.Get(sendCtx, tenantID, id)
	if err != nil {
		return err
	}
	if current.Status != SendingAction || sendCtx.Err() != nil {
		return ErrNotWaiting
	}
	outcome, sendErr := run(sendCtx, t, *q.Action)
	if sendErr != nil {
		outcome = "Không xác nhận được thao tác: " + sendErr.Error()
	}

	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelSave()
	before, err := s.update(saveCtx, tenantID, id, []string{SendingAction},
		map[string]any{"status": Queued, "wait_until": nil},
		func(models.AgentTask) (string, string, string, any) {
			return EventActionResult, UserActor(userID), outcome, nil
		}, nil)
	if errors.Is(err, ErrEnded) && before.Status == Cancelled {
		return s.Note(saveCtx, before, EventActionResult, UserActor(userID), outcome, nil)
	}
	return err
}

func (s Store) answer(ctx context.Context, tenantID, id, userID, approvalID, note string, decide Decide) (models.AgentTask, Question, error) {
	var t models.AgentTask
	var q Question
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&t).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		now := time.Now()
		var ok bool
		q, ok = ReadQuestion(t.Question)
		if t.Status != WaitingHuman || !ok || t.WaitUntil == nil || !t.WaitUntil.After(now) {
			return ErrNotWaiting
		}
		set := map[string]any{"status": Queued, "question": nil, "wait_until": nil, "updated_at": now}
		var text string
		var data any
		if approvalID != "" {
			if q.Kind != AskApproval || q.Action == nil || approvalID != q.Action.ID {
				return ErrNotWaiting
			}
			// The action is the agent's own work: it stays pending while off.
			if err := agentswitch.Require(tx, tenantID); err != nil {
				return err
			}
			until := now.Add(actionWait)
			t.WaitUntil = &until
			set["status"] = SendingAction
			set["wait_until"] = until
			text, data = note, map[string]string{"decision": "Đã duyệt"}
		} else {
			var err error
			text, data, err = decide(Store{DB: tx}, t, q)
			if err != nil {
				return err
			}
		}
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(set).Error; err != nil {
			return err
		}
		return event(tx, t, EventAnswered, UserActor(userID), text, data, now)
	})
	if err == nil {
		s.changed(tenantID)
	}
	return t, q, err
}

// Release puts a task its run left running back in the queue (the run
// ended without finishing, waiting or asking).
func (s Store) Release(ctx context.Context, tenantID, id string) error {
	res := s.DB.WithContext(ctx).Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ? AND status = ?", tenantID, id, Running).
		Updates(map[string]any{"status": Queued, "lease_until": nil, "updated_at": time.Now()})
	if res.Error == nil && res.RowsAffected > 0 {
		s.changed(tenantID)
	}
	return res.Error
}

// Settle runs again a task that waits for sub-tasks none of which is open
// (they ended during its run).
func (s Store) Settle(ctx context.Context, tenantID, id string) error {
	moved := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var t models.AgentTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status").Where("tenant_id = ? AND id = ?", tenantID, id).Take(&t).Error; err != nil {
			return ErrNotFound
		}
		if t.Status != WaitingChildren {
			return nil
		}
		var open int64
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND parent_id = ? AND status IN ?", tenantID, id, Open).Count(&open).Error; err != nil || open > 0 {
			return err
		}
		res := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(map[string]any{"status": Queued, "updated_at": time.Now()})
		moved = res.RowsAffected > 0
		return res.Error
	})
	if err == nil && moved {
		s.changed(tenantID)
	}
	return err
}

// Cancel stops a task and every open task under it.
func (s Store) Cancel(ctx context.Context, tenantID, id, actor string) error {
	now := time.Now()
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var t models.AgentTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&t).Error; err != nil {
			return ErrNotFound
		}
		if IsEnded(t.Status) {
			return ErrEnded
		}
		var tree []models.AgentTask
		if err := tx.Select("id", "parent_id", "status").Where("tenant_id = ? AND root_id = ?", tenantID, t.RootID).Find(&tree).Error; err != nil {
			return err
		}
		under := map[string]bool{t.ID: true}
		for grew := true; grew; {
			grew = false
			for _, x := range tree {
				if !under[x.ID] && under[x.ParentID] {
					under[x.ID], grew = true, true
				}
			}
		}
		var ids []string
		for _, x := range tree {
			if under[x.ID] && !IsEnded(x.Status) {
				ids = append(ids, x.ID)
			}
		}
		if err := tx.Model(&models.AgentTask{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).Updates(map[string]any{
			"status": Cancelled, "ended_at": now, "lease_until": nil, "wait_until": nil, "question": nil, "updated_at": now,
		}).Error; err != nil {
			return err
		}
		for _, x := range ids {
			if err := event(tx, models.AgentTask{TenantID: tenantID, ID: x}, EventCancelled, actor, "", nil, now); err != nil {
				return err
			}
		}
		return wakeParent(tx, t, Cancelled, now)
	})
	if err == nil {
		s.changed(tenantID)
	}
	return err
}

// ExpireWaits ends overdue questions and interrupted approval attempts.
func (s Store) ExpireWaits(ctx context.Context, now time.Time) error {
	var due []models.AgentTask
	statuses := []string{WaitingHuman, SendingAction}
	if err := s.DB.WithContext(ctx).Select("tenant_id", "id").Where("status IN ? AND wait_until <= ?", statuses, now).Limit(100).Find(&due).Error; err != nil {
		return err
	}
	for _, t := range due {
		changed := false
		err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current models.AgentTask
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id = ? AND id = ? AND status IN ? AND wait_until <= ?", t.TenantID, t.ID, statuses, now).Take(&current).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			message := "Hết thời gian chờ người trả lời."
			if current.Status == SendingAction {
				message = "Không xác nhận được kết quả thao tác đã duyệt. Kiểm tra kết quả trước khi thử lại."
			}
			if err := tx.Model(&current).Updates(map[string]any{
				"status": Failed, "ended_at": now, "lease_until": nil, "wait_until": nil, "question": nil, "updated_at": now, "error": message,
			}).Error; err != nil {
				return err
			}
			if err := event(tx, current, EventFailed, systemActor, message, nil, now); err != nil {
				return err
			}
			changed = true
			return wakeParent(tx, current, Failed, now)
		})
		if err != nil {
			return err
		}
		if changed {
			s.changed(t.TenantID)
		}
	}
	return nil
}

// AddSpend adds a run's model cost to its task and to the tree's root.
func (s Store) AddSpend(ctx context.Context, t models.AgentTask, usd float64) error {
	if usd <= 0 {
		return nil
	}
	db := s.DB.WithContext(ctx).Model(&models.AgentTask{})
	if err := db.Where("tenant_id = ? AND id = ?", t.TenantID, t.ID).UpdateColumn("spent_usd", gorm.Expr("spent_usd + ?", usd)).Error; err != nil {
		return err
	}
	if t.RootID == t.ID {
		return nil
	}
	return s.DB.WithContext(ctx).Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ?", t.TenantID, t.RootID).
		UpdateColumn("spent_usd", gorm.Expr("spent_usd + ?", usd)).Error
}

// RaiseBudget sets a tree's cost cap (a person answered a budget question).
func (s Store) RaiseBudget(ctx context.Context, tenantID, rootID string, usd float64) error {
	return s.DB.WithContext(ctx).Model(&models.AgentTask{}).Where("tenant_id = ? AND id = ? AND parent_id = ''", tenantID, rootID).
		UpdateColumn("budget_usd", usd).Error
}

// AnsweredBy reports whether message already answered the task. An answer that
// comes from a chat message carries it as "message" in its event's data.
func (s Store) AnsweredBy(ctx context.Context, tenantID, id, message string) (bool, error) {
	var answers []models.AgentTaskEvent
	if err := s.DB.WithContext(ctx).Select("data").Where("tenant_id = ? AND task_id = ? AND kind = ?", tenantID, id, EventAnswered).Find(&answers).Error; err != nil {
		return false, err
	}
	return slices.ContainsFunc(answers, func(e models.AgentTaskEvent) bool {
		var data struct {
			Message string `json:"message"`
		}
		return json.Unmarshal(e.Data, &data) == nil && data.Message == message
	}), nil
}

// Note adds an event to a task's history.
func (s Store) Note(ctx context.Context, t models.AgentTask, kind, actor, text string, data any) error {
	err := event(s.DB.WithContext(ctx), t, kind, actor, text, data, time.Now())
	if err == nil {
		s.changed(t.TenantID)
	}
	return err
}

// ReadQuestion decodes what a task waits for.
func ReadQuestion(raw []byte) (Question, bool) {
	var q Question
	if len(raw) == 0 || json.Unmarshal(raw, &q) != nil || q.Kind == "" {
		return q, false
	}
	return q, true
}
