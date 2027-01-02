package workers

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const intakeGuestZalo = "30001"

// waitingChat is an oaChat whose turns are collected, with a queue of its own.
type waitingChat struct {
	*oaChat
	queue *asynq.Inspector
}

func newWaitingChat(t *testing.T, metadata string) waitingChat {
	t.Helper()
	f := waitingChat{oaChat: newOAChat(t, metadata)}
	f.cfg.RedisURL = "redis://" + os.Getenv("TEST_REDIS_ADDR") + "/14"
	f.queue = asynq.NewInspector(asynq.RedisClientOpt{Addr: os.Getenv("TEST_REDIS_ADDR"), DB: 14})
	t.Cleanup(func() {
		f.emptyQueue()
		_ = f.queue.Close()
	})
	f.set(t, intake.SessionSetting, "all")
	return f
}

func (f waitingChat) emptyQueue() {
	_, _ = f.queue.DeleteAllScheduledTasks("default")
	_, _ = f.queue.DeleteAllPendingTasks("default")
}

// staffWrites is what Zalo reports of a message typed in OA Manager.
func (f waitingChat) staffWrites(t *testing.T, to, text string, at time.Time) {
	t.Helper()
	p := ZaloWebhookPayload{AppID: "app", OAID: f.oa, EventName: "oa_send_text", Timestamp: strconv.FormatInt(at.UnixMilli(), 10), SignatureVerified: true}
	p.Sender.ID, p.Sender.AdminID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = f.oa, "7001", to, pkg.NewUUID(), text
	if err := RecordZaloOAOutboundContext(t.Context(), p); err != nil {
		t.Fatal(err)
	}
}

// waits returns how long the sender's turn still waits, 0 when none does.
func (f waitingChat) waits(t *testing.T) (key string, state zaloTurnState, left time.Duration) {
	t.Helper()
	for _, task := range f.scheduled(t) {
		var due zaloTurnFlushPayload
		if task.Type != typeZaloTurnFlush || json.Unmarshal(task.Payload, &due) != nil {
			continue
		}
		raw, err := f.redis.Get(t.Context(), due.Key).Bytes()
		if err != nil || json.Unmarshal(raw, &state) != nil || state.Version != due.Version {
			continue
		}
		return due.Key, state, time.Until(time.UnixMilli(state.DueAtMS))
	}
	return "", zaloTurnState{}, 0
}

func (f waitingChat) scheduled(t *testing.T) []*asynq.TaskInfo {
	t.Helper()
	later, _ := f.queue.ListScheduledTasks("default", asynq.PageSize(100))
	now, _ := f.queue.ListPendingTasks("default", asynq.PageSize(100))
	return append(later, now...)
}

// comes lets the wait of the sender's turn end, and the worker take the turn.
func (f waitingChat) comes(t *testing.T) (asked, said []string) {
	t.Helper()
	key, state, _ := f.waits(t)
	if key == "" {
		t.Fatal("no turn is waiting")
	}
	state.DueAtMS = time.Now().UnixMilli() - 1
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	f.redis.Set(t.Context(), key, raw, time.Minute)
	f.emptyQueue()
	due, err := newZaloTurnFlushTask(zaloTurnFlushPayload{Key: key, Generation: state.Generation, Version: state.Version})
	if err != nil {
		t.Fatal(err)
	}
	if err := HandleZaloTurnFlushTask(f.cfg)(t.Context(), due); err != nil {
		t.Fatal(err)
	}
	queued, err := f.queue.ListPendingTasks("default")
	if err != nil || len(queued) != 1 {
		t.Fatalf("%d collected turns queued, %v", len(queued), err)
	}
	f.emptyQueue()
	f.runtime.inputs, f.said = nil, nil
	if err := HandleZaloWebhookTask(f.cfg, engine.NewLangflowClient(f.cfg), nil)(t.Context(), asynq.NewTask(queued[0].Type, queued[0].Payload)); err != nil {
		t.Fatal(err)
	}
	for _, in := range f.runtime.inputs {
		asked = append(asked, in.Input)
	}
	return asked, f.said
}

// Where the channel says so, the bot lets a staff member who has just written by
// hand go on: it waits for them, leaves what they answer, and answers the rest.
// It is the same for a customer and a guest. What staff write to the bot may be
// work they give it: that waits too, but is always done and told.
func TestZaloOALetsStaffGoFirstMySQL(t *testing.T) {
	const question = "còn size L không shop"
	held := func(left time.Duration) bool {
		return left > conversationturn.ContinuationWait-20*time.Second && left <= conversationturn.ContinuationWait
	}
	for name, sender := range map[string]string{"staff": intakeStaffZalo, "customer": intakeCustomerZalo, "guest": intakeGuestZalo} {
		always := 0
		if name == "staff" {
			always = 1
		}
		t.Run(name, func(t *testing.T) {
			f := newWaitingChat(t, `{"guest_access_mode":"knowledge","colleague_quiet_minutes":30}`)
			again := func(t *testing.T) {
				f.closeChat(sender)
				f.redis.Del(context.Background(), zaloStaffReplyKey("app", f.oa, "direct", sender), zaloOAGuestSessionKey(f.channel.ID, sender))
				f.emptyQueue()
				f.runtime.onRun = nil
			}
			t.Cleanup(func() { again(t) })
			ago := func(d time.Duration) time.Time { return time.Now().Add(-d) }

			t.Run("nobody goes on", func(t *testing.T) {
				again(t)
				f.staffWrites(t, sender, "Dạ em kiểm kho ạ", ago(time.Minute))
				if asked, said := f.deliver(t, f.message(sender, question)); len(asked)+len(said) != 0 {
					t.Fatalf("asked %q, said %q before staff had time", asked, said)
				}
				if _, _, left := f.waits(t); !held(left) {
					t.Fatalf("the turn waits %v", left)
				}
				if asked, said := f.deliver(t, f.message(sender, "loại đen nha")); len(asked)+len(said) != 0 {
					t.Fatalf("asked %q, said %q in the middle of the turn", asked, said)
				}
				asked, said := f.comes(t)
				if len(asked) != 1 || !strings.Contains(asked[0], question) || !strings.Contains(asked[0], "loại đen nha") || len(said) != 1 {
					t.Fatalf("nobody went on: asked %q, said %q", asked, said)
				}
			})
			t.Run("staff go on", func(t *testing.T) {
				again(t)
				f.staffWrites(t, sender, "Dạ em kiểm kho ạ", ago(time.Minute))
				f.deliver(t, f.message(sender, question))
				f.staffWrites(t, sender, "Dạ còn 2 cái ạ", time.Now().Add(time.Minute))
				if asked, said := f.comes(t); len(asked) != always || len(said) != always {
					t.Fatalf("staff answered: asked %q, said %q", asked, said)
				}
				// The chat is not muted: once the time is over the bot is back.
				f.redis.Del(t.Context(), zaloStaffReplyKey("app", f.oa, "direct", sender))
				f.staffWrites(t, sender, "Dạ còn 2 cái ạ", ago(31*time.Minute))
				if asked, _ := f.deliver(t, f.message(sender, "bot ơi còn không")); len(asked) == 0 {
					if asked, _ = f.comes(t); len(asked) != 1 {
						t.Fatalf("later: asked %q", asked)
					}
				}
			})
			t.Run("called while it waits", func(t *testing.T) {
				again(t)
				f.staffWrites(t, sender, "Dạ em kiểm kho ạ", ago(time.Minute))
				f.deliver(t, f.message(sender, question))
				f.deliver(t, f.message(sender, "bot ơi trả lời giúp"))
				if key, _, left := f.waits(t); key == "" || left > 0 {
					t.Fatalf("the turn still waits %v", left)
				}
				if asked, said := f.comes(t); len(asked) != 1 || !strings.Contains(asked[0], question) || !strings.Contains(asked[0], "trả lời giúp") || len(said) != 1 {
					t.Fatalf("asked %q, said %q", asked, said)
				}
			})
			t.Run("not held", func(t *testing.T) {
				for _, c := range []struct {
					why, text string
					wrote     time.Duration
					minutes   string
				}{
					{"calls the bot", "bot ơi " + question, time.Minute, "30"},
					{"staff wrote long ago", question, 31 * time.Minute, "30"},
					{"the channel does not wait", question, time.Minute, "0"},
					{"nobody wrote", question, 0, "30"},
				} {
					again(t)
					if err := f.db.Model(&f.channel).Update("metadata", `{"guest_access_mode":"knowledge","colleague_quiet_minutes":`+c.minutes+`}`).Error; err != nil {
						t.Fatal(err)
					}
					if c.wrote > 0 {
						f.staffWrites(t, sender, "Dạ em kiểm kho ạ", ago(c.wrote))
					}
					asked, _ := f.deliver(t, f.message(sender, c.text))
					if len(asked) == 0 {
						if _, _, left := f.waits(t); left == 0 || held(left) {
							t.Errorf("%s: the turn waits %v", c.why, left)
							continue
						}
						asked, _ = f.comes(t)
					}
					if len(asked) != 1 {
						t.Errorf("%s: asked %q", c.why, asked)
					}
				}
			})
			t.Run("staff answer while the bot writes", func(t *testing.T) {
				again(t)
				if err := f.db.Model(&f.channel).Update("metadata", `{"guest_access_mode":"knowledge","colleague_quiet_minutes":30}`).Error; err != nil {
					t.Fatal(err)
				}
				f.runtime.onRun = func(context.Context) {
					f.staffWrites(t, sender, "Dạ còn 2 cái ạ", time.Now().Add(10*time.Second))
				}
				asked, said := f.deliver(t, f.message(sender, question))
				if len(asked) == 0 {
					asked, said = f.comes(t)
				}
				if len(asked) != 1 || len(said) != always {
					t.Fatalf("asked %q, said %q", asked, said)
				}
			})
		})
	}
}

// A guest who is linked to a customer while their turn waits is still answered.
func TestZaloOAGuestLinkedWhileWaitingMySQL(t *testing.T) {
	f := newWaitingChat(t, `{"guest_access_mode":"knowledge","colleague_quiet_minutes":30}`)
	t.Cleanup(func() {
		f.closeChat(intakeGuestZalo)
		f.redis.Del(context.Background(), zaloOAGuestSessionKey(f.channel.ID, intakeGuestZalo))
	})
	f.staffWrites(t, intakeGuestZalo, "Dạ em kiểm kho ạ", time.Now().Add(-time.Minute))
	if asked, said := f.deliver(t, f.message(intakeGuestZalo, "còn size L không shop")); len(asked)+len(said) != 0 {
		t.Fatalf("asked %q, said %q before staff had time", asked, said)
	}
	if err := f.db.Create(&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ZaloUserID: intakeGuestZalo, Name: "Shop Mới", CustomerCode: "S002", Status: "approved"}).Error; err != nil {
		t.Fatal(err)
	}
	if asked, said := f.comes(t); len(asked) != 1 || len(said) != 1 {
		t.Fatalf("asked %q, said %q", asked, said)
	}
}

// A complaint is recorded as it comes, whoever is writing. What the customer is
// told of it waits for staff, and is not told when they answered by hand.
func TestZaloOAComplaintWaitsForStaffMySQL(t *testing.T) {
	f := newWaitingChat(t, `{"colleague_quiet_minutes":30}`)
	t.Cleanup(func() { f.closeChat(intakeCustomerZalo) })
	label := func(string) string { return engine.ZaloProductDefectLabel }
	f.classifies(t, func(input string) string { return label(input) })
	recorded := func() (n int64) {
		f.db.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ?", f.tenant).Count(&n)
		return n
	}
	for _, answered := range []bool{false, true} {
		f.closeChat(intakeCustomerZalo)
		f.emptyQueue()
		f.redis.Del(t.Context(), zaloStaffReplyKey("app", f.oa, "direct", intakeCustomerZalo))
		f.staffWrites(t, intakeCustomerZalo, "Dạ em nghe ạ", time.Now().Add(-time.Minute))
		before := recorded()
		if asked, said := f.deliver(t, f.message(intakeCustomerZalo, "nón của em bị bung kính")); len(asked)+len(said) != 0 || recorded() <= before {
			t.Fatalf("answered %v: asked %q, said %q, %d events before staff had time", answered, asked, said, recorded()-before)
		}
		before = recorded()
		if answered {
			f.staffWrites(t, intakeCustomerZalo, "Dạ anh gửi lại giúp em", time.Now().Add(time.Minute))
		}
		asked, said := f.comes(t)
		if recorded() != before || len(asked) != 0 {
			t.Fatalf("answered %v: %d more events, asked %q", answered, recorded()-before, asked)
		}
		if told := len(said) == 1 && strings.Contains(said[0], "em đã ghi nhận"); told == answered || (answered && len(said) != 0) {
			t.Fatalf("answered %v: said %q", answered, said)
		}
	}

	again := func(t *testing.T) int64 {
		t.Helper()
		f.closeChat(intakeCustomerZalo)
		f.emptyQueue()
		f.redis.Del(t.Context(), zaloStaffReplyKey("app", f.oa, "direct", intakeCustomerZalo))
		f.staffWrites(t, intakeCustomerZalo, "Dạ em nghe ạ", time.Now().Add(-time.Minute))
		return recorded()
	}
	t.Run("the customer leaves before staff had time", func(t *testing.T) {
		before := again(t)
		if err := f.db.Model(&f.channel).Update("metadata", `{"colleague_quiet_minutes":30,"session_end_keyword":"tạm biệt"}`).Error; err != nil {
			t.Fatal(err)
		}
		f.deliver(t, f.message(intakeCustomerZalo, "nón của em bị nứt"))
		f.deliver(t, f.message(intakeCustomerZalo, "tạm biệt"))
		if recorded() <= before {
			t.Fatal("the complaint is lost")
		}
	})
	t.Run("with a question", func(t *testing.T) {
		before := again(t)
		defect := label
		t.Cleanup(func() { label = defect })
		label = func(input string) string {
			if strings.Contains(input, "Tin của khách: ") && strings.Contains(input[strings.LastIndex(input, "Tin của khách: "):], "nứt") {
				return engine.ZaloProductDefectLabel
			}
			return "general"
		}
		f.set(t, intake.HistorySetting, "all")
		f.deliver(t, f.message(intakeCustomerZalo, "nón của em bị nứt"))
		recordedOnce := recorded()
		f.deliver(t, f.message(intakeCustomerZalo, "với lại còn size L không"))
		asked, said := f.comes(t)
		if recordedOnce <= before || recorded() != recordedOnce {
			t.Fatalf("%d events, then %d", recordedOnce-before, recorded()-before)
		}
		if len(asked) != 1 || strings.Contains(asked[0], "bị nứt") || !strings.Contains(asked[0], "còn size L không") || len(said) != 2 || !strings.Contains(said[0], "em đã ghi nhận") {
			t.Fatalf("asked %q, said %q", asked, said)
		}
		read := f.runtime.inputs[0].History
		if len(read) == 0 || read[len(read)-1].Speaker != "Bot" || !strings.Contains(read[len(read)-1].Text, "em đã ghi nhận") {
			t.Fatalf("the agent does not know what the customer was just told: %+v", read)
		}
	})
	t.Run("staff answer, and the customer thanks them", func(t *testing.T) {
		again(t)
		f.deliver(t, f.message(intakeCustomerZalo, "nón của em bị nứt"))
		f.staffWrites(t, intakeCustomerZalo, "Dạ anh gửi lại giúp em", time.Now().Add(10*time.Second))
		defect := label
		label = func(string) string { return "general" }
		defer func() { label = defect }()
		thanks := f.message(intakeCustomerZalo, "ok em")
		thanks.Timestamp = strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10)
		f.deliver(t, thanks)
		if _, said := f.comes(t); strings.Contains(strings.Join(said, " "), "em đã ghi nhận") {
			t.Fatalf("said %q after staff had answered", said)
		}
	})
	t.Run("staff answer the question before the complaint", func(t *testing.T) {
		before := again(t)
		defect := label
		label = func(string) string { return "general" }
		f.deliver(t, f.message(intakeCustomerZalo, "còn size L không"))
		label = defect
		f.staffWrites(t, intakeCustomerZalo, "Dạ còn ạ", time.Now().Add(10*time.Second))
		complaint := f.message(intakeCustomerZalo, "nón của em bị nứt")
		complaint.Timestamp = strconv.FormatInt(time.Now().Add(20*time.Second).UnixMilli(), 10)
		f.deliver(t, complaint)
		if asked, said := f.comes(t); recorded() <= before || len(asked) != 0 || len(said) != 1 || !strings.Contains(said[0], "em đã ghi nhận") {
			t.Fatalf("asked %q, said %q, %d events", asked, said, recorded()-before)
		}
	})
	t.Run("calls the bot with one more", func(t *testing.T) {
		again(t)
		f.deliver(t, f.message(intakeCustomerZalo, "nón của em bị nứt"))
		if asked, said := f.deliver(t, f.message(intakeCustomerZalo, "bot ơi nón nứt xử lý sao")); len(asked)+len(said) != 0 {
			t.Fatalf("asked %q, said %q beside the turn that waits", asked, said)
		}
		if _, _, left := f.waits(t); left > 0 {
			t.Fatalf("the turn still waits %v", left)
		}
		if asked, said := f.comes(t); len(asked) != 0 || len(said) != 1 || !strings.Contains(said[0], "em đã ghi nhận") {
			t.Fatalf("asked %q, said %q", asked, said)
		}
	})
}

// A turn that quotes a message waits too, and is answered with what it quotes.
// What staff write in a group holds nothing back there.
func TestZaloOAQuotedTurnWaitsForStaffMySQL(t *testing.T) {
	f := newWaitingChat(t, `{"colleague_quiet_minutes":30}`)
	t.Cleanup(func() { f.closeChat(intakeCustomerZalo) })
	f.staffWrites(t, intakeCustomerZalo, "FF800 giá 3.190.000 đ ạ", time.Now().Add(-time.Minute))
	conversation := models.Conversation{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel.ID, ExternalConversationID: intakeCustomerZalo, ExternalUserID: intakeCustomerZalo, Metadata: "{}"}
	quoted := models.Message{ID: pkg.NewUUID(), TenantID: f.tenant, ConversationID: conversation.ID, ExternalMessageID: "quoted-1", SenderType: "agent", Content: "FF800 giá 3.190.000 đ ạ",
		ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: time.Now().Add(-time.Minute)}
	if err := f.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&quoted).Error; err != nil {
		t.Fatal(err)
	}
	p := f.message(intakeCustomerZalo, "lấy mẫu này nha")
	p.Message.QuoteMsgID = "quoted-1"
	if asked, said := f.deliver(t, p); len(asked)+len(said) != 0 {
		t.Fatalf("asked %q, said %q before staff had time", asked, said)
	}
	if _, _, left := f.waits(t); left < conversationturn.ContinuationWait-20*time.Second {
		t.Fatalf("the turn waits %v", left)
	}
	if asked, _ := f.comes(t); len(asked) != 1 || !strings.Contains(f.runtime.inputs[0].SystemPrompt+asked[0], "3.190.000") {
		t.Fatalf("asked %q", asked)
	}
}
