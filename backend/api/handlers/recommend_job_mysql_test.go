package handlers

import (
	"os"
	"testing"
	"time"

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
	if err := database.AutoMigrate(&models.Tenant{}, &models.Job{}); err != nil {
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
}
