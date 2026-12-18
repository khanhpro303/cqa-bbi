package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestChatbotScheduleRole(t *testing.T) {
	for _, tc := range []struct {
		role, raw    string
		saving, want bool
	}{
		{"member", `["global"]`, true, true},
		{"member", `["global_zalo"]`, true, false},
		{"member", `["personal:one"]`, false, false},
		{"owner", `["personal:one"]`, true, true},
		{"admin", `["global_zalo"]`, true, true},
		{"admin", "[]", true, false},
		{"admin", "[]", false, true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("tenant_role", tc.role)
		if allowChatbotSchedule(c, tc.raw, tc.saving) != tc.want {
			t.Errorf("wrong access for %+v", tc)
		}
	}
	ch := models.Channel{IsActive: true, Metadata: `{"chatbot_mode":"internbot"}`}
	if changed, err := togglePersonalChatbot(t.Context(), ch, true); err != nil || changed {
		t.Fatalf("touched internbot: %v %v", changed, err)
	}
}

func TestChatbotScheduleDeleteAndCancelMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Job{}, &models.JobRun{}, &models.JobResult{},
		&models.AIUsageLog{}, &models.NotificationLog{}, &models.JobEventDelivery{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "chatbot-schedule-test"
	createFacebookOAuthTenant(t, database, tenant)

	for _, tc := range []struct {
		name, role, scope string
		status            int
	}{
		{"member personal", "member", `["personal:one"]`, http.StatusForbidden},
		{"member all Zalo", "member", `["global_zalo"]`, http.StatusForbidden},
		{"owner personal", "owner", `["personal:one"]`, http.StatusOK},
		{"admin all Zalo", "admin", `["global_zalo"]`, http.StatusOK},
		{"admin malformed legacy scope", "admin", `{}`, http.StatusOK},
		{"member legacy OA", "member", `["global"]`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := models.Job{ID: pkg.NewUUID(), TenantID: tenant, Name: tc.name, JobType: "chatbot_toggle",
				InputChannelIDs: tc.scope, Outputs: "[]", RulesConfig: "{}", ScheduleType: "manual"}
			if err := database.Create(&job).Error; err != nil {
				t.Fatal(err)
			}
			run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: tenant, Status: "running", Summary: "{}", StartedAt: time.Now()}
			if err := database.Create(&run).Error; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			jobCancelFuncs.Store(job.ID, cancel)
			t.Cleanup(func() { jobCancelFuncs.Delete(job.ID) })

			call := func(method string, handler gin.HandlerFunc) {
				t.Helper()
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(method, "/jobs/"+job.ID, nil)
				c.Params = gin.Params{{Key: "jobId", Value: job.ID}}
				c.Set("tenant_id", tenant)
				c.Set("tenant_role", tc.role)
				handler(c)
				if w.Code != tc.status {
					t.Errorf("%s: got %d, want %d: %s", method, w.Code, tc.status, w.Body)
				}
			}
			call(http.MethodPost, CancelJob)
			wantStatus, wantJobs := "running", int64(1)
			if tc.status == http.StatusOK {
				wantStatus, wantJobs = "cancelled", 0
			}
			if err := database.Take(&run, "id = ?", run.ID).Error; err != nil || run.Status != wantStatus {
				t.Errorf("run status = %q, want %q: %v", run.Status, wantStatus, err)
			}
			if cancelled := ctx.Err() != nil; cancelled != (wantStatus == "cancelled") {
				t.Errorf("run context cancelled = %t with status %q", cancelled, wantStatus)
			}

			call(http.MethodDelete, DeleteJob)
			if got := countRows(t, database.Model(&models.Job{}).Where("id = ?", job.ID)); got != wantJobs {
				t.Errorf("remaining jobs = %d, want %d", got, wantJobs)
			}
		})
	}
}
