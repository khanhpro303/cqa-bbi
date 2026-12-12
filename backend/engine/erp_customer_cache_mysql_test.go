package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMySQLCustomerCacheRollsBackAfterSecondBatchFails(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MySQL integration requires CQA_TEST_MYSQL_DSN")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test MySQL DSN")
	}
	cfg.DBName, cfg.ParseTime = "", true
	openDB := func() *gorm.DB {
		t.Helper()
		conn, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{})
		if err != nil {
			t.Fatal("cannot connect to test MySQL")
		}
		sqlDB, err := conn.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sqlDB.Close() })
		return conn
	}
	admin := openDB()
	schema := "cqa_test_customer_cache_" + strings.ReplaceAll(pkg.NewUUID(), "-", "")
	if err := admin.Exec("CREATE DATABASE `" + schema + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec("DROP DATABASE `" + schema + "`").Error })
	cfg.DBName = schema
	database := openDB()
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })
	if err := database.AutoMigrate(&models.Tenant{}, &models.Job{}, &models.JobRun{}, &models.ActivityLog{},
		&models.AppSetting{}, &models.ERPCustomerCodeExclusion{}, &models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	if err := database.Exec("ALTER TABLE cached_customers ADD CONSTRAINT reject_customer_code CHECK (ma <> 'REJECT')").Error; err != nil {
		t.Fatal(err)
	}

	customers := make([]map[string]string, 0, 101)
	for i := range 100 {
		customers = append(customers, map[string]string{"MA": fmt.Sprintf("NEW-%03d", i)})
	}
	customers = append(customers, map[string]string{"MA": "REJECT"})
	erp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/session/authenticate":
			_, _ = fmt.Fprint(w, `{"result":{"uid":1,"session_id":"test-session"}}`)
		case "/rest_api/private/khach_hang/search":
			_ = json.NewEncoder(w).Encode(customers)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(erp.Close)

	tenant := models.Tenant{ID: "tenant-a", Name: "Fixture", Slug: "fixture", Settings: "{}"}
	job := models.Job{ID: "job-a", TenantID: tenant.ID, Name: "Customer cache", JobType: "erp_customer_cache",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", LastRunStatus: "success"}
	old := models.CachedCustomer{ID: "previous-row", TenantID: tenant.ID, MA: "OLD", HO_VA_TEN: "Previous customer"}
	other := models.CachedCustomer{ID: "other-row", TenantID: "tenant-b", MA: "OTHER"}
	settings := []models.AppSetting{
		{ID: "erp-url", TenantID: tenant.ID, SettingKey: "erp_api_url", ValuePlain: erp.URL},
		{ID: "erp-user", TenantID: tenant.ID, SettingKey: "erp_api_username", ValuePlain: "test-user"},
		{ID: "erp-password", TenantID: tenant.ID, SettingKey: "erp_api_password", ValuePlain: "test-password"},
	}
	for _, row := range []any{&tenant, &job, &old, &other, &settings} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	run, err := NewAnalyzer(&config.Config{}).RunJob(t.Context(), job)
	if err == nil || !strings.Contains(err.Error(), "reject_customer_code") || run == nil || run.Status != "error" {
		t.Fatalf("expected failed run from rejected insert, got run=%+v err=%v", run, err)
	}
	var savedRun models.JobRun
	if err := database.First(&savedRun, "id = ?", run.ID).Error; err != nil {
		t.Fatal(err)
	}
	if savedRun.Status != "error" || savedRun.FinishedAt == nil || savedRun.ErrorMessage != run.ErrorMessage {
		t.Fatalf("failed run was not recorded: %+v", savedRun)
	}
	if err := database.First(&job, "id = ?", job.ID).Error; err != nil || job.LastRunStatus != "error" || job.LastRunAt == nil {
		t.Fatalf("job did not record the failed attempt: %+v, %v", job, err)
	}

	var saved []models.CachedCustomer
	if err := database.Order("tenant_id, id").Find(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || saved[0].ID != old.ID || saved[0].MA != old.MA || saved[0].HO_VA_TEN != old.HO_VA_TEN || saved[1].ID != other.ID {
		t.Fatalf("rollback did not preserve the previous cache: %+v", saved)
	}
}
