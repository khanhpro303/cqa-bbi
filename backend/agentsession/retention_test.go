package agentsession

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPolicyBoundsTiersAndDefaults(t *testing.T) {
	t.Setenv("AGENT_SESSION_RETENTION_DAYS", "")
	t.Setenv("AGENT_SESSION_RUN_RETENTION_DAYS", "")
	if got := DefaultPolicy(); got != (Policy{StepsDays: DefaultStepsDays, RunsDays: DefaultRunsDays}) {
		t.Fatalf("default = %+v", got)
	}
	// A steps window set longer than the runs default stretches the runs
	// tier: steps never outlive their run.
	t.Setenv("AGENT_SESSION_RETENTION_DAYS", "120")
	if got := DefaultPolicy(); got != (Policy{StepsDays: 120, RunsDays: 120}) {
		t.Fatalf("env default = %+v", got)
	}
	t.Setenv("AGENT_SESSION_RETENTION_DAYS", "9999")
	t.Setenv("AGENT_SESSION_RUN_RETENTION_DAYS", "abc")
	if got := DefaultPolicy(); got != (Policy{StepsDays: MaxRetentionDays, RunsDays: MaxRetentionDays}) {
		t.Fatalf("bounded default = %+v", got)
	}

	for _, bad := range []Policy{{StepsDays: -1}, {RunsDays: MaxRetentionDays + 1}, {StepsDays: 30, RunsDays: 7}} {
		if !errors.Is(bad.Validate(), ErrInvalidPolicy) {
			t.Fatalf("%+v accepted", bad)
		}
	}
	for _, ok := range []Policy{{}, {StepsDays: 7}, {RunsDays: 30}, {StepsDays: 7, RunsDays: 7}} {
		if err := ok.Validate(); err != nil {
			t.Fatalf("%+v refused: %v", ok, err)
		}
	}
	fallback := Policy{StepsDays: 14, RunsDays: 90}
	if got := (Policy{StepsDays: 3}).Normalize(fallback); got != (Policy{StepsDays: 3, RunsDays: 90}) {
		t.Fatalf("normalize = %+v", got)
	}
	if got := (Policy{RunsDays: 5}).Normalize(fallback); got != (Policy{StepsDays: 14, RunsDays: 14}) {
		t.Fatalf("runs under steps = %+v", got)
	}

	now := time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)
	steps, runs := Policy{StepsDays: 2, RunsDays: 10}.Cutoffs(now)
	if !steps.Equal(now.AddDate(0, 0, -2)) || !runs.Equal(now.AddDate(0, 0, -10)) {
		t.Fatalf("cutoffs = %v, %v", steps, runs)
	}

	policies := Policies{Default: fallback, Tenants: map[string]Policy{"a": {StepsDays: 30, RunsDays: 60}, "b": {StepsDays: 3, RunsDays: 200}}}
	if policies.For("a").StepsDays != 30 || policies.For("other") != fallback {
		t.Fatalf("for = %+v / %+v", policies.For("a"), policies.For("other"))
	}
	if got := policies.Loosest(); got != (Policy{StepsDays: 30, RunsDays: 200}) {
		t.Fatalf("loosest = %+v", got)
	}
}

type deletingProvider struct {
	fakeProvider
	// keep are local ids Delete refuses (a run that started again).
	keep    map[string]bool
	deletes [][]string
}

func (d *deletingProvider) Delete(_ context.Context, _ Viewer, ids []string) ([]string, error) {
	d.deletes = append(d.deletes, ids)
	var gone []string
	for _, id := range ids {
		if !d.keep[id] {
			gone = append(gone, id)
		}
	}
	return gone, nil
}

func TestHubDeletesThroughProvidersThatCan(t *testing.T) {
	base := time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)
	runs := &deletingProvider{fakeProvider: fakeProvider{name: "run", sessions: []Session{
		{ID: "r3", UpdatedAt: base.Add(3 * time.Minute), Deletable: true},
		{ID: "r2", UpdatedAt: base.Add(2 * time.Minute)},
		{ID: "r1", UpdatedAt: base.Add(1 * time.Minute), Deletable: true},
	}}, keep: map[string]bool{"r1": true}}
	// A provider without Delete keeps its runs.
	other := &fakeProvider{name: "other", sessions: []Session{{ID: "o1", UpdatedAt: base, Deletable: true}}}
	hub := Hub{Providers: []Provider{runs, other}}
	ctx, v := context.Background(), Viewer{TenantID: "t"}

	deleted, err := hub.Delete(ctx, v, []string{"run:r3", "run:r1", "other:o1", "nope:x", "run:", "bare"})
	if err != nil || strings.Join(deleted, ",") != "run:r3" {
		t.Fatalf("deleted = %v, %v", deleted, err)
	}
	if len(runs.deletes) != 1 || strings.Join(runs.deletes[0], ",") != "r3,r1" {
		t.Fatalf("provider asked to delete %v", runs.deletes)
	}

	// By filter: only runs marked deletable, at most the limit, the newest
	// first; the bound (Before) is passed on to every page.
	runs.deletes = nil
	before := &Cursor{At: base.Add(time.Hour)}
	bulk, err := hub.DeleteMatching(ctx, v, Query{Before: before}, 1, true)
	if err != nil || bulk.Count != 1 || !bulk.More || len(runs.deletes) != 0 {
		t.Fatalf("dry run = %+v, %v, deletes %v", bulk, err, runs.deletes)
	}
	bulk, err = hub.DeleteMatching(ctx, v, Query{Before: before}, 10, false)
	if err != nil || bulk.Count != 1 || bulk.More || !slices.Equal(bulk.Deleted, []string{"run:r3"}) {
		t.Fatalf("delete = %+v, %v", bulk, err)
	}
	if len(runs.deletes) != 1 || strings.Join(runs.deletes[0], ",") != "r3,r1" {
		t.Fatalf("provider asked to delete %v", runs.deletes)
	}
	for _, q := range runs.queries {
		if q.Before == nil {
			t.Fatalf("a page was read without the bound: %+v", q)
		}
	}
}
