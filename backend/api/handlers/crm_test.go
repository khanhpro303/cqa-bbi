package handlers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestNormalizeZaloWhitelistMemberUserIDsTrimsDeduplicatesAndLimits(t *testing.T) {
	staff := []models.ZaloWhitelist{
		{ZaloUserID: "  user-1 "},
		{ZaloUserID: ""},
		{ZaloUserID: "user-2"},
		{ZaloUserID: "user-1"},
		{ZaloUserID: "user-3"},
	}

	members := normalizeZaloWhitelistMemberUserIDs(staff, 2)

	if len(members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(members))
	}
	if members[0] != "user-1" || members[1] != "user-2" {
		t.Fatalf("unexpected members: %#v", members)
	}
}

// The customer list draws each province by code, and rows cached before codes
// were stored only have the name.
func TestCachedProvinceCode(t *testing.T) {
	for _, tc := range []struct{ province, code, want string }{
		{"Hồ Chí Minh", "79", "79"},
		{"Hà Nội", "", "01"},
		{"Thanh Hoá", "", "38"},
		{"", "", ""},
		{"Không có trong danh mục", "", ""},
	} {
		if got := cachedProvinceCode(tc.province, tc.code); got != tc.want {
			t.Errorf("cachedProvinceCode(%q, %q) = %q, want %q", tc.province, tc.code, got, tc.want)
		}
	}
}
