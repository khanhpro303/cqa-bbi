package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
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
			send := func(text string, wrote time.Duration, collected bool) (code int, wait time.Duration, reply string) {
				t.Helper()
				req := chat.message()
				req.Text, req.SenderID, req.ThreadID = text, sender, sender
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
				if !slices.Equal(callNames, []string{"bot"}) {
					t.Errorf("%s: the gateway is told to answer at once to %q", c.why, callNames)
				}
			}
			if code, _, reply := send(question, time.Minute, true); code != http.StatusOK || reply == "" {
				t.Errorf("the turn that waited: %d %q", code, reply)
			}
			if err := db.DB.Model(&models.Channel{}).Where("id = ?", sample.ChannelID).Update("metadata", `{"casual_full_agent_turns":5}`).Error; err != nil {
				t.Fatal(err)
			}
			if code, wait, _ := send(question, time.Minute, false); code != http.StatusAccepted || wait == conversationturn.ContinuationWait || callNames != nil {
				t.Errorf("the channel does not wait: %d, %v, %q", code, wait, callNames)
			}
		})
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
