package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A group defect whose agent plan could not be read is retried, never
// dropped as "the agent may not record complaints".
func TestZaloGroupDefectAllowedReportsPlanErrors(t *testing.T) {
	saved := db.DB
	db.DB = nil
	defer func() { db.DB = saved }()
	ch := models.Channel{ID: "ch", TenantID: "t", Metadata: `{"complaint_cases":true}`}
	if allowed, err := ZaloGroupDefectAllowed(t.Context(), &config.Config{}, ch, "mũ bị nứt"); err == nil || allowed {
		t.Fatalf("plan read failure: allowed=%t err=%v", allowed, err)
	}
	ch.Metadata = `{}`
	if allowed, err := ZaloGroupDefectAllowed(t.Context(), &config.Config{}, ch, "mũ bị nứt"); err != nil || allowed {
		t.Fatalf("cases off: allowed=%t err=%v", allowed, err)
	}
}
