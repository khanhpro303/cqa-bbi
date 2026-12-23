package workers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

type sentNotice struct{ channel, recipient, delivery, text string }

// noticeChat is an assistantChat whose staff member gave work in the chat;
// send says what Zalo answers.
type noticeChat struct {
	assistantChat
	store agenttask.Store
	task  models.AgentTask
	sent  *[]sentNotice
	send  *error
}

func newNoticeChat(t *testing.T, channel models.Channel) noticeChat {
	t.Helper()
	f := noticeChat{assistantChat: newAssistantChat(t, channel), sent: new([]sentNotice), send: new(error)}
	if err := f.db.AutoMigrate(&models.AIAgent{}, &models.AIAgentRevision{}, &models.AgentTask{}, &models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.OrderAction{}, &models.SalesMissionQuestion{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentTask{}, &models.AgentTaskEvent{}, &models.AIAgent{}, &models.OrderAction{}, &models.SalesMissionQuestion{}} {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	if channel.ChannelType != "zalo_oa" {
		if err := f.db.Create(&models.PersonalZaloThreadApproval{ChannelID: f.channel.ID, AccountExternalID: f.channel.ExternalID,
			ThreadType: "user", ThreadID: "10001", Status: "approved", Present: true, FirstSeenAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.db.Where("channel_id = ?", f.channel.ID).Delete(&models.PersonalZaloThreadApproval{}) })
	}
	previous := sendStaffChatText
	sendStaffChatText = func(_ context.Context, _ *config.Config, ch models.Channel, recipient, delivery, text string) error {
		*f.sent = append(*f.sent, sentNotice{ch.ID, recipient, delivery, text})
		return *f.send
	}
	t.Cleanup(func() { sendStaffChatText = previous })
	f.store = agenttask.Store{DB: f.db}
	assistant, err := agents.SavePersonalAgent(t.Context(), f.tenant, f.staff, agents.Agent{Name: "Kho", Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là Kho", IsActive: true}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if f.task, err = f.store.CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: assistant.ID, OwnerUserID: f.staff,
		NoticeChannelID: f.channel.ID, Title: "Đếm kho", Goal: "Đếm kho Quận 7"}, f.staff, agenttask.DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	f.ask(t)
	return f
}

func (f noticeChat) ask(t *testing.T) {
	t.Helper()
	if _, ok, err := f.store.Claim(t.Context(), f.tenant, f.task.ID, time.Now(), time.Minute); err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if _, err := f.store.Ask(t.Context(), f.tenant, f.task.ID, "agent:x", agenttask.Question{Kind: agenttask.AskQuestion, Text: "Đếm cả hàng lỗi?"}, time.Hour); err != nil {
		t.Fatal(err)
	}
}

// pass runs the sender once and returns the task and what was sent.
func (f noticeChat) pass(t *testing.T) (models.AgentTask, []sentNotice) {
	t.Helper()
	*f.sent = nil
	if err := sendAgentTaskNotices(t.Context(), &config.Config{}, f.store, time.Now()); err != nil {
		t.Fatal(err)
	}
	task, err := f.store.Get(t.Context(), f.tenant, f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return task, *f.sent
}

// due makes the message due now, as after a wait.
func (f noticeChat) due(t *testing.T) {
	t.Helper()
	if err := f.db.Model(&models.AgentTask{}).Where("id = ?", f.task.ID).UpdateColumn("notice_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
}

// Both kinds of channel carry the message to the person's own chat, once.
func TestAgentTaskNoticeReachesTheChatMySQL(t *testing.T) {
	for name, channel := range map[string]models.Channel{
		"OA":            {ChannelType: "zalo_oa"},
		"personal Zalo": {ChannelType: "personal_zalo_import", PersonalZaloAutoReplyEnabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeChat(t, channel)
			task, sent := f.pass(t)
			if len(sent) != 1 || sent[0].channel != f.channel.ID || sent[0].recipient != "10001" || !strings.Contains(sent[0].text, "Đếm cả hàng lỗi?") {
				t.Fatalf("sent = %+v", sent)
			}
			if task.NoticeAt != nil || task.NoticedAt == nil {
				t.Errorf("task = %+v", task)
			}
			if _, again := f.pass(t); len(again) != 0 {
				t.Errorf("sent again: %+v", again)
			}
			if _, err := f.store.Finish(t.Context(), f.tenant, f.task.ID, agenttask.Succeeded, "40 cái", "agent:x"); err != nil {
				t.Fatal(err)
			}
			if _, done := f.pass(t); len(done) != 1 || !strings.Contains(done[0].text, "40 cái") || done[0].delivery == sent[0].delivery {
				t.Errorf("done = %+v", done)
			}
		})
	}
}

// A message Zalo refuses is tried three times. So is one the personal Zalo
// gateway may have sent, which it knows by its ID; the OA's is not repeated.
func TestAgentTaskNoticeRetriesMySQL(t *testing.T) {
	oa, personal := models.Channel{ChannelType: "zalo_oa"}, models.Channel{ChannelType: "personal_zalo_import", PersonalZaloAutoReplyEnabled: true}
	for name, c := range map[string]struct {
		channel models.Channel
		err     error
		tries   int
		told    bool // the person may have it
	}{
		"OA, refused":                  {oa, fmt.Errorf("zalo send message failed: %w", &channels.ZaloAPIError{Code: -230, Message: "user has not interacted"}), 3, false},
		"OA, no answer":                {oa, errors.New("zalo send message failed: EOF"), 1, true},
		"personal Zalo, gateway away":  {personal, channels.ErrInternalWorkSendUnconfirmed, 3, true},
		"personal Zalo, not connected": {personal, channels.ErrInternalWorkUnavailable, 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeChat(t, c.channel)
			*f.send = c.err
			var delivery string
			for try := 1; try <= c.tries; try++ {
				task, sent := f.pass(t)
				if len(sent) != 1 || (task.NoticeAt != nil) != (try < c.tries) || (task.NoticedAt != nil) != c.told {
					t.Fatalf("try %d: sent %+v, task %+v", try, sent, task)
				}
				if delivery != "" && sent[0].delivery != delivery {
					t.Errorf("a retry is another delivery: %s, %s", delivery, sent[0].delivery)
				}
				delivery = sent[0].delivery
				if _, early := f.pass(t); len(early) != 0 {
					t.Errorf("try %d: retried at once", try)
				}
				if try < c.tries {
					f.due(t)
				}
			}
			if _, err := f.store.Answer(t.Context(), f.tenant, f.task.ID, f.staff, func(agenttask.Store, models.AgentTask, agenttask.Question) (string, any, error) {
				return "có", nil, nil
			}); err != nil {
				t.Fatal(err)
			}
			f.ask(t)
			*f.send = nil
			if task, sent := f.pass(t); len(sent) != 1 || sent[0].delivery == delivery || task.NoticeAt != nil || task.NoticedAt == nil {
				t.Errorf("the next question: sent %+v, task %+v", sent, task)
			}
		})
	}
}

// What Zalo answers the real sender is a refusal the notice understands.
func TestAgentTaskNoticeReadsZaloRefusalMySQL(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	send := sendStaffChatText
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	creds, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"16500"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Update("credentials_encrypted", creds).Error; err != nil {
		t.Fatal(err)
	}
	var requests int
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":-230,"message":"User has not interacted with the OA in the past 7 days"}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	sendStaffChatText = func(ctx context.Context, cfg *config.Config, ch models.Channel, recipient, delivery, text string) error {
		cfg.EncryptionKey = key
		return send(ctx, cfg, ch, recipient, delivery, text)
	}
	if task, _ := f.pass(t); requests != 1 || task.NoticeAt == nil || task.NoticedAt != nil {
		t.Errorf("%d requests, task %+v", requests, task)
	}
}

// The message waits for an order draft to be settled: the person's "đồng ý"
// must not confirm the order when they mean the assistant.
func TestAgentTaskNoticeWaitsForAnOrderDraftMySQL(t *testing.T) {
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	draft := models.OrderAction{ID: pkg.NewUUID(), TenantID: f.tenant, Kind: orderactions.KindCreate, Status: orderactions.StatusPending,
		WorkKey: engine.BuildSessionKey(f.channel.ID, "10001", ""), ZaloUserID: "10001", Payload: "{}", ExpiresAt: time.Now().Add(time.Hour)}
	if err := f.db.Create(&draft).Error; err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if task, sent := f.pass(t); len(sent) != 0 || task.NoticeAt == nil || task.NoticeAt.Before(time.Now().Add(30*time.Second)) || task.NoticeTries != 0 {
			t.Fatalf("sent %+v, task %+v", sent, task)
		}
		f.due(t)
	}
	if err := f.db.Model(&draft).UpdateColumn("status", orderactions.StatusDeclined).Error; err != nil {
		t.Fatal(err)
	}
	if _, sent := f.pass(t); len(sent) != 1 {
		t.Errorf("after the draft: sent %+v", sent)
	}
}

// Nor may it answer the question a sales mission has for the person.
func TestAgentTaskNoticeWaitsForASalesAnswerMySQL(t *testing.T) {
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	question := models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: f.tenant, MissionID: pkg.NewUUID(), Code: "NV4K7Q", OwnerUserID: f.staff,
		Status: salesmissions.QuestionPending, Question: "Giảm được không?", AskedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := f.db.Create(&question).Error; err != nil {
		t.Fatal(err)
	}
	if task, sent := f.pass(t); len(sent) != 0 || task.NoticeAt == nil || task.NoticeTries != 0 {
		t.Fatalf("sent %+v, task %+v", sent, task)
	}
	if err := f.db.Model(&question).Update("status", salesmissions.QuestionAnswered).Error; err != nil {
		t.Fatal(err)
	}
	f.due(t)
	if _, sent := f.pass(t); len(sent) != 1 {
		t.Errorf("after the answer: sent %+v", sent)
	}
}

// The bot stays quiet where the company turned notices off, for a person who
// lost the right, and on a channel that no longer reaches them.
func TestAgentTaskNoticeStaysQuietMySQL(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, f noticeChat) error{
		"turned off": func(t *testing.T, f noticeChat) error {
			return agenttask.SaveLimits(t.Context(), f.db, f.tenant, agenttask.Limits{PersonalNoticesOff: true})
		},
		"right revoked": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.staff).Update("permissions", "{}").Error
		},
		"left the company": func(_ *testing.T, f noticeChat) error {
			return f.db.Where("tenant_id = ? AND user_id = ?", f.tenant, f.staff).Delete(&models.UserTenant{}).Error
		},
		"link removed": func(_ *testing.T, f noticeChat) error {
			return f.db.Where("tenant_id = ? AND user_id = ?", f.tenant, f.staff).Delete(&models.ZaloWhitelist{}).Error
		},
		"channel off": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Update("is_active", false).Error
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
			if err := change(t, f); err != nil {
				t.Fatal(err)
			}
			if task, sent := f.pass(t); len(sent) != 0 || task.NoticeAt != nil || task.NoticedAt != nil {
				t.Errorf("sent %+v, task %+v", sent, task)
			}
		})
	}
}
