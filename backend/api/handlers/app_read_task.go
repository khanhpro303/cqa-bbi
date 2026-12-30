package handlers

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// On a task app_read reads the app for the person who gave it: the same
// modules, asked of their rights at each call. Nobody ticks it; every task has
// it, as every staff chat does.

// appReadTaskWords words the tool, and what it answers, for a task: the text
// on the AI Engine page speaks of the person in the chat.
var appReadTaskWords = strings.NewReplacer(
	"cho nhân viên đang chat", "thay người giao việc",
	"Dùng khi họ hỏi", "Dùng khi việc cần",
	"Người đang chat", "Người giao việc",
	"nhân viên đang chat", "người giao việc",
	"người đang chat", "người giao việc",
)

// What reading the app costs the whole tree of tasks, told an agent that may
// search the web, or have a teammate do it.
const (
	appReadTaskWeb     = "\nĐọc bằng công cụ này rồi thì cả việc, kể cả việc con, không ra web được nữa: "
	appReadTaskSearch  = appReadTaskWeb + "cần cả hai thì gọi search_web trước."
	appReadTaskThrough = appReadTaskWeb + "cần cả hai thì giao đồng đội tìm web trước."
)

// appReadTaskGrant reports whether p is a task's own grant: signed for no chat
// and for nobody. Who gave the task is read from the task.
func appReadTaskGrant(p *engine.GroupPermissionContext) bool {
	return p.AgentTaskID != "" && p.StaffUserID == "" && p.StaffID == "" && p.ChannelID == "" && p.ZaloUserID == "" && p.AppChatTurnID == "" && !p.DryRun
}

// appReadTaskPerson is who gave the task that runs, with the rights they have
// today.
func appReadTaskPerson(ctx context.Context, tenantID string, p *engine.GroupPermissionContext) (appReadPerson, error) {
	task, err := agenttask.Store{DB: db.DB}.Get(ctx, tenantID, p.AgentTaskID)
	if errors.Is(err, agenttask.ErrNotFound) || (err == nil && task.Status != agenttask.Running) {
		return appReadPerson{}, errAppReadDenied
	}
	if err != nil {
		return appReadPerson{}, err
	}
	person, err := agentTaskPerson(ctx, tenantID, task.CreatedBy)
	if err == nil && person.role == "" {
		err = errAppReadDenied // no longer in the company
	}
	return appReadPerson{tenantID: tenantID, userID: task.CreatedBy, may: person.may, task: &task}, err
}

// onTask reports whether a task that reads for person has m. The board of
// someone's own work is no business of an agent the company shares.
func (m appReadModule) onTask(person appReadPerson) bool {
	return person.task.OwnerUserID != "" || len(m.needs) > 0
}

// taskMarks are the permissions that whoever opens the tree must hold once m
// was read in it: the ones person read it with, and those that added to what
// they were shown. A module every member has is read by their own assistant
// alone (onTask), and marked with the right to one.
func (m appReadModule) taskMarks(person appReadPerson) []string {
	marks := []string{}
	for _, need := range slices.Concat(m.needs, m.adds) {
		for one := range strings.SplitSeq(need, "|") {
			permission, action, _ := strings.Cut(one, ":")
			if person.may(permission, action) {
				marks = append(marks, permission)
				break
			}
		}
	}
	if len(marks) == 0 {
		marks = append(marks, models.PermPersonalAssistants)
	}
	return marks
}

// markAppRead marks the task's tree before m is read: colleagues without the
// right to the page do not read it there, and what was read does not go to the
// web (agenttask.searchWeb).
func markAppRead(ctx context.Context, person appReadPerson, m appReadModule) error {
	if person.task == nil {
		return nil
	}
	return agenttask.Store{DB: db.DB}.NoteDataRead(ctx, person.tenantID, person.task.ID, m.taskMarks(person))
}

// appReadTaskTool is tool worded for a task.
func appReadTaskTool(tool erpMCPTool, p *engine.GroupPermissionContext) erpMCPTool {
	words, more := tool.words, ""
	switch {
	case slices.Contains(p.AgentTools, agents.ToolSearchWeb):
		more = appReadTaskSearch
	case slices.Contains(p.AgentTools, agents.ToolDelegateTask):
		more = appReadTaskThrough
	}
	return worded(func(t engine.ToolTexts) string { return appReadTaskWords.Replace(words(t)) + more }, tool)
}
