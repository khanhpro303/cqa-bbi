package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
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
