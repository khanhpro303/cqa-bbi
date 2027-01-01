package engine

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/vietbui/chat-quality-agent/casework"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloHandoverWorkRejectsUnsupportedMatches(t *testing.T) {
	items := []ConversationWorkItem{{Ref: "work", Brief: "Nhân viên đang kiểm tra kiện hàng tuần trước", Senders: []string{"customer"}}}
	assessment := ConversationWorkMatch{Ref: "work", Evidence: "kiện hàng tuần trước", CurrentEvidence: "kiện này"}
	if ValidateConversationWorkMatch(assessment, "Em hỏi đơn khác ạ", items, "customer").Ref != "" {
		t.Fatal("a quote from an earlier turn cannot link an unrelated turn")
	}
	if ValidateConversationWorkMatch(assessment, "kiện này còn nguyên hộp ạ", items, "customer").Ref != "work" {
		t.Fatal("a quote from the selected item and the current turn should support the link")
	}
}

func TestZaloHandoverWorkContextualReminder(t *testing.T) {
	const (
		text  = "Bên mình xem giúp em đến đâu rồi ạ?"
		brief = "Chờ nhân viên kiểm tra lịch đổi hàng."
		reply = "Dạ, em ghi nhận mình đang chờ xác nhận lịch đổi hàng ạ."
	)
	now := time.Now()
	item := zaloWorkItem{Ref: "test-work-ref", Brief: brief, Senders: []string{"customer"}, Revision: 1, Delivered: 1, At: now}
	assessment := zaloHandoverAssessment{
		ZaloHandoverContext: ZaloHandoverContext{Topic: "lịch đổi hàng"},
		ConversationWorkMatch: ConversationWorkMatch{
			Ref: item.Ref, Evidence: brief, CurrentEvidence: text, ContextOnly: true,
			Brief: brief + " Khách hỏi tiến độ.", CustomerReply: strings.Replace(reply, "lịch đổi hàng", "**lịch đổi hàng**", 1),
		},
	}
	for _, threadType := range []string{"user", "group"} {
		t.Run(threadType, func(t *testing.T) {
			scope := ZaloHandoverScope{ThreadType: threadType, SenderID: "customer"}
			state := zaloWorkState{Items: []zaloWorkItem{item}}
			work := state.apply(scope, text, "followup-turn", now, assessment, ZaloHandoverWork{})
			if !work.Matched || work.Ref != item.Ref || !work.NeedsAlert || work.Revision != 2 || len(state.Items) != 1 {
				t.Fatalf("expected an update of the existing work, got %+v", work)
			}
			if work.Reply(true, "") != reply || strings.Contains(work.Reply(false, ""), "đã chuyển") {
				t.Fatalf("unexpected reply before or after staff delivery: %q / %q", work.Reply(false, ""), work.Reply(true, ""))
			}
			state.Items[0].Delivered = 2
			repeated := assessment
			repeated.Brief, repeated.CustomerReply = "", ""
			if work := state.apply(scope, text, "repeat-turn", now, repeated, ZaloHandoverWork{}); !work.Matched || work.NeedsAlert || work.CustomerReply != "" {
				t.Fatalf("same reminder should remain quiet after delivery: %+v", work)
			}
		})
	}
	t.Run("ambiguous or unrecognized participant", func(t *testing.T) {
		other := item
		other.Ref = "other-work-ref"
		state := zaloWorkState{Items: []zaloWorkItem{item, other}}
		if work := state.apply(ZaloHandoverScope{SenderID: "customer"}, text, "", now, assessment, ZaloHandoverWork{}); work.Matched {
			t.Fatalf("ambiguous reminder linked to %+v", work)
		}
		state.Items = state.Items[:1]
		if work := state.apply(ZaloHandoverScope{SenderID: "another"}, text, "", now, assessment, ZaloHandoverWork{}); work.Matched {
			t.Fatalf("unrecognized participant linked to %+v", work)
		}
	})
}

type zaloWorkTestSender struct {
	err   error
	calls int
}

func (s *zaloWorkTestSender) SendGroupMessage(_ context.Context, _, _ string) error {
	s.calls++
	return s.err
}

func TestZaloHandoverWorkStaffDeliveryRequiresConfirmation(t *testing.T) {
	address := os.Getenv("TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: address})
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = database, client
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = client.Close()
		if pool, err := database.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if err := database.Callback().Query().After("gorm:query").Register("test:zalo-work-destination", func(tx *gorm.DB) {
		if group, ok := tx.Statement.Dest.(*models.CRMGroup); ok {
			group.ZaloGroupID = "management-room"
		}
		if ch, ok := tx.Statement.Dest.(*models.Channel); ok {
			ch.ID, ch.ChannelType, ch.IsActive = "channel", "zalo_oa", true
		}
	}); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	alert := (ZaloHandoverWork{Ref: "draft-reference"}).Apply(HandoverAlert{TenantID: tenant,
		Channel:   models.Channel{ID: "channel", TenantID: tenant, ChannelType: "zalo_oa", Metadata: `{"handover_alert_group_id":"staff-group"}`},
		DedupeKey: "zalo-work:failed"}, models.CustomerCase{})
	defer client.Del(context.Background(), "handover_alert:"+tenant+":zalo-work:failed:staff-group", "handover_alert:"+tenant+":zalo-work:next:staff-group")
	sender := &zaloWorkTestSender{err: errors.New("missing provider receipt")}
	if NotifyHandover(t.Context(), sender, alert) || NotifyHandover(t.Context(), sender, alert) || sender.calls != 1 {
		t.Fatalf("unconfirmed delivery must not be claimed or resent, got %d sends", sender.calls)
	}
	alert.DedupeKey = "zalo-work:next"
	sender.err = nil
	if NotifyHandover(t.Context(), sender, alert, HandoverTracking{SourceGroupID: "management-room"}) || sender.calls != 1 {
		t.Fatal("an internal summary must never be sent to its source chat")
	}
	if !NotifyHandover(t.Context(), sender, alert) || !NotifyHandover(t.Context(), sender, alert) || sender.calls != 2 {
		t.Fatalf("one new revision must deliver once and preserve the receipt, got %d sends", sender.calls)
	}
}

func TestZaloHandoverWorkAlertUsesSavedCase(t *testing.T) {
	at := time.Date(2026, time.December, 5, 11, 28, 0, 0, time.UTC)
	work := ZaloHandoverWork{
		Ref: "draft-reference", Brief: "Trao đổi về đơn đang chờ", Revision: 1, key: "handover-test",
		Context: ZaloHandoverContext{StaffAction: "Xác nhận mẫu và số lượng cần thêm."},
	}
	for _, tc := range []struct {
		name  string
		saved models.CustomerCase
		want  string
	}{
		{"no saved case", models.CustomerCase{}, "🔔 Khách cần nhân viên hỗ trợ\n"},
		{"new case", models.CustomerCase{ID: "case", WorkRef: "saved-reference", CreatedAt: at, UpdatedAt: at}, "Việc #saved-reference\n"},
		{"old case without a committed update event", models.CustomerCase{ID: "case", WorkRef: "existing-reference", CreatedAt: at.Add(-time.Hour), UpdatedAt: at}, "Việc #existing-reference\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alert := work.Apply(HandoverAlert{Message: "Lên đơn cái giáp rời nữa giúp em."}, tc.saved)
			body := BuildHandoverAlertMessage(alert, at)
			if !strings.Contains(body, tc.want) || strings.Contains(body, work.Ref) || !strings.Contains(body, work.Context.StaffAction) {
				t.Fatalf("alert body = %q, want %q with staff action and no draft reference", body, tc.want)
			}
			if alert.DedupeKey != work.DeliveryID("") || !alert.trackWorkDelivery {
				t.Fatalf("alert lost its internal delivery identity: %+v", alert)
			}
		})
	}
}

func TestZaloHandoverWorkS062LS22Replay(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	previousRedis, previousAssessment := db.RedisClient, runZaloHandoverAssessment
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient, runZaloHandoverAssessment = previousRedis, previousAssessment
		_ = client.Close()
	})

	const first = "FF805 3 mũ, E31 đen bóng S-M, ADV nâu sz 43, găng Snow Man 2XL lỗi trả hãng.\nGồm có các sản phẩm này em à.\nSpx ý em"
	const history = "16:00:26 Khách: Kích thước 64,55,51 ạ\n16:00:36 Khách: Em đóng thành 1 kiện to rồi\n16:00:38 Nhân viên Mia: C định gửi bên DVVC nào vậy ạ?\n16:01:35 Khách: SPX không nhận bưu phẩm to\n16:02:07 Nhân viên Mia: Xem phí trước để kho xin duyệt xong rồi mình hẵng bấm đặt nha."
	const more = "Tất cả sản phẩm đều mới chưa qua sử dụng ạ\nMình check giúp em xem kho bên nào nếu ship không qua thì bên em chủ động chở sang ạ\nVà 1 đôi Snow Man sz 2XL lỗi trả hãng ạ"
	const pending = "kiện hàng gửi bảo hành và phương án vận chuyển"
	const supplement = "găng Snow Man 2XL và kho nhận trực tiếp"
	const unrelated = "Cho em hỏi số dư một đơn khác ạ"

	for _, channel := range []struct{ name, route string }{{"personal-chatbot", "normal"}, {"zalo-oa-thieu-du-lieu", "unanswered"}} {
		t.Run(channel.name, func(t *testing.T) {
			ctx := t.Context()
			scope := ZaloHandoverScope{TenantID: uuid.NewString(), ChannelID: channel.name, ThreadType: "group", ThreadID: "6022", SenderID: "101", TurnID: "106", Route: channel.route}
			key, _ := scope.keys()
			t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })
			var openedRef string
			repeat := false
			runZaloHandoverAssessment = func(_ context.Context, _ string, message, surrounding, candidates string) zaloHandoverAssessment {
				var raw zaloHandoverAssessment
				switch message {
				case first:
					if !strings.Contains(surrounding, "kho xin duyệt xong rồi mình hẵng bấm đặt") {
						t.Fatal("assistant missed the staff decision attached to the turn")
					}
					raw.ZaloHandoverContext = ZaloHandoverContext{Topic: pending, StaffAction: "Xác nhận cách gửi, kiểm tra phí và chờ kho duyệt trước khi đặt."}
				case more:
					if !strings.Contains(candidates, openedRef) || (!repeat && !strings.Contains(candidates, "người gửi mới")) {
						t.Fatal("match lost the existing work or cross-sender context")
					}
					raw.Ref, raw.Evidence, raw.CurrentEvidence = openedRef, "găng Snow Man 2XL", "Mình check giúp em xem kho bên nào"
					raw.ZaloHandoverContext = ZaloHandoverContext{Topic: supplement, StaffAction: "Đối chiếu hàng lỗi và xác nhận kho nhận trực tiếp nếu không gửi được."}
					if !repeat {
						raw.Brief = "Kiện 64 × 55 × 51 đang chờ kho duyệt phương án gửi. Khách bổ sung găng Snow Man 2XL lỗi và đề nghị điểm nhận trực tiếp nếu hãng vận chuyển không nhận."
					}
				case unrelated:
					raw.Ref, raw.Evidence, raw.CurrentEvidence = openedRef, "găng Snow Man 2XL", "giá cước SPX"
				}
				encoded, _ := json.Marshal(raw)
				return parseZaloHandoverAssessment(string(encoded))
			}

			initial := PrepareZaloHandoverWork(ctx, scope, first, history, "", true)
			openedRef = initial.Ref
			if openedRef == "" || initial.Matched || !initial.NeedsAlert {
				t.Fatalf("want a new handoff work item, got %+v", initial)
			}
			saved := models.CustomerCase{ID: "saved-work", WorkRef: "saved-reference", CreatedAt: time.Now()}
			saved.UpdatedAt = saved.CreatedAt
			alert := BuildHandoverAlertMessage(initial.Apply(HandoverAlert{Message: first}, saved), time.Now())
			if !strings.Contains(alert, saved.WorkRef) || strings.Contains(alert, openedRef) || !strings.Contains(alert, "chờ kho duyệt trước khi đặt") {
				t.Fatalf("initial alert lost reference or pending decision: %q", alert)
			}
			initial.Complete(ctx, true)
			if retry := PrepareZaloHandoverWork(ctx, scope, first, history, "", true); retry.NeedsAlert || !retry.Confirmed {
				t.Fatalf("confirmed alert must not be sent a second time: %+v", retry)
			}

			follow := scope
			follow.SenderID, follow.TurnID, follow.Route = "102", "113", "normal"
			update := PrepareZaloHandoverWork(ctx, follow, more, history, "", false)
			if !update.Matched || !update.NeedsAlert || update.Ref != openedRef || update.Route != channel.route || update.DeliveryID("") == initial.DeliveryID("") {
				t.Fatalf("update must use same work and staff route, with a new delivery revision: %+v", update)
			}
			saved.UpdatedAt = saved.CreatedAt.Add(time.Second)
			savedAlert := update.Apply(HandoverAlert{Message: more}, saved).WithInternalWorkNotice(casework.Result{
				Work:  saved,
				Event: models.CustomerCaseEvent{ID: "followup-event", CaseID: saved.ID, Kind: "followup", Text: more},
			})
			body := BuildHandoverAlertMessage(savedAlert, time.Now())
			if !strings.Contains(body, "Cập nhật việc #"+saved.WorkRef) || strings.Contains(body, openedRef) || !strings.Contains(body, "Tóm tắt đầu việc: Tất cả sản phẩm") {
				t.Fatalf("internal update lost the open work or its context: %q", body)
			}
			if reply := update.Reply(false, "dự phòng"); strings.Contains(reply, "đã gửi") || !strings.Contains(reply, supplement) {
				t.Fatalf("unconfirmed send needs a truthful contextual reply: %q", reply)
			}
			update.Complete(ctx, false)
			if retry := PrepareZaloHandoverWork(ctx, follow, more, history, "", false); !retry.NeedsAlert || retry.Confirmed || retry.DeliveryID("") != update.DeliveryID("") {
				t.Fatalf("unconfirmed retried turn must keep its delivery identity: %+v", retry)
			}
			update.Complete(ctx, true)
			if reply := update.Reply(true, "dự phòng"); !strings.Contains(reply, "đã gửi thêm thông tin về "+supplement) || strings.Contains(reply, openedRef) {
				t.Fatalf("confirmed update should tell the customer what was added: %q", reply)
			}
			repeat = true
			follow.TurnID = "114"
			if duplicate := PrepareZaloHandoverWork(ctx, follow, more, history, "", false); !duplicate.Matched || duplicate.NeedsAlert || !duplicate.Confirmed {
				t.Fatalf("redundant followup should not alert again: %+v", duplicate)
			}
			follow.TurnID = "115"
			if other := PrepareZaloHandoverWork(ctx, follow, unrelated, history, "", true); other.Matched || other.Ref == openedRef || !other.NeedsAlert {
				t.Fatalf("unrelated request must open a separate work item: %+v", other)
			}
			follow.ThreadID = "other"
			if foreign := PrepareZaloHandoverWork(ctx, follow, more, history, "", false); foreign.Matched || foreign.Ref != "" {
				t.Fatalf("work must not cross source conversations: %+v", foreign)
			}
		})
	}
}

func TestZaloHandoverSummaryHasTwelveSecondBudget(t *testing.T) {
	previousRedis, previousAssessment := db.RedisClient, runZaloHandoverAssessment
	db.RedisClient = nil
	t.Cleanup(func() {
		db.RedisClient, runZaloHandoverAssessment = previousRedis, previousAssessment
	})
	calls := 0
	runZaloHandoverAssessment = func(ctx context.Context, _, _, _, _ string) zaloHandoverAssessment {
		calls++
		deadline, ok := ctx.Deadline()
		if remaining := time.Until(deadline); !ok || remaining < 11*time.Second || remaining > 12*time.Second {
			t.Fatalf("summary deadline has %v remaining, want up to 12s", remaining)
		}
		return zaloHandoverAssessment{}
	}
	PrepareZaloHandoverWork(t.Context(), ZaloHandoverScope{}, "Kiểm tra giá giúp em", "", "", true)
	if calls != 1 {
		t.Fatalf("summary calls = %d, want 1", calls)
	}
}
