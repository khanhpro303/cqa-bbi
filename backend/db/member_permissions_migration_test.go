package db

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Members keep the access they had: settings → CRM read/orders/knowledge/
// ai_agents/logs, messages → cases, jobs+messages read → reports. It runs
// once, so a group an admin later empties is not refilled on restart.
func TestMigrateMemberPermissionGroupsRunsOnce(t *testing.T) {
	database := promptMigrationTestDatabase(t)
	if err := database.AutoMigrate(&models.UserTenant{}, &models.DataMigration{}); err != nil {
		t.Fatal(err)
	}
	previousDB := DB
	DB = database
	t.Cleanup(func() { DB = previousDB })

	member := models.UserTenant{UserID: pkg.NewUUID(), TenantID: pkg.NewUUID(), Role: "member", Permissions: `{"channels":"r","messages":"r","jobs":"r","settings":"rw"}`}
	emptyMember := models.UserTenant{UserID: pkg.NewUUID(), TenantID: member.TenantID, Role: "member", Permissions: "null"}
	if err := database.Create(&emptyMember).Error; err != nil {
		t.Fatal(err)
	}
	admin := models.UserTenant{UserID: pkg.NewUUID(), TenantID: member.TenantID, Role: "admin"}
	if err := database.Create(&member).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateMemberPermissionGroups(); err != nil {
		t.Fatal(err)
	}
	var unchanged models.UserTenant
	if err := database.Where("user_id = ?", emptyMember.UserID).First(&unchanged).Error; err != nil {
		t.Fatal(err)
	}
	if unchanged.Permissions != "null" {
		t.Fatalf("migration changed empty member permissions: %s", unchanged.Permissions)
	}
	var got models.UserTenant
	database.Where("user_id = ?", member.UserID).First(&got)
	var perms map[string]string
	if err := json.Unmarshal([]byte(got.Permissions), &perms); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"crm": "r", "knowledge": "rw", "logs": "rw", "cases": "r", "reports": "r", "settings": "rw"} {
		if perms[key] != want {
			t.Errorf("%s = %q, want %q", key, perms[key], want)
		}
	}

	if err := database.Model(&models.UserTenant{}).Where("user_id = ?", member.UserID).
		Update("permissions", `{"messages":"r"}`).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateMemberPermissionGroups(); err != nil {
		t.Fatal(err)
	}
	database.Where("user_id = ?", member.UserID).First(&got)
	if got.Permissions != `{"messages":"r"}` {
		t.Fatalf("second run changed permissions: %s", got.Permissions)
	}
}
