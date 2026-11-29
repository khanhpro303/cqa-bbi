package handlers

import "testing"

// A failed turn goes to staff only when the channel names someone to hand
// to and has not turned the handover off.
func TestPersonalZaloAIFailureHandover(t *testing.T) {
	cases := map[string]bool{
		`{}`:                              false,
		`{"handover_alert_group_id":"g"}`: true,
		`{"personal_zalo_handover_staff_id":"s"}`:                             true,
		`{"handover_alert_group_id":" "}`:                                     false,
		`{"handover_alert_group_id":"g","ai_failure_handover_enabled":false}`: false,
		`not json`: false,
	}
	for metadata, want := range cases {
		if got := personalZaloAIFailureHandover(metadata); got != want {
			t.Errorf("%s: got %v, want %v", metadata, got, want)
		}
	}
}
