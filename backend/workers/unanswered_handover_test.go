package workers

import (
	"encoding/json"
	"strings"
	"testing"

)

func TestUnansweredHandoverAction(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"exact action", "\n" + unansweredHandoverAction + " ", true},
		{"legacy exhausted knowledge retrieval", "No relevant supporting sources were found for that request.", true},
		{"clarifying question", "Anh/chị cho em tên mẫu cần kiểm tra nhé?", false},
		{"verified empty orders", "Hôm nay anh/chị không có đơn đang giao.", false},
		{"verified zero stock", "Mẫu này hiện không còn tồn khả dụng.", false},
		{"ERP picker", "[RICH_MESSAGE_SENT]", false},
		{"empty model response", " ", false},
		{"action mentioned in prose", "Dạ " + unansweredHandoverAction, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUnansweredHandoverAction(tc.text); got != tc.want {
				t.Fatalf("action = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestUnansweredCustomerReplyRequiresConfirmedDelivery(t *testing.T) {
	if answer := unansweredCustomerReply(false, false); strings.Contains(answer, "đã chuyển") {
		t.Fatalf("failure reply promised handover: %q", answer)
	}
	if answer := unansweredCustomerReply(true, true); !strings.Contains(answer, "đã chuyển câu hỏi") {
		t.Fatalf("success reply did not acknowledge handover: %q", answer)
	}
}

func TestUnansweredCustomerReplyDistinguishesNoStaffFromFailedDelivery(t *testing.T) {
	if noStaff, unavailable := unansweredCustomerReply(false, false), unansweredCustomerReply(false, true); noStaff == unavailable ||
		!strings.Contains(noStaff, "chưa chuyển được") || strings.Contains(unavailable, "đã chuyển") {
		t.Fatalf("unexpected failure responses: %q, %q", noStaff, unavailable)
	}
}

// Whether a message is in scope is the classifier's answer (no keyword
// shortcut), and an unrelated pricing question can still be OUT_OF_SCOPE.
func TestUnrelatedPricingQuestionCanBeOutOfScope(t *testing.T) {
	if parseMessageIntent("{\"label\":\"OUT_OF_SCOPE\"}", "giá Bitcoin") != "OUT_OF_SCOPE" {
		t.Fatal("an unrelated pricing question must remain eligible for OUT_OF_SCOPE")
	}
}

func TestOrderPeriodReplyContinuesPendingERPLookup(t *testing.T) {
	for _, text := range []string{"3 ngày", "xem 5 ngày gần đây", "7 ngày qua ạ", "hôm nay", "hôm qua"} {
		if !isExpectedLookupFollowup(text) {
			t.Errorf("%q should continue the pending ERP lookup", text)
		}
	}
	if isExpectedLookupFollowup("đơn nào đang giao") {
		t.Fatal("a new order question must go through normal AI intent handling")
	}
}

func TestUnansweredHandoverUsesExistingChannelGroup(t *testing.T) {
	for _, tc := range []struct {
		metadata  string
		wantGroup string
	}{
		{`{"handover_alert_group_id":"management","unanswered_handover_enabled":true}`, "management"},
		{`{"campaign_alerts_enabled":true,"campaign_alert_group_id":"campaign","unanswered_handover_enabled":true}`, ""},
	} {
		var meta ChannelMetadata
		if err := json.Unmarshal([]byte(tc.metadata), &meta); err != nil {
			t.Fatal(err)
		}
		if meta.HandoverAlertGroupID != tc.wantGroup || !meta.UnansweredHandoverEnabled {
			t.Fatalf("got group %q, rollout=%t, want group %q and rollout enabled", meta.HandoverAlertGroupID,
				meta.UnansweredHandoverEnabled, tc.wantGroup)
		}
	}
}
