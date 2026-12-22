// Package agentreview has the tenant's own AI read recorded agent runs
// (package agentsession) a manager picked, next to what those agents were
// given, and say what caused what went wrong. It only reads: nothing is
// stored and nothing changes how an agent answers. A manager who agrees
// makes the change in the rule, agent or document editor, as before.
package agentreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	// MaxRuns bounds one review.
	MaxRuns = 10
	// Timeout bounds one review, its second try included.
	Timeout = 4 * time.Minute

	maxFindings  = 6
	maxTitle     = 120 // as a section rule's title
	maxRuleRunes = 1200
	maxTextRunes = 1500
)

// ErrNoAI means the tenant has no usable model for the review.
var ErrNoAI = errors.New("no AI model for the run review")

// Ask asks a model and returns its raw answer. Tests replace it.
type Ask func(ctx context.Context, tenantID, system, input string) (string, error)

// TenantAsk asks the model the tenant set for the review task (AI Engine,
// per-task models), else the tenant's default model. It uses the tenant's
// own key only: whole chats go into a review.
func TenantAsk(cfg *config.Config) Ask {
	return func(ctx context.Context, tenantID, system, input string) (string, error) {
		resolved, err := engine.ResolveTenantAIProviderWithTenantKey(tenantID, cfg, engine.PromptAgentRunReview)
		if err != nil {
			return "", err
		}
		if resolved.Client == nil {
			return "", ErrNoAI
		}
		var resp ai.AIResponse
		if jp, ok := resolved.Client.(ai.JSONProvider); ok {
			resp, err = jp.AnalyzeJSON(ctx, system, input)
		} else {
			resp, err = resolved.Client.AnalyzeChat(ctx, system, input)
		}
		engine.RecordAITask(engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"}), tenantID, engine.PromptAgentRunReview, resolved, resp, err)
		return resp.Content, err
	}
}

// Run is a recorded run and its steps, as the viewer may read them. Setup is
// its agent as it is now, nil when the agent is gone; runs of one agent share
// it.
type Run struct {
	Session agentsession.Session
	Events  []agentsession.EventView
	Setup   *Setup
	// AtRun is the setup the run started with, nil when it was not kept. Now
	// is the same description of today's, nil when the agent is gone.
	AtRun, Now *agents.Setup
}

// Rule is a rule the AI suggests: text for the manager to copy.
type Rule struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Finding is one cause the AI found, with the runs that show it.
type Finding struct {
	Cause  string   `json:"cause"`
	Title  string   `json:"title"`
	Detail string   `json:"detail"`
	Fix    string   `json:"fix"`
	Runs   []string `json:"runs"` // session ids
	Rule   *Rule    `json:"rule,omitempty"`
}

// Report is what a review found; no findings is a valid result.
type Report struct {
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

const causeOther = "other"

// causes the page has a label for; anything else reads as causeOther.
var causes = []string{"rule_missing", "rule_not_followed", "tool_not_granted", "tool_missing", "tool_failed", "knowledge_missing", "wrong_agent", causeOther}

// Review asks the tenant's AI about runs. An answer that cannot be read is
// sent back once with the reason.
func Review(ctx context.Context, tenantID string, runs []Run, ask Ask) (Report, error) {
	if ask == nil {
		return Report{}, ErrNoAI
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	hide := newMasker(runs)
	input, err := reviewInput(tenantID, runs, hide)
	if err != nil {
		return Report{}, err
	}
	system := engine.BuildTaskPrompt(tenantID, engine.PromptAgentRunReview, nil)
	answer, err := ask(ctx, tenantID, system, input)
	if err != nil {
		return Report{}, err
	}
	report, badAnswer := parseReport(answer, runs, hide)
	if badAnswer == nil {
		return report, nil
	}
	answer, err = ask(ctx, tenantID, system+"\n\nLần trả lời trước không đọc được ("+badAnswer.Error()+"). Trả lời lại đúng định dạng JSON.", input)
	if err != nil {
		return Report{}, err
	}
	return parseReport(answer, runs, hide)
}

// parseReport reads the AI's answer and keeps only what the runs back: a
// finding must cite a run it was shown, and a suggested rule must not carry
// anything from a chat that was hidden. An answer without a findings list, or
// whose findings all fail that, is an error: it must not read as "nothing to
// fix".
func parseReport(answer string, runs []Run, hide masker) (Report, error) {
	var out Report
	raw := engine.ExtractJSONObject(answer)
	if raw == "" {
		return Report{}, errors.New("không có JSON")
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return Report{}, fmt.Errorf("JSON sai: %w", err)
	}
	if out.Findings == nil {
		return Report{}, errors.New(`thiếu "findings"`)
	}
	kept := []Finding{}
	for _, f := range out.Findings {
		f.Title, f.Detail, f.Fix = clip(f.Title, maxTitle), clip(f.Detail, maxTextRunes), clip(f.Fix, maxTextRunes)
		var cited []string
		for i, run := range runs {
			if slices.Contains(f.Runs, runCode(i)) {
				cited = append(cited, run.Session.ID)
			}
		}
		if len(cited) == 0 || f.Title == "" {
			continue
		}
		f.Runs = cited
		if !slices.Contains(causes, f.Cause) {
			f.Cause = causeOther
		}
		f.Rule = usableRule(f.Rule, hide)
		if kept = append(kept, f); len(kept) == maxFindings {
			break
		}
	}
	if len(out.Findings) > 0 && len(kept) == 0 {
		return Report{}, errors.New(`không nhận định nào có "title" và "runs" là mã phiên trong đầu vào`)
	}
	out.Summary, out.Findings = clip(out.Summary, maxTextRunes), kept
	return out, nil
}

func usableRule(r *Rule, hide masker) *Rule {
	if r == nil {
		return nil
	}
	rule := Rule{Title: strings.TrimSpace(r.Title), Text: strings.TrimSpace(r.Text)}
	both := rule.Title + "\n" + rule.Text
	if rule.Title == "" || rule.Text == "" || utf8.RuneCountInString(rule.Title) > maxTitle || utf8.RuneCountInString(rule.Text) > maxRuleRunes ||
		strings.Contains(both, maskedPerson) || strings.Contains(both, maskedNumber) || hide.mask(both) != both {
		return nil
	}
	return &rule
}

// runCode names a run to the AI: short, and no real id leaves the app.
func runCode(i int) string { return fmt.Sprintf("P%d", i+1) }

func setupCode(i int) string { return fmt.Sprintf("A%d", i+1) }

func pastCode(i int) string { return fmt.Sprintf("B%d", i+1) }

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// Reviewable reports whether a run is a recorded agent turn that is over.
// Browser tasks have steps and an outcome of their own kind, and a run still
// at work has no outcome yet.
func Reviewable(s agentsession.Session) bool {
	return strings.HasPrefix(s.ID, agentsession.Recorded{}.Name()+":") && s.Status != agentsession.StatusRunning
}
