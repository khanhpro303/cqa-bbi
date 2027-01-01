package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type workAlertChat struct {
	channel models.Channel
	work    models.CustomerCase
	router  *gin.Engine
}

const (
	workAlertStaffUID = "720002"
	workAlertGroupID  = "720009"
)

// newWorkAlertChat is a personal Zalo bot whose group staff must call it, with
// one open work item that was announced privately to its person in charge.
func newWorkAlertChat(t *testing.T) *workAlertChat {
	t.Helper()
	if os.Getenv("TEST_REDIS_ADDR") == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.AIAgentRevision{}, &models.AITeam{}, &models.AITeamMember{},
		&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupCustomer{}, &models.CRMGroupEmployee{}, &models.CRMGroupOwner{}, &models.CRMGroupZaloMember{},
		&models.ERPEndpoint{}, &models.PersonalZaloThreadApproval{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.CustomerCase{}, &models.CustomerCaseEvent{},
		&models.InternalWorkMessageLink{}, &models.InternalWorkAlertMessage{}, &models.InternalWorkAttachment{}, &models.NotificationLog{}, &models.Conversation{},
		&models.Message{}, &models.AIUsageLog{}, &models.OrderAction{}, &models.SePayTransaction{}, &models.SePayNoticeMessage{}); err != nil {
		t.Fatal(err)
	}
	// The fixture made user_tenants as a bare join table.
	if err := database.Migrator().AddColumn(&models.UserTenant{}, "Role"); err != nil {
		t.Fatal(err)
	}
	if err := database.Migrator().AddColumn(&models.UserTenant{}, "Permissions"); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: os.Getenv("TEST_REDIS_ADDR"), DB: 6})
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previousRedis; _ = client.Close() })
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")

	tenant, now := pkg.NewUUID(), time.Now().UTC().Truncate(time.Millisecond)
	createFacebookOAuthTenant(t, database, tenant)
	if err := agentstest.TurnOn(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	chat := &workAlertChat{channel: models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "720001", Name: "Bot",
		CredentialsEncrypted: []byte("fixture"), IsActive: true, PersonalZaloAutoReplyEnabled: true,
		Metadata: `{"personal_zalo_group_reply_enabled":true,"group_staff_call_only":true,"session_keyword":"bot ơi"}`}}
	user := models.User{ID: pkg.NewUUID(), Email: pkg.NewUUID() + "@example.test"}
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: chat.channel.ID, UserID: user.ID, ZaloUserID: workAlertStaffUID, Name: "Bình", Status: "active"}
	chat.work = models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: chat.channel.ID, CaseKind: casework.Kind, WorkRef: "W" + pkg.NewUUID()[:8],
		SubjectType: "group", SubjectID: workAlertGroupID, ZaloGroupID: workAlertGroupID, ZaloUserID: "720004", Title: "Tìm link shop", Images: "[]", Status: "open",
		AssigneeWhitelistID: staff.ID, AssigneeID: user.ID, AssigneeName: "Bình", CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: chat.channel.ID, ZaloGroupID: workAlertGroupID, Name: "Đại lý", CustomerCode: "KH001"}
	rows := []any{&chat.channel, &user, &models.UserTenant{TenantID: tenant, UserID: user.ID, Role: "member", Permissions: "{}"}, &staff, &chat.work, &group,
		&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID}}
	for threadType, id := range map[string]string{personalZaloThreadUser: workAlertStaffUID, personalZaloThreadGroup: workAlertGroupID} {
		rows = append(rows, &models.PersonalZaloThreadApproval{ChannelID: chat.channel.ID, AccountExternalID: chat.channel.ExternalID,
			ThreadType: threadType, ThreadID: id, Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour)})
	}
	for _, row := range rows {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := casework.SaveAlertMessage(t.Context(), chat.work, chat.channel.ID, workAlertStaffUID, "alert-1"); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	chat.router = gin.New()
	chat.router.POST("/chatbot", func(c *gin.Context) { c.Set("internal_request_id", "fixture"); c.Next() },
		NewPersonalZaloChatbotHandler(&config.Config{EncryptionKey: stockFixtureSigningKey, ChatbotSessionWelcomeMessage: "Bot xin chào"}))
	return chat
}

func (chat *workAlertChat) send(t *testing.T, edit func(*personalZaloChatbotRequest)) *httptest.ResponseRecorder {
	t.Helper()
	req := personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, RequestID: "fixture", TenantID: chat.channel.TenantID,
		ChannelID: chat.channel.ID, AccountExternalID: chat.channel.ExternalID, ThreadType: personalZaloThreadUser, ThreadID: workAlertStaffUID,
		SenderID: workAlertStaffUID, SenderName: "Bình", MessageID: "880001", SentAt: time.Now(), Text: "Cho em xin link shop",
		ZaloReply: &engine.ZaloReply{MessageID: "alert-1"}}
	if edit != nil {
		edit(&req)
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	chat.router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/chatbot", bytes.NewReader(body)))
	return res
}

func (chat *workAlertChat) notes(t *testing.T) []string {
	t.Helper()
	var texts []string
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", chat.work.ID).Pluck("text", &texts).Error; err != nil {
		t.Fatal(err)
	}
	return texts
}

func TestPersonalZaloReplyToWorkAlertNeedsNoKeywordMySQL(t *testing.T) {
	chat := newWorkAlertChat(t)

	res := chat.send(t, nil)

	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Đã ghi chú vào việc #"+chat.work.WorkRef) {
		t.Fatalf("status=%d body=%s", res.Code, res.Body)
	}
	if notes := chat.notes(t); len(notes) != 1 || notes[0] != "Cho em xin link shop" {
		t.Fatalf("notes=%q", notes)
	}
}

func TestPersonalZaloOtherPrivateMessagesKeepTheirFlowMySQL(t *testing.T) {
	chat := newWorkAlertChat(t)
	for _, tc := range []struct {
		name, want string
		edit       func(*personalZaloChatbotRequest)
	}{
		{"a quote of another message", "", func(r *personalZaloChatbotRequest) { r.ZaloReply.MessageID = "something-else" }},
		{"no quote", "", func(r *personalZaloChatbotRequest) { r.ZaloReply = nil }},
		{"the session keyword", `"reply"`, func(r *personalZaloChatbotRequest) { r.Text = "bot ơi" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := chat.send(t, tc.edit)

			if body := res.Body.String(); (body == "") != (tc.want == "") || !strings.Contains(body, tc.want) ||
				strings.Contains(body, "ghi chú") || len(chat.notes(t)) != 0 {
				t.Fatalf("status=%d body=%s notes=%q", res.Code, res.Body, chat.notes(t))
			}
		})
	}
}

func TestPersonalZaloWorkAlertReplyLeavesTheRestOfTheTurnMySQL(t *testing.T) {
	chat := newWorkAlertChat(t)
	now, pairing := time.Now(), personalZaloPairingPrefix+strings.Repeat("a", 42)+"A"
	req := personalZaloChatbotRequest{TenantID: chat.channel.TenantID, ChannelID: chat.channel.ID, AccountExternalID: chat.channel.ExternalID,
		ThreadType: personalZaloThreadUser, ThreadID: workAlertStaffUID, SenderID: workAlertStaffUID, MessageID: "2", SentAt: now,
		Text: "Giá FF901 bao nhiêu\nCho em xin link shop", ZaloReply: &engine.ZaloReply{MessageID: "alert-1"},
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "1", SenderID: workAlertStaffUID, Text: "Giá FF901 bao nhiêu " + pairing, SentAt: now},
			{MessageID: "2", SenderID: workAlertStaffUID, Text: "Cho em xin link shop", SentAt: now},
		}}

	reply, whole, err := answerPersonalZaloWorkAlert(t.Context(), &req, false)

	if err != nil || whole || !strings.Contains(reply, "Đã ghi chú") {
		t.Fatalf("reply=%q whole=%t err=%v", reply, whole, err)
	}
	if notes := chat.notes(t); len(notes) != 1 || notes[0] != "Cho em xin link shop" {
		t.Fatalf("notes=%q", notes)
	}
	if !strings.HasPrefix(req.Text, "Giá FF901 bao nhiêu") || strings.Contains(req.Text, pairing) || req.ZaloReply != nil {
		t.Fatalf("the question to the bot was lost: %+v", req)
	}
}

func TestPersonalZaloGroupStaffQuoteIsRecordedSilentlyMySQL(t *testing.T) {
	chat := newWorkAlertChat(t)
	if err := db.DB.Model(&chat.channel).Update("metadata", `{"personal_zalo_group_reply_enabled":true,"group_staff_call_only":true,"group_assistant_mode":true,"session_timeout_minutes":10,"session_keyword":"bot ơi"}`).Error; err != nil {
		t.Fatal(err)
	}
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	var calls int
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, _ string) (casework.ReplyResult, error) {
		calls++
		if turn.SenderID != workAlertStaffUID || turn.ThreadID != workAlertGroupID || original != "group-line" {
			t.Errorf("turn=%+v original=%q", turn, original)
		}
		return casework.ReplyResult{Matched: true, Work: chat.work,
			Event: models.CustomerCaseEvent{ID: pkg.NewUUID(), CaseID: chat.work.ID, Kind: "followup", Text: turn.Text}}, nil
	}
	text := "đã gửi link shop " + chat.work.WorkRef
	inGroup := func(mentioned bool) func(*personalZaloChatbotRequest) {
		return func(r *personalZaloChatbotRequest) {
			r.SchemaVersion, r.ThreadType, r.ThreadID = "personal-zalo-chatbot-v2", personalZaloThreadGroup, workAlertGroupID
			r.ZaloReply.MessageID, r.BotMentioned, r.Text = "group-line", mentioned, text
		}
	}

	res := chat.send(t, inGroup(false))
	if res.Code != http.StatusNoContent || calls != 1 {
		t.Fatalf("unaddressed quote: status=%d body=%s calls=%d", res.Code, res.Body, calls)
	}
	remembered := false
	keys := db.RedisClient.Scan(t.Context(), 0, "personal_zalo_group_recent:*", 1000).Iterator()
	for keys.Next(t.Context()) {
		lines, err := db.RedisClient.LRange(t.Context(), keys.Val(), 0, -1).Result()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(lines, "\n"), text) {
			remembered = true
			t.Cleanup(func() { db.RedisClient.Del(context.Background(), keys.Val()) })
			break
		}
	}
	if err := keys.Err(); err != nil || !remembered {
		t.Fatalf("the bot lost a line of the group's conversation (%v)", err)
	}
	var alerts int64
	if err := db.DB.Model(&models.NotificationLog{}).Where("tenant_id = ?", chat.channel.TenantID).Count(&alerts).Error; err != nil || alerts != 0 {
		t.Fatalf("a colleague's group note raised %d alerts (%v)", alerts, err)
	}

	chat.send(t, inGroup(true))
	if calls != 1 {
		t.Fatal("a message to the bot was taken as a work note")
	}
}

func TestPersonalZaloStaffQuoteWithoutAnUpdateStaysInTheTurn(t *testing.T) {
	previous := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previous })
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, _, _ string) (casework.ReplyResult, error) {
		if turn.TurnID == "2" {
			return casework.ReplyResult{Matched: true, Event: models.CustomerCaseEvent{ID: "event", Kind: "followup"}}, nil
		}
		return casework.ReplyResult{Matched: true}, nil
	}
	quote := &engine.ZaloReply{MessageID: "group-line"}
	req := personalZaloChatbotRequest{MessageID: "2", SenderID: workAlertStaffUID, Text: "cái này là gì\nđã giao xong", ZaloReply: quote,
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "1", SenderID: workAlertStaffUID, Text: "cái này là gì", ZaloReply: quote},
			{MessageID: "2", SenderID: workAlertStaffUID, Text: "đã giao xong", ZaloReply: quote},
		}}

	matched, outcomes, err := personalZaloRecordStaffQuotedWork(t.Context(), models.Channel{ID: "channel"}, &req, "personal_zalo")

	if err != nil || matched || len(outcomes) != 1 || req.Text != "cái này là gì" {
		t.Fatalf("matched=%t outcomes=%d text=%q err=%v", matched, len(outcomes), req.Text, err)
	}
}

func TestPersonalZaloStaffTalksToGroup(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr, DB: 6}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	req := personalZaloChatbotRequest{ChannelID: pkg.NewUUID(), ThreadType: personalZaloThreadGroup, ThreadID: workAlertGroupID, SenderID: workAlertStaffUID}
	key := personalZaloSessionKey(req)
	for _, tc := range []struct {
		name                          string
		assistant, callOnly, followup bool
		want                          bool
	}{
		{"the bot answers only when called", false, false, false, true},
		{"the bot may answer anyone", true, false, false, false},
		{"staff must call the bot", true, true, false, true},
		{"staff are talking to the bot", true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { client.Del(context.Background(), key, key+personalZaloStaffSuffix) })
			if tc.followup {
				for k, value := range map[string]string{key: "session", key + personalZaloStaffSuffix: personalZaloStaffFollowupValue("session", time.Now().Add(time.Minute))} {
					if err := client.Set(t.Context(), k, value, time.Minute).Err(); err != nil {
						t.Fatal(err)
					}
				}
			}

			got := personalZaloStaffTalksToGroup(t.Context(), req, personalZaloSessionConfig{GroupAssistantMode: tc.assistant, GroupStaffCallOnly: tc.callOnly})

			if got != tc.want {
				t.Fatalf("got %t", got)
			}
		})
	}
}

func TestRememberPersonalZaloRecordedLinesKeepsOnlyWhatLeftTheTurn(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr, DB: 6}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	turn := personalZaloChatbotRequest{ChannelID: pkg.NewUUID(), ThreadType: personalZaloThreadGroup, ThreadID: workAlertGroupID, SenderID: workAlertStaffUID,
		InternbotTurnMessages: []personalZaloRecentMessage{{MessageID: "1", Text: "đã gửi link"}, {MessageID: "2", Text: "trưa ăn gì"}}}
	rest := turn
	rest.InternbotTurnMessages = turn.InternbotTurnMessages[1:]
	key := "personal_zalo_group_recent:" + personalZaloLegacyFlowScope(turn)
	t.Cleanup(func() { client.Del(context.Background(), key) })

	rememberPersonalZaloRecordedLines(t.Context(), personalZaloSessionConfig{GroupAssistantMode: true, SessionTimeoutMinutes: 5}, turn, rest, false)

	lines, err := client.LRange(t.Context(), key, 0, -1).Result()
	if err != nil || len(lines) != 1 || !strings.HasSuffix(lines[0], "(nhân viên): đã gửi link") {
		t.Fatalf("lines=%q err=%v", lines, err)
	}
}

func TestSendPersonalZaloWorkAlertAckGoesToTheSender(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	type message struct{ RecipientID, Text string }
	sent := make(chan message, 1)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got message
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"status":"sent","messageId":"1"}`))
		sent <- got
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	ctx, cancel := context.WithCancel(t.Context())

	sendPersonalZaloWorkAlertAck(ctx, models.Channel{TenantID: "tenant", ID: "bot", ChannelType: "personal_zalo_import", ExternalID: "720001"},
		personalZaloChatbotRequest{ThreadID: workAlertStaffUID, MessageID: "2"}, "Đã ghi chú")
	cancel() // the turn's request ends before the answer is sent

	select {
	case got := <-sent:
		if got.RecipientID != workAlertStaffUID || got.Text != "Đã ghi chú" {
			t.Fatalf("sent %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no answer was sent")
	}
}
