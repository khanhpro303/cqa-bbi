package browseragent

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"gorm.io/gorm"
)

func TestMoveGrantMySQL(t *testing.T) {
	tests := []struct {
		name string
		// Saves of somebody else that land between reading and saving.
		conflicts   int
		wantErr     error
		wantRuntime string
	}{
		{name: "nobody else saves", wantRuntime: agents.RuntimeNative},
		{name: "another settings screen saves in between", conflicts: 1, wantRuntime: agents.RuntimeNative},
		{name: "gives up while others keep saving", conflicts: 3, wantErr: ErrVersion, wantRuntime: agents.RuntimeLangflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := mysqlFixture(t)
			ctx, tenant := t.Context(), uuid.NewString()
			policies := Policies{DB: s.DB}
			if _, err := policies.Save(ctx, tenant, Policy{Grants: map[string]Grant{
				"bot":   {Enabled: true, Runtime: agents.RuntimeLangflow, FlowID: "flow-1", Entries: []string{"https://a.test"}, Tools: []string{"browser_click"}},
				"other": {Enabled: true, Runtime: agents.RuntimeLangflow, FlowID: "flow-2"},
			}}); err != nil {
				t.Fatal(err)
			}

			left, saving := tt.conflicts, false
			if err := s.DB.Callback().Query().After("gorm:query").Register("test:save_in_between", func(tx *gorm.DB) {
				_, inTransaction := tx.Statement.ConnPool.(gorm.TxCommitter)
				if inTransaction || saving || left == 0 || tx.Statement.Table != "app_settings" {
					return
				}
				saving = true
				defer func() { saving = false }()
				left--
				policy, err := policies.Load(ctx, tenant)
				if err != nil {
					t.Error(err)
					return
				}
				policy.MaxTokens++
				if _, err := policies.Save(ctx, tenant, policy); err != nil {
					t.Error(err)
				}
			}); err != nil {
				t.Fatal(err)
			}

			if err := policies.MoveGrant(ctx, tenant, "bot", agents.RuntimeNative); !errors.Is(err, tt.wantErr) {
				t.Fatalf("MoveGrant() = %v, want %v", err, tt.wantErr)
			}
			got, err := policies.Load(ctx, tenant)
			if err != nil {
				t.Fatal(err)
			}
			if left != 0 || got.MaxTokens != tt.conflicts {
				t.Errorf("other saves: %d still to come, %d kept, want 0 and %d", left, got.MaxTokens, tt.conflicts)
			}
			bot := got.Grants["bot"]
			if bot.Runtime != tt.wantRuntime || !bot.Enabled || bot.FlowID != "flow-1" || len(bot.Entries) != 1 || len(bot.Tools) != 1 {
				t.Errorf("moved grant = %+v, want the same one on %s", bot, tt.wantRuntime)
			}
			if got.Grants["other"].Runtime != agents.RuntimeLangflow {
				t.Error("another agent's grant moved too")
			}
		})
	}
}

func TestMoveGrantWithoutOneSavesNothingMySQL(t *testing.T) {
	s := mysqlFixture(t)
	policies, tenant := Policies{DB: s.DB}, uuid.NewString()
	if err := policies.MoveGrant(t.Context(), tenant, "bot", agents.RuntimeNative); err != nil {
		t.Fatal(err)
	}
	got, err := policies.Load(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "" {
		t.Error("moving no grant must not store a configuration")
	}
}
