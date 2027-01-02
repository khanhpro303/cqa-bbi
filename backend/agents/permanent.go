package agents

import (
	"errors"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// StaysFailed reports whether trying the turn again will not fix err, whatever
// runtime it comes from. When a model and its backups all failed, one of them
// that may answer in a minute is enough to try again, though the runtime marks
// the whole error by the first refusal it reads.
func StaysFailed(err error) bool {
	if err == nil {
		return false
	}
	return engine.IsPermanentAIError(err) || (errors.Is(err, ErrPermanent) && !plainerr.SeveralModels(err.Error()))
}
