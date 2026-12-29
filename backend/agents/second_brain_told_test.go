package agents

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Only long messages of the same person in the same chat, sent before the turn
// that asks, are handed on, whole and the newest first.
func TestToldMySQL(t *testing.T) {
	connectTestMySQL(t) // the time of each message is told in the company's zone
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	ctx, now := t.Context(), time.Now()
	chat := PersonalChat{TenantID: uuid.NewString(), ChannelID: "c1", SenderID: "z1"}
	turn := func(user string, before time.Duration) *engine.SecondBrainGrant {
		return &engine.SecondBrainGrant{UserID: user, At: now.Add(-before)}
	}
	t.Cleanup(func() {
		ForgetTold(context.Background(), chat.TenantID, "u1")
		ForgetTold(context.Background(), chat.TenantID, "u2")
	})
	first, second := "MỘT "+strings.Repeat("đổi trả ", 300), "HAI "+strings.Repeat("bảo hành ", 100)
	NoteTold(ctx, chat, turn("u1", 10*time.Minute), first)
	NoteTold(ctx, chat, turn("u1", 5*time.Minute), second)
	NoteTold(ctx, chat, turn("u1", 5*time.Minute), second) // the same turn again
	NoteTold(ctx, chat, turn("u1", 4*time.Minute), "ai được đọc?")
	NoteTold(ctx, chat, turn("u2", 4*time.Minute), "BA "+strings.Repeat("của người khác ", 100))
	NoteTold(ctx, chat, nil, "BỐN "+strings.Repeat("không có quyền ", 100))
	NoteTold(ctx, chat, turn("u1", 3*time.Hour), "NĂM "+strings.Repeat("quá lâu ", 100))
	elsewhere := chat
	elsewhere.ChannelID = "c2"
	NoteTold(ctx, elsewhere, turn("u1", 3*time.Minute), "SÁU "+strings.Repeat("kênh khác ", 100))
	got := Told(ctx, chat, turn("u1", 0))
	if one, two := strings.Index(got, strings.TrimSpace(first)), strings.Index(got, strings.TrimSpace(second)); two < 0 || one < two || strings.Count(got, "HAI ") != 1 {
		t.Errorf("told %q", got)
	}
	for _, other := range []string{"BA ", "BỐN ", "NĂM ", "SÁU ", "ai được đọc"} {
		if strings.Contains(got, other) {
			t.Errorf("%q is handed on", other)
		}
	}
	// The turn itself, and what came after it, is not "before".
	if got := Told(ctx, chat, turn("u1", 5*time.Minute)); !strings.Contains(got, "MỘT ") || strings.Contains(got, "HAI ") {
		t.Errorf("in the turn of the second: %q", got)
	}
	for i := range 2 * toldKept {
		NoteTold(ctx, chat, turn("u1", time.Duration(100-i)*time.Second), strings.Repeat("x", toldMost+500+i))
	}
	if got := Told(ctx, chat, turn("u1", 0)); strings.Count(got, "\n\n")+1 > toldKept || strings.Contains(got, strings.Repeat("x", toldMost+1)) {
		t.Errorf("%d letters are kept", len(got))
	}
	if ForgetTold(ctx, chat.TenantID, "u1"); Told(ctx, chat, turn("u1", 0)) != "" {
		t.Error("kept after the person left")
	}
}

func TestNoteTurnFailed(t *testing.T) {
	saving, plain := NoteTurnFailed(&engine.SecondBrainGrant{Codes: []string{"4821"}}), NoteTurnFailed(&engine.SecondBrainGrant{})
	if !strings.Contains(saving, "lưu xong chưa") || strings.Contains(plain, "lưu") || plain == "" || strings.Contains(saving+plain, "4821") {
		t.Errorf("%q, %q", saving, plain)
	}
}
