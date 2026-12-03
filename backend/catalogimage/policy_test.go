package catalogimage

import (
	"context"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestBotModeForPermission(t *testing.T) {
	tests := []struct {
		name string
		perm *engine.GroupPermissionContext
		want string
	}{
		{name: "OA", perm: &engine.GroupPermissionContext{}, want: BotModeZaloOA},
		{name: "personal", perm: &engine.GroupPermissionContext{PersonalZalo: true}, want: BotModePersonalZalo},
		{name: "internbot turn", perm: &engine.GroupPermissionContext{PersonalZalo: true, TurnID: InternbotTurnPrefix + "attempt"}, want: BotModeInternbot},
		{name: "internbot simulation", perm: &engine.GroupPermissionContext{PersonalZalo: true, Simulate: true}, want: BotModeInternbot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := BotModeForPermission(tt.perm); got != tt.want {
				t.Fatalf("BotModeForPermission() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestImageLookupDefaultsOff(t *testing.T) {
	previous := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = previous })

	access, err := LoadBotAccess(context.Background(), "tenant")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range BotModes() {
		if access[mode] {
			t.Errorf("%s image lookup enabled without an explicit setting", mode)
		}
		if key, ok := SettingKey(mode); !ok || key == "" {
			t.Errorf("%s setting key = %q, %v", mode, key, ok)
		}
	}
	if BotToolAllowed(context.Background(), &engine.GroupPermissionContext{TenantID: "tenant"}) {
		t.Fatal("image lookup allowed without an explicit setting")
	}
	if _, ok := SettingKey("unknown"); ok {
		t.Fatal("unknown bot mode accepted")
	}
}
