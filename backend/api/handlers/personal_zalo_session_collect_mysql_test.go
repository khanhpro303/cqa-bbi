package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// idleChat plays one personal Zalo chat through the real handler, with the
// idle checks that the handler itself schedules, on a clock that only wait
// moves.
type idleChat struct {
	t         *testing.T
	message   func() personalZaloChatbotRequest
	writtenAt time.Time // when the next messages were sent; zero: just now
	key       string
	router    *gin.Engine
	close     asynq.HandlerFunc
	inspector *asynq.Inspector
	now       time.Duration // since the real clock
	due       map[string]time.Duration
	payloads  map[string][]byte
	// said holds the idle goodbyes that reached the chat.
	said      []string
	idleSince time.Time
	gateway   string // what the gateway answers to a goodbye
	working   func() // runs while the agent answers
	runs      int
	read      agents.RunInput // what the agent was given last
}

const idleChatGoodbye = "Em xin phép đóng phiên ạ."

func newIdleChat(t *testing.T, metadata string) *idleChat {
	t.Helper()
	f := newChatFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	botAnswers(t, channel, metadata)
	team, agent := pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.AIAgent{ID: agent, TenantID: f.tenant, Key: "noi-bo", Name: "Nội bộ", Audience: agents.AudienceStaff, Runtime: agents.RuntimeNative, Provider: "openai", Model: "fixture",
			SystemPrompt: "Nội bộ.", IsActive: true, Tools: "[]", KnowledgeTags: "[]", Options: "{}"},
		&models.AITeam{ID: team, TenantID: f.tenant, Name: "Nội bộ", IsActive: true, Options: "{}"},
		&models.AITeamMember{TeamID: team, AgentID: agent, TenantID: f.tenant, Enabled: true},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Update("ai_team_id", team).Error; err != nil {
		t.Fatal(err)
	}
	chat := &idleChat{t: t, due: map[string]time.Duration{}, payloads: map[string][]byte{}, gateway: "sent"}
	last := 700
	chat.message = func() personalZaloChatbotRequest {
		last++
		req := message("99112")
		req.MessageID = strconv.Itoa(last)
		req.SupportsInternbot, req.SupportsTurnCollection, req.TurnCollectionMode = true, true, "chatbot"
		return req
	}
	chat.key = personalZaloSessionKey(chat.message())
	t.Cleanup(func() { _ = db.RedisClient.Del(context.Background(), chat.key).Err() })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/accounts" {
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "gateway-account", TenantID: f.tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ZaloUID: channel.ExternalID, Status: "connected",
			}}})
			return
		}
		var body personalZaloSessionNotice
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.WhileCollecting || body.SenderID != "99112" {
			t.Errorf("a goodbye must not go out while its person is writing: %+v, %v", body, err)
		}
		if chat.gateway == "sent" {
			chat.said = append(chat.said, body.Text)
			chat.idleSince, _ = time.Parse(time.RFC3339Nano, body.IdleSince)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": chat.gateway})
	}))
	t.Cleanup(server.Close)
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != strings.TrimPrefix(server.URL, "http://") {
			return nil, errors.New("no network in this test")
		}
		return transport.RoundTrip(r)
	})
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(_ context.Context, in agents.RunInput) (agents.RunResult, error) {
		chat.runs++
		chat.read = in
		if chat.working != nil {
			chat.working()
		}
		return agents.RunResult{Text: "Em kiểm tra rồi ạ."}, nil
	}))
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	cfg := *f.cfg
	cfg.PersonalZaloGatewayBaseURL, cfg.RedisURL = server.URL, "redis://"+os.Getenv("TEST_REDIS_ADDR")+"/12"
	queue := asynq.RedisClientOpt{Addr: os.Getenv("TEST_REDIS_ADDR"), DB: 12}
	chat.inspector = asynq.NewInspector(queue)
	t.Cleanup(func() {
		http.DefaultTransport = transport
		agents.RegisterRuntime(agents.RuntimeNative, old)
		_ = chat.inspector.Close()
	})
	handler := newPersonalZaloChatbotHandler(&cfg, time.Now)
	gin.SetMode(gin.TestMode)
	chat.router = gin.New()
	chat.router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	chat.close = HandlePersonalZaloSessionTimeoutTask(&cfg)
	return chat
}

// send delivers text, alone (the backend may ask to collect more) or as the
// turn that was collected, and returns the HTTP status and the reply.
func (c *idleChat) send(text string, collected bool) (int, string) {
	c.t.Helper()
	req := c.message()
	req.Text = text
	if !c.writtenAt.IsZero() {
		req.SentAt = c.writtenAt
	}
	if collected {
		req.TurnMessages = []personalZaloRecentMessage{{MessageID: req.MessageID, SenderID: req.SenderID, SentAt: req.SentAt, Text: text}}
	}
	body, err := json.Marshal(req)
	if err != nil {
		c.t.Fatal(err)
	}
	turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
	turn.Header.Set("X-Request-ID", req.RequestID)
	out := httptest.NewRecorder()
	c.router.ServeHTTP(out, turn)
	c.schedule()
	var answer struct{ Reply string }
	_ = json.Unmarshal(out.Body.Bytes(), &answer)
	return out.Code, answer.Reply
}

// schedule takes over the idle checks the handler queued.
func (c *idleChat) schedule() {
	c.t.Helper()
	tasks, err := c.inspector.ListScheduledTasks("default", asynq.PageSize(1000))
	if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
		c.t.Fatal(err)
	}
	for _, task := range tasks {
		var payload workers.PersonalZaloSessionTimeoutPayload
		if json.Unmarshal(task.Payload, &payload) != nil || payload.SessionKey != c.key {
			continue
		}
		c.due[task.ID], c.payloads[task.ID] = c.now+time.Until(task.NextProcessAt).Round(time.Second), task.Payload
		if err := c.inspector.DeleteTask("default", task.ID); err != nil {
			c.t.Fatal(err)
		}
	}
}

// wait lets d pass in silence: the session runs down, and every idle check
// that falls due runs at its moment.
func (c *idleChat) wait(d time.Duration) {
	c.t.Helper()
	until := c.now + d
	for {
		next, at := "", until
		for id, due := range c.due {
			if due <= at {
				next, at = id, due
			}
		}
		if passed := max(at-c.now, 0); passed > 0 {
			switch left := db.RedisClient.PTTL(c.t.Context(), c.key).Val(); {
			case left <= 0:
			case left <= passed:
				db.RedisClient.Del(c.t.Context(), c.key)
			default:
				db.RedisClient.PExpire(c.t.Context(), c.key, left-passed)
			}
			c.now = at
		}
		if next == "" {
			return
		}
		payload := c.payloads[next]
		delete(c.due, next)
		if err := c.close(c.t.Context(), asynq.NewTask(workers.TypePersonalZaloSessionTimeout, payload)); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *idleChat) session() string {
	c.t.Helper()
	id, err := db.RedisClient.Get(c.t.Context(), c.key).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		c.t.Fatal(err)
	}
	return id
}

// The bot waits up to seven minutes for the rest of what a person is writing.
// A chat they write in is not idle meanwhile: the session stays, nobody is
// told goodbye, and the bot answers in the same conversation.
func TestPersonalZaloSessionOutlivesCollectionMySQL(t *testing.T) {
	for name, keyword := range map[string]string{"with an opening keyword": "chào bot", "without one": ""} {
		t.Run(name, func(t *testing.T) {
			chat := newIdleChat(t, `{"casual_full_agent_turns":5,"session_keyword":"`+keyword+`","session_timeout_minutes":5,"session_timeout_notice":true,"session_timeout_message":"`+idleChatGoodbye+`"}`)
			open := func() string {
				t.Helper()
				if keyword == "" {
					if code, reply := chat.send("đơn hôm nay thế nào", true); code != http.StatusOK || reply == "" {
						t.Fatalf("opening turn: %d %q", code, reply)
					}
				} else if code, _ := chat.send(keyword, false); code != http.StatusOK {
					t.Fatalf("opening keyword: %d", code)
				}
				id := chat.session()
				if id == "" {
					t.Fatal("no session is open")
				}
				return id
			}

			// Written ten seconds before the close, collected for as long as it may be.
			first := open()
			chat.wait(5*time.Minute - 10*time.Second)
			if code, _ := chat.send("kiểm tra giúp anh mấy mã này:", false); code != http.StatusAccepted {
				t.Fatalf("the message is not collected: %d", code)
			}
			chat.wait(conversationturn.MaxWait)
			if len(chat.said) != 0 || chat.session() != first {
				t.Fatalf("while collecting: said %q, session %q, want %q", chat.said, chat.session(), first)
			}
			runs := chat.runs
			if code, reply := chat.send("kiểm tra giúp anh mấy mã này:\nFF901", true); code != http.StatusOK || reply == "" || chat.runs != runs+1 {
				t.Fatalf("the collected turn: %d %q, %d runs", code, reply, chat.runs-runs)
			}
			if chat.session() != first {
				t.Error("the collected turn is answered in another session")
			}

			// Then silence closes it, once, after the channel's own five minutes.
			// (The queue keeps whole seconds.)
			chat.wait(5*time.Minute - 2*time.Second)
			if len(chat.said) != 0 || chat.session() != first {
				t.Errorf("closed too early: said %q", chat.said)
			}
			chat.wait(2 * time.Second)
			if !slices.Equal(chat.said, []string{idleChatGoodbye}) || chat.session() != "" {
				t.Errorf("silence: said %q, session %q", chat.said, chat.session())
			}
			chat.wait(time.Hour)
			if len(chat.said) != 1 {
				t.Errorf("said goodbye again: %q", chat.said)
			}

			// A message whose turn never comes back (staff took over the chat)
			// does not leave the session open for good.
			chat.said = nil
			open()
			chat.wait(5*time.Minute - 10*time.Second)
			before := time.Now()
			if code, _ := chat.send("chờ em chút...", false); code != http.StatusAccepted {
				t.Fatalf("the message is not collected: %d", code)
			}
			after := time.Now()
			chat.wait(20 * time.Minute)
			if len(chat.said) != 1 || chat.session() != "" {
				t.Errorf("a turn that never came: said %q, session %q", chat.said, chat.session())
			}
			// Whoever took over answered after that message.
			if chat.idleSince.Before(before.Truncate(time.Millisecond)) || chat.idleSince.After(after) {
				t.Errorf("idle since %s, want when the last message came, %s", chat.idleSince, before)
			}
		})
	}
}

// The wait for silence starts when the bot has answered, not when it started:
// a slow answer never finds its session closed.
func TestPersonalZaloSessionOutlivesSlowTurnMySQL(t *testing.T) {
	chat := newIdleChat(t, `{"casual_full_agent_turns":5,"session_keyword":"chào bot","session_timeout_minutes":1,"session_timeout_notice":true,"session_timeout_message":"`+idleChatGoodbye+`"}`)
	if code, _ := chat.send("chào bot", false); code != http.StatusOK {
		t.Fatalf("opening keyword: %d", code)
	}
	first := chat.session()
	chat.wait(50 * time.Second)
	chat.working = func() {
		chat.schedule()
		chat.wait(3 * time.Minute)
	}
	if code, reply := chat.send("báo cáo doanh thu", true); code != http.StatusOK || reply == "" {
		t.Fatalf("slow turn: %d %q", code, reply)
	}
	if len(chat.said) != 0 || chat.session() != first {
		t.Fatalf("closed under the bot's hands: said %q, session %q, want %q", chat.said, chat.session(), first)
	}
	chat.working = nil
	chat.wait(58 * time.Second)
	if len(chat.said) != 0 || chat.session() != first {
		t.Errorf("closed before the minute after the answer: said %q", chat.said)
	}
	chat.wait(2 * time.Second)
	if len(chat.said) != 1 || chat.session() != "" {
		t.Errorf("silence after the answer: said %q, session %q", chat.said, chat.session())
	}
}

// What the person wrote before the close reaches CQA after it, and the goodbye
// has not gone out: the chat goes on as if it had not been closed.
func TestPersonalZaloSessionComesBackFromAnUnsentGoodbyeMySQL(t *testing.T) {
	chat := newIdleChat(t, `{"casual_full_agent_turns":5,"session_keyword":"chào bot","session_end_keyword":"tạm biệt","session_goodbye_message":"Hẹn gặp lại","session_timeout_minutes":5,"session_timeout_notice":true,"session_timeout_message":"`+idleChatGoodbye+`"}`)
	chat.gateway = "skipped_busy"
	if code, _ := chat.send("chào bot", false); code != http.StatusOK {
		t.Fatalf("opening keyword: %d", code)
	}
	first := chat.session()
	chat.writtenAt = time.Now()
	time.Sleep(2 * time.Millisecond)
	chat.wait(5 * time.Minute)
	if len(chat.said) != 0 || chat.session() != "" {
		t.Fatalf("said %q in a busy chat, session %q", chat.said, chat.session())
	}
	if code, _ := chat.send("còn mã FF901 không", false); code != http.StatusAccepted {
		t.Fatalf("the waiting message: %d", code)
	}
	chat.gateway = "sent"
	chat.wait(conversationturn.ShortWait)
	if code, reply := chat.send("còn mã FF901 không", true); code != http.StatusOK || reply == "" || chat.session() != first {
		t.Fatalf("the waiting message is not answered in its session: %d %q, session %q, want %q", code, reply, chat.session(), first)
	}

	chat.writtenAt = time.Time{}

	// The end keyword still ends it at once, for good.
	if code, _ := chat.send("tạm biệt", false); code != http.StatusOK || chat.session() != "" {
		t.Fatalf("end keyword: %d, session %q", code, chat.session())
	}
	chat.wait(time.Hour)
	if code, _ := chat.send("còn mã FF901 không", true); code != http.StatusNoContent || len(chat.said) != 0 {
		t.Errorf("after the end keyword: %d, said %q", code, chat.said)
	}

	// What is written after the close starts anew, goodbye or not.
	if code, _ := chat.send("chào bot", false); code != http.StatusOK {
		t.Fatalf("opening keyword: %d", code)
	}
	chat.gateway = "skipped_busy"
	chat.wait(5 * time.Minute)
	if code, _ := chat.send("còn mã FF901 không", true); code != http.StatusNoContent || chat.session() != "" {
		t.Errorf("written after the close: %d, session %q", code, chat.session())
	}
	chat.gateway = "sent"

	// Told goodbye, the person opens the chat again as usual.
	if code, _ := chat.send("chào bot", false); code != http.StatusOK {
		t.Fatalf("opening keyword: %d", code)
	}
	chat.wait(5 * time.Minute)
	if len(chat.said) != 1 {
		t.Fatalf("silence: said %q", chat.said)
	}
	if code, _ := chat.send("còn mã FF901 không", true); code != http.StatusNoContent || chat.session() != "" {
		t.Errorf("after the goodbye: %d, session %q", code, chat.session())
	}
}
