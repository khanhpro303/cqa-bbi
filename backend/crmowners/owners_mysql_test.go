package crmowners

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func ownersDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MySQL integration requires CQA_TEST_MYSQL_DSN")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	cfg.DBName, cfg.ParseTime = "", true
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("cannot connect to test MySQL")
	}
	name := "cqa_owners_" + strings.ReplaceAll(pkg.NewUUID(), "-", "")[:16]
	if err := admin.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE `" + name + "`") })
	cfg.DBName = name
	database, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := database.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.ZaloCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	// Groups reference channels and tenants; these tests only need groups.
	database.Exec("SET FOREIGN_KEY_CHECKS = 0")
	return database
}

func TestOwnersHidePricesOnlyInOwnedGroupsMySQL(t *testing.T) {
	database := ownersDatabase(t)
	ctx := t.Context()
	now := time.Now().UTC()
	for _, group := range []models.CRMGroup{
		{ID: "g1", TenantID: "t1", Name: "Nhóm 1", ZaloGroupID: "zg-1", ChannelID: "oa", CreatedAt: now, UpdatedAt: now},
		{ID: "g2", TenantID: "t1", Name: "Nhóm 2", ZaloGroupID: "zg-2", ChannelID: "oa", CreatedAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&group).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, customer := range []models.ZaloCustomer{
		{ID: "ok", TenantID: "t1", Name: "Anh Chủ", Status: Approved, CreatedAt: now, UpdatedAt: now},
		{ID: "pending", TenantID: "t1", Name: "Chưa duyệt", Status: "pending_approval", CreatedAt: now, UpdatedAt: now},
		{ID: "other-tenant", TenantID: "t2", Name: "Khác", Status: Approved, CreatedAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&customer).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := Set(ctx, database, "t1", "g1", []string{"ok", "pending"}, "u"); !errors.Is(err, ErrNotVerified) {
		t.Fatalf("unverified owner accepted: %v", err)
	}
	if err := Set(ctx, database, "t1", "g1", []string{"other-tenant"}, "u"); !errors.Is(err, ErrNotVerified) {
		t.Fatalf("another tenant's customer accepted: %v", err)
	}
	many := make([]string, MaxOwnersPerGroup+1)
	for i := range many {
		many[i] = pkg.NewUUID()
	}
	if err := Set(ctx, database, "t1", "g1", many, "u"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("too many owners accepted: %v", err)
	}
	if ChatHidesPrices(ctx, database, "t1", "oa", "zg-1") {
		t.Fatal("a rejected save must not add owners")
	}
	if err := Set(ctx, database, "t1", "g1", []string{"ok", " ok "}, "u"); err != nil {
		t.Fatal(err)
	}
	switch {
	case !ChatHidesPrices(ctx, database, "t1", "oa", "zg-1"):
		t.Fatal("owned group must hide prices")
	case !ChatHidesPrices(ctx, database, "t1", "", "zg-1"):
		t.Fatal("owned group must hide prices for a legacy token without channel")
	case ChatHidesPrices(ctx, database, "t1", "other-channel", "zg-1"):
		t.Fatal("the same Zalo group ID on another channel is another group")
	case ChatHidesPrices(ctx, database, "t1", "oa", "zg-2"), ChatHidesPrices(ctx, database, "t1", "oa", ""):
		t.Fatal("groups without owners and 1:1 chats keep prices")
	}
	counts, err := Counts(ctx, database, "t1", []string{"g1", "g2"})
	if err != nil || counts["g1"] != 1 || counts["g2"] != 0 {
		t.Fatalf("counts = %v, %v", counts, err)
	}

	// An owner whose verification is withdrawn stops counting at once.
	if err := database.Model(&models.ZaloCustomer{}).Where("id = ?", "ok").Update("status", "rejected").Error; err != nil {
		t.Fatal(err)
	}
	if ChatHidesPrices(ctx, database, "t1", "oa", "zg-1") {
		t.Fatal("a rejected customer is no longer an owner")
	}
	database.Model(&models.ZaloCustomer{}).Where("id = ?", "ok").Update("status", Approved)
	if err := Set(ctx, database, "t1", "g1", []string{}, "u"); err != nil || ChatHidesPrices(ctx, database, "t1", "oa", "zg-1") {
		t.Fatalf("clearing owners must show prices again: %v", err)
	}
}
