package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCustomerDebtJobNeedsCRMRead(t *testing.T) {
	for _, tc := range []struct {
		permissions string
		want        int
	}{
		{permissions: `{"jobs":"w"}`, want: http.StatusForbidden},
		{permissions: `{"jobs":"w","crm":"r"}`, want: http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/jobs", strings.NewReader(
			`{"name":"Công nợ khách hàng","job_type":"customer_debt_report","schedule_type":"manual","output_schedule":"none","rules_config":{"start_date":"bad"}}`))
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = req
		c.Set("tenant_role", "member")
		c.Set("tenant_permissions", tc.permissions)

		CreateJob(c)

		if rec.Code != tc.want {
			t.Errorf("permissions %s: got %d (%s), want %d", tc.permissions, rec.Code, rec.Body, tc.want)
		}
	}
}

func TestCustomerDebtJobScheduleAndSettingsRemainBound(t *testing.T) {
	job := models.Job{ScheduleType: "cron", ScheduleCron: "0 8 * * 1-5"}
	patch, err := customerDebtJobUpdates(job, map[string]any{
		"schedule_type": "manual", "schedule_cron": "0 9 * * *", "type": "qc_analysis", "outputs": []any{"email"},
		"rules_config": map[string]any{"start_date": "2024-01-01", "branch": "Chi nhánh", "reminder_template": "{{customer_name}}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(patch) != 3 || patch["schedule_type"] != "manual" || patch["schedule_cron"] != "" {
		t.Fatalf("unexpected debt job changes: %#v", patch)
	}
	var cfg customerdebt.Config
	if err := json.Unmarshal([]byte(patch["rules_config"].(string)), &cfg); err != nil || cfg.StartDate != "2024-01-01" || cfg.ReminderTemplate != "{{customer_name}}" {
		t.Fatalf("invalid persisted config: %+v, %v", cfg, err)
	}
	for _, invalid := range []map[string]any{
		{"schedule_type": "after_sync"},
		{"schedule_cron": "@daily"},
		{"schedule_cron": "* * * * * *"},
		{"rules_config": map[string]any{"start_date": "2025-17-01"}},
	} {
		if _, err := customerDebtJobUpdates(job, invalid); err == nil {
			t.Errorf("accepted invalid debt job changes %#v", invalid)
		}
	}
}
