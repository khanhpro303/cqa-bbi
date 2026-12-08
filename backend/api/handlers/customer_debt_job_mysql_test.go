package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestCustomerDebtJobSnapshotMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.Job{}, &models.JobRun{}); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenantID, otherTenantID := pkg.NewUUID(), pkg.NewUUID()
	for _, id := range []string{tenantID, otherTenantID} {
		if err := database.Create(&models.Tenant{ID: id, Name: "Debt job test", Slug: "debtjob-" + id, Settings: "{}"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		database.Where("tenant_id = ?", tenantID).Delete(&models.JobRun{})
		database.Where("tenant_id = ?", tenantID).Delete(&models.Job{})
		database.Where("id IN ?", []string{tenantID, otherTenantID}).Delete(&models.Tenant{})
		db.DB = previousDB
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	ctx := context.Background()
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenantID, Name: "Công nợ", JobType: CustomerDebtJobType,
		InputChannelIDs: "[]", Outputs: "[]", OutputSchedule: "none", ScheduleType: "manual",
		RulesConfig: `{"start_date":"2025-01-01","branch":"Test"}`, IsActive: true}
	if err := createCustomerDebtJob(ctx, database, &job); err != nil {
		t.Fatal(err)
	}
	dupe := job
	dupe.ID = pkg.NewUUID()
	if err := createCustomerDebtJob(ctx, database, &dupe); !errors.Is(err, errCustomerDebtJobExists) {
		t.Fatalf("expected one debt job per tenant; got %v", err)
	}
	if cfg, err := loadCustomerDebtConfig(ctx, tenantID); err != nil || cfg.Branch != "Test" {
		t.Fatalf("tenant configuration not loaded: %+v %v", cfg, err)
	}

	getReport := func(tenant string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/customer-debt", nil)
		c.Set("tenant_id", tenant)
		c.Params = gin.Params{{Key: "jobId", Value: job.ID}}
		GetCustomerDebtReport(c)
		return rec
	}
	first, err := reserveCustomerDebtRun(ctx, database, job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reserveCustomerDebtRun(ctx, database, job); !errors.Is(err, errCustomerDebtJobRunning) {
		t.Fatalf("accepted duplicate refresh: %v", err)
	}
	report := customerdebt.Report{AsOf: "2026-12-08", Branch: "Test", Currency: "VND", Customers: []customerdebt.Customer{
		{Code: "S001", Documents: []customerdebt.Document{{DocumentNumber: "hidden-document"}}},
	}}
	if _, err := first.finish(ctx, database, report, nil); err != nil {
		t.Fatal(err)
	}
	replacement, err := reserveCustomerDebtRun(ctx, database, job)
	if err != nil {
		t.Fatal(err)
	}
	report.AsOf = "2026-12-09"
	if _, err := replacement.finish(ctx, database, report, nil); err != nil {
		t.Fatal(err)
	}
	var prior models.JobRun
	if err := database.Take(&prior, "id = ?", first.run.ID).Error; err != nil || prior.Summary != "{}" {
		t.Fatalf("prior run kept snapshot: %q, %v", prior.Summary, err)
	}

	failed, err := reserveCustomerDebtRun(ctx, database, job)
	if err != nil {
		t.Fatal(err)
	}
	upstream := errors.New("provider error with sensitive payload")
	if _, err := failed.finish(ctx, database, report, upstream); !errors.Is(err, upstream) {
		t.Fatalf("failure not surfaced: %v", err)
	}
	var response struct {
		Report     customerdebt.Report   `json:"report"`
		SnapshotAt *time.Time            `json:"snapshot_at"`
		Latest     customerDebtRunStatus `json:"latest_run"`
	}
	w := getReport(tenantID)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil {
		t.Fatalf("GET dashboard: %d %s", w.Code, w.Body)
	}
	if response.Latest.Status != "error" || response.SnapshotAt == nil || response.Report.AsOf != "2026-12-09" ||
		len(response.Report.Customers) != 1 || len(response.Report.Customers[0].Documents) != 0 {
		t.Fatalf("failed refresh replaced or leaked snapshot: %+v", response)
	}
	if w := getReport(otherTenantID); w.Code != http.StatusNotFound {
		t.Fatalf("other tenant accessed dashboard: %d %s", w.Code, w.Body)
	}
	if err := deleteCustomerDebtJob(ctx, database, job); err != nil {
		t.Fatal(err)
	}
	if w := getReport(tenantID); w.Code != http.StatusNotFound {
		t.Fatalf("deleted job still accessible: %d %s", w.Code, w.Body)
	}
	var count int64
	if err := database.Model(&models.JobRun{}).Where("job_id = ?", job.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("deleted job has %d runs remaining: %v", count, err)
	}

}
