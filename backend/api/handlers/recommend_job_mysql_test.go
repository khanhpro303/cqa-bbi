package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestEnsureRecommendJobMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.Job{}, &models.JobRun{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	tenant := pkg.NewUUID()
	now := time.Now()
	if err := database.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "recjob-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		database.Where("tenant_id = ?", tenant).Delete(&models.ActivityLog{})
		database.Where("tenant_id = ?", tenant).Delete(&models.Job{})
		database.Where("id = ?", tenant).Delete(&models.Tenant{})
		db.DB = previousDB
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	// The first call makes the page's job with the schedule off.
	job, err := ensureRecommendJob(tenant)
	if err != nil {
		t.Fatal(err)
	}
	if job.ID != recommendJobID(tenant) || job.IsActive || job.JobType != recommend.JobType || job.ScheduleCron != defaultRecommendCron {
		t.Fatalf("created job = %+v", job)
	}
	again, err := ensureRecommendJob(tenant)
	if err != nil || again.ID != job.ID {
		t.Fatalf("second call = %+v, %v", again, err)
	}
	var n int64
	database.Model(&models.Job{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 1 {
		t.Errorf("jobs = %d, want 1", n)
	}

	// A job made on the Jobs page under another id is reused when it is the
	// only one.
	other := pkg.NewUUID()
	database.Where("tenant_id = ?", tenant).Delete(&models.Job{})
	if err := database.Create(&models.Job{ID: other, TenantID: tenant, Name: "x", JobType: recommend.JobType, InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]",
		OutputSchedule: "instant", ScheduleType: "cron", ScheduleCron: "0 2 * * *", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := ensureRecommendJob(tenant); err != nil || got.ID != other {
		t.Errorf("existing job = %+v, %v", got, err)
	}

	request := func(h gin.HandlerFunc, url, body, role, perms string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, url, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "jobId", Value: other}}
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", perms)
		h(c)
		return w
	}
	w := request(SaveRecommendSchedule, "/schedule", `{"job_id":"`+other+`","enabled":true,"cron":"15 2 * * *"}`, "owner", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), other) {
		t.Fatalf("set schedule on existing job: %d %s", w.Code, w.Body)
	}
	job = models.Job{}
	if err := database.First(&job, "id = ?", other).Error; err != nil || !job.IsActive || job.ScheduleCron != "15 2 * * *" {
		t.Fatalf("updated job = %+v, %v", job, err)
	}

	previousRunner := recommendRunner
	recommendRunner = &recommend.Runner{Now: time.Now}
	t.Cleanup(func() { recommendRunner = previousRunner })
	release, err := recommend.LockTenantDeletion(context.Background(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if w := request(TriggerJob, "/trigger", "", "owner", ""); w.Code != http.StatusConflict {
		t.Fatalf("trigger under lock = %d %s", w.Code, w.Body)
	}
	if w := request(TriggerJob, "/trigger", "", "member", `{"jobs":"rw"}`); w.Code != http.StatusForbidden {
		t.Fatalf("trigger without recommendation permission = %d %s", w.Code, w.Body)
	}
	if w := request(TestRunJob, "/test-run", "", "owner", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("test-run = %d %s", w.Code, w.Body)
	}
	if err := database.Model(&models.JobRun{}).Where("job_id = ?", other).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("blocked trigger recorded %d runs, err=%v", n, err)
	}
}
