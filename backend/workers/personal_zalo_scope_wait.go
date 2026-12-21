package workers

import (
	"encoding/json"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/engine"
)

const TypePersonalZaloScopeWait = "personal_zalo:scope_wait"

type PersonalZaloScopeWaitPayload struct {
	TenantID          string    `json:"tenant_id"`
	ChannelID         string    `json:"channel_id"`
	AccountExternalID string    `json:"account_external_id"`
	ThreadType        string    `json:"thread_type"`
	ThreadID          string    `json:"thread_id"`
	SenderID          string    `json:"sender_id"`
	MessageID         string    `json:"message_id"`
	SentAt            time.Time `json:"sent_at"`
	// GroupAccess is the group access the turn arrived under. The wait
	// acknowledges that turn only while the group still matches it.
	GroupAccess *engine.ZaloGroupAccess `json:"group_access,omitempty"`
}

func NewPersonalZaloScopeWaitTask(payload PersonalZaloScopeWaitPayload) (*asynq.Task, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePersonalZaloScopeWait, data, asynq.MaxRetry(2), asynq.Timeout(30*time.Second)), nil
}
