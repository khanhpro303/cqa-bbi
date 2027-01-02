package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Where the channel says so, the bot gives a staff member who has just written by
// hand on the account time to go on before it answers, a staff member as much as
// a guest. The turn that waited is answered.
func TestPersonalZaloLetsStaffGoFirstMySQL(t *testing.T) {
	for name, sender := range map[string]string{"staff": "99112", "guest": "99113"} {
		t.Run(name, func(t *testing.T) {
			chat := newIdleChat(t, `{"casual_full_agent_turns":5,"colleague_quiet_minutes":30,"session_keyword":""}`)
			sample := chat.message()
			var team models.AITeam
			if err := db.DB.Where("tenant_id = ?", sample.TenantID).Take(&team).Error; err != nil {
				t.Fatal(err)
			}
			agent := models.AIAgent{ID: pkg.NewUUID(), TenantID: sample.TenantID, Key: "khach", Name: "Khách", Audience: agents.AudienceCustomer, Runtime: agents.RuntimeNative, Provider: "openai", Model: "fixture",
				SystemPrompt: "Khách.", IsActive: true, Tools: `["search_knowledge"]`, KnowledgeTags: "[]", Options: "{}"}
			for _, row := range []any{&agent, &models.AITeamMember{TeamID: team.ID, AgentID: agent.ID, TenantID: sample.TenantID, Enabled: true}} {
				if err := db.DB.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			var callNames []string
			schema := chat.message().SchemaVersion
			send := func(text string, wrote time.Duration, collected bool) (code int, wait time.Duration, reply string) {
				t.Helper()
				req := chat.message()
				req.Text, req.SenderID, req.ThreadID, req.SchemaVersion = text, sender, sender, schema
				if wrote != 0 {
					req.ManualReplyAt = req.SentAt.Add(-wrote)
				}
				if collected {
					req.TurnMessages = []personalZaloRecentMessage{{MessageID: req.MessageID, SenderID: sender, SentAt: req.SentAt, Text: text}}
				}
				body, err := json.Marshal(req)
				if err != nil {
					t.Fatal(err)
				}
				turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
				turn.Header.Set("X-Request-ID", req.RequestID)
				out := httptest.NewRecorder()
				chat.router.ServeHTTP(out, turn)
				chat.schedule()
				var answer struct {
					Reply string
					Defer struct {
						IdleMS    int64    `json:"idle_ms"`
						CallNames []string `json:"call_names"`
					} `json:"conversation_defer"`
				}
				_ = json.Unmarshal(out.Body.Bytes(), &answer)
				callNames = answer.Defer.CallNames
				return out.Code, time.Duration(answer.Defer.IdleMS) * time.Millisecond, answer.Reply
			}
			const question = "FF800 còn size L không"
			for _, c := range []struct {
				why, text string
				wrote     time.Duration
				held      bool
			}{
				{"staff have just written", question, time.Minute, true},
				{"staff wrote long ago", question, 31 * time.Minute, false},
				{"nobody wrote", question, 0, false},
				{"calls the bot", "bot ơi " + question, time.Minute, false},
			} {
				if code, wait, _ := send(c.text, c.wrote, false); code != http.StatusAccepted || (wait == conversationturn.ContinuationWait) != c.held {
					t.Errorf("%s: %d, waits %v", c.why, code, wait)
				}
				// The gateway hears that CQA weighs what staff write, and the
				// names only while the bot waits for them.
				if want := map[bool][]string{true: {"bot"}, false: {}}[c.held]; callNames == nil || !slices.Equal(callNames, want) {
					t.Errorf("%s: the gateway is told to answer at once to %q", c.why, callNames)
				}
			}
			if code, _, reply := send(question, time.Minute, true); code != http.StatusOK || reply == "" {
				t.Errorf("the turn that waited: %d %q", code, reply)
			}
			// Staff answered it meanwhile: nothing is left for the bot, but what
			// staff write to the bot may be work they give it.
			if code, _, reply := send(question, -time.Minute, true); (code == http.StatusOK && reply != "") != (name == "staff") || name == "guest" && code != http.StatusNoContent {
				t.Errorf("staff answered the turn: %d %q", code, reply)
			}
			// Who wrote at the same moment answered the message before.
			if code, _, reply := send(question, -2*time.Second, true); code != http.StatusOK || reply == "" {
				t.Errorf("staff wrote at the same moment: %d %q", code, reply)
			}
			// Staff wrote before CQA saw the message: the gateway asks for an
			// Internbot draft alone, and is told to wait as for any other.
			schema = personalZaloInternbotProtocol
			if code, wait, _ := send(question, -10*time.Second, false); code != http.StatusAccepted || wait != conversationturn.ContinuationWait || !slices.Equal(callNames, []string{"bot"}) {
				t.Errorf("staff wrote first: %d, %v, %q", code, wait, callNames)
			}
			if code, wait, _ := send("bot ơi "+question, -10*time.Second, false); code != http.StatusAccepted || wait != time.Second {
				t.Errorf("staff wrote first, calls the bot: %d, %v", code, wait)
			}
			if code, _, _ := send("cho gặp nhân viên", -10*time.Second, false); code != http.StatusNoContent {
				t.Errorf("asks for the staff who just wrote: %d", code)
			}
			schema = chat.message().SchemaVersion
			if code, _, reply := send("bot ơi "+question, -10*time.Second, true); code != http.StatusOK || reply == "" {
				t.Errorf("the turn that calls the bot: %d %q", code, reply)
			}
			if err := db.DB.Model(&models.Channel{}).Where("id = ?", sample.ChannelID).Update("metadata", `{"casual_full_agent_turns":5}`).Error; err != nil {
				t.Fatal(err)
			}
			if code, wait, _ := send(question, time.Minute, false); code != http.StatusAccepted || wait == conversationturn.ContinuationWait || callNames != nil {
				t.Errorf("the channel does not wait: %d, %v, %q", code, wait, callNames)
			}
			schema = personalZaloInternbotProtocol
			if code, _, _ := send(question, -10*time.Second, false); code != http.StatusNoContent {
				t.Errorf("the channel does not wait, staff wrote first: %d", code)
			}
		})
	}
}

// A complaint is always recorded, also one that answers a message and one that
// staff answered by hand first. Only then is the customer not told of it.
func TestPersonalZaloComplaintWaitsForStaffMySQL(t *testing.T) {
	const sender = "99113"
	chat := newIdleChat(t, `{"casual_full_agent_turns":5,"colleague_quiet_minutes":30,"session_keyword":""}`)
	sample := chat.message()
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"model":"classifier","choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, engine.ZaloProductDefectLabel)
	}))
	t.Cleanup(classifier.Close)
	elsewhere := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == strings.TrimPrefix(classifier.URL, "http://") {
			return (&http.Transport{}).RoundTrip(r)
		}
		return elsewhere.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = elsewhere })
	for key, value := range map[string]string{
		ai.ProviderAPIKeySettingKey("openrouter"):                       "key",
		ai.ProviderBaseURLSettingKey("openrouter"):                      classifier.URL + "/v1",
		engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier: `{"provider":"openrouter","model":"classifier"}`,
	} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: sample.TenantID, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	recorded := func() (n int64) {
		db.DB.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ?", sample.TenantID).Count(&n)
		return n
	}
	for _, answered := range []bool{false, true} {
		req := chat.message()
		req.Text, req.SenderID, req.ThreadID = "nón của em bị nứt", sender, sender
		req.ZaloReply = &engine.ZaloReply{MessageID: "7001", ReplyMessageID: req.MessageID, Text: "Dạ anh cần gì ạ"}
		req.ManualReplyAt = req.SentAt.Add(-time.Minute)
		send := func() (int, string) {
			t.Helper()
			body, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
			turn.Header.Set("X-Request-ID", req.RequestID)
			out := httptest.NewRecorder()
			chat.router.ServeHTTP(out, turn)
			chat.schedule()
			return out.Code, out.Body.String()
		}
		before := recorded()
		if code, body := send(); code != http.StatusAccepted || !strings.Contains(body, `"call_names":["bot"]`) || recorded() != before {
			t.Fatalf("answered %v: %d %s, %d events before staff had time", answered, code, body, recorded()-before)
		}
		req.TurnMessages = []personalZaloRecentMessage{{MessageID: req.MessageID, SenderID: sender, SentAt: req.SentAt, Text: req.Text}}
		if answered {
			req.ManualReplyAt = req.SentAt.Add(time.Minute)
		}
		code, body := send()
		if told := code == http.StatusOK && strings.Contains(body, personalZaloCaseRecorded); recorded() <= before || told == answered || answered && code != http.StatusNoContent {
			t.Fatalf("answered %v: %d %s, %d events", answered, code, body, recorded()-before)
		}
	}
}

func TestValidateColleagueQuiet(t *testing.T) {
	for raw, ok := range map[string]bool{`{}`: true, `{"colleague_quiet_minutes":0}`: true, `{"colleague_quiet_minutes":30}`: true, `{"colleague_quiet_minutes":180}`: true,
		`{"colleague_quiet_minutes":181}`: false, `{"colleague_quiet_minutes":-1}`: false, `{"colleague_quiet_minutes":1.5}`: false, `{"colleague_quiet_minutes":"30"}`: false} {
		var metadata map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
			t.Fatal(err)
		}
		if err := validateColleagueQuiet(metadata); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
