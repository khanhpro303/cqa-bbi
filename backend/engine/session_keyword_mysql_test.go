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

func TestWithOpeningKeyword(t *testing.T) {
	for metadata, want := range map[string]string{
		``:                       `{"session_keyword":"chào bull"}`,
		`{}`:                     `{"session_keyword":"chào bull"}`,
		`{"session_keyword":""}`: `{"session_keyword":"chào bull"}`,
		// Nobody can type these, so they name no keyword either.
		`{"session_keyword":" "}`:                           `{"session_keyword":"chào bull"}`,
		`{"session_keyword":" ;"}`:                          `{"session_keyword":"chào bull"}`,
		`{"session_keyword":null,"n":12345678901234567890}`: `{"n":12345678901234567890,"session_keyword":"chào bull"}`,
		// What someone set stays, and so does what cannot be read.
		`{"session_keyword":"hello"}`: `{"session_keyword":"hello"}`,
		`{"session_keyword":5}`:       `{"session_keyword":5}`,
		`null`:                        `null`,
		`[]`:                          `[]`,
		`not json`:                    `not json`,
	} {
		got, filled := WithOpeningKeyword(metadata, " chào bull ")
		if got != want || filled != (metadata != want) {
			t.Errorf("%s: %s (%v), want %s", metadata, got, filled, want)
		}
	}
	if got, filled := WithOpeningKeyword("{}", " "); filled || got != "{}" {
		t.Errorf("no default to write: %s", got)
	}
}

// Every OA without a keyword gets the running default once; what is changed
// later stays, and no other kind of channel is touched.
func TestFillZaloOAOpeningKeywordsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	// A schema of its own: the migration reads every tenant.
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	quiet := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableForeignKeyConstraintWhenMigrating: true}
	admin, err := gorm.Open(mysql.Open(dsn), quiet)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "cqa_keyword_test_" + strings.ReplaceAll(pkg.NewUUID(), "-", "")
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
	t.Cleanup(func() { db.DB = previous; closed(conn) })
	if err := conn.AutoMigrate(&models.Channel{}, &models.DataMigration{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	create := func(kind, metadata string) string {
		t.Helper()
		channel := models.Channel{ID: pkg.NewUUID(), TenantID: pkg.NewUUID(), ChannelType: kind, Name: kind, ExternalID: pkg.NewUUID()[:12], Metadata: metadata, CredentialsEncrypted: []byte("x")}
		if err := conn.Create(&channel).Error; err != nil {
			t.Fatal(err)
		}
		return channel.ID
	}
	empty, set := create("zalo_oa", `{"group_assistant_mode":true}`), create("zalo_oa", `{"session_keyword":"hello"}`)
	personal := create("personal_zalo_import", `{}`)
	metadata := func(id string) string {
		t.Helper()
		var channel models.Channel
		if err := conn.Take(&channel, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return channel.Metadata
	}
	if err := FillZaloOAOpeningKeywords(t.Context(), "alo bull"); err != nil {
		t.Fatal(err)
	}
	if got := metadata(empty); !strings.Contains(got, `"alo bull"`) || !strings.Contains(got, "group_assistant_mode") {
		t.Errorf("the empty OA: %s", got)
	}
	if got := metadata(set); !strings.Contains(got, `"hello"`) {
		t.Errorf("the OA with a keyword: %s", got)
	}
	if got := metadata(personal); strings.Contains(got, "session_keyword") {
		t.Errorf("the personal Zalo: %s", got)
	}
	// Cleared on purpose afterwards: the next start leaves it.
	if err := conn.Model(&models.Channel{}).Where("id = ?", empty).UpdateColumn("metadata", `{"session_keyword":""}`).Error; err != nil {
		t.Fatal(err)
	}
	if err := FillZaloOAOpeningKeywords(t.Context(), "alo bull"); err != nil || strings.Contains(metadata(empty), "alo") {
		t.Fatalf("ran twice: %s, %v", metadata(empty), err)
	}
	// Cleared while the switch kept the default in force: it is written once
	// more, except where the switch let everyone in without a keyword.
	meant, kept := create("zalo_oa", `{}`), create("zalo_oa", `{}`)
	for id, mode := range map[string]string{meant: "all", kept: "staff"} {
		var channel models.Channel
		if err := conn.Take(&channel, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if err := conn.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: channel.TenantID, SettingKey: openingKeywordSwitch, ValuePlain: mode}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Delete(&models.DataMigration{}, "`key` = ?", openingKeywordMigrationKey).Error; err != nil {
		t.Fatal(err)
	}
	if err := FillZaloOAOpeningKeywords(t.Context(), "alo bull"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{empty: true, kept: true, meant: false, set: false, personal: false} {
		if got := strings.Contains(metadata(id), `"alo bull"`); got != want {
			t.Errorf("with the switch gone: %s", metadata(id))
		}
	}
}
