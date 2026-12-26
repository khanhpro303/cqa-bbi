package sepay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const samplePayload = `{"id":92704,"gateway":"Vietcombank","transactionDate":"2024-07-02 11:08:33","accountNumber":"1017588888","subAccount":"","code":"KH0123","content":"KH0123 chuyen tien","transferType":"in","description":"NGUYEN VAN A chuyen tien","transferAmount":5000000,"accumulated":105000000,"referenceCode":"FT24012345678"}`

func sign(secret string, ts int64, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "." + body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyHMAC(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	secret := "0123456789abcdef0123"
	auth := Auth{Type: AuthHMAC, Secret: secret}
	ts := now.Unix()
	good := Headers{Signature: sign(secret, ts, samplePayload), Timestamp: strconv.FormatInt(ts, 10)}
	if err := Verify(auth, good, []byte(samplePayload), now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// One byte of the body changed: the signature no longer matches.
	tampered := strings.Replace(samplePayload, "5000000", "9000000", 1)
	if err := Verify(auth, good, []byte(tampered), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered body: got %v", err)
	}
	wrongKey := Headers{Signature: sign("another-secret-0000", ts, samplePayload), Timestamp: good.Timestamp}
	if err := Verify(auth, wrongKey, []byte(samplePayload), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("wrong key: got %v", err)
	}
	old := ts - 6*60
	stale := Headers{Signature: sign(secret, old, samplePayload), Timestamp: strconv.FormatInt(old, 10)}
	if err := Verify(auth, stale, []byte(samplePayload), now); !errors.Is(err, ErrExpired) {
		t.Fatalf("stale timestamp: got %v", err)
	}
	if err := Verify(auth, Headers{}, []byte(samplePayload), now); !errors.Is(err, ErrMissingAuth) {
		t.Fatalf("no headers: got %v", err)
	}
}

func TestVerifyFailsClosedWithoutSecret(t *testing.T) {
	now := time.Now()
	h := Headers{Signature: sign("", now.Unix(), samplePayload), Timestamp: strconv.FormatInt(now.Unix(), 10)}
	for _, typ := range []string{AuthHMAC, AuthAPIKey} {
		if err := Verify(Auth{Type: typ}, h, []byte(samplePayload), now); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("%s with empty secret: got %v", typ, err)
		}
	}
}

func TestVerifyAPIKey(t *testing.T) {
	auth := Auth{Type: AuthAPIKey, Secret: "key-1234567890abcd"}
	now := time.Now()
	if err := Verify(auth, Headers{Authorization: "Apikey key-1234567890abcd"}, nil, now); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if err := Verify(auth, Headers{Authorization: "Apikey nope"}, nil, now); !errors.Is(err, ErrBadAPIKey) {
		t.Fatalf("wrong key: got %v", err)
	}
	if err := Verify(auth, Headers{Authorization: "Bearer key-1234567890abcd"}, nil, now); !errors.Is(err, ErrMissingAuth) {
		t.Fatalf("wrong scheme: got %v", err)
	}
}

func TestParsePayload(t *testing.T) {
	p, err := ParsePayload([]byte(samplePayload))
	if err != nil {
		t.Fatal(err)
	}
	tx := p.Transaction("t1", []byte(samplePayload), time.Now())
	if tx.SePayID != 92704 || tx.TransferAmount != 5000000 || tx.TransferType != "in" || tx.Code != "KH0123" {
		t.Fatalf("unexpected row: %+v", tx)
	}
	// transactionDate is Vietnam time; stored in UTC.
	if got := tx.TransactionDate.Format(time.RFC3339); got != "2024-07-02T04:08:33Z" {
		t.Fatalf("transaction date = %s", got)
	}
	// null code, numbers as strings.
	if p, err := ParsePayload([]byte(`{"id":"7","transferType":"out","transferAmount":"1200","code":null}`)); err != nil || p.ID != 7 || p.TransferAmount != 1200 || p.Code != "" {
		t.Fatalf("lenient parse: %+v %v", p, err)
	}
	for _, bad := range []string{`{}`, `{"id":1,"transferType":"sideways","transferAmount":1}`, `not json`} {
		if _, err := ParsePayload([]byte(bad)); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestConfigFilters(t *testing.T) {
	cfg, err := NormalizeConfig([]byte(`{"directions":["in","IN"],"accounts":[{"number":"1017 588 888","label":"VCB công ty"},{"number":"VA-001"}],"min_amount":100000}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Directions) != 1 || len(cfg.Accounts) != 2 || cfg.Accounts[0].Number != "1017588888" || cfg.Accounts[1].Number != "VA001" {
		t.Fatalf("normalized %+v", cfg)
	}
	base := models.SePayTransaction{TransferType: "in", TransferAmount: 500000, AccountNumber: "1017588888"}
	if !cfg.Accepts(base) {
		t.Fatal("matching transfer rejected")
	}
	out := base
	out.TransferType = "out"
	small := base
	small.TransferAmount = 99999
	other := base
	other.AccountNumber = "999"
	va := other
	va.SubAccount = "VA001"
	for name, tx := range map[string]models.SePayTransaction{"out": out, "small": small, "other account": other} {
		if cfg.Accepts(tx) {
			t.Fatalf("%s accepted", name)
		}
	}
	if !cfg.Accepts(va) {
		t.Fatal("VA in the list rejected")
	}
	if _, err := NormalizeConfig([]byte(`{"directions":[]}`)); err == nil {
		t.Fatal("no direction accepted")
	}
	if !ParseConfig("").Accepts(base) {
		t.Fatal("default config should take money in on every account")
	}
}

func TestRenderNotice(t *testing.T) {
	p, _ := ParsePayload([]byte(samplePayload))
	tx := p.Transaction("t1", []byte(samplePayload), time.Now())
	tpl, _ := engine.LookupTaskPrompt(engine.PromptSePayTransferAlert)
	cfg := Config{Directions: []string{"in"}, Accounts: []Account{{Number: "1017588888", Label: "VCB công ty"}}}
	got := RenderNotice(tpl.Instructions, cfg, tx, []string{"Cửa hàng An (KH0123)"}, true, false)
	for _, want := range []string{"Tiền vào 5.000.000đ", "VCB công ty (••8888)", "KH0123 chuyen tien", "Mã thanh toán: KH0123", "Khách: Cửa hàng An (KH0123)", "105.000.000đ", "11:08 02/07/2024", "FT24012345678"} {
		if !strings.Contains(got, want) {
			t.Fatalf("notice lacks %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "Trả lời tin này kèm mã KH để ghi nhận khách.") {
		t.Fatalf("a Zalo notice should invite a reply:\n%s", got)
	}
	if strings.Contains(got, "1017588888") {
		t.Fatalf("full account number in notice:\n%s", got)
	}
	tx.Code, tx.Accumulated, tx.ReferenceCode = "", 0, ""
	got = RenderNotice(tpl.Instructions, Config{}, tx, nil, false, true)
	for _, gone := range []string{"Mã thanh toán", "Khách:", "Số dư", "tham chiếu", "xác nhận", "Trả lời"} {
		if strings.Contains(got, gone) {
			t.Fatalf("empty line %q kept:\n%s", gone, got)
		}
	}
	if !strings.HasPrefix(got, TestNotice) || !strings.Contains(got, "Vietcombank ••8888") {
		t.Fatalf("test notice:\n%s", got)
	}
}

func TestFormatForEscapesHTMLOutputs(t *testing.T) {
	text := "💰 Tiền vào 1đ\nNội dung CK: <b>x</b> & y"
	if m := FormatFor("zalo", text); m.Body != text || m.Subject != "" {
		t.Fatalf("zalo: %+v", m)
	}
	if m := FormatFor("telegram", text); strings.Contains(m.Body, "<b>") {
		t.Fatalf("telegram not escaped: %s", m.Body)
	}
	m := FormatFor("email", text)
	if strings.Contains(m.Body, "<b>x") || !strings.Contains(m.Body, "<br>") || m.Subject != "💰 Tiền vào 1đ" {
		t.Fatalf("email: %+v", m)
	}
}

func TestFormatVNDAndMask(t *testing.T) {
	if FormatVND(5000000) != "5.000.000đ" || FormatVND(999) != "999đ" || FormatVND(0) != "0đ" {
		t.Fatal(FormatVND(5000000), FormatVND(999))
	}
	if MaskAccount("1017588888") != "••8888" || MaskAccount("12") != "12" {
		t.Fatal(MaskAccount("1017588888"))
	}
}

func TestMatchCustomers(t *testing.T) {
	rows := []models.CachedCustomer{
		{MA: "BINHAN", HO_VA_TEN: "Bình An"},
		{MA: "KH0123", HO_VA_TEN: "Cửa hàng An"},
		{MA: "S052 - Đen Helmets", HO_VA_TEN: "Đen Helmets"},
		{MA: "S0520 - Tài Đạt", HO_VA_TEN: "Tài Đạt"},
		{MA: "S063", HO_VA_TEN: "Hoàng Long"},
		{MA: "S063 - Ký gửi", HO_VA_TEN: "Hoàng Long"},
		{MA: "S063 - Ký gửi", HO_VA_TEN: "Hoàng Long"},
		{MA: "2024001", HO_VA_TEN: "Mã toàn số"},
	}
	for _, tc := range []struct{ name, code, memo, want string }{
		{"payment code", "KH0123", "KH0123 thanh toan", "Cửa hàng An (KH0123)"},
		{"root in the payment code", "S052", "", "S052 - Đen Helmets"},
		{"root in the memo only", "", "S052", "S052 - Đen Helmets"},
		{"memo wrapped by the bank", "", "MBVCB.2024001.s052 chuyen tien.CT tu 0071000 toi 1017588888", "S052 - Đen Helmets"},
		{"longer root is another customer", "", "S0520 tt don", "S0520 - Tài Đạt"},
		{"main and consignment codes", "", "S063 tra tien", "Hoàng Long (S063)|Hoàng Long (S063 - Ký gửi)"},
		{"two customers in one memo", "", "KH0123 va S052", "Cửa hàng An (KH0123)|S052 - Đen Helmets"},
		{"payment code without a customer", "DH1001", "S052 DH1001", "S052 - Đen Helmets"},
		{"code without digits", "BINHAN", "", "Bình An (BINHAN)"},
		{"words and numbers are not codes", "", "BINHAN chuyen 2024001", ""},
		{"unknown", "", "S05 S999", ""},
	} {
		if got := strings.Join(customerLabels(matchCustomers(rows, models.SePayTransaction{Code: tc.code, Content: tc.memo})), "|"); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRenderNoticeSeveralCustomers(t *testing.T) {
	tx := models.SePayTransaction{Gateway: "VCB", Content: "S063", TransferType: DirectionIn, TransferAmount: 1000}
	two := []string{"Hoàng Long (S063)", "Hoàng Long (S063 - Ký gửi)"}
	tpl, _ := engine.LookupTaskPrompt(engine.PromptSePayTransferAlert)
	got := RenderNotice(tpl.Instructions, Config{}, tx, two, false, false)
	if !strings.Contains(got, "⚠️ Khách cần xác nhận (trùng nhiều mã): Hoàng Long (S063); Hoàng Long (S063 - Ký gửi)") || strings.Contains(got, "\nKhách: ") {
		t.Fatalf("notice:\n%s", got)
	}
	// A template the tenant saved earlier has no {cac_khach} line.
	got = RenderNotice("{neu_khach}Khách: {khach}", Config{}, tx, two, false, false)
	if got != "Khách: cần xác nhận, trùng nhiều mã: Hoàng Long (S063); Hoàng Long (S063 - Ký gửi)" {
		t.Fatalf("old template: %q", got)
	}
	if got := joinCustomers([]string{"1", "2", "3", "4", "5", "6", "7"}); got != "1; 2; 3; 4; 5 và 2 mã khác" {
		t.Fatalf("long list: %q", got)
	}
}

func TestSearchCustomersWholeCodes(t *testing.T) {
	rows := []models.CachedCustomer{{MA: "S0520 - Tài Đạt", HO_VA_TEN: "Tài Đạt"}, {MA: "S360", HO_VA_TEN: "Duy Anh Motorbikes"}}
	for _, tc := range []struct {
		query string
		whole bool
		want  string
	}{
		{"S052", true, ""}, // a finished code is never the start of another
		{"S052", false, "S0520 - Tài Đạt"},
		{"s0520", true, "S0520 - Tài Đạt"},
		{"duy anh moto", true, "S360"},
		{"S360 duy anh", true, "S360"},
	} {
		found, _ := searchCustomers(rows, tc.query, 5, tc.whole)
		got := ""
		for _, c := range found {
			got += c.Code
		}
		if got != tc.want {
			t.Errorf("%q whole=%v: got %q, want %q", tc.query, tc.whole, got, tc.want)
		}
	}
}

// "Đúng rồi" can only mean a customer the notice named.
func TestShownCustomers(t *testing.T) {
	one := []models.CachedCustomer{{MA: "KH0123", HO_VA_TEN: "Cửa hàng An"}}
	two := append(one[:1:1], models.CachedCustomer{MA: "KH0123 ký gửi", HO_VA_TEN: "Cửa hàng An"})
	tx := models.SePayTransaction{Content: "Cửa hàng An (KH0123) thanh toan", TransferType: DirectionIn}
	for _, tc := range []struct {
		template string
		found    []models.CachedCustomer
		want     int
	}{
		{"{noi_dung}\n{neu_khach}Khách: {khach}", one, 1},
		{"{noi_dung}", one, 0},                         // only the memo spells it out
		{"{noi_dung}\n{neu_ma}Khách: {khach}", one, 0}, // the line is hidden: no payment code
		{"{noi_dung}\n{neu_nhieu_khach}Cần xác nhận: {cac_khach}", two, 2},
		// The warning shows, the list does not.
		{"{noi_dung}\n{neu_nhieu_khach}Có nhiều mã KH\n{neu_ma}{cac_khach}", two, 0},
	} {
		render := func(labels []string) string { return RenderNotice(tc.template, Config{}, tx, labels, true, false) }
		if got := shownCustomers(render, tc.found); len(got) != tc.want {
			t.Errorf("%q: %v", tc.template, got)
		}
	}
}

type replyModel struct {
	ai.AIProvider
	rounds []ai.ToolChatResponse
	last   string // what the AI was told last
}

func (m *replyModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	m.last = req.Messages[len(req.Messages)-1].Text
	if len(m.rounds) == 0 {
		return ai.ToolChatResponse{}, errors.New("no more rounds")
	}
	resp := m.rounds[0]
	m.rounds = m.rounds[1:]
	return resp, nil
}

// A confirmation the AI could not note is never dropped without a word: the
// reading fails, which the bot says in the group, or goes on.
func TestReplyReadingNeverEndsWithAnOpenDecision(t *testing.T) {
	say := func(text string) ai.ToolChatResponse {
		return ai.ToolChatResponse{Message: ai.ToolChatMessage{Role: ai.RoleAssistant, Text: text}}
	}
	use := func(calls ...string) ai.ToolChatResponse {
		var resp ai.ToolChatResponse
		for _, call := range calls {
			name, args, _ := strings.Cut(call, " ")
			resp.ToolCalls = append(resp.ToolCalls, ai.ToolCall{ID: name, Name: name, Arguments: json.RawMessage(args)})
		}
		resp.Message = ai.ToolChatMessage{Role: ai.RoleAssistant, ToolCalls: resp.ToolCalls}
		return resp
	}
	const (
		finish  = "finish_reading {}"
		ok1     = `record_customer {"transaction":"GD1","customer_code":"S101"}`
		ok2     = `record_customer {"transaction":"GD2","customer_code":"S101"}`
		bad1    = `record_customer {"transaction":"GD1","customer_code":"S999"}`
		bad2    = `record_customer {"transaction":"GD2","customer_code":"S999"}`
		nowhere = `record_customer {"transaction":"GD9","customer_code":"S101"}`
		ask1    = `ask_staff {"transactions":"GD1","question":"Mã nào ạ?"}`
		none1   = `record_not_customer {"transaction":"GD1"}`
	)
	for _, tc := range []struct {
		name   string
		rounds []ai.ToolChatResponse
		done   bool
		order  int
	}{
		{"small talk said twice", []ai.ToolChatResponse{say("Không có gì ạ"), say("Tin này không cần ghi")}, true, 0},
		{"empty, then prose", []ai.ToolChatResponse{say(""), say("Đã hiểu, khách S101")}, false, 0},
		{"asking about one of two refused", []ai.ToolChatResponse{use(bad1, bad2), use(ask1), use(finish)}, false, 0},
		{"one asked, the other made good", []ai.ToolChatResponse{use(bad1, bad2), use(ask1, ok2), use(finish)}, true, 1},
		{"no code", []ai.ToolChatResponse{use(`record_customer {"transaction":"GD1","customer_code":""}`), use(finish)}, false, 0},
		{"not a customer's", []ai.ToolChatResponse{use(`record_not_customer {"transaction":"GD1","reason":"hoàn tiền công ty"}`, finish)}, true, 1},
		{"not a customer's, no reason", []ai.ToolChatResponse{use(none1), use(finish)}, false, 0},
		{"not a customer's, yet a code", []ai.ToolChatResponse{use(`record_not_customer {"transaction":"GD1","reason":"lãi","customer_code":"S101"}`), use(finish)}, false, 0},
		{"a refused correction, then asked", []ai.ToolChatResponse{use(ok1, ok2), use(none1), use(ask1), use(finish)}, true, 1},
		{"a question asked badly, then well", []ai.ToolChatResponse{use(ok1), use(`ask_staff {"transactions":"GD1,GD2","question":""}`),
			use(`ask_staff {"transactions":"GD1,GD2","question":"GD2 mã nào ạ?"}`), use(finish)}, true, 1},
		{"a refused correction, then made good", []ai.ToolChatResponse{use(ok1), use(bad1), use(ok1), use(finish)}, true, 1},
		{"no code, then made good", []ai.ToolChatResponse{use(`record_customer {"transaction":"GD1"}`), use(ok1), use(finish)}, true, 1},
		{"broken arguments", []ai.ToolChatResponse{use(`record_customer {"transaction":"GD1"`), use(finish), use(finish)}, false, 0},
		{"a code of the wrong type", []ai.ToolChatResponse{use(`record_customer {"transaction":"GD1","customer_code":101}`, ok2), use(finish)}, false, 1},
		{"an unknown tool", []ai.ToolChatResponse{use(`save_customer {"transaction":"GD1"}`), use(finish)}, false, 0},
		{"an unknown transaction beside a good one", []ai.ToolChatResponse{use(nowhere, ok1), use(finish)}, false, 1},
		{"the AI confirms after being told", []ai.ToolChatResponse{use(nowhere, ok1), use(finish), use(ok2), use(finish)}, true, 2},
		{"told, but nothing was decided", []ai.ToolChatResponse{use(nowhere), use(finish), use(finish)}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &replyModel{rounds: tc.rounds}
			saved := ReplyModel
			ReplyModel = func(string, *config.Config) (engine.TenantAIProvider, error) {
				return engine.TenantAIProvider{Client: model, Provider: "test", Model: "test"}, nil
			}
			t.Cleanup(func() { ReplyModel = saved })
			turn := &replyTurn{chosen: map[string]CustomerChoice{}, scope: &replyScope{
				customers: []models.CachedCustomer{{MA: "S101", HO_VA_TEN: "Helmets4u"}}, main: 1,
				items: []replyItem{{ref: "GD1", tx: models.SePayTransaction{ID: "one"}}, {ref: "GD2", tx: models.SePayTransaction{ID: "two"}}},
			}}
			err := turn.run(t.Context(), nil, "Nhung", "S101")
			if (err == nil) != tc.done || len(turn.order) != tc.order || len(turn.chosen) != tc.order || len(model.rounds) != 0 {
				t.Fatalf("err %v, decided %v, rounds left %d, last told %q", err, turn.order, len(model.rounds), model.last)
			}
		})
	}
}
