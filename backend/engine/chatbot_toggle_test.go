package engine

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestChatbotToggleScope(t *testing.T) {
	for _, tc := range []struct {
		raw          string
		oa, personal []string
		all, invalid bool
	}{
		{"[]", nil, nil, false, false},
		{"[\"global\"]", nil, nil, false, false},
		{"[\"global_zalo\"]", nil, nil, true, false},
		{"[\"a\",\"b\"]", []string{"a", "b"}, nil, false, false},
		{"[\"a\",\"personal:b\"]", []string{"a"}, []string{"b"}, false, false},
		{"[\"personal:b\"]", nil, []string{"b"}, false, false},
		{"[\"personal:\"]", nil, nil, false, true},
		{"[\"global\",\"a\"]", nil, nil, false, true},
		{"[\"global_zalo\",\"personal:b\"]", nil, nil, false, true},
		{"malformed", nil, nil, false, true},
	} {
		scope, err := ParseChatbotToggleScope(tc.raw)
		if (err != nil) != tc.invalid || !tc.invalid && (!slices.Equal(scope.OA, tc.oa) || !slices.Equal(scope.Personal, tc.personal) || scope.AllZalo != tc.all || scope.AllOA != (tc.all || tc.raw == "[]" || tc.raw == "[\"global\"]")) {
			t.Errorf("scope %s = %+v, %v", tc.raw, scope, err)
		}
	}
}

func TestChatbotToggleMySQL(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.Tenant{ID: tenant, Slug: tenant, Name: "Fixture", Settings: "{}"}).Error)
	saved := TogglePersonalChatbot
	t.Cleanup(func() {
		TogglePersonalChatbot = saved
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	create := func(kind string) models.Channel {
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: kind, ChannelType: kind, ExternalID: pkg.NewUUID(), IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: "{}"}
		must(db.DB.Create(&ch).Error)
		return ch
	}
	oa, personal, inactive := create("zalo_oa"), create("personal_zalo_import"), create("personal_zalo_import")
	must(db.DB.Model(&inactive).Update("is_active", false).Error)
	var calls []string
	TogglePersonalChatbot = func(_ context.Context, ch models.Channel, enabled bool) (bool, error) {
		calls = append(calls, ch.ID)
		return true, nil
	}
	run := func(raw string, enabled bool, wantOA bool, wantPersonal bool) {
		t.Helper()
		calls = nil
		_, err := applyChatbotToggle(t.Context(), db.DB, tenant, raw, enabled)
		must(err)
		var current models.Channel
		must(db.DB.Where("id = ?", oa.ID).Take(&current).Error)
		if current.AutoReplyEnabled != wantOA || (wantPersonal && !slices.Equal(calls, []string{personal.ID})) || (!wantPersonal && len(calls) != 0) {
			t.Fatalf("scope %s changed wrong accounts: oa=%v personal=%v", raw, current.AutoReplyEnabled, calls)
		}
	}
	run(`["global"]`, false, false, false)
	run(`["`+personal.ID+`"]`, true, false, false)
	run(`["personal:`+personal.ID+`"]`, true, false, true)
	run(`["global_zalo"]`, true, true, true)

	// A schedule made before the account became a staff member's own says so.
	must(db.DB.Model(&personal).Update("metadata", `{"staff_account":true}`).Error)
	calls = nil
	if _, err := applyChatbotToggle(t.Context(), db.DB, tenant, `["personal:`+personal.ID+`"]`, true); err == nil || !strings.Contains(err.Error(), personal.Name) || len(calls) != 0 {
		t.Fatalf("a bot started on a staff member's own Zalo: %v %v", err, calls)
	}
	run(`["personal:`+personal.ID+`"]`, false, true, true)
}
