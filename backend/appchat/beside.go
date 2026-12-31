package appchat

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// States of a chat beside a customer conversation.
const (
	ThreadAnswering = "answering" // an answer is being written
	ThreadWaiting   = "waiting"   // for its member: a card to confirm, or an agent's question
	ThreadWorking   = "working"   // an agent has work given from it
	ThreadDone      = "done"
	ThreadFailed    = "failed"
	ThreadIdle      = "idle"
)

// Thread is a chat beside a customer conversation with what it is at.
type Thread struct {
	models.AppChat
	State string
	// Agents are the names of those tagged in it, or reporting in it.
	Agents []string
	// Last is the beginning of its last message.
	Last string
}

const threadLimit = 200

// Beside lists the chats beside the conversations, newest first: a member's
// own, or with userID empty everyone's.
func (s Store) Beside(ctx context.Context, tenantID, userID string, conversationIDs []string) ([]Thread, error) {
	threads := []Thread{}
	if len(conversationIDs) == 0 {
		return threads, nil
	}
	conn := s.DB.WithContext(ctx)
	query := conn.Where("tenant_id = ? AND conversation_id IN ?", tenantID, conversationIDs)
	if userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	var chats []models.AppChat
	if err := query.Order("updated_at DESC, id").Limit(threadLimit).Find(&chats).Error; err != nil || len(chats) == 0 {
		return threads, err
	}
	ids, at := make([]string, len(chats)), map[string]int{}
	for i, chat := range chats {
		ids[i], at[chat.ID] = chat.ID, i
		threads = append(threads, Thread{AppChat: chat, State: ThreadIdle, Agents: []string{}})
	}

	var messages []models.AppChatMessage
	if err := conn.Select("chat_id", "role", "status", "LEFT(text, 200) AS text", "mentions", "report", "created_at").
		Where("tenant_id = ? AND chat_id IN ?", tenantID, ids).Order("created_at, role").Find(&messages).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	for _, message := range messages {
		thread := &threads[at[message.ChatID]]
		var tagged []Mention
		_ = json.Unmarshal(message.Mentions, &tagged)
		for _, agent := range tagged {
			thread.addAgent(agent.Name)
		}
		if message.Text != "" {
			thread.Last = clip(message.Text, 160)
		}
		message = Settled(message, now)
		report, _ := ReportOf(message)
		switch {
		case message.Role == RoleReport:
			thread.addAgent(report.Agent)
			thread.State = ThreadDone
			if slices.Contains([]string{ReportFailed, ReportUnsent, ReportUnsure}, report.Kind) {
				thread.State = ThreadFailed
			}
		case message.Role != RoleAssistant:
		case message.Status == Running:
			thread.State = ThreadAnswering
		case message.Status == Failed:
			thread.State = ThreadFailed
		case message.Status == Stopped:
			thread.State = ThreadIdle
		default:
			thread.State = ThreadDone
		}
	}

	var works []struct {
		ChatID  string
		Waiting bool
	}
	if err := conn.Table("app_chat_tasks AS c").Select("c.chat_id, MAX(t.status = ? AND (t.wait_until IS NULL OR t.wait_until > ?)) AS waiting", agenttask.WaitingHuman, now.UTC()).
		Joins("JOIN agent_tasks t ON t.tenant_id = c.tenant_id AND t.root_id = c.root_id").
		Where("c.tenant_id = ? AND c.chat_id IN ? AND t.status IN ?", tenantID, ids, agenttask.Open).
		Group("c.chat_id").Scan(&works).Error; err != nil {
		return nil, err
	}
	var asking []string
	if err := conn.Model(&models.AppChatAction{}).Where("tenant_id = ? AND chat_id IN ? AND status = ? AND expires_at > ?", tenantID, ids, Pending, now.UTC()).
		Distinct().Pluck("chat_id", &asking).Error; err != nil {
		return nil, err
	}
	for _, work := range works {
		thread := &threads[at[work.ChatID]]
		if thread.State == ThreadAnswering {
			continue
		}
		thread.State = ThreadWorking
		if work.Waiting {
			thread.State = ThreadWaiting
		}
	}
	for _, id := range asking {
		if thread := &threads[at[id]]; thread.State != ThreadAnswering {
			thread.State = ThreadWaiting
		}
	}
	return threads, nil
}

func (t *Thread) addAgent(name string) {
	if name != "" && !slices.Contains(t.Agents, name) {
		t.Agents = append(t.Agents, name)
	}
}
