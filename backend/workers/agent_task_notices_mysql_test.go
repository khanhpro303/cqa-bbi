package workers

import (
	"context"
	"encoding/json"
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
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

type sentNotice struct{ channel, recipient, delivery, text string }

// noticeChat is an assistantChat whose staff member gave work in the chat;
// send says what Zalo answers.
type noticeChat struct {
	assistantChat
	id    string // the chat, once confirmed
	store agenttask.Store
	task  models.AgentTask
	sent  *[]sentNotice
	send  *error
}

func newNoticeChat(t *testing.T, channel models.Channel) noticeChat {
	t.Helper()
	f := noticeChat{assistantChat: newAssistantChat(t, channel), sent: new([]sentNotice), send: new(error)}
	if err := f.db.AutoMigrate(&models.AIAgent{}, &models.AIAgentRevision{}, &models.AgentTask{}, &models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{},
		&models.AgentTaskChat{}, &models.AgentTaskNotice{}, &models.OrderAction{}, &models.SalesMissionQuestion{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentTask{}, &models.AgentTaskEvent{}, &models.AgentTaskChat{}, &models.AgentTaskNotice{}, &models.AIAgent{}, &models.OrderAction{}, &models.SalesMissionQuestion{}} {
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
	if f.id, err = (agents.PersonalChat{TenantID: f.tenant, ChannelID: f.channel.ID, SenderID: "10001", UserID: f.staff}).AskToConfirm(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.AssistantChat{}).Where("id = ?", f.id).Update("confirmed_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	id := pkg.NewUUID()
	if err := f.store.ReportTo(t.Context(), f.tenant, id, f.id); err != nil {
		t.Fatal(err)
	}
	if f.task, err = f.store.CreateRoot(t.Context(), agenttask.NewTask{ID: id, TenantID: f.tenant, AgentID: assistant.ID, OwnerUserID: f.staff,
		Title: "Đếm kho", Goal: "Đếm kho Quận 7"}, f.staff, agenttask.DefaultLimits()); err != nil {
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

// pass runs the sender once and returns the message about the task as it is
// now, and what was sent.
func (f noticeChat) pass(t *testing.T) (models.AgentTaskNotice, []sentNotice) {
	t.Helper()
	*f.sent = nil
	if err := sendAgentTaskNotices(t.Context(), &config.Config{}, f.store, time.Now()); err != nil {
		t.Fatal(err)
	}
	task, err := f.store.Get(t.Context(), f.tenant, f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var notice models.AgentTaskNotice
	if err := f.db.Where("task_id = ? AND runs = ? AND status = ?", task.ID, task.Runs, task.Status).Take(&notice).Error; err != nil {
		t.Fatal(err)
	}
	return notice, *f.sent
}

// noted is what the task's page says last of its messages; none of it is in
// the history the assistants read.
func (f noticeChat) noted(t *testing.T) string {
	t.Helper()
	notes, err := f.store.NoticeNotes(t.Context(), f.tenant, []string{f.task.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) == 0 {
		return ""
	}
	return notes[len(notes)-1].Note
}

// due makes the message due now, as after a wait.
func (f noticeChat) due(t *testing.T) {
	t.Helper()
	if err := f.db.Model(&models.AgentTaskNotice{}).Where("task_id = ? AND next_at IS NOT NULL", f.task.ID).UpdateColumn("next_at", time.Now().Add(-time.Second)).Error; err != nil {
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
			notice, sent := f.pass(t)
			if len(sent) != 1 || sent[0].channel != f.channel.ID || sent[0].recipient != "10001" || !strings.Contains(sent[0].text, "Đếm cả hàng lỗi?") {
				t.Fatalf("sent = %+v", sent)
			}
			if notice.NextAt != nil || notice.SentAt == nil {
				t.Errorf("notice = %+v", notice)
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
				notice, sent := f.pass(t)
				if len(sent) != 1 || (notice.NextAt != nil) != (try < c.tries) || (notice.SentAt != nil) != c.told {
					t.Fatalf("try %d: sent %+v, notice %+v", try, sent, notice)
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
			if notice, sent := f.pass(t); len(sent) != 1 || sent[0].delivery == delivery || notice.NextAt != nil || notice.SentAt == nil {
				t.Errorf("the next question: sent %+v, notice %+v", sent, notice)
			}
		})
	}
}

// realOA has the notices of f go out through the real OA sender, to answer in
// place of Zalo.
func (f noticeChat) realOA(t *testing.T, send func(context.Context, *config.Config, models.Channel, string, string, string) error, answer func(*http.Request) string) {
	t.Helper()
	const key = "0123456789abcdef0123456789abcdef"
	creds, err := pkg.Encrypt([]byte(`{"app_id":"app","app_secret":"fixture","access_token":"old","refresh_token":"fixture","oa_id":"16500"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Update("credentials_encrypted", creds).Error; err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer(r)))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	sendStaffChatText = func(ctx context.Context, cfg *config.Config, ch models.Channel, recipient, delivery, text string) error {
		cfg.EncryptionKey = key
		return send(ctx, cfg, ch, recipient, delivery, text)
	}
}

// What Zalo answers the real sender is a refusal the notice understands.
func TestAgentTaskNoticeReadsZaloRefusalMySQL(t *testing.T) {
	send := sendStaffChatText
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	var requests int
	f.realOA(t, send, func(*http.Request) string {
		requests++
		return `{"error":-230,"message":"User has not interacted with the OA in the past 7 days"}`
	})
	if notice, _ := f.pass(t); requests != 1 || notice.NextAt == nil || notice.SentAt != nil {
		t.Errorf("%d requests, notice %+v", requests, notice)
	}
}

// The message waits for an order draft to be settled, however the bot of the
// channel files it: the person's "đồng ý" must not confirm the order when they
// mean the assistant. The draft of a group, or of someone else, is no reason.
func TestAgentTaskNoticeWaitsForAnOrderDraftMySQL(t *testing.T) {
	for name, channel := range map[string]models.Channel{
		"OA":            {ChannelType: "zalo_oa"},
		"personal Zalo": {ChannelType: "personal_zalo_import", PersonalZaloAutoReplyEnabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNoticeChat(t, channel)
			draft := func(user, group string) *models.OrderAction {
				t.Helper()
				id := pkg.NewUUID()
				d := &models.OrderAction{ID: id, TenantID: f.tenant, Kind: orderactions.KindCreate, Status: orderactions.StatusPending,
					WorkKey: "chat-order:" + id, ChannelID: f.channel.ID, ZaloUserID: user, ZaloGroupID: group, Payload: "{}", ExpiresAt: time.Now().Add(time.Hour)}
				if err := f.db.Create(d).Error; err != nil {
					t.Fatal(err)
				}
				return d
			}
			own := draft("10001", "")
			draft("10001", "group-1")
			draft("10002", "")
			for range 5 {
				if notice, sent := f.pass(t); len(sent) != 0 || notice.NextAt == nil || notice.NextAt.Before(time.Now().Add(30*time.Second)) || notice.Tries != 0 {
					t.Fatalf("sent %+v, notice %+v", sent, notice)
				}
				f.due(t)
			}
			if err := f.db.Model(own).UpdateColumn("status", orderactions.StatusDeclined).Error; err != nil {
				t.Fatal(err)
			}
			if _, sent := f.pass(t); len(sent) != 1 {
				t.Errorf("after the draft: sent %+v", sent)
			}
		})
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
	if notice, sent := f.pass(t); len(sent) != 0 || notice.NextAt == nil || notice.Tries != 0 {
		t.Fatalf("sent %+v, notice %+v", sent, notice)
	}
	if err := f.db.Model(&question).Update("status", salesmissions.QuestionAnswered).Error; err != nil {
		t.Fatal(err)
	}
	f.due(t)
	if _, sent := f.pass(t); len(sent) != 1 {
		t.Errorf("after the answer: sent %+v", sent)
	}
}

// A sales question that comes while the assistant waits asks for its code, and
// leaves an answer without one to the assistant.
func TestSalesQuestionLeavesTheAssistantItsAnswerMySQL(t *testing.T) {
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	if _, sent := f.pass(t); len(sent) != 1 {
		t.Fatalf("sent %+v", sent)
	}
	question := models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: f.tenant, MissionID: pkg.NewUUID(), Code: "NV4K7Q", OwnerUserID: f.staff,
		NeedsCode: true, Status: salesmissions.QuestionPending, Question: "Giảm được không?", AskedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := f.db.Create(&question).Error; err != nil {
		t.Fatal(err)
	}
	leaves := func(waiting int) {
		t.Helper()
		if r := salesmissions.HandleManagerReply(t.Context(), f.tenant, f.staff, "đếm cả hàng lỗi", salesmissions.Chat{}); r.Handled {
			t.Errorf("with %d waiting, sales took the assistant's answer: %+v", waiting, r)
		}
	}
	leaves(1)
	second := question
	second.ID, second.Code = pkg.NewUUID(), "NV8M2P"
	if err := f.db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	leaves(2)
	if err := f.db.Delete(&second).Error; err != nil {
		t.Fatal(err)
	}
	if r := salesmissions.HandleManagerReply(t.Context(), f.tenant, f.staff, "NV4K7Q", salesmissions.Chat{}); !r.Handled || !strings.Contains(r.Ack, "NV4K7Q") {
		t.Errorf("an answer with the code = %+v", r)
	}
	if _, err := f.store.Answer(t.Context(), f.tenant, f.task.ID, f.staff, func(agenttask.Store, models.AgentTask, agenttask.Question) (string, any, error) {
		return "có", nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	// What they write now may still be for the assistant.
	if r := salesmissions.HandleManagerReply(t.Context(), f.tenant, f.staff, "ok", salesmissions.Chat{}); !r.Handled || !strings.Contains(r.Ack, "Nhắn lại kèm mã") {
		t.Errorf("an ok after the assistant had its answer = %+v", r)
	}
}

// Tasks of one work that stop at its budget together ask once: one raise lets
// all of them go on.
func TestAgentTaskNoticeAsksForTheBudgetOnceMySQL(t *testing.T) {
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	raise, err := json.Marshal(agenttask.Question{Kind: agenttask.AskBudget, Text: "Nâng ngân sách?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.AgentTask{}).Where("id = ?", f.task.ID).Update("question", raise).Error; err != nil {
		t.Fatal(err)
	}
	part := f.task
	if err := f.db.Take(&part, "id = ?", f.task.ID).Error; err != nil {
		t.Fatal(err)
	}
	part.ID, part.ParentID = pkg.NewUUID(), f.task.ID
	question := part
	question.ID, question.Question = pkg.NewUUID(), []byte(`{"kind":"question","text":"Kho nào?"}`)
	if err := f.db.Create([]models.AgentTask{part, question}).Error; err != nil {
		t.Fatal(err)
	}
	_, sent := f.pass(t)
	var raises, others int
	for _, m := range sent {
		if strings.Contains(m.text, "Nâng ngân sách?") {
			raises++
		} else if strings.Contains(m.text, "Kho nào?") {
			others++
		}
	}
	if raises != 1 || others != 1 {
		t.Errorf("asked for the budget %d times, the other question %d times: %+v", raises, others, sent)
	}
	if _, again := f.pass(t); len(again) != 0 {
		t.Errorf("sent again: %+v", again)
	}
}

// The bot stays quiet where the company turned notices off, for a person who
// lost the right, and on a channel that no longer reaches them.
func TestAgentTaskNoticeStaysQuietMySQL(t *testing.T) {
	changes := map[string]func(t *testing.T, f noticeChat) error{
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
		"linked to another account": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.staff).Update("zalo_user_id", "10009").Error
		},
		"not confirmed any more": func(_ *testing.T, f noticeChat) error {
			return f.db.Where("id = ?", f.id).Delete(&models.AssistantChat{}).Error
		},
		"data they may not see": func(_ *testing.T, f noticeChat) error {
			return f.store.NoteDataRead(t.Context(), f.tenant, f.task.ID, []string{models.PermMessages})
		},
		"bot off": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Update("auto_reply_enabled", false).Error
		},
		"too late to answer": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.AgentTask{}).Where("id = ?", f.task.ID).Update("wait_until", time.Now().Add(-time.Second)).Error
		},
		"channel off": func(_ *testing.T, f noticeChat) error {
			return f.db.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Update("is_active", false).Error
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
			if err := change(t, f); err != nil {
				t.Fatal(err)
			}
			if notice, sent := f.pass(t); len(sent) != 0 || notice.NextAt != nil || notice.SentAt != nil {
				t.Errorf("sent %+v, notice %+v", sent, notice)
			}
			if note := f.noted(t); (note == "") != (name == "turned off" || name == "too late to answer") {
				t.Errorf("the page says %q", note)
			}
		})
		if name == "channel off" || name == "bot off" {
			continue // the OA's row is locked while it gets a new token
		}
		// The same while the message waits for the OA's new token: it does not
		// go out again, and the next try closes it.
		t.Run(name+", while it is being sent", func(t *testing.T) {
			send := sendStaffChatText
			f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
			var messages int
			f.realOA(t, send, func(r *http.Request) string {
				if r.URL.Host == "oauth.zaloapp.com" {
					if err := change(t, f); err != nil {
						t.Error(err)
					}
					return `{"access_token":"new","refresh_token":"next","expires_in":"90000"}`
				}
				if messages++; messages == 1 {
					return `{"error":-216,"message":"Access token is invalid"}`
				}
				return `{"error":0,"data":{"message_id":"m1"}}`
			})
			if notice, _ := f.pass(t); messages != 1 || notice.NextAt == nil || notice.SentAt != nil {
				t.Errorf("%d messages, notice %+v", messages, notice)
			}
			f.due(t)
			if notice, _ := f.pass(t); messages != 1 || notice.NextAt != nil || notice.SentAt != nil {
				t.Errorf("tried again: %d messages, notice %+v", messages, notice)
			}
		})
	}
}

// Work the person stopped is not reported, and nothing is kept to look at.
func TestAgentTaskNoticeEndsWithStoppedWorkMySQL(t *testing.T) {
	f := newNoticeChat(t, models.Channel{ChannelType: "zalo_oa"})
	if err := f.store.Cancel(t.Context(), f.tenant, f.task.ID, f.staff); err != nil {
		t.Fatal(err)
	}
	if err := sendAgentTaskNotices(t.Context(), &config.Config{}, f.store, time.Now()); err != nil {
		t.Fatal(err)
	}
	var chats int64
	if err := f.db.Model(&models.AgentTaskChat{}).Where("tenant_id = ?", f.tenant).Count(&chats).Error; err != nil || chats != 0 || len(*f.sent) != 0 {
		t.Errorf("sent %+v, %d chats kept (%v)", *f.sent, chats, err)
	}
}
