package handlers

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestAgentTaskExecUsesPrivateERPGrant(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	savedDB := db.DB
	savedRuntime, _ := agents.RuntimeFor(agents.RuntimeNative)
	db.DB = database
	t.Cleanup(func() {
		db.DB = savedDB
		agents.RegisterRuntime(agents.RuntimeNative, savedRuntime)
		_ = pool.Close()
	})

	readFailure := errors.New("permission lookup failed")
	failRead := false
	if err := database.Callback().Query().After("gorm:query").Register("fixture:task-erp-grant", func(query *gorm.DB) {
		rows, ok := query.Statement.Dest.(*[]models.ERPEndpoint)
		args := query.Statement.Vars
		if !ok || len(args) != 2 || args[0] != "task-tenant" || args[1] != "private_bot" {
			t.Fatalf("expected tenant's private ERP grant query, got %s %v", query.Statement.SQL.String(), args)
		}
		if failRead {
			query.AddError(readFailure)
			return
		}
		*rows = []models.ERPEndpoint{
			{Resource: "inventory", IsEnabled: true, ScopeType: "all", ProductGroups: "Mũ", Brands: "BBI"},
			{Resource: "products", IsEnabled: false},
		}
	}); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey}
	runs := 0
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(_ context.Context, in agents.RunInput) (agents.RunResult, error) {
		runs++
		permission, err := engine.VerifyPermissionToken(in.PermissionToken, cfg.EncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		if permission.TenantID != "task-tenant" || permission.AgentType != agents.TierPrivate ||
			permission.AgentTaskID != "task-id" || permission.TurnID != "agent-task:task-id:2" ||
			permission.AgentKey != "staff" || permission.PersonalZalo || permission.ChannelID != "" || permission.ZaloUserID != "" ||
			!permission.ToolAllowed("inventory_by_sku") || !permission.ToolAllowed(agents.ToolFinishTask) {
			t.Fatalf("incorrect signed task grant: %+v", permission)
		}
		if allowed, _, groups := permission.IsResourceAllowed("inventory"); !allowed || !slices.Equal(groups, []string{"mũ"}) {
			t.Errorf("inventory permission = %t, groups = %v", allowed, groups)
		}
		if brands, all := permission.ResolveBrandFilter("inventory"); all || !slices.Equal(brands, []string{"bbi"}) {
			t.Errorf("inventory brands = %v, all = %t", brands, all)
		}
		if allowed, _, _ := permission.IsResourceAllowed("products"); allowed {
			t.Error("disabled products resource was allowed")
		}
		return agents.RunResult{}, nil
	}))

	exec := AgentTaskExec(cfg)
	turn := agenttask.Turn{
		Task:  models.AgentTask{ID: "task-id", TenantID: "task-tenant", Runs: 2},
		Agent: agents.Agent{Key: "staff", Tools: []string{"inventory_by_sku", agents.ToolFinishTask}},
	}
	if _, err := exec(t.Context(), turn); err != nil {
		t.Fatal(err)
	}
	failRead = true
	if _, err := exec(t.Context(), turn); !errors.Is(err, readFailure) || runs != 1 {
		t.Fatalf("the runtime must stay disabled when ERP policy cannot load, runs = %d, error = %v", runs, err)
	}
}
