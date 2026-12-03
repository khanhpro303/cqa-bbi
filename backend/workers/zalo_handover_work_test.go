package workers

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloOAHandoverScopeKeepsS062FollowupsInOneBusinessThread(t *testing.T) {
	channel := models.Channel{ID: "oa-channel", TenantID: "tenant"}
	messages := []string{
		"Kích thước 64,55,51 ạ",
		"Em đóng thành 1 kiện to rồi",
		"Tất cả sản phẩm đều mới chưa qua sử dụng ạ",
		"Và 1 đôi snow man sz 2xl lỗi trả hãng ạ",
	}
	var threadID string
	for i, message := range messages {
		payload := ZaloWebhookPayload{EventName: "user_send_group_text", Timestamp: "fixture"}
		payload.Sender.ID = "s062-sender"
		payload.Recipient.ID = "ls22-group"
		payload.Message.MsgID = "msg-" + string(rune('a'+i))
		payload.Message.Text = message
		scope := zaloOAHandoverScope(channel, payload.Recipient.ID, payload.Sender.ID,
			complaintTurnID(channel.ID, payload), "normal")
		if scope.ThreadType != "group" || scope.ThreadID != "ls22-group" || scope.SenderID != "s062-sender" {
			t.Fatalf("message %q scope = %+v", message, scope)
		}
		if scope.Route != "normal" || scope.TurnID == "" {
			t.Fatalf("message %q route/turn = %+v", message, scope)
		}
		if threadID == "" {
			threadID = scope.ThreadID
		} else if scope.ThreadID != threadID {
			t.Fatalf("message %q moved from thread %q to %q", message, threadID, scope.ThreadID)
		}
	}
}

func TestZaloOANativeMentionsRequiresLinkedStaff(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous; _ = pool.Close() })
	if err := database.Callback().Query().After("gorm:query").Register("test:oa-mentions", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]models.ZaloWhitelist); ok {
			*rows = []models.ZaloWhitelist{{ZaloUserID: "20003", Name: "Bbi - Châu", Status: "active"}}
		}
	}); err != nil {
		t.Fatal(err)
	}

	got := zaloOANativeMentions(context.Background(), "tenant", "channel",
		"[@10001] nhờ [@20003] xử lý với [@99999]", "10001")
	if len(got) != 1 || got[0].UserID != "20003" || got[0].DisplayName != "Bbi - Châu" {
		t.Fatalf("mentions = %+v, want the single linked employee", got)
	}
	if got := zaloOANativeMentions(context.Background(), "tenant", "channel", "@Bbi - Châu xử lý giúp"); len(got) != 0 {
		t.Fatalf("typed display name must not establish identity: %+v", got)
	}
}

func TestTrackZaloOAInternalWorkUsesStableInboundIdentity(t *testing.T) {
	previous := trackZaloOAWork
	defer func() { trackZaloOAWork = previous }()
	var got engine.InternalWorkTurn
	trackZaloOAWork = func(_ context.Context, turn engine.InternalWorkTurn) (models.CustomerCase, error) {
		got = turn
		return models.CustomerCase{ID: "work", TenantID: "tenant", Status: "open"}, nil
	}
	at := time.Date(2026, 12, 2, 9, 30, 0, 0, time.FixedZone("ICT", 7*60*60))
	file := models.WorkAttachmentSource{MessageID: "original-message", Type: "file", URL: "https://do55.dlfl.me/conversation/file.xlsx", Name: "Bảng giá.xlsx"}
	notice := trackZaloOAInternalWork(context.Background(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "customer", "turn", "Khách A", "8231461891e0", "[@20003] nhờ xử lý", "lịch sử", "soạn hàng",
		[]engine.InternalWorkMention{{UserID: "20003", DisplayName: "Bbi - Châu"}}, []models.WorkAttachmentSource{file}, at, true, false)
	if got.TenantID != "tenant" || got.ChannelID != "channel" || got.ThreadType != "group" || got.ThreadID != "group" ||
		got.SenderID != "customer" || got.TurnID != "turn" || got.Source != "zalo_oa" || got.Ref != "8231461891e0" ||
		got.ReporterName != "Khách A" || got.Text != `[tag Zalo: "Bbi - Châu"] nhờ xử lý` || !got.Handover || !got.At.Equal(at) ||
		len(got.Mentions) != 1 || got.Mentions[0].UserID != "20003" {
		t.Fatalf("tracked turn = %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0] != file || notice == "" {
		t.Fatalf("original source file or staff link missing: %+v, %s", got.Attachments, notice)
	}
}

func TestZaloOAHandoverScopeSeparatesDirectCustomers(t *testing.T) {
	channel := models.Channel{ID: "oa-channel", TenantID: "tenant"}
	first := zaloOAHandoverScope(channel, "", "customer-a", "turn-a", "unanswered")
	second := zaloOAHandoverScope(channel, "", "customer-b", "turn-b", "unanswered")
	if first.ThreadType != "user" || first.ThreadID != "customer-a" || first.Route != "unanswered" {
		t.Fatalf("first direct scope = %+v", first)
	}
	if first.ThreadID == second.ThreadID {
		t.Fatalf("direct customers shared thread %q", first.ThreadID)
	}
}

func TestZaloOALiveWorkEligibilityProtectsGroupAndStaffTraffic(t *testing.T) {
	tests := []struct {
		name                                       string
		signed, customer, staff, groupMember, want bool
		groupID                                    string
	}{
		{"verified direct customer", true, true, false, false, true, ""},
		{"verified customer in own group", true, true, false, true, true, "ls22-group"},
		{"customer in another group", true, true, false, false, false, "other-group"},
		{"staff message", true, true, true, true, false, "ls22-group"},
		{"unsigned customer", false, true, false, true, false, "ls22-group"},
		{"unknown sender", true, false, false, true, false, "ls22-group"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := zaloOALiveWorkEligible(tt.signed, tt.customer, tt.staff, tt.groupID, tt.groupMember); got != tt.want {
				t.Fatalf("eligible = %t, want %t", got, tt.want)
			}
		})
	}
}
