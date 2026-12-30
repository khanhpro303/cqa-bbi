package handlers

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// "Nhớ giúp anh chị Thuần không thích bị đòi nợ lúc 9h": the AI passes the
// name, remember saves the memory and returns the customers it may be about,
// the staff member's own first; the AI then attaches the code it picked.
func TestRememberLooksUpTheCustomerMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.AutoMigrate(&models.Tenant{}, &models.User{}, &models.UserTenant{}, &models.Channel{}, &models.ZaloWhitelist{},
		&models.AgentMemory{}, &models.CachedCustomer{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupEmployee{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })

	ctx := context.Background()
	now := time.Now()
	tenant, user, staff, channel := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	mine, other := pkg.NewUUID(), pkg.NewUUID()
	rows := []any{
		&models.Tenant{ID: tenant, Name: "Memory lookup", Slug: "ml-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&models.User{ID: user, Email: user + "@example.com", PasswordHash: "x", Name: "Nam", CreatedAt: now, UpdatedAt: now},
		&models.UserTenant{UserID: user, TenantID: tenant, Role: "member"},
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: staff, TenantID: tenant, ChannelID: channel, UserID: user, ZaloUserID: "z-" + staff[:8], Name: "Nam", Status: "active", CreatedAt: now, UpdatedAt: now},
		&models.CRMGroup{ID: mine, TenantID: tenant, ChannelID: channel, Name: "Shop Chị Thuần", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now},
		&models.CRMGroup{ID: other, TenantID: tenant, ChannelID: channel, Name: "Thuần Phát Q7", CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: other, CustomerCode: "S310", IsPrimary: true, CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupEmployee{GroupID: mine, ZaloWhitelistID: staff},
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S084", HO_VA_TEN: "Nguyễn Thị Thuần"},
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S310", HO_VA_TEN: "Trần Văn Thuần"},
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "S900", HO_VA_TEN: "Phạm Thuần Hoa"},
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AgentMemory{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CachedCustomer{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CRMGroupCustomerCode{})
		db.DB.Where("group_id IN ?", []string{mine, other}).Delete(&models.CRMGroupEmployee{})
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("id = ?", channel).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.UserTenant{})
		db.DB.Where("id = ?", user).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	turn := engine.GroupPermissionContext{TenantID: tenant, AgentType: "private", StaffID: staff, StaffUserID: user,
		AgentKey: "noi-bo", AgentTools: agents.MemoryTools}
	type reply struct {
		Saved      bool                `json:"saved"`
		Memory     struct{ ID string } `json:"memory"`
		Candidates []memoryCustomer    `json:"customer_candidates"`
		Next       string              `json:"next"`
		Replaced   []string            `json:"replaced"`
	}
	call := func(p engine.GroupPermissionContext, args map[string]any) reply {
		t.Helper()
		raw := map[string]json.RawMessage{}
		for k, v := range args {
			raw[k], _ = json.Marshal(v)
		}
		out := handleAgentMemoryTool(ctx, tenant, &p, agents.ToolRemember, raw)
		data, _ := json.Marshal(out["content"])
		var parts []struct{ Text string }
		_ = json.Unmarshal(data, &parts)
		if out["isError"] == true || len(parts) != 1 {
			t.Fatalf("remember failed: %+v", out)
		}
		var r reply
		if err := json.Unmarshal([]byte(parts[0].Text), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	codes := func(list []memoryCustomer) string {
		var out []string
		for _, m := range list {
			out = append(out, m.Code)
		}
		return strings.Join(out, ",")
	}

	first := call(turn, map[string]any{"content": "Chị Thuần không thích bị đòi nợ lúc 09:00", "customer_hints": []string{"Thuần"}, "guards_actions": true})
	if !first.Saved || codes(first.Candidates) != "S084,S310,S900" || !first.Candidates[0].Yours ||
		first.Candidates[0].Name != "Nguyễn Thị Thuần" || !strings.Contains(first.Next, `replaces=["`+first.Memory.ID+`"]`) {
		t.Fatalf("first = %+v", first)
	}
	// The AI picked S084: the memory is saved again with the code.
	second := call(turn, map[string]any{"content": "Chị Thuần không thích bị đòi nợ lúc 09:00", "customer_codes": []string{"S084"},
		"replaces": []string{first.Memory.ID}, "guards_actions": true})
	if !second.Saved || len(second.Replaced) != 1 || second.Candidates != nil || second.Next != "" {
		t.Fatalf("second = %+v", second)
	}
	var kept models.AgentMemory
	if err := db.DB.Where("tenant_id = ? AND status = ?", tenant, models.AgentMemoryActive).Take(&kept).Error; err != nil ||
		strings.Join(kept.CustomerCodes, ",") != "S084" {
		t.Fatalf("kept = %+v, %v", kept, err)
	}

	// A turn that may not read every customer only searches the staff
	// member's own groups.
	limited := turn
	limited.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: true, ScopeType: "all"}}}}
	if got := call(limited, map[string]any{"content": "Anh Thuần thích nhận báo giá qua email", "customer_hints": []string{"Thuần"}}); codes(got.Candidates) != "S084" {
		t.Fatalf("limited = %+v", got)
	}
	// Nobody matches: the memory is kept, and the AI is told to ask.
	if got := call(turn, map[string]any{"content": "Cô Mai muốn gọi trước 8h", "customer_hints": []string{"Mai"}}); !got.Saved ||
		len(got.Candidates) != 0 || !strings.Contains(got.Next, "hỏi người dùng") {
		t.Fatalf("no match = %+v", got)
	}
}
