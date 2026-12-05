package handlers

import (
	"context"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestNormalizeInternalWorkAlertMetadata(t *testing.T) {
	channel := models.Channel{ID: "c", TenantID: "t", ChannelType: "zalo_oa"}
	untouched := map[string]interface{}{"complaint_cases": true}
	if key, err := normalizeInternalWorkAlertMetadata(context.Background(), channel, untouched); err != nil || key != "" {
		t.Fatalf("metadata without the setting: %s %v", key, err)
	}
	// No recipients: nothing to look up, the setting is stored normalized.
	merged := map[string]interface{}{engine.MetaInternalWorkAlerts: map[string]interface{}{
		"enabled": true, "streams": []interface{}{map[string]interface{}{"key": "kho", "name": " Kho "}},
	}}
	if key, err := normalizeInternalWorkAlertMetadata(context.Background(), channel, merged); err != nil {
		t.Fatalf("valid setting rejected: %s %v", key, err)
	}
	s, ok := merged[engine.MetaInternalWorkAlerts].(engine.InternalWorkAlertSettings)
	if !ok || !s.Enabled || !s.NotifyAssignee || len(s.Streams) != 1 || s.Streams[0].Name != "Kho" {
		t.Fatalf("stored %#v", merged[engine.MetaInternalWorkAlerts])
	}
	bad := map[string]interface{}{engine.MetaInternalWorkAlerts: map[string]interface{}{"enabled": "yes"}}
	if key, err := normalizeInternalWorkAlertMetadata(context.Background(), channel, bad); err == nil || key != "invalid_internal_work_alerts" {
		t.Fatalf("invalid setting accepted: %s %v", key, err)
	}
}
