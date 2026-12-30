package db

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The Service Quality backfill runs even after the original permission
// migration has finished and preserves explicit grants across restarts.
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
	if err := migrateMemberPermissionGroups(memberPermissionGroupsMigrationKey, models.ExpandLegacyMemberPermissions); err != nil {
		t.Fatal(err)
	}
	editMember := models.UserTenant{UserID: pkg.NewUUID(), TenantID: member.TenantID, Role: "member", Permissions: `{"cases":"","messages":"rw"}`}
	disabledMember := models.UserTenant{UserID: pkg.NewUUID(), TenantID: member.TenantID, Role: "member", Permissions: `{"messages":"rw","service_quality":""}`}
	if err := database.Create(&[]models.UserTenant{editMember, disabledMember}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateMemberPermissionGroups(serviceQualityPermissionMigrationKey, models.ExpandServiceQualityPermission); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		member models.UserTenant
		want   string
	}{
		{editMember, `{"cases":"","messages":"rw","service_quality":"rw"}`},
		{disabledMember, disabledMember.Permissions},
		{emptyMember, emptyMember.Permissions},
		{admin, admin.Permissions},
	} {
		var got models.UserTenant
		if err := database.Where("user_id = ?", tc.member.UserID).First(&got).Error; err != nil {
			t.Fatal(err)
		}
		if got.Permissions != tc.want {
			t.Errorf("permissions %s migrated to %s, want %s", tc.member.Permissions, got.Permissions, tc.want)
		}
	}
	var got models.UserTenant
	if err := database.Where("user_id = ?", member.UserID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	var perms map[string]string
	if err := json.Unmarshal([]byte(got.Permissions), &perms); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"crm": "r", "knowledge": "rw", "logs": "rw", "cases": "r", "reports": "r", "settings": "rw", "service_quality": "r"} {
		if perms[key] != want {
			t.Errorf("%s = %q, want %q", key, perms[key], want)
		}
	}

	const changedPermissions = `{"messages":"r","service_quality":""}`
	if err := database.Model(&models.UserTenant{}).Where("user_id = ?", member.UserID).
		Update("permissions", changedPermissions).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateMemberPermissionGroups(memberPermissionGroupsMigrationKey, models.ExpandLegacyMemberPermissions); err != nil {
		t.Fatal(err)
	}
	if err := migrateMemberPermissionGroups(serviceQualityPermissionMigrationKey, models.ExpandServiceQualityPermission); err != nil {
		t.Fatal(err)
	}
	if err := database.Where("user_id = ?", member.UserID).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Permissions != changedPermissions {
		t.Fatalf("second run changed permissions: %s", got.Permissions)
	}

	// Whoever answers customers goes on writing as the company's Zalo, until the
	// Owner says otherwise; starting again does not give it back. An admin's is
	// kept for the day they are a member again.
	if err := database.Model(&models.UserTenant{}).Where("user_id = ?", member.UserID).Update("role", "admin").Error; err != nil {
		t.Fatal(err)
	}
	const answers = `{"messages":"rw","service_quality":""}`
	set := func(permissions string) {
		t.Helper()
		if err := database.Model(&models.UserTenant{}).Where("user_id = ?", member.UserID).Update("permissions", permissions).Error; err != nil {
			t.Fatal(err)
		}
		if err := migrateMemberPermissionGroups(companyZaloPermissionMigrationKey, models.ExpandCompanyZaloPermission, "owner", "admin"); err != nil {
			t.Fatal(err)
		}
		if err := database.Where("user_id = ?", member.UserID).First(&got).Error; err != nil {
			t.Fatal(err)
		}
	}
	if set(answers); got.Permissions != `{"company_zalo":"rw","messages":"rw","service_quality":""}` {
		t.Errorf("may write as the company = %s", got.Permissions)
	}
	if set(answers); got.Permissions != answers {
		t.Errorf("second run changed permissions: %s", got.Permissions)
	}

	// Whoever worked with shipments through Orders goes on doing so, once.
	const orders = `{"orders":"rw"}`
	split := func() {
		t.Helper()
		if err := database.Model(&models.UserTenant{}).Where("user_id = ?", member.UserID).Update("permissions", orders).Error; err != nil {
			t.Fatal(err)
		}
		if err := migrateMemberPermissionGroups(dropshipPermissionMigrationKey, models.ExpandDropshipPermission, "owner", "admin"); err != nil {
			t.Fatal(err)
		}
		if err := database.Where("user_id = ?", member.UserID).First(&got).Error; err != nil {
			t.Fatal(err)
		}
	}
	if split(); got.Permissions != `{"dropship":"rw","orders":"rw"}` {
		t.Errorf("shipments after the split = %s", got.Permissions)
	}
	if split(); got.Permissions != orders {
		t.Errorf("second run gave shipments back: %s", got.Permissions)
	}
}
