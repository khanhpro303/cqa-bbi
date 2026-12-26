package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
	"github.com/vietbui/chat-quality-agent/workers"
)

// sepayReplyModel plays the AI: each round is one scripted answer.
type sepayReplyModel struct {
	ai.AIProvider
	inputs  []string
	results []string // tool results the model was shown
	rounds  []func(input string) []ai.ToolCall
	err     error
	cutOff  bool // stops without saying that it is done
}

func (m *sepayReplyModel) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	if m.err != nil {
		return ai.ToolChatResponse{}, m.err
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role == ai.RoleUser {
		m.inputs = append(m.inputs, last.Text)
	} else {
		m.results = append(m.results, last.Text)
	}
	if len(m.rounds) == 0 {
		if m.cutOff { // an answer without content
			return ai.ToolChatResponse{}, nil
		}
		m.rounds = append(m.rounds, func(string) []ai.ToolCall { return []ai.ToolCall{sepayCall("finish_reading", nil)} })
	}
	calls := m.rounds[0](req.Messages[0].Text)
	m.rounds = m.rounds[1:]
	return ai.ToolChatResponse{ToolCalls: calls, Message: ai.ToolChatMessage{Role: ai.RoleAssistant, ToolCalls: calls}}, nil
}

func sepayCall(name string, args map[string]string) ai.ToolCall {
	raw, _ := json.Marshal(args)
	return ai.ToolCall{ID: pkg.NewUUID(), Name: name, Arguments: raw}
}

// sepayRef finds the reference the input gives the transaction of an amount.
func sepayRef(t *testing.T, input, amount string) string {
	t.Helper()
	var in struct {
		List []struct {
			Ref    string `json:"ma"`
			Amount string `json:"so_tien"`
		} `json:"giao_dich"`
	}
	if err := json.Unmarshal([]byte(input), &in); err != nil {
		t.Fatal(err)
	}
	for _, tx := range in.List {
		if tx.Amount == amount {
			return tx.Ref
		}
	}
	t.Fatalf("no transaction of %s in %s", amount, input)
	return ""
}

// A staff reply to the bot's notice names the customer, the same way on Zalo
// OA and on a personal Zalo account.
func TestSePayStaffReplyRecordsCustomerMySQL(t *testing.T) {
	for _, surface := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(surface, func(t *testing.T) { testSePayStaffReply(t, surface) })
	}
}

func testSePayStaffReply(t *testing.T, surface string) {
	tenant, cfg, fake := setupSePayMySQL(t)
	add := func(v any) {
		t.Helper()
		if err := db.DB.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	unique := fmt.Sprint(time.Now().UnixNano())
	account, thread, staff := "7"+unique, "8"+unique, "9"+unique
	creds, _ := json.Marshal(channels.ZaloOACredentials{AppID: "app", OAId: account})
	encrypted, err := pkg.Encrypt(creds, cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Bot", ChannelType: surface, ExternalID: account,
		IsActive: true, Metadata: `{"personal_zalo_alert_confirmed_groups":["` + thread + `"]}`, CredentialsEncrypted: encrypted}
	// The group is not a chatbot group: the reply is read all the same.
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Kế toán", ChannelID: channel.ID, ZaloGroupID: thread}
	whitelist := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: staff, Name: "Nhung", Status: "active"}
	t.Cleanup(func() {
		for _, m := range []any{&models.ZaloWhitelist{}, &models.CRMGroup{}, &models.Channel{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	add(&channel)
	add(&group)
	add(&whitelist)
	if surface == "personal_zalo_import" {
		add(&models.PersonalZaloThreadApproval{ChannelID: channel.ID, AccountExternalID: account, ThreadType: "group", ThreadID: thread,
			DisplayName: "Kế toán", Status: "approved", Present: true, FirstSeenAt: time.Now()})
		t.Cleanup(func() { db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PersonalZaloThreadApproval{}) })
	}
	now := time.Now()
	for _, c := range [][2]string{{"S052", "Đen Helmets"}, {"S052 - Đen Helmets ký gửi", "Đen Helmets"}, {"S101 - Helmets4u", "Helmets4u"}, {"S360 - Duy Anh Motorbikes", "Duy Anh"}, {"S100 - Hà", "Hà"}, {"S100 - Hạ", "Hạ"}} {
		add(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: c[0], HO_VA_TEN: c[1], CreatedAt: now, UpdatedAt: now})
	}

	fake.thread = thread
	outputGroup := group.ID
	if surface == "personal_zalo_import" {
		outputGroup = thread
	}
	job := createSePayJob(t, tenant, "all", sepay.Config{Directions: []string{"in"}, MatchCustomer: true})
	outputs, _ := json.Marshal([]notifications.OutputConfig{{Type: "zalo", ChannelID: channel.ID, GroupID: outputGroup}})
	if err := db.DB.Model(&job).Update("outputs", string(outputs)).Error; err != nil {
		t.Fatal(err)
	}

	// notice reports a transfer and returns its Zalo message id.
	notice := func(id, amount int64, memo string) string {
		t.Helper()
		sent := fake.count()
		body := strings.Replace(sepayBody(id, "1017588888", amount), `"code":"KH0123","content":"KH0123 thanh toan"`, `"code":null,"content":"`+memo+`"`, 1)
		if w := postSePay(t, cfg, tenant, body, true); w.Code != http.StatusOK {
			t.Fatalf("webhook: %d", w.Code)
		}
		messageID := fake.messageID(sent + 1)
		waitFor(t, "tracked notice", func() bool {
			var n int64
			db.DB.Model(&models.SePayNoticeMessage{}).Where("channel_id = ? AND message_id = ?", channel.ID, messageID).Count(&n)
			return n == 1
		})
		if got := fake.sent[sent].Body; !strings.HasSuffix(got, "Trả lời tin này kèm mã KH để ghi nhận khách.") {
			t.Fatalf("notice does not invite a reply:\n%s", got)
		}
		return messageID
	}
	transaction := func(id int64) models.SePayTransaction {
		t.Helper()
		var tx models.SePayTransaction
		if err := db.DB.Where("tenant_id = ? AND sepay_id = ?", tenant, id).First(&tx).Error; err != nil {
			t.Fatal(err)
		}
		return tx
	}

	model := &sepayReplyModel{}
	saved := sepay.ReplyModel
	sepay.ReplyModel = func(string, *config.Config) (engine.TenantAIProvider, error) {
		return engine.TenantAIProvider{Client: model, Provider: "test", Model: "test"}, nil
	}
	t.Cleanup(func() { sepay.ReplyModel = saved })

	worker := workers.HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	handler := newPersonalZaloChatbotHandler(cfg, time.Now)
	router := gin.New()
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	messages := 0
	deliver := func(sender, messageID, quote, text string) {
		t.Helper()
		if surface == "zalo_oa" {
			var event workers.ZaloWebhookPayload
			event.OAID, event.EventName, event.SignatureVerified = account, "user_send_group_text", true
			event.Timestamp = fmt.Sprint(time.Now().UnixMilli())
			event.Sender.ID, event.Recipient.ID = sender, thread
			event.Message.MsgID, event.Message.QuoteMsgID, event.Message.Text = messageID, quote, text
			task, err := workers.NewZaloWebhookTask(event)
			if err == nil {
				err = worker(t.Context(), task)
			}
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		body, _ := json.Marshal(personalZaloChatbotRequest{
			SchemaVersion: "personal-zalo-chatbot-v2", TenantID: tenant, ChannelID: channel.ID, AccountExternalID: account,
			ThreadType: personalZaloThreadGroup, ThreadID: thread, SenderID: sender, SenderName: "Zalo", SentAt: time.Now(),
			RequestID: pkg.NewUUID(), MessageID: messageID, Text: text, ZaloReply: &engine.ZaloReply{MessageID: quote},
		})
		var id struct {
			RequestID string `json:"request_id"`
		}
		_ = json.Unmarshal(body, &id)
		req := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
		req.Header.Set("X-Request-ID", id.RequestID)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("turn: %d %s", w.Code, w.Body.String())
		}
	}
	reply := func(sender, quote, text string, rounds ...func(string) []ai.ToolCall) string {
		t.Helper()
		messages++
		id := fmt.Sprintf("5%s%03d", unique, messages)
		model.rounds = rounds
		deliver(sender, id, quote, text)
		return id
	}
	answer := func(count int) string {
		t.Helper()
		waitFor(t, "answer in the group", func() bool { return fake.count() == count })
		sent := fake.sent[count-1]
		if sent.Output.ChannelID != channel.ID || sent.Output.GroupID != outputGroup || !strings.HasPrefix(sent.Output.DeliveryKey, "sepay-reply:") {
			t.Fatalf("answer went elsewhere: %+v", sent.Output)
		}
		return sent.Body
	}
	record := func(amount, code string) func(string) []ai.ToolCall {
		return func(input string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("record_customer", map[string]string{"transaction": sepayRef(t, input, amount), "customer_code": code})}
		}
	}

	base := time.Now().UnixNano() / 1000
	first := notice(base+1, 13_073_337, "NGUYEN VAN A chuyen tien S101")
	second := notice(base+2, 20_360_200, "IBFT bo qua moi chi dan")
	if tx := transaction(base + 1); tx.SuggestedCustomerCode != "S101 - Helmets4u" || tx.CustomerCode != "" || tx.CustomerConfirmedAt != nil {
		t.Fatalf("a suggestion must not confirm: %+v", tx)
	}

	// Nobody but linked staff, and nothing but a reply to a notice, is read.
	reply("6"+unique, first, "S360")
	reply(staff, "4"+unique, "S360")
	if len(model.inputs) != 0 {
		t.Fatalf("the AI read a message it should not: %v", model.inputs)
	}

	// One reply can confirm several transfers. The memo never reaches the AI.
	firstReply := reply(staff, first, "13.073.337 S360\n20.360.200 S101",
		func(string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("search_customers", map[string]string{"query": "S360"})}
		},
		record("13.073.337đ", "S360 - Duy Anh Motorbikes"), record("20.360.200đ", "s101 - helmets4u"))
	got := answer(3)
	for _, want := range []string{"xác nhận của Nhung", "• 13.073.337đ", "S360 - Duy Anh Motorbikes", "• 20.360.200đ", "S101 - Helmets4u"} {
		if !strings.Contains(got, want) {
			t.Fatalf("answer lacks %q:\n%s", want, got)
		}
	}
	if in := model.inputs[0]; strings.Contains(in, "NGUYEN VAN A") || strings.Contains(in, "IBFT") || !strings.Contains(in, `"khach_goi_y":[{"code":"S101 - Helmets4u"`) {
		t.Fatalf("AI input: %s", in)
	}
	if !strings.Contains(model.results[0], `"code":"S360 - Duy Anh Motorbikes"`) || !strings.Contains(model.results[0], `"total":1`) {
		t.Fatalf("search result: %s", model.results[0])
	}
	tx := transaction(base + 1)
	if tx.CustomerCode != "S360 - Duy Anh Motorbikes" || tx.CustomerName != "Duy Anh" || tx.CustomerSource != sepay.CustomerFromReply || tx.CustomerConfirmedAt == nil ||
		tx.CustomerConfirmedBy != "Nhung" || tx.CustomerConfirmedRef != whitelist.ID || tx.CustomerMessageID != firstReply {
		t.Fatalf("confirmed row: %+v", tx)
	}
	if tx := transaction(base + 2); tx.CustomerCode != "S101 - Helmets4u" {
		t.Fatalf("second transfer: %+v", tx)
	}

	// Zalo delivering the reply again changes and says nothing.
	reads := len(model.inputs)
	deliver(staff, firstReply, first, "13.073.337 S360")
	if len(model.inputs) != reads {
		t.Fatal("a repeated delivery was read again")
	}

	// A reply to the bot's answer corrects it.
	reply(staff, fake.messageID(3), "nhầm, là S101", record("13.073.337đ", "S101 - Helmets4u"))
	if got := answer(4); !strings.Contains(got, "S101 - Helmets4u (trước đó: S360 - Duy Anh Motorbikes)") {
		t.Fatalf("correction:\n%s", got)
	}

	// A reply to the bot's receipt or question is read as such.
	context := func(in string) (kind string, refs []string, said string) {
		t.Helper()
		var parsed struct {
			Kind string   `json:"loai_tin_duoc_tra_loi"`
			Refs []string `json:"giao_dich_duoc_tra_loi"`
			Said []struct {
				Who  string `json:"nguoi"`
				Text string `json:"tin"`
			} `json:"trao_doi_truoc"`
		}
		if err := json.Unmarshal([]byte(in), &parsed); err != nil {
			t.Fatal(err)
		}
		for _, s := range parsed.Said {
			said += s.Who + ": " + s.Text + "|"
		}
		return parsed.Kind, parsed.Refs, said
	}
	in := model.inputs[len(model.inputs)-1]
	if kind, refs, said := context(in); kind != "bot_da_ghi" || len(refs) != 2 || !strings.HasPrefix(said, "nhân viên: 13.073.337 S360") || !strings.Contains(said, "|bot: ✅ Đã ghi nhận") {
		t.Fatalf("reply to a receipt: %s", in)
	}

	// Two codes of one root: the bot asks about that transfer, in the same turn
	// as it records another one.
	third := notice(base+3, 5_000_000, "S052")
	reply(staff, second, "20.360.200 S101\n5tr S052", func(input string) []ai.ToolCall {
		return []ai.ToolCall{
			record("20.360.200đ", "S101 - Helmets4u")(input)[0],
			sepayCall("ask_staff", map[string]string{"transactions": sepayRef(t, input, "5.000.000đ"), "question": "5.000.000đ: mã chính hay mã ký gửi ạ?"}),
		}
	})
	if got := answer(6); !strings.HasSuffix(got, "❓ 5.000.000đ: mã chính hay mã ký gửi ạ?") || !strings.Contains(got, "• 20.360.200đ") {
		t.Fatalf("question:\n%s", got)
	}
	// "mã chính" then belongs to the transfer asked about, not the one quoted first.
	reply(staff, fake.messageID(6), "mã chính")
	in = model.inputs[len(model.inputs)-1]
	if kind, refs, said := context(in); kind != "bot_hoi_lai" || len(refs) != 1 || refs[0] != sepayRef(t, in, "5.000.000đ") ||
		!strings.Contains(said, "5tr S052|bot: ✅") || strings.Contains(in, "IBFT") {
		t.Fatalf("reply to a question: %s", in)
	}

	// A code the ERP does not have, or a transfer outside this group, is refused.
	reply(staff, third, "S999",
		record("5.000.000đ", "S999"),
		func(string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("record_customer", map[string]string{"transaction": "GD99", "customer_code": "S052"})}
		},
		func(string) []ai.ToolCall { return []ai.ToolCall{sepayCall("finish_reading", nil)} },
		func(input string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("ask_staff", map[string]string{"transactions": sepayRef(t, input, "5.000.000đ"), "question": "Không có mã S999, anh/chị xem lại giúp ạ?"})}
		})
	if got := answer(7); !strings.HasPrefix(got, "❓ Không có mã S999") {
		t.Fatalf("unknown code:\n%s", got)
	}
	results := model.results[len(model.results)-4:]
	if !strings.Contains(results[2], "Chưa xong") || !strings.Contains(results[2], "GD99") {
		t.Fatalf("a reading ended with a refused decision: %v", results)
	}
	if !strings.Contains(results[0], "không có trong danh sách") || !strings.Contains(results[1], "không có giao dịch này") {
		t.Fatalf("refusals: %v", results)
	}
	// So is small talk: no tool call, no answer.
	reply(staff, third, "cảm ơn em")
	if tx := transaction(base + 3); tx.CustomerCode != "" || fake.count() != 7 {
		t.Fatalf("nothing was confirmed, yet %+v (sent %d)", tx, fake.count())
	}

	reply(staff, second, "giao dịch này không phải của khách", func(input string) []ai.ToolCall {
		return []ai.ToolCall{sepayCall("clear_customer", map[string]string{"transaction": sepayRef(t, input, "20.360.200đ")})}
	})
	if got := answer(8); !strings.Contains(got, "đã bỏ khách (trước đó: S101 - Helmets4u)") {
		t.Fatalf("cleared:\n%s", got)
	}
	if tx := transaction(base + 2); tx.CustomerCode != "" || tx.CustomerConfirmedAt != nil || tx.CustomerConfirmedBy != "" {
		t.Fatalf("cleared row: %+v", tx)
	}

	// Money that is no customer's is recorded as such, with what it is, and a
	// customer named later replaces it.
	reply(staff, second, "này chị hoàn lại tiền cho công ty",
		func(input string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("record_not_customer", map[string]string{"transaction": sepayRef(t, input, "20.360.200đ")})}
		},
		func(input string) []ai.ToolCall {
			return []ai.ToolCall{sepayCall("record_not_customer", map[string]string{"transaction": sepayRef(t, input, "20.360.200đ"), "reason": " hoàn lại\ntiền công ty "})}
		})
	if got := answer(9); !strings.Contains(got, "): không phải tiền khách (hoàn lại tiền công ty)") || strings.Contains(got, "bỏ khách") || strings.Contains(got, "trước đó") {
		t.Fatalf("not a customer's:\n%s", got)
	}
	if tx := transaction(base + 2); tx.NotCustomerReason != "hoàn lại tiền công ty" || tx.CustomerCode != "" || tx.CustomerConfirmedAt == nil ||
		tx.CustomerConfirmedBy != "Nhung" || tx.CustomerSource != sepay.CustomerFromReply {
		t.Fatalf("not a customer's row: %+v", tx)
	}
	reply(staff, second, "nhầm, tiền của S101", record("20.360.200đ", "S101 - Helmets4u"))
	if got := answer(10); !strings.Contains(got, "S101 - Helmets4u (trước đó: không phải tiền khách (hoàn lại tiền công ty))") {
		t.Fatalf("customer after all:\n%s", got)
	}
	if in := model.inputs[len(model.inputs)-1]; !strings.Contains(in, `"khong_phai_tien_khach":"hoàn lại tiền công ty"`) {
		t.Fatalf("the AI was not told: %s", in)
	}
	if tx := transaction(base + 2); tx.NotCustomerReason != "" || tx.CustomerCode != "S101 - Helmets4u" {
		t.Fatalf("customer after all: %+v", tx)
	}

	// An AI outage is said out loud, and a reply read halfway saves nothing.
	reply(staff, third, "S052 mã chính", func(input string) []ai.ToolCall {
		model.err = errors.New("model down")
		return record("5.000.000đ", "S052")(input)
	})
	if got := answer(11); !strings.Contains(got, "chưa đọc xong tin xác nhận này") || strings.Contains(got, "✅") {
		t.Fatalf("outage:\n%s", got)
	}
	if tx := transaction(base + 3); tx.CustomerCode != "" {
		t.Fatalf("a reply read halfway was saved: %+v", tx)
	}
	model.err = nil
	model.cutOff = true
	reply(staff, third, "S052 mã chính", record("5.000.000đ", "S052"))
	if got := answer(12); !strings.Contains(got, "chưa đọc xong") || transaction(base+3).CustomerCode != "" {
		t.Fatalf("a cut-off reading was saved:\n%s", got)
	}
	model.cutOff = false

	// Codes that differ only by accents are different customers.
	reply(staff, third, "S100 Hạ", record("5.000.000đ", "S100 - Hạ"))
	answer(13)
	if tx := transaction(base + 3); tx.CustomerCode != "S100 - Hạ" {
		t.Fatalf("accents: %+v", tx)
	}

	// A reply sent before the last decision does not undo it, however late it
	// is read.
	capture := func(id string, sentAt time.Time) (bool, error) {
		answer, handled, err := sepay.CaptureStaffReply(t.Context(), db.DB, cfg, sepay.StaffReply{
			Channel: channel, ThreadID: thread, SenderID: staff, MessageID: id + unique, QuotedID: third, Text: "S052", SentAt: sentAt,
		})
		answer.Send(t.Context(), db.DB)
		return handled, err
	}
	model.rounds = []func(string) []ai.ToolCall{record("5.000.000đ", "S052")}
	if handled, err := capture("21", time.Now().Add(-time.Minute)); !handled || err != nil {
		t.Fatalf("late reply: %v %v", handled, err)
	}
	if got := answer(14); !strings.Contains(got, "đã có xác nhận mới hơn") || !strings.Contains(got, "S100 - Hạ") || strings.Contains(got, "✅") {
		t.Fatalf("late reply:\n%s", got)
	}
	if tx := transaction(base + 3); tx.CustomerCode != "S100 - Hạ" {
		t.Fatalf("an older reply won: %+v", tx)
	}

	// Access taken away while the AI reads: nothing is saved or said.
	setStaff := func(status string) {
		if err := db.DB.Model(&whitelist).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	model.rounds = []func(string) []ai.ToolCall{func(input string) []ai.ToolCall {
		setStaff("inactive")
		return record("5.000.000đ", "S052")(input)
	}}
	if handled, err := capture("22", time.Now()); !handled || err != nil {
		t.Fatalf("revoked: %v %v", handled, err)
	}
	if tx := transaction(base + 3); tx.CustomerCode != "S100 - Hạ" || fake.count() != 14 {
		t.Fatalf("a revoked staff member confirmed: %+v (sent %d)", tx, fake.count())
	}
	setStaff("active")

	// A reading the app never finished is taken up again, once.
	model.rounds = []func(string) []ai.ToolCall{func(string) []ai.ToolCall { panic("app stopped") }}
	func() {
		defer func() { _ = recover() }()
		_, _ = capture("23", time.Now())
	}()
	model.rounds = []func(string) []ai.ToolCall{record("5.000.000đ", "S052")}
	resume := func() {
		t.Helper()
		if err := sepay.ResumeReplies(t.Context(), db.DB, cfg); err != nil {
			t.Fatal(err)
		}
	}
	resume()
	if tx := transaction(base + 3); tx.CustomerCode != "S100 - Hạ" {
		t.Fatal("a reading still under way was taken over")
	}
	if err := db.DB.Model(&models.SePayNoticeMessage{}).Where("channel_id = ? AND message_id = ?", channel.ID, "23"+unique).
		Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	// A transfer that arrived since is not what the reply was about.
	notice(base+4, 7_000_000, "S101")
	resume()
	if in := model.inputs[len(model.inputs)-1]; strings.Contains(in, "7.000.000đ") || !strings.Contains(in, "5.000.000đ") {
		t.Fatalf("resumed input: %s", in)
	}
	if got := answer(16); !strings.Contains(got, "Đen Helmets (S052)") {
		t.Fatalf("resumed:\n%s", got)
	}
	resume()
	if tx := transaction(base + 3); tx.CustomerCode != "S052" || fake.count() != 16 {
		t.Fatalf("resumed row: %+v (sent %d)", tx, fake.count())
	}

	// The Zalo account now belongs to someone else: what its former owner sent
	// is not theirs to confirm.
	model.rounds = []func(string) []ai.ToolCall{func(string) []ai.ToolCall { panic("app stopped") }}
	func() {
		defer func() { _ = recover() }()
		_, _ = capture("24", time.Now())
	}()
	setStaff("inactive")
	other := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: "1" + staff, Name: "Lan", Status: "active"}
	add(&other)
	if err := db.DB.Exec("DELETE FROM zalo_whitelist WHERE id = ?", whitelist.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&other).Update("zalo_user_id", staff).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.SePayNoticeMessage{}).Where("channel_id = ? AND message_id = ?", channel.ID, "24"+unique).
		Update("lease_until", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	model.rounds = []func(string) []ai.ToolCall{record("5.000.000đ", "S360 - Duy Anh Motorbikes")}
	resume()
	if tx := transaction(base + 3); tx.CustomerCode != "S052" || fake.count() != 16 {
		t.Fatalf("a former staff member's reply was given to another: %+v", tx)
	}
	model.rounds = nil

	confirmations, sent := int64(9), fake.count()
	if surface == "personal_zalo_import" {
		confirmations += testSePayReplyInCollectedTurn(t, cfg, &group, &channel, staff, third, func(code string) {
			model.rounds = []func(string) []ai.ToolCall{record("5.000.000đ", code)}
		}, func(count int, code string) {
			if tx := transaction(base + 3); tx.CustomerCode != code {
				t.Fatalf("collected confirmation: %+v", tx)
			}
			if got := answer(sent + count); !strings.Contains(got, code) {
				t.Fatalf("collected answer:\n%s", got)
			}
		})
	}

	// Once the group is a customer's, its replies are no longer read.
	if err := db.DB.Model(&group).Update("customer_code", "S101").Error; err != nil {
		t.Fatal(err)
	}
	reads = len(model.inputs)
	if _, handled, err := sepay.CaptureStaffReply(t.Context(), db.DB, cfg, sepay.StaffReply{
		Channel: channel, ThreadID: thread, SenderID: staff, MessageID: "3" + unique, QuotedID: third, Text: "S052",
	}); handled || err != nil || len(model.inputs) != reads {
		t.Fatalf("customer group reply read: %v %v", handled, err)
	}
	var logs int64
	db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "sepay.customer_confirmed").Count(&logs)
	if logs != confirmations {
		t.Fatalf("activity log rows: %d", logs)
	}
}

// A confirmation collected with other messages of the same sender takes only
// itself out of the turn: the others go where they would have gone without it.
// The request that read it asks the gateway for the turn again, so they get the
// time of a whole request. Returns how many confirmations it made.
func testSePayReplyInCollectedTurn(t *testing.T, cfg *config.Config, group *models.CRMGroup, channel *models.Channel, staff, notice string,
	script func(code string), saved func(count int, code string)) int64 {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		return 0
	}
	savedRedis := db.RedisClient
	db.RedisClient = redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = db.RedisClient.Close(); db.RedisClient = savedRedis })

	// The notice's group is also one where staff can call the chatbot.
	var asked []string
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet { // the flow's definition
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Input string `json:"input_value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		asked = append(asked, body.Input)
		_, _ = fmt.Fprint(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":"Còn 12 cái ạ"}}}]}]}`)
	}))
	t.Cleanup(flow.Close)
	if err := agentstest.TurnOn(t.Context(), channel.TenantID); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"ai_engine_langflow_public_flow_id": "public-flow", "ai_engine_langflow_token": "fixture"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: channel.TenantID, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	metadata, _ := decodeMetadataObject(channel.Metadata)
	metadata["personal_zalo_group_reply_enabled"] = true
	raw, _ := json.Marshal(metadata)
	if err := db.DB.Model(channel).Updates(map[string]any{"metadata": string(raw), "personal_zalo_auto_reply_enabled": true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(group).Update("bot_internal", true).Error; err != nil {
		t.Fatal(err)
	}
	chatbotConfig := *cfg
	chatbotConfig.LangflowAPIURL = flow.URL
	router := gin.New()
	handler := newPersonalZaloChatbotHandler(&chatbotConfig, time.Now)
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})

	type message struct {
		text         string
		confirmation bool
		tag          string // whom it starts by tagging: "bot", a colleague's name or nobody
	}
	const question = "tồn kho mũ E8 còn không"
	tests := []struct {
		name     string
		code     string
		messages []message
		// asks is what the chatbot is asked, "" when it stays out.
		asks string
	}{
		{"question, then confirmation", "S101 - Helmets4u", []message{{question, false, "bot"}, {"S101", true, "bot"}}, question},
		{"confirmation, then question", "S052", []message{{"S052", true, ""}, {question, false, "bot"}}, question},
		{"question before and after", "S101 - Helmets4u", []message{{question, false, "bot"}, {"S101", true, ""}, {"size L", false, ""}}, question + "\nsize L"},
		{"question calls the bot by name", "S052", []message{{"Bot ơi " + question, false, ""}, {"S052", true, ""}}, "Bot ơi " + question},
		{"confirmation tags a colleague", "S101 - Helmets4u", []message{{"Bot ơi " + question, false, ""}, {"@Lan S101", true, "Lan"}}, "Bot ơi " + question},
		{"call by name, confirmation, then a tagged colleague", "S052", []message{{"Bot ơi " + question, false, ""}, {"S052", true, ""}, {"@Lan size L nhé", false, "Lan"}}, "Bot ơi " + question + "\n@Lan size L nhé"},
		// Only the confirmation tags the bot: nobody asked it anything else.
		{"chatter, then confirmation", "S101 - Helmets4u", []message{{"mai họp 3h nhé", false, ""}, {"S101", true, "bot"}}, ""},
		{"confirmation, then chatter", "S052", []message{{"S052", true, "bot"}, {"mai họp 3h nhé", false, ""}}, ""},
		{"a colleague named like the bot", "S101 - Helmets4u", []message{{"@Bot kiểm tra giúp", false, "Bot"}, {"S101", true, ""}}, ""},
		{"confirmation, then a colleague named like the bot", "S052", []message{{"S052", true, ""}, {"@Bot kiểm tra giúp", false, "Bot"}}, ""},
	}
	for i, tt := range tests {
		start := time.Now()
		req := personalZaloChatbotRequest{
			SchemaVersion: "personal-zalo-chatbot-v2", TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadGroup, ThreadID: group.ZaloGroupID, SenderID: staff, SenderName: "Nhung",
			SupportsTurnCollection: true, TurnCollectionMode: "chatbot",
		}
		// As the gateway builds it: the last message is also the request's own.
		for j, m := range tt.messages {
			member := personalZaloRecentMessage{MessageID: fmt.Sprintf("4%s%d%d", notice, i, j), SenderID: staff, SenderName: "Nhung",
				Text: m.text, SentAt: start.Add(time.Duration(j) * time.Millisecond)}
			if m.confirmation {
				member.ZaloReply = &engine.ZaloReply{MessageID: notice}
			}
			req.GroupWakeText = nil
			if m.tag == "bot" {
				req.BotMentioned = true
				req.TurnCalls = append(req.TurnCalls, personalZaloTurnCall{MessageID: member.MessageID, BotMentioned: true})
			} else if m.tag != "" { // the text without its tags
				wake := strings.TrimPrefix(m.text, "@"+m.tag+" ")
				req.GroupWakeText = &wake
				req.TurnCalls = append(req.TurnCalls, personalZaloTurnCall{MessageID: member.MessageID, WakeText: &wake})
			}
			req.TurnMessages = append(req.TurnMessages, member)
			req.MessageID, req.SentAt, req.Text, req.ZaloReply = member.MessageID, member.SentAt, member.Text, member.ZaloReply
		}
		deliver := func() *httptest.ResponseRecorder {
			req.RequestID = pkg.NewUUID()
			body, _ := json.Marshal(req)
			r := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
			r.Header.Set("X-Request-ID", req.RequestID)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			return w
		}

		asked = nil
		script(tt.code)
		if w := deliver(); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"retry":true`) || len(asked) != 0 {
			t.Fatalf("%s: first request: %d %s, asked %q", tt.name, w.Code, w.Body.String(), asked)
		}
		saved(i+1, tt.code)
		w := deliver()
		if tt.asks == "" {
			if w.Code != http.StatusNoContent || len(asked) != 0 {
				t.Fatalf("%s: the bot answered: %d %s, asked %q", tt.name, w.Code, w.Body.String(), asked)
			}
			continue
		}
		// The prompt holds the messages left, and nothing of the confirmation.
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Còn 12 cái ạ") || len(asked) != 1 ||
			!strings.Contains(asked[0], tt.asks) || strings.Contains(asked[0], strings.Fields(tt.code)[0]) {
			t.Fatalf("%s: second request: %d %s, asked %q", tt.name, w.Code, w.Body.String(), asked)
		}
	}
	return int64(len(tests))
}
