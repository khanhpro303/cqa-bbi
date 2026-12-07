package handlers

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloSalesAssignmentConfigDefaultsAndPreservesMetadata(t *testing.T) {
	channel := models.Channel{Metadata: `{"sync_interval":15}`}
	config, err := parsePersonalZaloSalesAssignmentConfig(channel)
	if err != nil {
		t.Fatal(err)
	}
	if config.Enabled || config.TriggerPhrase != defaultSalesAssignmentTriggerPhrase || config.SessionTimeoutMinutes != 15 {
		t.Fatalf("unexpected defaults: %+v", config)
	}

	config.Enabled = true
	config.TriggerPhrase = "  Bắt đầu giao nhiệm vụ  "
	config.SessionTimeoutMinutes = 30
	config, err = normalizePersonalZaloSalesAssignmentConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := encodePersonalZaloSalesAssignmentConfig(channel, config)
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(encoded), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["sync_interval"].(float64) != 15 {
		t.Fatalf("unrelated metadata changed: %s", encoded)
	}
	channel.Metadata = encoded
	got, err := parsePersonalZaloSalesAssignmentConfig(channel)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.TriggerPhrase != "Bắt đầu giao nhiệm vụ" || got.SessionTimeoutMinutes != 30 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestNormalizePersonalZaloSalesAssignmentConfigRejectsUnsafeBounds(t *testing.T) {
	for _, config := range []personalZaloSalesAssignmentConfig{
		{TriggerPhrase: "x", SessionTimeoutMinutes: 15},
		{TriggerPhrase: "Bắt đầu", SessionTimeoutMinutes: 0},
		{TriggerPhrase: "Bắt đầu", SessionTimeoutMinutes: 121},
	} {
		if _, err := normalizePersonalZaloSalesAssignmentConfig(config); err == nil {
			t.Fatalf("accepted invalid config: %+v", config)
		}
	}
}

func TestSalesAssignmentMetadataIsReservedAndRedacted(t *testing.T) {
	raw := `{"sync_interval":15,"sales_assignment_session":{"enabled":true,"trigger_phrase":"secret","session_timeout_minutes":15}}`
	reserved, err := containsPersonalZaloSalesAssignmentMetadata(raw)
	if err != nil || !reserved {
		t.Fatalf("reserved=%v err=%v", reserved, err)
	}
	redacted := redactPersonalZaloSalesAssignmentMetadata(raw)
	var metadata map[string]any
	if err := json.Unmarshal([]byte(redacted), &metadata); err != nil {
		t.Fatal(err)
	}
	if _, exists := metadata[personalZaloSalesAssignmentKey]; exists {
		t.Fatalf("reserved metadata leaked: %s", redacted)
	}
	if metadata["sync_interval"].(float64) != 15 {
		t.Fatalf("ordinary metadata was removed: %s", redacted)
	}
}
