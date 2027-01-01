package engine

import (
	"strings"
	"testing"
)

func TestZaloHandoverContextKeepsInternalActionOutOfCustomerReply(t *testing.T) {
	const fallback = "Phản hồi dự phòng."
	context := parseZaloHandoverContext(`{"topic":"**điểm nhận kiện hàng**.","staff_action":"Kiểm tra ở kho trước khi hẹn khách. OTP: 123456"}`)
	if strings.Contains(context.StaffAction, "123456") || !strings.Contains(context.StaffAction, "Kiểm tra ở kho") {
		t.Fatalf("unexpected staff action: %q", context.StaffAction)
	}
	if reply := context.ConfirmedReply(fallback); reply != "Dạ, em đã chuyển nhân viên kiểm tra điểm nhận kiện hàng giúp mình ạ." {
		t.Fatalf("unexpected customer reply: %q", reply)
	}
	if reply := parseZaloHandoverContext(`invalid`).ConfirmedReply(fallback); reply != fallback {
		t.Fatalf("invalid data should use fallback: %q", reply)
	}
}
