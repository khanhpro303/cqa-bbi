package handlers

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestNormalizePersonalZaloChatbotRequest(t *testing.T) {
	tests := []struct {
		name       string
		req        personalZaloChatbotRequest
		want       bool
		threadType string
		senderID   string
	}{
		{name: "legacy direct", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "456"}, want: true, threadType: "user", senderID: "456"},
		{name: "new direct", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "456", ThreadType: "user", SenderID: "456"}, want: true, threadType: "user", senderID: "456"},
		{name: "group sender", req: personalZaloChatbotRequest{SchemaVersion: "personal-zalo-chatbot-v2", AccountExternalID: "123", ThreadID: "999", ThreadType: "group", SenderID: "456"}, want: true, threadType: "group", senderID: "456"},
		{name: "v1 group rejected", req: personalZaloChatbotRequest{SchemaVersion: "personal-zalo-chatbot-v1", AccountExternalID: "123", ThreadID: "999", ThreadType: "group", SenderID: "456"}},
		{name: "direct sender mismatch", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "456", ThreadType: "user", SenderID: "789"}},
		{name: "self message", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "999", ThreadType: "group", SenderID: "123"}},
		{name: "group without sender", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "999", ThreadType: "group"}},
		{name: "unknown type", req: personalZaloChatbotRequest{AccountExternalID: "123", ThreadID: "456", ThreadType: "room", SenderID: "456"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizePersonalZaloChatbotRequest(&tt.req); got != tt.want {
				t.Fatalf("normalize=%t, want %t", got, tt.want)
			}
			if tt.want && (tt.req.ThreadType != tt.threadType || tt.req.SenderID != tt.senderID) {
				t.Fatalf("normalized type/sender = %q/%q, want %q/%q", tt.req.ThreadType, tt.req.SenderID, tt.threadType, tt.senderID)
			}
		})
	}
}

func TestPersonalZaloGroupAddressing(t *testing.T) {
	session := personalZaloSessionConfig{
		SessionKeyword: "Chào Bull;hi bull", SessionEndKeyword: "Tạm biệt Bull", GroupBotNames: "Bull;bot",
	}
	for _, text := range []string{"chào bull", "Hi Bull", "Bull ơi kiểm tra giúp", "@bot kiểm tra giúp", "nhờ BOT tra giúp"} {
		if !personalZaloGroupMessageAddressed(personalZaloChatbotRequest{Text: text}, session) {
			t.Errorf("%q should address the bot", text)
		}
	}
	for _, text := range []string{"mọi người kiểm tra giúp", "robot kiểm tra giúp", "bullish quá", "anh ơi mai em giao"} {
		if personalZaloGroupMessageAddressed(personalZaloChatbotRequest{Text: text}, session) {
			t.Errorf("%q should stay silent", text)
		}
	}
	withoutTag := "kiểm tra giúp"
	if personalZaloGroupMessageAddressed(personalZaloChatbotRequest{Text: "@Bull kiểm tra giúp", GroupWakeText: &withoutTag}, session) {
		t.Error("a real tag of someone whose display name matches the alias should stay silent")
	}
}

func TestPlanPersonalZaloLegacyDirectAndSilentGroup(t *testing.T) {
	previousRedis := db.RedisClient
	db.RedisClient = nil
	t.Cleanup(func() { db.RedisClient = previousRedis })
	session := personalZaloSessionConfig{SessionTimeoutMinutes: 30, GroupBotNames: "bot"}
	direct := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "123", ThreadID: "456", ThreadType: "user", SenderID: "456", Text: "xin chào"}
	turn, err := planPersonalZaloTurn(t.Context(), session, direct, false)
	if err != nil || !turn.RunFlow || !strings.HasPrefix(turn.FlowScope, "personal-zalo-") {
		t.Fatalf("legacy direct turn = %+v, err=%v", turn, err)
	}
	group := direct
	group.ThreadType, group.ThreadID, group.Text = "group", "999", "mọi người kiểm tra giúp"
	turn, err = planPersonalZaloTurn(t.Context(), session, group, false)
	if err != nil || turn.RunFlow || turn.Reply != "" {
		t.Fatalf("unaddressed group turn = %+v, err=%v", turn, err)
	}
}

func TestPersonalZaloConfiguredSessions(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("connect to test Redis: %v", err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})

	cfg := &config.Config{
		ChatbotSessionEndKeyword: "tạm biệt", ChatbotSessionWelcomeMessage: "xin chào",
		ChatbotSessionGoodbyeMessage: "hẹn gặp lại", ChatbotSessionTimeout: 7,
	}
	channel := models.Channel{Metadata: `{"session_keyword":"chào bot","session_timeout_minutes":7,"group_bot_names":"Bull;bot"}`}
	session, err := parsePersonalZaloSessionConfig(channel, cfg)
	if err != nil {
		t.Fatal(err)
	}
	base := personalZaloChatbotRequest{
		TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
		ThreadID: "456", ThreadType: "user", SenderID: "456",
	}
	keys := []string{personalZaloSessionKey(base)}
	t.Cleanup(func() { _ = client.Del(context.Background(), keys...).Err() })

	base.Text = "tư vấn giúp tôi"
	if !personalZaloCanCollectTurn(t.Context(), session, base) {
		t.Fatal("an ordinary turn before a managed session opens should be collectable")
	}
	beforeOpen, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || beforeOpen.RunFlow || beforeOpen.Reply != "" {
		t.Fatalf("turn before open = %+v, err=%v", beforeOpen, err)
	}
	base.Text = "chào bot"
	if personalZaloCanCollectTurn(t.Context(), session, base) {
		t.Fatal("a session command must bypass turn collection")
	}
	opened, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || opened.RunFlow || opened.Reply != "xin chào" || opened.FlowScope == "" {
		t.Fatalf("open turn = %+v, err=%v", opened, err)
	}
	base.Text = "tư vấn giúp tôi"
	if !personalZaloCanCollectTurn(t.Context(), session, base) {
		t.Fatal("ordinary follow-ups in an active session should still be collectable")
	}
	workKey := engine.BuildSessionKey(base.ChannelID, base.SenderID, "")
	if err := client.Set(t.Context(), workKey+engine.PendingOptionsSuffix, `[]`, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	keys = append(keys, workKey+engine.PendingOptionsSuffix)
	if personalZaloCanCollectTurn(t.Context(), session, base) {
		t.Fatal("a pending numbered interaction must bypass turn collection")
	}
	active, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || !active.RunFlow || active.FlowScope != opened.FlowScope {
		t.Fatalf("active turn = %+v, err=%v; opened=%+v", active, err, opened)
	}
	ttl, err := client.TTL(t.Context(), personalZaloSessionKey(base)).Result()
	if err != nil || ttl <= 6*time.Minute || ttl > 7*time.Minute {
		t.Fatalf("session TTL=%s, err=%v", ttl, err)
	}
	base.Text = "chào bot"
	reopened, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || reopened.FlowScope == opened.FlowScope {
		t.Fatalf("reopen did not isolate history: opened=%+v reopened=%+v err=%v", opened, reopened, err)
	}
	base.Text = "tạm biệt"
	closed, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || closed.Reply != "hẹn gặp lại" {
		t.Fatalf("close turn = %+v, err=%v", closed, err)
	}
	base.Text = "tư vấn tiếp"
	afterClose, err := planPersonalZaloTurn(t.Context(), session, base, false)
	if err != nil || afterClose.RunFlow || afterClose.Reply != "" {
		t.Fatalf("turn after close = %+v, err=%v", afterClose, err)
	}

	groupOne := base
	groupOne.ThreadType, groupOne.ThreadID, groupOne.SenderID, groupOne.Text = "group", "999", "456", "Bull ơi kiểm tra giúp"
	groupTwo := groupOne
	groupTwo.SenderID = "789"
	keys = append(keys, personalZaloSessionKey(groupOne), personalZaloSessionKey(groupTwo))
	tagOnly := groupOne
	tagOnly.Text, tagOnly.BotMentioned = "", true
	tagged, err := planPersonalZaloTurn(t.Context(), session, tagOnly, false)
	if err != nil || tagged.RunFlow || tagged.Reply != "xin chào" || tagged.FlowScope == "" {
		t.Fatalf("tag-only group turn = %+v, err=%v", tagged, err)
	}
	tagWithQuestion := groupTwo
	tagWithQuestion.Text, tagWithQuestion.BotMentioned = "FF399 còn hàng không?", true
	question, err := planPersonalZaloTurn(t.Context(), session, tagWithQuestion, false)
	if err != nil || !question.RunFlow || question.Reply != "" || question.FlowScope == "" {
		t.Fatalf("tagged group question = %+v, err=%v", question, err)
	}
	first, err := planPersonalZaloTurn(t.Context(), session, groupOne, false)
	if err != nil || !first.RunFlow || first.FlowScope != tagged.FlowScope {
		t.Fatalf("first group turn = %+v, err=%v", first, err)
	}
	second, err := planPersonalZaloTurn(t.Context(), session, groupTwo, false)
	if err != nil || !second.RunFlow || second.FlowScope == first.FlowScope || second.FlowScope != question.FlowScope {
		t.Fatalf("per-sender group isolation failed: first=%+v second=%+v err=%v", first, second, err)
	}
	if err := client.Expire(t.Context(), personalZaloSessionKey(groupOne), -time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	afterTimeout, err := planPersonalZaloTurn(t.Context(), session, groupOne, false)
	if err != nil || !afterTimeout.RunFlow || afterTimeout.FlowScope == first.FlowScope {
		t.Fatalf("group turn after timeout = %+v, err=%v", afterTimeout, err)
	}
	groupOne.Text = "mọi người cứ trao đổi"
	silent, err := planPersonalZaloTurn(t.Context(), session, groupOne, false)
	if err != nil || silent.RunFlow || silent.Reply != "" {
		t.Fatalf("unaddressed active group turn = %+v, err=%v", silent, err)
	}
}

// oldPersonalZaloPlan is how the 1:1 chat decided before package intake, kept
// to prove that nothing changes while the switch is off.
func oldPersonalZaloPlan(text string, open, keywordSet, expected bool) (reply string, runs bool) {
	is := func(keyword string) bool { return strings.EqualFold(strings.TrimSpace(text), keyword) }
	switch {
	case is("tạm biệt"):
		if open {
			return "hẹn gặp lại", false
		}
		return "", false
	case keywordSet && is("chào bot"):
		return "xin chào", false
	}
	return "", open || !keywordSet || expected
}

func TestPersonalZaloSessionFollowsTheSwitch(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, saved := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = saved; _ = client.Close() })
	req := personalZaloChatbotRequest{TenantID: uuid.NewString(), ChannelID: uuid.NewString(), AccountExternalID: "123",
		ThreadID: "456", ThreadType: "user", SenderID: "456"}
	key := personalZaloSessionKey(req)
	t.Cleanup(func() { client.Del(context.Background(), key) })
	flag := []bool{false, true}
	for _, text := range []string{"chào bot", " Chào Bot ", "chào bot ơi, còn size L không", "chào bottle", "tạm biệt", "tạm biệt size M nha", "còn size L không"} {
		for _, open := range flag {
			for _, keywordSet := range flag {
				for _, expected := range flag {
					for _, on := range flag {
						session := personalZaloSessionConfig{Managed: true, SessionEndKeyword: "tạm biệt", SessionWelcomeMessage: "xin chào",
							SessionGoodbyeMessage: "hẹn gặp lại", SessionTimeoutMinutes: 7, KeywordWithText: on}
						if keywordSet {
							session.SessionKeyword = "chào bot"
						}
						client.Del(t.Context(), key)
						if open {
							client.Set(t.Context(), key, "before", time.Minute)
						}
						req.Text = text
						turn, err := planPersonalZaloTurnFor(t.Context(), session, req, false, func() bool { return expected })
						if err != nil {
							t.Fatal(err)
						}
						reply, runs := oldPersonalZaloPlan(text, open, keywordSet, expected)
						if on && keywordSet && strings.HasPrefix(text, "chào bot ơi") {
							runs = true
						}
						if turn.Reply != reply || turn.RunFlow != runs {
							t.Fatalf("%q open=%v keyword=%v expected=%v on=%v: %+v, want reply %q, runs %v", text, open, keywordSet, expected, on, turn, reply, runs)
						}
						now := client.Get(t.Context(), key).Val()
						if wantOpen := runs || reply == "xin chào"; (now != "") != wantOpen || (runs && open && now != "before") || (now != turn.SessionID) {
							t.Fatalf("%q open=%v keyword=%v expected=%v on=%v: session %q, turn %+v", text, open, keywordSet, expected, on, now, turn)
						}
					}
				}
			}
		}
	}
	// A turn collected from several messages opens when any of them does.
	client.Del(t.Context(), key)
	session := personalZaloSessionConfig{Managed: true, SessionKeyword: "chào bot", SessionTimeoutMinutes: 7, KeywordWithText: true}
	req.Text = "alo\nchào bot ơi, còn size L không"
	req.InternbotTurnMessages = []personalZaloRecentMessage{{Text: "alo"}, {Text: "chào bot ơi, còn size L không"}}
	if turn, err := planPersonalZaloTurn(t.Context(), session, req, false); err != nil || !turn.RunFlow {
		t.Fatalf("collected turn = %+v, err=%v", turn, err)
	}
}
