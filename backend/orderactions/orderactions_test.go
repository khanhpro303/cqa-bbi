package orderactions

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestParseReply(t *testing.T) {
	cases := map[string]Reply{
		"1":                  ReplyConfirm,
		" Xác nhận ":         ReplyConfirm,
		"OK!":                ReplyConfirm,
		"đồng ý":             ReplyConfirm,
		"chốt đơn":           ReplyConfirm,
		"2":                  ReplyDecline,
		"Huỷ":                ReplyDecline,
		"hủy":                ReplyDecline,
		"không":              ReplyDecline,
		"ko":                 ReplyDecline,
		"1 cái FF818 size L": ReplyNone,
		"huỷ đơn ĐH000016":   ReplyNone,
		"còn hàng không":     ReplyNone,
		"":                   ReplyNone,
		"12":                 ReplyNone,
	}
	for text, want := range cases {
		if got := ParseReply(text); got != want {
			t.Errorf("ParseReply(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestSharedShortConfirmation(t *testing.T) {
	for text, want := range map[string]Reply{
		ConfirmText: ReplyConfirm, "  xác nhận  ": ReplyConfirm, "xac nhan": ReplyConfirm,
		DeclineText: ReplyDecline, "bỏ nháp": ReplyDecline,
		"1": ReplyNone, "ok": ReplyNone, "chốt": ReplyNone, "XÁC NHẬN CQA-AAAAAAAAAAAA": ReplyNone,
		"xác nhận và thêm hàng": ReplyNone, "không xác nhận": ReplyNone,
	} {
		if got := ParseShortReply(text); got != want {
			t.Errorf("ParseShortReply(%q) = %v, want %v", text, got, want)
		}
	}
	for _, summary := range []string{
		"Bản nháp" + ConfirmationFooter(DraftTTL),
		"Giỏ hàng" + ConfirmationFooter(CartDraftTTL),
	} {
		if !UsesShortConfirmation(summary) || UsesShortConfirmation(summary+"\nNội dung thêm") {
			t.Errorf("new draft must end with the shared instruction: %q", summary)
		}
	}
	if UsesShortConfirmation("Bản nháp cũ\nTrả lời 1 để lên đơn.") {
		t.Fatal("legacy OA draft must retain its original confirmation")
	}
}

func TestFormatVND(t *testing.T) {
	cases := map[float64]string{0: "0đ", 950: "950đ", 1250000: "1.250.000đ", 4490000.4: "4.490.000đ", -12000: "-12.000đ"}
	for amount, want := range cases {
		if got := FormatVND(amount); got != want {
			t.Errorf("FormatVND(%v) = %q, want %q", amount, got, want)
		}
	}
}

func TestCreatedOrderCode(t *testing.T) {
	cases := map[string]string{
		`{"code":200,"message":"ok","data":{"id":12,"SO_DON_HANG":"ĐH000017"}}`: "ĐH000017",
		`{"data":[{"id":12,"MA_HOA_DON":"ĐH000018"}]}`:                          "ĐH000018",
		`{"result":{"record":{"SO_DON_HANG":"ĐH000019"}}}`:                      "ĐH000019",
		`[{"SO_DON_HANG":"ĐH000020"}]`:                                          "ĐH000020",
	}
	for raw, want := range cases {
		if got, ok := CreatedOrderCode([]byte(raw)); !ok || got != want {
			t.Errorf("CreatedOrderCode(%s) = %q %v, want %q", raw, got, ok, want)
		}
	}
	if _, ok := CreatedOrderCode([]byte(`{"status":"ok"}`)); ok {
		t.Error("expected no code")
	}
}

func TestValidApprovalResponse(t *testing.T) {
	approve := models.OrderAction{Kind: KindApprove, OrderID: 24797, OrderCode: "DHWS059236-1"}
	unapprove := models.OrderAction{Kind: KindUnapprove, OrderID: 24751, OrderCode: "YCSC101298"}
	for name, tc := range map[string]struct {
		raw    string
		action models.OrderAction
		want   bool
	}{
		"approve":               {`{"code":200,"message":"Success","data":{"id":24797,"MA_HOA_DON":"DHWS059236-1","TRANG_THAI_DUYET":"2"}}`, approve, true},
		"unapprove":             {`{"code":200,"message":"Success","data":{"id":24751,"MA_HOA_DON":"YCSC101298","TRANG_THAI_DUYET":"1"}}`, unapprove, true},
		"wrong state":           {`{"code":200,"data":{"id":24797,"MA_HOA_DON":"DHWS059236-1","TRANG_THAI_DUYET":"1"}}`, approve, false},
		"wrong id":              {`{"code":200,"data":{"id":1,"MA_HOA_DON":"DHWS059236-1","TRANG_THAI_DUYET":"2"}}`, approve, false},
		"wrong code":            {`{"code":200,"data":{"id":24797,"MA_HOA_DON":"DH-OTHER","TRANG_THAI_DUYET":"2"}}`, approve, false},
		"missing envelope code": {`{"data":{"id":24797,"MA_HOA_DON":"DHWS059236-1","TRANG_THAI_DUYET":"2"}}`, approve, false},
		"malformed":             {`not-json`, approve, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := validApprovalResponse([]byte(tc.raw), tc.action); got != tc.want {
				t.Errorf("validApprovalResponse() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsApprovalKind(t *testing.T) {
	for kind, want := range map[string]bool{
		KindApprove: true, KindUnapprove: true, KindCreate: false, KindUpdate: false, KindCancel: false,
	} {
		if got := IsApprovalKind(kind); got != want {
			t.Errorf("IsApprovalKind(%q) = %v, want %v", kind, got, want)
		}
	}
}

func TestApprovalWriteRequestDiscardsPayload(t *testing.T) {
	body := map[string]any{"_cqa_oa_order_note_revision": "server-only", "other": "must-not-leak"}
	for _, tc := range []struct {
		kind     string
		endpoint string
	}{
		{KindApprove, "saorders/24797/duyet"},
		{KindUnapprove, "saorders/24797/huy_duyet"},
	} {
		endpoint, outgoing := orderWriteRequest(models.OrderAction{Kind: tc.kind, OrderID: 24797}, body)
		if endpoint != tc.endpoint || len(outgoing) != 0 {
			t.Errorf("%s request = %s %#v", tc.kind, endpoint, outgoing)
		}
	}
	if len(body) != 2 {
		t.Fatalf("source body was mutated: %#v", body)
	}
}

func TestConfirmedDraftReplyReflectsStoredOutcome(t *testing.T) {
	action := models.OrderAction{Kind: KindCreate, OrderCode: "DH123", Status: StatusDone}
	for status, want := range map[string]string{
		StatusDone: "DH123", StatusFailed: "chưa", StatusUnknown: "chưa", StatusExecuting: "đang",
		StatusPending: "", StatusDeclined: "", StatusSuperseded: "",
	} {
		action.Status = status
		got := ConfirmedDraftReply(action)
		if (want == "" && got != "") || (want != "" && !strings.Contains(strings.ToLower(got), strings.ToLower(want))) {
			t.Errorf("%s: got %q, want %q", status, got, want)
		}
	}
}

func TestApprovalOutcomeText(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		action string
	}{
		{KindApprove, "duyệt đơn DH123"},
		{KindUnapprove, "huỷ duyệt đơn DH123"},
	} {
		action := models.OrderAction{Kind: tc.kind, OrderCode: "DH123", Status: StatusDone}
		actionText := strings.ToLower(tc.action)
		if got := strings.ToLower(ConfirmedDraftReply(action)); !strings.Contains(got, "đã "+actionText) {
			t.Errorf("%s done text = %q", tc.kind, got)
		}
		for status, phrase := range map[string]string{StatusFailed: "từ chối", StatusUnknown: "chưa xác định"} {
			action.Status = status
			got := strings.ToLower(ConfirmedDraftReply(action))
			if !strings.Contains(got, phrase) || !strings.Contains(got, kindLabel(tc.kind)) || !strings.Contains(got, "dh123") {
				t.Errorf("%s %s replay = %q", tc.kind, status, got)
			}
		}
	}
}
