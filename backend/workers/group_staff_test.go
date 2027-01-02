package workers

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
)

// startFor is the decision the worker takes on a message while the chat is
// closed, without any of the replies the bot waits for.
func startFor(meta ChannelMetadata, text string, accountMentioned, staffGated, assistant bool) intake.Decision {
	return intake.Decide(intake.Turn{Group: true, Text: text, Engaged: assistant,
		Addressed: zaloGroupCallsBot(meta, text, accountMentioned, staffGated)}, meta.sessionRules())
}

func TestZaloSessionStartForStaffCall(t *testing.T) {
	on, off := true, false
	const question = "Bull ơi, Giày LS2 Zoe Man - Black H-V Yellow - 44 còn tồn khả dụng không?"
	tests := []struct {
		name, text, role, groupID, customerCode string
		crm, assistant                          bool
		switchValue                             *bool
		want                                    intake.Action
	}{
		{"staff question", question, groupRoleStaff, "s084", "S084", true, false, &on, intake.Answer},
		{"default on", question, groupRoleStaff, "s084", "S084", true, false, nil, intake.Answer},
		{"manual keyword with name", "Chào Bull", groupRoleStaff, "s084", "S084", true, false, &on, intake.Welcome},
		{"second manual keyword", "hi bull", groupRoleStaff, "s084", "S084", true, true, &on, intake.Welcome},
		{"closing keyword with name", "Tạm biệt Bull", groupRoleStaff, "s084", "S084", true, false, &on, intake.Silent},
		{"staff talking to customer", "anh ơi, mai em giao nhé", groupRoleStaff, "s084", "S084", true, false, &on, intake.Silent},
		{"switch off", question, groupRoleStaff, "s084", "S084", true, false, &off, intake.Silent},
		{"customer calling", question, groupRoleCustomer, "s084", "S084", true, false, &on, intake.Silent},
		{"staff internal group", question, groupRoleStaff, "internal", "", true, false, &on, intake.Silent},
		{"unlinked group", question, groupRoleStaff, "unlinked", "S084", false, false, &on, intake.Silent},
		{"assistant mode", "anh ơi, mai em giao nhé", groupRoleStaff, "s084", "S084", true, true, &on, intake.Answer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := ChannelMetadata{
				GroupBotNames:      "Bull;Bell;bot",
				GroupStaffCallOnly: tt.switchValue,
				SessionKeyword:     "Chào Bull; Hi Bull",
				SessionEndKeyword:  "Tạm biệt Bull",
			}
			staffGated := staffCallOnlyOn(meta, tt.groupID, tt.crm, tt.customerCode, tt.role)
			if got := startFor(meta, tt.text, false, staffGated, tt.assistant); got.Action != tt.want {
				t.Fatalf("session start = %+v, want %v", got, tt.want)
			}
		})
	}
}

func TestZaloSessionStartForAccountMention(t *testing.T) {
	meta := ChannelMetadata{SessionKeyword: "Chào Bull", GroupBotNames: "Bull"}
	if got := startFor(meta, "tra giúp mã FF399", true, false, false); got.Action != intake.Answer || !got.Opens {
		t.Fatalf("account mention start = %+v, want an answer", got)
	}
	if got := startFor(meta, "Chào Bull", true, false, false); got.Action != intake.Welcome {
		t.Fatalf("opening keyword with account mention = %+v, want the welcome", got)
	}
}

// oldZaloStart is how the worker decided before package intake. What it did in a
// group, and with whom the bot waits for, is still so.
func oldZaloStart(meta ChannelMetadata, text string, group, accountMentioned, staffGated, assistant, goodbye, mission, notice bool) (opens, welcome bool) {
	is := func(text, keywords string) bool {
		for _, kw := range strings.Split(keywords, ";") {
			if kw = strings.TrimSpace(kw); kw != "" && strings.EqualFold(text, kw) {
				return true
			}
		}
		return false
	}
	switch {
	case is(text, meta.SessionKeyword):
		return true, true
	case accountMentioned, assistant,
		staffGated && !is(text, meta.SessionEndKeyword) && strings.Contains(strings.ToLower(text), "bull"):
		return true, false
	case !group && (mission || (notice && !goodbye)):
		return true, false
	}
	return false, false
}

func TestZaloSessionStartChangedOnlyInPrivateChats(t *testing.T) {
	meta := ChannelMetadata{SessionKeyword: "Chào Bull; Hi Bull", SessionEndKeyword: "Tạm biệt Bull; bye", GroupBotNames: "Bull"}
	texts := []string{"Chào Bull", "chào bull", "hi bull", "chào bull ơi, còn size L không", "bull ơi còn hàng không",
		"tạm biệt bull", "bye", "bye nha", "còn size L không", "1", ""}
	flag := []bool{false, true}
	for _, keywords := range []string{meta.SessionKeyword, " ; ", "bye; chào bull"} { // one word in both lists
		meta.SessionKeyword = keywords
		for _, text := range texts {
			for _, group := range flag {
				for _, mentioned := range flag {
					for _, gated := range flag {
						for _, assistant := range flag {
							for _, mission := range flag {
								for _, notice := range flag {
									if !group && (mentioned || gated || assistant) {
										continue // only a group has these
									}
									goodbye := intake.Is(text, meta.SessionEndKeyword)
									wantOpens, wantWelcome := oldZaloStart(meta, text, group, mentioned, gated, assistant, goodbye, mission, notice)
									got := intake.Decide(intake.Turn{Group: group, Text: text, Engaged: assistant,
										Addressed: zaloGroupCallsBot(meta, text, mentioned, gated),
										Reopen:    func() bool { return mission || (notice && !goodbye) },
									}, meta.sessionRules())
									if !group && !goodbye && (!intake.HasKeyword(keywords) || intake.StartsWith(text, keywords)) {
										wantOpens = true // no keyword to say, or a question after it
									}
									if opens, welcome := got.Action != intake.Silent, got.Action == intake.Welcome; opens != wantOpens || welcome != wantWelcome {
										t.Fatalf("%q group=%v mentioned=%v gated=%v assistant=%v mission=%v notice=%v: %+v, want opens=%v welcome=%v",
											text, group, mentioned, gated, assistant, mission, notice, got, wantOpens, wantWelcome)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestZaloOAGroupMessageEvent(t *testing.T) {
	for _, event := range []string{"user_send_group_text", "user_send_group_image", "user_send_group_video", "user_send_group_file"} {
		if !zaloOAGroupMessageEvent(event) {
			t.Errorf("%s must be accepted as a group message", event)
		}
	}
	for _, event := range []string{"", "user_send_text", "user_send_group_reaction", "oa_send_group_text"} {
		if zaloOAGroupMessageEvent(event) {
			t.Errorf("%s must not enter the group message pipeline", event)
		}
	}
}

func TestStripGroupBotAccountMention(t *testing.T) {
	tests := []struct {
		name, text, accountID, wantText string
		wantMention                     bool
	}{
		{"question", "[@607812198688816074] tra giúp mã FF399", "607812198688816074", "tra giúp mã FF399", true},
		{"tag only", "  [@607812198688816074] ", "607812198688816074", "", true},
		{"repeated", "[@607812198688816074] tra [@607812198688816074] giúp", "607812198688816074", "tra  giúp", true},
		{"preserve whitespace", "[@607812198688816074] tra\t  giúp", "607812198688816074", "tra\t  giúp", true},
		{"another member", "[@8756287263669629130] tra giúp", "607812198688816074", "[@8756287263669629130] tra giúp", false},
		{"group mention", "[@group] tra giúp", "607812198688816074", "[@group] tra giúp", false},
		{"missing account", "[@607812198688816074] tra giúp", "", "[@607812198688816074] tra giúp", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotText, gotMention := stripGroupBotAccountMention(tt.text, tt.accountID)
			if gotText != tt.wantText || gotMention != tt.wantMention {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotText, gotMention, tt.wantText, tt.wantMention)
			}
		})
	}
}

func TestOpenZaloSessionSharesGroupActivationAcrossSenders(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previousRedis, previousPerSender := db.RedisClient, engine.PerSenderGroupSessions()
	db.RedisClient = client
	engine.SetPerSenderGroupSessions(true)
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		engine.SetPerSenderGroupSessions(previousPerSender)
		_ = client.Close()
	})

	ctx := context.Background()
	groupID := "g-open-" + time.Now().Format("150405.000000")
	sessionKey := engine.BuildSessionKey("test", "", groupID)
	senders := []string{"staff1", "staff2"}
	for _, sender := range senders {
		workKey := engine.BuildSessionKey("test", sender, groupID)
		if err := client.Set(ctx, workKey+engine.PendingOptionsSuffix, "stale", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		token, ok := engine.AcquireSessionLock(ctx, workKey+":lock")
		if !ok {
			t.Fatalf("could not acquire %s's processing lock", sender)
		}
		t.Cleanup(func() { engine.ReleaseSessionLock(ctx, workKey+":lock", token) })
	}
	t.Cleanup(func() { _, _ = engine.ClearGroupSessionState(ctx, groupID) })

	type result struct {
		id     string
		opened bool
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, len(senders))
	for _, sender := range senders {
		go func() {
			<-start
			workKey := engine.BuildSessionKey("test", sender, groupID)
			id, opened, err := openZaloSession(ctx, sessionKey, workKey, groupID, time.Minute)
			results <- result{id, opened, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.id == "" || first.id != second.id || first.opened == second.opened {
		t.Fatalf("expected exactly one opening and a shared session ID, got %+v and %+v", first, second)
	}
	if id, err := client.Get(ctx, sessionKey).Result(); err != nil || id != first.id {
		t.Fatalf("stored session = %q, %v; want %q", id, err, first.id)
	}
	for _, sender := range senders {
		workKey := engine.BuildSessionKey("test", sender, groupID)
		if n, err := client.Exists(ctx, workKey+":lock").Result(); n != 1 || err != nil {
			t.Fatalf("%s's processing lock was lost: %d, %v", sender, n, err)
		}
		if n, err := client.Exists(ctx, workKey+engine.PendingOptionsSuffix).Result(); n != 0 || err != nil {
			t.Fatalf("%s's stale options remain: %d, %v", sender, n, err)
		}
	}
}

func TestStaffCallOnlyOn(t *testing.T) {
	off := false
	on := true
	tests := []struct {
		name  string
		meta  ChannelMetadata
		group string
		crm   bool
		code  string
		role  string
		want  bool
	}{
		{"staff in customer group, switch unset", ChannelMetadata{}, "g1", true, "KH01", groupRoleStaff, true},
		{"staff in customer group, switch on", ChannelMetadata{GroupStaffCallOnly: &on}, "g1", true, "KH01", groupRoleStaff, true},
		{"switch off", ChannelMetadata{GroupStaffCallOnly: &off}, "g1", true, "KH01", groupRoleStaff, false},
		{"customer", ChannelMetadata{}, "g1", true, "KH01", groupRoleCustomer, false},
		{"staff 1:1", ChannelMetadata{}, "", false, "", groupRoleStaff, false},
		{"staff group without customer code", ChannelMetadata{}, "g1", true, "", groupRoleStaff, false},
		{"group not in CRM", ChannelMetadata{}, "g1", false, "", groupRoleStaff, false},
	}
	for _, tt := range tests {
		if got := staffCallOnlyOn(tt.meta, tt.group, tt.crm, tt.code, tt.role); got != tt.want {
			t.Errorf("%s: staffCallOnlyOn = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestStaffCallOnlyMetadataDefault(t *testing.T) {
	var meta ChannelMetadata
	if err := json.Unmarshal([]byte(`{"session_keyword":"Chào Bull"}`), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.GroupStaffCallOnly != nil {
		t.Fatalf("missing switch should stay unset (on), got %v", *meta.GroupStaffCallOnly)
	}
	if err := json.Unmarshal([]byte(`{"group_staff_call_only":false}`), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.GroupStaffCallOnly == nil || *meta.GroupStaffCallOnly {
		t.Fatal("explicit false should turn the switch off")
	}
}

// TestClassifyStaffTurn runs against a real Redis when TEST_REDIS_ADDR is set.
func TestClassifyStaffTurn(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previous
		_ = client.Close()
	})
	ctx := context.Background()
	sessionKey := "zalo_session:test:group:g-staff-" + time.Now().Format("150405.000000")
	workKey := sessionKey + ":user:staff1"
	t.Cleanup(func() { client.Del(ctx, staffEngagedKey(sessionKey, "staff1")) })
	meta := ChannelMetadata{GroupBotNames: "Bull", SessionKeyword: "Chào Bull"}

	if got := classifyStaffTurn(ctx, meta, "t", sessionKey, workKey, "staff1", "anh ơi FF399 chiều giao nhé"); got != staffTurnNotForBot {
		t.Fatalf("talking to the customer = %v, want not for bot", got)
	}
	if got := classifyStaffTurn(ctx, meta, "t", sessionKey, workKey, "staff1", "Bull ơi FF399 còn bao nhiêu"); got != staffTurnCalled {
		t.Fatalf("calling the bot = %v, want called", got)
	}
	markStaffEngaged(ctx, sessionKey, "staff1")
	if got := classifyStaffTurn(ctx, meta, "t", sessionKey, workKey, "staff1", "kho HCM"); got != staffTurnEngaged {
		t.Fatalf("reply while talking with the bot = %v, want engaged", got)
	}
	if got := classifyStaffTurn(ctx, meta, "t", sessionKey, workKey, "staff2", "kho HCM"); got != staffTurnNotForBot {
		t.Fatalf("another staff member = %v, want not for bot", got)
	}
	if ttl := client.TTL(ctx, staffEngagedKey(sessionKey, "staff1")).Val(); ttl <= 0 || ttl > staffEngagedWindow {
		t.Fatalf("engaged ttl = %v", ttl)
	}
	clearStaffEngaged(ctx, sessionKey, "staff1")
	if got := classifyStaffTurn(ctx, meta, "t", sessionKey, workKey, "staff1", "kho HCM"); got != staffTurnNotForBot {
		t.Fatalf("after the session ended = %v, want not for bot", got)
	}
}
