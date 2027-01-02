package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	intakeStaffZalo    = "10002"
	intakeCustomerZalo = "20001"
)

// oaChat is an OA with one staff member and one verified customer, whose
// agents run on a recording runtime. Messages go through the whole worker.
type oaChat struct {
	assistantChat
	redis   *redis.Client
	runtime *recordingRuntime
	said    []string
	oa, key string
	cfg     *config.Config
}

func newOAChat(t *testing.T, metadata string) *oaChat {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	f := &oaChat{assistantChat: newAssistantChat(t, models.Channel{ChannelType: "zalo_oa", AutoReplyEnabled: true}),
		key: "12345678901234567890123456789012", oa: strconv.FormatInt(time.Now().UnixNano(), 10), runtime: &recordingRuntime{text: "Dạ."}}
	client, saved := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient, f.redis = client, client
	t.Cleanup(func() { db.RedisClient = saved; _ = client.Close() })
	tables := []any{&models.AITeamMember{}, &models.AITeam{}, &models.AIAgent{}, &models.Message{}, &models.Conversation{}, &models.ZaloCustomer{}}
	if err := f.db.AutoMigrate(append(tables, &models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.CRMGroup{}, &models.ERPEndpoint{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range tables {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	if err := f.db.Create(&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ZaloUserID: intakeCustomerZalo, Name: "Shop An Phát", CustomerCode: "S001", Status: "approved"}).Error; err != nil {
		t.Fatal(err)
	}
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+f.oa+`","access_token":"x"}`), f.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: f.oa, CredentialsEncrypted: credentials, Metadata: metadata}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.AIAgent{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"runtime": agents.RuntimeNative, "provider": "openai",
		"model": "fixture", "system_prompt": "Bạn là trợ lý."}).Error; err != nil {
		t.Fatal(err)
	}
	agents.RegisterRuntime(agents.RuntimeNative, f.runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, nil) })
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "127.0.0.1:") {
			return transport.RoundTrip(r)
		}
		if r.URL.Host != "openapi.zalo.me" {
			return nil, fmt.Errorf("no network in this test: %s", r.URL)
		}
		if strings.Contains(r.URL.Path, "/message") {
			var sent struct {
				Message struct{ Text string }
			}
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				return nil, err
			}
			f.said = append(f.said, sent.Message.Text)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"` + pkg.NewUUID() + `"}}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	f.cfg = &config.Config{EncryptionKey: f.key, ChatbotSessionKeyword: "chào bull", ChatbotSessionEndKeyword: "tạm biệt",
		ChatbotSessionWelcomeMessage: "Chào bạn", ChatbotSessionGoodbyeMessage: "Hẹn gặp lại", ChatbotSessionTimeout: 30}
	return f
}

func (f *oaChat) set(t *testing.T, key, value string) {
	t.Helper()
	if err := f.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
		t.Fatal(err)
	}
}

// message is a signed 1:1 text that sender writes to the OA now.
func (f *oaChat) message(sender, text string) ZaloWebhookPayload {
	p := ZaloWebhookPayload{AppID: "app", OAID: f.oa, EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
	p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = sender, f.oa, pkg.NewUUID(), text
	return p
}

// deliver runs the worker on p and returns what the agent was asked and what
// the OA said because of it.
func (f *oaChat) deliver(t *testing.T, p ZaloWebhookPayload) (asked []string, said []string) {
	t.Helper()
	task, err := NewZaloWebhookTask(p)
	if err != nil {
		t.Fatal(err)
	}
	f.runtime.inputs, f.said = nil, nil
	if err := HandleZaloWebhookTask(f.cfg, engine.NewLangflowClient(f.cfg), nil)(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	for _, in := range f.runtime.inputs {
		asked = append(asked, in.Input)
	}
	return asked, f.said
}

func (f *oaChat) closeChat(sender string) {
	_ = engine.ClearSessionState(context.Background(), engine.BuildSessionKey(f.channel.ID, sender, ""))
}

// The opening keyword works as the switch says: alone it always opens with the
// welcome; with a question after it, or left empty, only where it is on.
func TestZaloOAOpensByTheSharedRulesMySQL(t *testing.T) {
	const question = "chào bull ơi, LS2 FF800 còn size L không"
	for _, c := range []struct {
		name, metadata, sender, text string
		answered                     []string // modes in which the agent reads it
		said                         string   // what the OA says instead, in every mode
	}{
		{"staff, keyword and question", `{"session_keyword":"chào bull"}`, intakeStaffZalo, question, []string{"staff", "all"}, ""},
		{"customer, keyword and question", `{"session_keyword":"chào bull"}`, intakeCustomerZalo, question, []string{"all"}, ""},
		{"staff without the keyword", `{"session_keyword":"chào bull"}`, intakeStaffZalo, "FF800 còn size L không", nil, ""},
		{"customer without the keyword", `{"session_keyword":"chào bull"}`, intakeCustomerZalo, "FF800 còn size L không", nil, ""},
		{"keyword alone", `{"session_keyword":"chào bull"}`, intakeCustomerZalo, "Chào Bull", nil, "Chào bạn"},
		{"the default keyword alone", `{}`, intakeStaffZalo, "chào bull", nil, "Chào bạn"},
		{"no keyword set", `{}`, intakeCustomerZalo, "FF800 còn size L không", []string{"all"}, ""},
		{"goodbye to a closed chat", `{}`, intakeCustomerZalo, "tạm biệt", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newOAChat(t, c.metadata)
			t.Cleanup(func() { f.closeChat(c.sender) })
			for _, mode := range []string{"", "off", "staff", "all"} {
				f.closeChat(c.sender)
				f.set(t, intake.SessionSetting, mode)
				if c.said == "Chào bạn" && c.metadata == "{}" && mode == "all" {
					continue // an OA without a keyword has no welcome of its own
				}
				asked, said := f.deliver(t, f.message(c.sender, c.text))
				if want := slices.Contains(c.answered, mode); (len(asked) == 1) != want || len(asked) > 1 {
					t.Fatalf("mode %q: the agent was asked %q, want an answer: %v", mode, asked, want)
				}
				if len(asked) == 1 && !strings.Contains(asked[0], c.text) {
					t.Errorf("mode %q: the agent read %q", mode, asked[0])
				}
				if c.said != "" && !slices.Equal(said, []string{c.said}) || (len(asked) == 0 && c.said == "" && len(said) > 0) {
					t.Errorf("mode %q: said %q", mode, said)
				}
			}
		})
	}
}

// classifies answers the classifier's calls with what label makes of each.
func (f *oaChat) classifies(t *testing.T, label func(request string) string) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", f.key)
	t.Setenv("JWT_SECRET", f.key)
	t.Setenv("DB_PASSWORD", "test-db-password")
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"model":"classifier","choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`, label(string(request)))
	}))
	t.Cleanup(classifier.Close)
	f.set(t, ai.ProviderAPIKeySettingKey("openrouter"), "key")
	f.set(t, ai.ProviderBaseURLSettingKey("openrouter"), classifier.URL+"/v1")
	f.set(t, engine.AITaskModelSettingPrefix+engine.PromptIntentClassifier, `{"provider":"openrouter","model":"classifier"}`)
}

// A complaint written after the keyword is recorded as before; where the switch
// is on it also opens the chat, so the customer hears about it and can go on.
func TestZaloOAComplaintAfterTheKeywordOpensMySQL(t *testing.T) {
	f := newOAChat(t, `{"session_keyword":"chào bull"}`)
	t.Cleanup(func() { f.closeChat(intakeCustomerZalo) })
	label := engine.ZaloProductDefectLabel
	f.classifies(t, func(string) string { return label })
	for _, c := range []struct {
		mode, text string
		heard      bool
	}{
		{"off", "chào bull, nón của em bị bung kính", false},
		{"all", "nón của em bị bung kính", false},
		{"all", "chào bull, nón của em bị bung kính", true},
	} {
		f.closeChat(intakeCustomerZalo)
		f.set(t, intake.SessionSetting, c.mode)
		var before, after int64
		f.db.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ?", f.tenant).Count(&before)
		asked, said := f.deliver(t, f.message(intakeCustomerZalo, c.text))
		f.db.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ?", f.tenant).Count(&after)
		if after <= before || len(asked) != 0 {
			t.Fatalf("%s %q: %d new events, the agent was asked %q", c.mode, c.text, after-before, asked)
		}
		if heard := len(said) == 1 && strings.Contains(said[0], "em đã ghi nhận"); heard != c.heard || (!heard && len(said) != 0) {
			t.Fatalf("%s %q: said %q", c.mode, c.text, said)
		}
		label = engine.ZaloProductOtherLabel
		if asked, _ := f.deliver(t, f.message(intakeCustomerZalo, "mua hôm qua ạ")); (len(asked) == 1) != c.heard {
			t.Fatalf("%s %q: then the agent was asked %q", c.mode, c.text, asked)
		}
		label = engine.ZaloProductDefectLabel
	}
}

// An OA without a keyword keeps the default one as a way to call the bot in a
// group, whatever the switch says: only its 1:1 chats stop needing one.
func TestZaloOAGroupKeepsTheDefaultKeywordMySQL(t *testing.T) {
	f := newOAChat(t, `{}`)
	if err := f.db.AutoMigrate(&models.CRMGroupEmployee{}); err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel.ID, ZaloGroupID: "g-" + f.oa, Name: "Đại lý", CustomerCode: "S001"}
	if err := f.db.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Delete(&group) })
	key := engine.BuildSessionKey(f.channel.ID, intakeCustomerZalo, group.ZaloGroupID)
	t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), key) })
	for _, mode := range []string{"off", "staff", "all"} {
		f.set(t, intake.SessionSetting, mode)
		for text, want := range map[string][]string{"chào bull": {"Chào bạn"}, "FF800 còn size L không": nil} {
			_ = engine.ClearSessionState(t.Context(), key)
			p := f.message(intakeCustomerZalo, text)
			p.EventName, p.Recipient.ID = "user_send_group_text", group.ZaloGroupID
			if asked, said := f.deliver(t, p); len(asked) != 0 || !slices.Equal(said, want) {
				t.Errorf("%s %q: the agent was asked %q, the OA said %q, want %q", mode, text, asked, said, want)
			}
		}
	}
}

// Where the switch is on, a chat that was closed and opened again goes on from
// what was said before: the bot's question, and what a staff member typed on
// the OA. Who wrote is told apart, for staff, a customer and a guest alike.
func TestZaloOAReadsTheChatAcrossSessionsMySQL(t *testing.T) {
	const guestZalo = "30001"
	for _, c := range []struct {
		name, sender, who string
		on                []string
	}{
		{"staff", intakeStaffZalo, chatmemory.SenderLabel(true), []string{"staff", "all"}},
		{"customer", intakeCustomerZalo, chatmemory.SenderLabel(false), []string{"all"}},
		{"guest", guestZalo, chatmemory.SenderLabel(false), []string{"all"}},
	} {
		for _, mode := range []string{"off", "staff", "all"} {
			t.Run(c.name+" "+mode, func(t *testing.T) {
				f := newOAChat(t, `{"session_keyword":"chào bull","guest_access_mode":"knowledge"}`)
				if err := f.db.AutoMigrate(&models.ChatSession{}, &models.ChatSessionDeletion{}, &models.ChatCustomerProfile{}); err != nil {
					t.Fatal(err)
				}
				observer := zalotoken.SentObserver
				f.cfg.ChatMemory.Enabled, zalotoken.SentObserver = true, chatmemory.RecordOutbound
				chatmemory.SetEnabled(true)
				t.Cleanup(func() {
					f.closeChat(c.sender)
					chatmemory.SetEnabled(false)
					zalotoken.SentObserver = observer
					f.db.Where("tenant_id = ?", f.tenant).Delete(&models.ChatSession{})
				})
				f.set(t, intake.SessionSetting, "all")
				f.set(t, intake.HistorySetting, mode)
				long := "FF800 có màu nào?\n" + strings.Repeat("Mình cần cho 3 cửa hàng. ", 80) + "Giao trước thứ Sáu."
				f.runtime.text = "Dạ bạn lấy màu nào ạ?"
				opening := f.message(c.sender, "chào bull, "+long)
				if asked, _ := f.deliver(t, opening); len(asked) != 1 {
					t.Fatalf("the agent was asked %q", asked)
				}
				if err := chatmemory.RecordZaloOALine(t.Context(), chatmemory.GroupLine{TenantID: f.tenant, ChannelID: f.channel.ID, ZaloUserID: c.sender,
					Staff: true, Outbound: true, Inbound: chatmemory.Inbound{MessageID: pkg.NewUUID(), Text: "Mẫu đen còn 2 nón nha", SentAt: time.Now()}}); err != nil {
					t.Fatal(err)
				}
				f.closeChat(c.sender)
				if asked, _ := f.deliver(t, f.message(c.sender, "chào bull, màu đen nha")); len(asked) != 1 {
					t.Fatalf("then the agent was asked %q", asked)
				}
				got := f.runtime.inputs[0].History
				if !slices.Contains(c.on, mode) {
					// A guest's agent keeps its own record of their chat, as before:
					// each message cut short, nothing of what staff typed.
					var before []chatmemory.RecentTurn
					if c.sender == guestZalo {
						before = []chatmemory.RecentTurn{{Speaker: c.who, Text: string([]rune("chào bull, " + long)[:1200]) + "…"}, {Speaker: "Bot", Text: "Dạ bạn lấy màu nào ạ?"}}
					}
					if !slices.Equal(got, before) {
						t.Errorf("read %q of the closed session, want %q", got, before)
					}
				} else if want := []chatmemory.RecentTurn{{Speaker: c.who, Text: "chào bull, " + long}, {Speaker: "Bot", Text: "Dạ bạn lấy màu nào ạ?"}, {Speaker: "Nhân viên", Text: "Mẫu đen còn 2 nón nha"}}; !slices.Equal(got, want) {
					t.Errorf("read %q, want %q", got, want)
				}
				// A quote is whole for staff as before, for others with the switch.
				quoting := f.message(c.sender, "như này nha")
				quoting.Message.QuoteMsgID = opening.Message.MsgID
				asked, _ := f.deliver(t, quoting)
				if len(asked) != 1 {
					t.Fatalf("with a quote the agent was asked %q", asked)
				}
				prompt := f.runtime.inputs[0].SystemPrompt + asked[0]
				if whole := strings.Contains(prompt, "Giao trước thứ Sáu."); whole != (c.sender == intakeStaffZalo || mode == "all") {
					t.Errorf("the whole quote was read: %v", whole)
				}
			})
		}
	}
}
