package dropship

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Billing waits for a carrier update that confirms the fee: a finished
// parcel CQA cannot read back would wait forever.
func TestFeeCanArrive(t *testing.T) {
	for _, tc := range []struct {
		provider, status string
		want             bool
	}{
		{"goship", "905", true},       // delivered, read back from Goship
		{"viettelpost", "105", true},  // in transit: webhooks still come
		{"viettelpost", "501", false}, // delivered, no read-back
	} {
		row := models.DropshipShipment{Provider: tc.provider, CarrierStatus: tc.status, State: "created"}
		if got := feeCanArrive(row); got != tc.want {
			t.Errorf("feeCanArrive(%s %s) = %v, want %v", tc.provider, tc.status, got, tc.want)
		}
	}
}

// Cloudify order codes start with Đ; a code is one line of letters,
// digits and plain separators.
func TestValidOrderCode(t *testing.T) {
	for code, want := range map[string]bool{
		"ĐH000016": true, "DHWS060343": true, "DH/2026-01.5": true,
		"": false, "-DH1": false, `DH"1`: false, "DH\n1": false, strings.Repeat("Đ", 65): false, strings.Repeat("Đ", 64): true,
	} {
		if got := validOrderCode(code); got != want {
			t.Errorf("validOrderCode(%q) = %v, want %v", code, got, want)
		}
	}
}
