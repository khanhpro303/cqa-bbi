package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCreateOpsReportJobRequiresMessagesReadPermission(t *testing.T) {
	for _, tc := range []struct {
		permissions string
		want        int
	}{
		{permissions: "{\"jobs\":\"w\"}", want: http.StatusForbidden},
		{permissions: "{\"jobs\":\"w\",\"messages\":\"r\"}", want: http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/jobs", strings.NewReader(
			"{\"name\":\"Daily report\",\"job_type\":\"ops_daily_report\",\"schedule_type\":\"manual\",\"output_schedule\":\"instant\",\"outputs\":[]}"))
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
