package plainerr

import (
	"reflect"
	"strings"
	"testing"
)

func TestReason(t *testing.T) {
	for text, want := range map[string]string{
		`openai api error 403: {"error":"client_not_allowed"}`:                                                               "dịch vụ AI từ chối kết nối, có thể do khóa API hoặc quyền truy cập",
		"gemini api error: Error 429, Message: You exceeded your current quota, please check your plan and billing details.": "Gemini đã hết hạn mức sử dụng",
		"gemini retry cancelled: context deadline exceeded":                                                                  "Gemini phản hồi quá chậm",
		"gemini api error: Error 404, Message: models/gemini-9 is not found for API version v1beta":                          "Gemini không có model đang chọn",
		`claude api error: POST "https://api.anthropic.com/v1/messages": 529 Overloaded`:                                     "Claude đang gặp sự cố",
		"API key not configured - go to Settings > AI Config":                                                                "chưa có khóa API của dịch vụ AI",
		"ERP timeout":                    "ERP phản hồi quá chậm",
		"dial tcp 10.0.0.1:443: refused": "không kết nối được tới dịch vụ liên quan",
		"zalo api error -230: User has not interacted with the OA in the past 7 days": "người nhận chưa nhắn Zalo OA gần đây nên Zalo không cho gửi",
		"zalo error code 213": "Zalo từ chối gửi tin (mã 213)",
		"zalo send group message failed: zalo token refresh error -14014: Invalid refresh token: refresh token Zalo không còn hợp lệ — vào Kênh": "Zalo OA đã hết phiên kết nối, vào trang Kênh kết nối lại",
		"lưu vector khẩu vị: Error 1205 (HY000): Lock wait timeout exceeded":                                                                     "dịch vụ liên quan phản hồi quá chậm",
		"dữ liệu Zalo: message activity: invalid connection":                                                                                     "dữ liệu Zalo: lỗi hệ thống chưa rõ nguyên nhân",
		"zalo send group message chunk 2/3 failed: part of the message was already delivered: zalo api json error -213: x":                       "Zalo từ chối gửi tin (mã -213), một phần tin đã tới, kiểm tra trước khi gửi lại",
		"destination changed": "lỗi hệ thống chưa rõ nguyên nhân",
		"not_ready_yet":       "lỗi hệ thống (mã not_ready_yet)",
		"":                    "chưa rõ nguyên nhân",
		"gọi AI lỗi: openai api error 500: upstream":                     "dịch vụ AI đang gặp sự cố",
		"Job bị gián đoạn do hệ thống khởi động lại. Vui lòng chạy lại.": "Job bị gián đoạn do hệ thống khởi động lại. Vui lòng chạy lại.",
	} {
		if got := Reason(text); got != want {
			t.Errorf("Reason(%q)\n got %q\nwant %q", text, got, want)
		}
	}
}

// The incident staff reported: the model picked and its backup both fail,
// kept as text on a job run.
func TestDiagnoseSplitsBackupModels(t *testing.T) {
	text := "AI errors: 5/5 conversations failed. First error: 9router/cx/gpt-6-luna: openai api error 403: {\"error\":\"client_not_allowed\"}\n" +
		"gemini/gemini-3.8-flash: gemini api error: Error 429, Message: You exceeded your current quota, please check your plan and billing details."
	got := Diagnose(text, "", "", 0)
	want := Diagnosis{
		Causes: []string{"9Router từ chối kết nối, có thể do khóa API hoặc quyền truy cập", "Gemini (dự phòng) đã hết hạn mức sử dụng"},
		Fixes:  []string{"kiểm tra khóa API và quyền truy cập của 9Router", "kiểm tra gói cước và hạn mức của Gemini"},
		Codes:  []string{"9router / cx/gpt-6-luna: HTTP 403 client_not_allowed", "gemini / gemini-3.8-flash: HTTP 429"},
		Known:  true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestDiagnoseNamesWhoIsAtFault(t *testing.T) {
	flow := Diagnose(`langflow api error (status 500): {"detail":"Error code: 401 - Incorrect API key provided"}`, "langflow", "flow-1", 500)
	if flow.Causes[0] != "model trong flow Langflow từ chối kết nối, có thể do khóa API hoặc quyền truy cập" {
		t.Errorf("flow: %+v", flow)
	}
	tools := Diagnose("list agent tools: mcp tools/list: http 403: forbidden", "openai", "gpt", 0)
	if tools.Causes[0] != "máy chủ công cụ của app đang gặp sự cố" || len(tools.Fixes) != 0 {
		t.Errorf("tools: %+v", tools)
	}
}

func TestCode(t *testing.T) {
	for text, want := range map[string]string{
		`openai api error 403: {"error":"client_not_allowed"}`:                                        "HTTP 403 client_not_allowed",
		`openai api error 401: {"error":{"message":"Incorrect","type":"x","code":"invalid_api_key"}}`: "HTTP 401 invalid_api_key",
		`openai api error 400: {"error":"customer 0903 said hello"}`:                                  "HTTP 400",
		"context deadline exceeded":                                                                   "quá thời gian chờ",
		"order 500 pieces not found":                                                                  "",
	} {
		if got := Code(text, 0); got != want {
			t.Errorf("Code(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestCleanHidesSecrets(t *testing.T) {
	key := "sk-" + strings.Repeat("a", 24)
	if got := Clean("Bearer "+key+" api_key=abc123", 200); strings.Contains(got, key) || strings.Contains(got, "abc123") {
		t.Fatalf("secret shown: %s", got)
	}
}

// A limit that passes within a minute and an account without credit both come
// as HTTP 429, and both providers write about billing in both.
func TestLastingTellsALimitFromAnEmptyAccount(t *testing.T) {
	for text, want := range map[string]Kind{
		`openai api error 429: {"error":{"message":"Your account is not active, please check your billing details on our website.","type":"billing_not_active","code":"billing_not_active"}}`:                                         Quota,
		`openai api error 429: {"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"insufficient_quota","code":"insufficient_quota"}}`:                                          Quota,
		`openai api error 429: {"error":{"message":"Rate limit reached for gpt-5.4 on tokens per min (TPM). You can add a payment method at https://platform.openai.com/account/billing.","code":"rate_limit_exceeded"}}`:             Busy,
		"gemini api error: Error 429, Message: You exceeded your current quota, please check your plan and billing details. Please retry in 38.5s., Details: [map[quotaId:GenerateRequestsPerMinutePerProjectPerModel-FreeTier]]":     Busy,
		"gemini api error: Error 429, Message: You exceeded your current quota. Please retry in 38.5s., Details: [map[quotaId:GenerateRequestsPerDayPerProjectPerModel-FreeTier]]":                                                    Quota,
		`langflow api error (status 500): {"detail":"Error 429, Message: You exceeded your current quota, please check your plan and billing details. Please retry in 12s., Details: [quotaId:GenerateRequestsPerMinutePerProject]"}`: Busy,
		`langflow api error (status 500): {"detail":"You exceeded your current quota. Please retry in 12s. quotaId:GenerateRequestsPerDayPerProject"}`:                                                                                Quota,
		`langflow api error (status 500): {"detail":"Error code: 429 - Your account is not active, type: billing_not_active"}`:                                                                                                        Quota,
		`claude api error: 400 Bad Request {"error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`:                                                                        Quota,
		`openai api error 401: {"error":{"code":"invalid_api_key"}}`: Refused,
		"openai api error 503: overloaded":                           Down,
	} {
		if got := Classify(text, 0); got != want {
			t.Errorf("Classify(%q) = %s, want %s", text, got.Key(), want.Key())
		}
		if got := Lasting(text, 0); got != want.NeedsPerson() {
			t.Errorf("Lasting(%q) = %v", text, got)
		}
	}
	refused, busy := "openai/gpt-5.4: openai api error 401: x", "gemini/gemini-3.8-flash: gemini api error: Error 503, Message: x"
	if !Lasting(refused+"\n"+"9router/a: openai api error 403: x", 401) || Lasting(refused+"\n"+busy, 401) {
		t.Error("a chain lasts only when all of its models do")
	}
	if Lasting("list agent tools: mcp tools/list: http 403: forbidden", 0) {
		t.Error("the app's own tool server is not a provider setting")
	}
	for kind := range kindKeys {
		if KindOf(kind.Key()) != kind {
			t.Errorf("KindOf(%q)", kind.Key())
		}
	}
}

func TestProviderWords(t *testing.T) {
	text := `openai API HTTP 401: {"error":{"message":"Incorrect API key provided: sk-abcdefghijklmnop1234. \"Find\" yours.","code":"invalid_api_key"}}`
	if got := ProviderWords(text); got != `Incorrect API key provided: [đã ẩn]. "Find" yours.` {
		t.Errorf("words = %q", got)
	}
	if got := ProviderWords("dial tcp: no such host"); got != "" {
		t.Errorf("words = %q", got)
	}
}
