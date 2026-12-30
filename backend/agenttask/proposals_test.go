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

// A change is proposed and carried out for a personal assistant only, and a
// change that was not made is told apart from one that may have been.
func TestProposalsAreForAssistants(t *testing.T) {
	mine, company := models.AgentTask{ID: "t", OwnerUserID: "u"}, models.AgentTask{ID: "t"}
	for _, tool := range proposingTools {
		if tool == agents.ToolEmailCustomer || tool == agents.ToolProposeReply {
			continue // TestSomeProposalsAreForCompanyAgentsToo
		}
		p := &fakeProposer{outcome: "Đã làm."}
		if got := (Toolbox{Proposer: p}).propose(t.Context(), company, "agent", tool, nil); !got.IsError || p.calls != 0 {
			t.Errorf("%s for a company agent = %+v", tool, got)
		}
		if got := (Toolbox{}).propose(t.Context(), mine, "agent", tool, nil); !got.IsError {
			t.Errorf("%s with nothing behind it = %+v", tool, got)
		}
		if _, err := (Toolbox{Proposer: p}).RunAction(t.Context(), company, Action{Tool: tool}); err == nil || p.calls != 0 {
			t.Errorf("%s was carried out for a company agent", tool)
		}
		if got, err := (Toolbox{Proposer: p}).RunAction(t.Context(), mine, Action{Tool: tool}); got != "Đã làm." || err != nil {
			t.Errorf("%s = %q, %v", tool, got, err)
		}
		refusing := Toolbox{Proposer: &fakeProposer{err: ProposalRefused{"hết hàng."}}}
		if got := refusing.propose(t.Context(), mine, "agent", tool, nil); !got.IsError || !strings.Contains(got.Text, "hết hàng.") {
			t.Errorf("%s refused = %+v", tool, got)
		}
		if got, err := refusing.RunAction(t.Context(), mine, Action{Tool: tool}); got != "Chưa thực hiện: hết hàng." || err != nil {
			t.Errorf("%s refused after the approval = %q, %v", tool, got, err)
		}
		broken := Toolbox{Proposer: &fakeProposer{err: errors.New("dial tcp 10.0.0.1")}}
		if got := broken.propose(t.Context(), mine, "agent", tool, nil); !got.IsError || strings.Contains(got.Text, "10.0.0.1") {
			t.Errorf("%s broken = %+v", tool, got)
		}
		if _, err := broken.RunAction(t.Context(), mine, Action{Tool: tool}); err == nil {
			t.Errorf("%s: an unsure outcome reads as done", tool)
		}
		if info, ok := agents.LookupTool(tool); !ok || !info.Personal {
			t.Errorf("%s is not a tool of personal assistants", tool)
		}
	}
}

// An email to a customer and answers to conversations may also be proposed by a
// company agent, and carried out for one; without anything behind them, they
// are refused like the others.
func TestSomeProposalsAreForCompanyAgentsToo(t *testing.T) {
	for _, tool := range []string{agents.ToolEmailCustomer, agents.ToolProposeReply} {
		for name, task := range map[string]models.AgentTask{"assistant": {ID: "t", OwnerUserID: "u"}, "company agent": {ID: "t"}} {
			refusing := Toolbox{Proposer: &fakeProposer{err: ProposalRefused{"chưa có email."}}}
			if got := refusing.propose(t.Context(), task, "agent", tool, nil); !got.IsError || !strings.Contains(got.Text, "chưa có email.") {
				t.Errorf("%s, %s: refused = %+v", tool, name, got)
			}
			done := Toolbox{Proposer: &fakeProposer{outcome: "Đã gửi."}}
			if got, err := done.RunAction(t.Context(), task, Action{Tool: tool}); got != "Đã gửi." || err != nil {
				t.Errorf("%s, %s = %q, %v", tool, name, got, err)
			}
			if got := (Toolbox{}).propose(t.Context(), task, "agent", tool, nil); !got.IsError {
				t.Errorf("%s, %s with nothing behind it = %+v", tool, name, got)
			}
		}
	}
}
