package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type fakeProposer struct {
	outcome string
	err     error
	calls   int
}

func (p *fakeProposer) Propose(context.Context, models.AgentTask, string, map[string]json.RawMessage) (Proposal, error) {
	p.calls++
	return Proposal{}, p.err
}

func (p *fakeProposer) Carry(context.Context, models.AgentTask, Action) (string, error) {
	p.calls++
	return p.outcome, p.err
}

// A change is proposed and carried out for a personal assistant and for an
// agent of the company alike, and one that was not made is told apart from one
// that may have been.
func TestProposalsOfEveryAgent(t *testing.T) {
	for _, tool := range proposingTools {
		for name, task := range map[string]models.AgentTask{"assistant": {ID: "t", OwnerUserID: "u", CreatedBy: "u"}, "company agent": {ID: "t", CreatedBy: "u"}} {
			if got := (Toolbox{}).propose(t.Context(), task, "agent", tool, nil); !got.IsError {
				t.Errorf("%s, %s with nothing behind it = %+v", tool, name, got)
			}
			done := Toolbox{Proposer: &fakeProposer{outcome: "Đã làm."}}
			if got, err := done.RunAction(t.Context(), task, Action{Tool: tool}); got != "Đã làm." || err != nil {
				t.Errorf("%s, %s = %q, %v", tool, name, got, err)
			}
			refusing := Toolbox{Proposer: &fakeProposer{err: ProposalRefused{"hết hàng."}}}
			if got := refusing.propose(t.Context(), task, "agent", tool, nil); !got.IsError || !strings.Contains(got.Text, "hết hàng.") {
				t.Errorf("%s, %s refused = %+v", tool, name, got)
			}
			if got, err := refusing.RunAction(t.Context(), task, Action{Tool: tool}); got != "Chưa thực hiện: hết hàng." || err != nil {
				t.Errorf("%s, %s refused after the approval = %q, %v", tool, name, got, err)
			}
			broken := Toolbox{Proposer: &fakeProposer{err: errors.New("dial tcp 10.0.0.1")}}
			if got := broken.propose(t.Context(), task, "agent", tool, nil); !got.IsError || strings.Contains(got.Text, "10.0.0.1") {
				t.Errorf("%s, %s broken = %+v", tool, name, got)
			}
			if _, err := broken.RunAction(t.Context(), task, Action{Tool: tool}); err == nil {
				t.Errorf("%s, %s: an unsure outcome reads as done", tool, name)
			}
		}
	}
	p := &fakeProposer{outcome: "Đã làm."}
	if got := (Toolbox{Proposer: p}).propose(t.Context(), models.AgentTask{ID: "t"}, "agent", agents.ToolDraftOrderApprove, nil); !got.IsError || p.calls != 0 {
		t.Errorf("a tool that proposes nothing = %+v", got)
	}
}
