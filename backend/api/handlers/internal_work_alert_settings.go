package handlers

import (
	"context"
	"errors"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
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
	if err := engine.ValidateInternalWorkAlertTargets(ctx, channel, settings, merged); err != nil {
		switch {
		case errors.Is(err, personalzaloalerts.ErrConfirmationRequired):
			return "personal_zalo_alert_confirmation_required", err
		case errors.Is(err, personalzaloalerts.ErrGroupUnavailable):
			return "personal_zalo_alert_group_unavailable", err
		}
		return "invalid_internal_work_alert_target", err
	}
	merged[engine.MetaInternalWorkAlerts] = settings
	return "", nil
}
