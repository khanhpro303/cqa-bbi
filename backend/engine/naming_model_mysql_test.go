package engine

import (
	"os"
	"strings"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Naming keeps the model it had through the group classifier's setting, and
// what is changed later stays.
func TestMigrateNamingModelMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	// A schema of its own: the migration reads every tenant.
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	quiet := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}
	admin, err := gorm.Open(mysql.Open(dsn), quiet)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "cqa_naming_test_" + strings.ReplaceAll(pkg.NewUUID(), "-", "")
	if err := admin.Exec("CREATE DATABASE `" + cfg.DBName + "` CHARACTER SET utf8mb4").Error; err != nil {
		t.Fatal(err)
	}
	closed := func(database *gorm.DB) {
		if pool, err := database.DB(); err == nil {
			_ = pool.Close()
		}
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP DATABASE `" + cfg.DBName + "`").Error; err != nil {
			t.Errorf("drop the test schema: %v", err)
		}
		closed(admin)
	})
	conn, err := gorm.Open(mysql.Open(cfg.FormatDSN()), quiet)
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = conn
	t.Cleanup(func() {
		db.DB = previous
		closed(conn)
	})
	if err := conn.AutoMigrate(&models.AppSetting{}, &models.DataMigration{}); err != nil {
		t.Fatal(err)
	}
	chose, plain, already := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	const classifier, naming = AITaskModelSettingPrefix + PromptGroupClassifier, AITaskModelSettingPrefix + AITaskNaming
	const light = `{"provider":"openrouter","model":"google/gemini-2.5-flash","fallbacks":[{"provider":"9router","model":"cx/gpt-6-luna"}]}`
	const own = `{"provider":"openai","model":"gpt-5-mini","fallbacks":[]}`
	for _, row := range []models.AppSetting{
		{TenantID: chose, SettingKey: classifier, ValuePlain: light},
		{TenantID: plain, SettingKey: "ai_model", ValuePlain: "gpt-5"},
		{TenantID: already, SettingKey: classifier, ValuePlain: light},
		{TenantID: already, SettingKey: naming, ValuePlain: own},
	} {
		row.ID = pkg.NewUUID()
		if err := conn.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	saved := func(tenant, key string) string {
		var rows []models.AppSetting
		if err := conn.Where("tenant_id = ? AND setting_key = ?", tenant, key).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			return ""
		}
		return rows[0].ValuePlain
	}

	if err := MigrateNamingModel(t.Context()); err != nil {
		t.Fatal(err)
	}
	if saved(chose, naming) != light || saved(chose, classifier) != light || saved(plain, naming) != "" || saved(already, naming) != own {
		t.Fatalf("naming = %q, %q, %q", saved(chose, naming), saved(plain, naming), saved(already, naming))
	}
	// Back to the default model: the next start does not bring it back.
	if err := conn.Where("tenant_id = ? AND setting_key = ?", chose, naming).Delete(&models.AppSetting{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := MigrateNamingModel(t.Context()); err != nil || saved(chose, naming) != "" {
		t.Fatalf("the second start: %q, %v", saved(chose, naming), err)
	}
}
