package handlers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// normalizeInternalWorkAlertMetadata checks the "Báo việc nội bộ mới"
// setting in merged channel metadata and stores it in its normal form.
func normalizeInternalWorkAlertMetadata(ctx context.Context, channel models.Channel, merged map[string]interface{}) (string, error) {
	raw, ok := merged[engine.MetaInternalWorkAlerts]
	if !ok {
		return "", nil
	}
	settings, err := engine.NormalizeInternalWorkAlertSettings(raw)
	if err != nil {
		return "invalid_internal_work_alerts", err
	}
	preferOA := ""
	if channel.ChannelType == "zalo_oa" {
		preferOA = channel.ID
	}
	if err := engine.ValidateInternalWorkAlertTargets(ctx, channel.TenantID, preferOA, settings); err != nil {
		return "invalid_internal_work_alert_target", err
	}
	merged[engine.MetaInternalWorkAlerts] = settings
	return "", nil
}
