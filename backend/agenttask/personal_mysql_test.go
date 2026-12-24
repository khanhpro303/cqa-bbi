package agenttask

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// assistant saves a personal assistant of the fixture's person.
func (f fixture) assistant(t *testing.T, name string, delegates ...string) agents.Agent {
	t.Helper()
	if err := f.store.DB.AutoMigrate(&models.AIAgentRevision{}); err != nil {
		t.Fatal(err)
	}
	a, err := agents.SavePersonalAgent(t.Context(), f.tenant, f.user, agents.Agent{Name: name, Provider: "openai", Model: "gpt-5-mini",
		SystemPrompt: "Bạn là " + name, IsActive: true, Options: agents.Options{Delegates: delegates}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f fixture) give(t *testing.T, a agents.Agent, goal string, limits Limits) (models.AgentTask, error) {
	t.Helper()
	return f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: a.ID, OwnerUserID: a.OwnerUserID, Goal: goal,
		BudgetUSD: limits.TreeBudget(a, 0)}, f.user, limits)
}

// ready lists the fixture's tasks one lane would run.
func (f fixture) ready(t *testing.T, personal bool) []string {
	t.Helper()
	tasks, err := f.store.Ready(t.Context(), time.Now(), personal, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range tasks {
		if x.TenantID == f.tenant {
			if (x.OwnerUserID != "") != personal {
				t.Errorf("task of %q in the wrong lane", x.OwnerUserID)
			}
			ids = append(ids, x.ID)
		}
	}
	return ids
}

// One person's assistants work together on the same engine as the company's
// agents: their own lane, their own lists, never each other's teammates.
func TestPersonalAssistantsWorkAsATeamMySQL(t *testing.T) {
	f := mysqlFixture(t)
	ctx, limits := t.Context(), DefaultLimits()
	clerk := f.assistant(t, "Trợ lý số liệu")
	lead := f.assistant(t, "Trợ lý điều phối", clerk.ID, f.helper.ID) // the company's helper is not theirs to use
	company := f.root(t, "Việc của công ty", limits)
	root, err := f.give(t, lead, "Lập báo cáo tuần", limits)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ready(t, false); !slices.Equal(got, []string{company.ID}) {
		t.Errorf("company lane = %v", got)
	}
	if got := f.ready(t, true); !slices.Equal(got, []string{root.ID}) {
		t.Errorf("personal lane = %v", got)
	}

	mates, err := teammates(ctx, lead)
	if err != nil || len(mates) != 1 || mates[0].ID != clerk.ID {
		t.Errorf("teammates = %+v, %v", mates, err)
	}
	companyLead := f.lead
	companyLead.Options.Delegates = []string{f.helper.ID, clerk.ID}
	if mates, err = teammates(ctx, companyLead); err != nil || len(mates) != 1 || mates[0].ID != f.helper.ID {
		t.Errorf("the company agent's teammates = %+v, %v", mates, err)
	}

	f.claim(t, root.ID)
	child, err := f.store.Delegate(ctx, root.ID, NewTask{TenantID: f.tenant, AgentID: clerk.ID, Goal: "Lấy số liệu"}, limits)
	if err != nil || child.OwnerUserID != f.user || child.CreatedBy != f.user {
		t.Fatalf("sub-task = %+v, %v", child, err)
	}
	if _, err := f.store.Ask(ctx, f.tenant, root.ID, AgentActor(lead.ID), Question{Kind: AskQuestion, Text: "Tuần nào?"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]struct {
		scope Scope
		roots []string
		asks  int
	}{
		"the company's": {Scope{}, []string{company.ID}, 0},
		"their own":     {Scope{OwnerUserID: f.user}, []string{root.ID}, 1},
		"a colleague's": {Scope{OwnerUserID: "someone-else"}, nil, 0},
		"everyone's":    {Scope{Personal: true}, []string{root.ID}, 1},
	} {
		roots, err := f.store.ListRoots(ctx, f.tenant, Query{Scope: want.scope})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range roots {
			ids = append(ids, r.ID)
		}
		asks, err := f.store.Waiting(ctx, f.tenant, want.scope)
		if err != nil || !slices.Equal(ids, want.roots) || len(asks) != want.asks {
			t.Errorf("%s tasks = %v, %d waiting, %v", name, ids, len(asks), err)
		}
	}
}

// A person keeps a few tasks open with their assistants; sub-tasks and the
// company's tasks do not count.
func TestPersonalOpenTasksAreLimitedMySQL(t *testing.T) {
	f := mysqlFixture(t)
	limits := Limits{PersonalOpen: 1}.Normalize()
	mine := f.assistant(t, "Trợ lý")
	first, err := f.give(t, mine, "Việc một", limits)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.give(t, mine, "Việc hai", limits); !errors.Is(err, ErrTooManyOpen) {
		t.Fatalf("a second open task: %v", err)
	}
	f.root(t, "Việc của công ty", limits)
	if err := f.store.Cancel(t.Context(), f.tenant, first.ID, UserActor(f.user)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.give(t, mine, "Việc hai", limits); err != nil {
		t.Fatalf("after the first ended: %v", err)
	}
	if _, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: mine.ID, OwnerUserID: f.user, Goal: "Mượn trợ lý"}, uuid.NewString(), limits); !errors.Is(err, ErrAgentRefused) {
		t.Errorf("a colleague gave it a task: %v", err)
	}
}

// Whatever put it there, a task of someone else never runs on a personal
// assistant.
func TestPersonalAssistantRunsForItsOwnerOnlyMySQL(t *testing.T) {
	f := mysqlFixture(t)
	mine := f.assistant(t, "Trợ lý")
	task, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: mine.ID, Goal: "Việc của người khác"}, uuid.NewString(), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	ran := false
	runner := Runner{Store: f.store, Exec: func(context.Context, Turn) (Outcome, error) { ran = true; return Outcome{Text: "xong"}, nil }}
	if err := runner.Run(t.Context(), f.tenant, task.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.Get(t.Context(), f.tenant, task.ID); ran || got.Status != Failed || !strings.Contains(got.Error, "không chạy được") {
		t.Errorf("ran = %t, task = %s %q", ran, got.Status, got.Error)
	}
}

// The person picks the budget: per task, else per assistant, within the cap
// the company sets. The company's tasks keep their own bound.
func TestTreeBudget(t *testing.T) {
	limits := Limits{BudgetUSD: 2, PersonalBudgetUSD: 3}.Normalize()
	mine := agents.Agent{OwnerUserID: "user", Options: agents.Options{TaskBudgetUSD: 1.5}}
	for name, c := range map[string]struct {
		agent agents.Agent
		asked float64
		want  float64
	}{
		"set on the task":         {mine, 0.5, 0.5},
		"set on the assistant":    {mine, 0, 1.5},
		"the company's default":   {agents.Agent{OwnerUserID: "user"}, 0, 2},
		"a cap lowered since":     {agents.Agent{OwnerUserID: "user", Options: agents.Options{TaskBudgetUSD: 9}}, 0, 3},
		"a company agent":         {agents.Agent{}, 0, 2},
		"a company task set high": {agents.Agent{}, 50, 50},
	} {
		if got := limits.TreeBudget(c.agent, c.asked); got != c.want {
			t.Errorf("%s = %v, want %v", name, got, c.want)
		}
	}
	if low := (Limits{BudgetUSD: 9, PersonalBudgetUSD: 1}).Normalize(); low.TreeBudget(agents.Agent{OwnerUserID: "user"}, 0) != 1 {
		t.Error("the company's default passed the personal cap")
	}
	if (Limits{PersonalAgents: 21}).Validate() == nil || (Limits{PersonalBudgetUSD: -1}).Validate() == nil {
		t.Error("limits out of bounds were accepted")
	}
}
