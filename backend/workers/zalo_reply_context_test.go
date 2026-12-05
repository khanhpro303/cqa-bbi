package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type oaReplyRedisFixture map[string][]string

func (f oaReplyRedisFixture) DialHook(next redis.DialHook) redis.DialHook { return next }
func (f oaReplyRedisFixture) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (f oaReplyRedisFixture) ProcessHook(_ redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		if rows, ok := cmd.(*redis.StringSliceCmd); ok && cmd.Name() == "zrangebyscore" {
			rows.SetVal(f[fmt.Sprint(cmd.Args()[1])])
			return nil
		}
		return fmt.Errorf("unexpected Redis fixture command: %s", cmd.Name())
	}
}

func TestZaloOAQuoteResolvesSignedStaffMessageInSameGroup(t *testing.T) {
	const app, oa, group, originalID = "app", "oa", "group", "original"
	const intended = "Chốt giao lại hàng chiều nay"
	now := time.Now().UnixMilli()
	entry := func(id, text string, at int64) string {
		t.Helper()
		body, err := json.Marshal(zaloOAOutboundText{
			ID: id, Staff: true, zaloOATimedText: zaloOATimedText{Text: text, SentAtMS: at},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	client := redis.NewClient(&redis.Options{Addr: "unused.invalid"})
	client.AddHook(oaReplyRedisFixture{
		zaloOAOutboundKey(app, oa, "group", group): {
			entry(originalID, intended, now-1), entry("other-id", "Sai tin gốc", now-1),
			entry(originalID, "Tin tương lai", now+1),
		},
		zaloOAOutboundKey(app, oa, "group", "other"): {entry(originalID, "Sai nhóm", now-1)},
	})
	previousDB, previousRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, client
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = client.Close()
	})

	event := zaloTurnTestPayload("user_send_group_text", "customer", "reply", "Dạ em xác nhận", true)
	event.AppID, event.OAID, event.Recipient.ID = app, oa, group
	event.Message.QuoteMsgID, event.Timestamp = originalID, strconv.FormatInt(now, 10)
	creds := channels.ZaloOACredentials{AppID: app}
	ch := models.Channel{ID: "channel", TenantID: "tenant", ExternalID: oa}
	quoted := event
	attachZaloOAReplyContext(t.Context(), ch, creds, group, &quoted)
	got := zaloOAReplyContext(quoted)
	if !strings.Contains(got, `Tin "reply" trả lời tin gốc "original" của Nhân viên qua OA Manager: `+intended) ||
		strings.Contains(got, "Tin tương lai") || strings.Contains(got, "Sai tin gốc") {
		t.Fatalf("unexpected quote context: %s", got)
	}

	for name, change := range map[string]func(*ZaloWebhookPayload){
		"unsigned":    func(p *ZaloWebhookPayload) { p.SignatureVerified = false },
		"wrong app":   func(p *ZaloWebhookPayload) { p.AppID = "other" },
		"wrong OA":    func(p *ZaloWebhookPayload) { p.OAID = "other" },
		"wrong group": func(p *ZaloWebhookPayload) { p.Recipient.ID = "other" },
		"direct":      func(p *ZaloWebhookPayload) { p.EventName = "user_send_text" },
	} {
		t.Run(name, func(t *testing.T) {
			payload := event
			change(&payload)
			attachZaloOAReplyContext(t.Context(), ch, creds, group, &payload)
			if got := zaloOAReplyContext(payload); got != "" {
				t.Fatalf("out-of-scope reply context: %s", got)
			}
		})
	}
}
