package handlers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/vietbui/chat-quality-agent/engine"
)

func validateChannelZaloRecipients(ctx context.Context, tenantID string, incoming map[string]interface{}) error {
	for _, key := range []string{
		engine.MetaStaffRequestZaloRecipient, engine.MetaAIFailureZaloRecipient, engine.MetaSessionIssueZaloRecipient,
	} {
		value, exists := incoming[key]
		if !exists || value == nil {
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		recipient, _, err := engine.ParseZaloStaffRecipient(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if recipient.Kind != "none" {
			if key == engine.MetaStaffRequestZaloRecipient {
				if _, _, _, err := engine.ResolveZaloStaffRecipientChannel(ctx, tenantID, recipient); err != nil {
					return fmt.Errorf("%s: %w", key, err)
				}
				continue
			}
			if _, _, _, err := engine.ResolveZaloStaffRecipient(ctx, tenantID, recipient); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	return nil
}
