package browseragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
)

const ToolCallsPerStep = 15

type Model interface {
	Complete(context.Context, ModelRequest) (ModelResult, error)
}

type ModelRequest struct {
	Phase           string
	System          string
	Input           string
	Tools           []ai.ToolSpec
	MaxOutputTokens int
}

type ModelResult struct {
	Text     string
	ToolCall *ai.ToolCall
	Usage    agents.Usage
}

type Postcondition struct {
	Kind   string          `json:"kind"`
	Value  string          `json:"value,omitempty"`
	Path   string          `json:"path,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

type Step struct {
	Goal          string        `json:"goal"`
	Checklist     []string      `json:"checklist"`
	Postcondition Postcondition `json:"postcondition"`
}

type Plan struct {
	Steps []Step `json:"steps"`
}

type Snapshot struct {
	URL      string `json:"url"`
	Text     string `json:"text"`
	location string
	fullHash [32]byte
}

func decodeObject(raw string, dst any) error {
	body := bytes.TrimSpace([]byte(raw))
	if len(body) == 0 || body[0] != '{' || len(body) > 64<<10 {
		return errors.New("model must return a bounded JSON object")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return errors.New("invalid model JSON")
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after model JSON")
	}
	return nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
