package salesmissions

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The user's ask (2026-12-07): after a mission is assigned the bot should
// write to the customer first instead of waiting. The bot finds where the
// customer can be reached, writes the opening without the floor price, sends
// it in the chat the customer used last, and remembers what it said.
func TestOpeningMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tenant := pkg.NewUUID()
	at := time.Now().UTC().Truncate(time.Second)
	oa, oldOA, personal := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	account := "9" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	must(db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "op-" + tenant[:8], Settings: "{}", CreatedAt: at, UpdatedAt: at}).Error)
	must(agentswitch.Set(db.DB, tenant, true))
	for _, ch := range []models.Channel{
		{ID: oa, ChannelType: "zalo_oa", Name: "BBI", ExternalID: "oa-" + tenant[:8]},
		{ID: oldOA, ChannelType: "zalo_oa", Name: "BBI cũ", ExternalID: "oa-old-" + tenant[:8]},
		{ID: personal, ChannelType: "personal_zalo_import", Name: "Sale Lan", ExternalID: account},
	} {
		ch.TenantID, ch.CredentialsEncrypted, ch.Metadata, ch.IsActive, ch.CreatedAt, ch.UpdatedAt = tenant, []byte("x"), "{}", true, at, at
		must(db.DB.Create(&ch).Error)
	}
	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "oa-user-1", Name: "Thuần", Status: "approved", CustomerCode: "S084", CreatedAt: at, UpdatedAt: at}
	must(db.DB.Create(&customer).Error)
	// Another customer's chats are never offered.
	must(db.DB.Create(&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "oa-user-2", Name: "Lan", Status: "approved", CustomerCode: "S001", CreatedAt: at, UpdatedAt: at}).Error)
	sender, verified := "900000555", at
	must(db.DB.Create(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal, AccountExternalID: account, Kind: "customer",
		TargetID: customer.ID, SenderID: &sender, VerifiedAt: &verified, ExpiresAt: at.Add(time.Hour), CreatedAt: at}).Error)
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "S084 - Thuần", ZaloGroupID: "grp-1", ChannelID: oa, CustomerCode: "S084", CreatedAt: at, UpdatedAt: at}
	alert := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Sale nội bộ", ZaloGroupID: "grp-staff", ChannelID: oa, CustomerCode: "S084", CreatedAt: at, UpdatedAt: at}
	must(db.DB.Create(&group).Error)
	must(db.DB.Create(&alert).Error)
	chat := func(channel, ext, user string, ago time.Duration) {
		conv := models.Conversation{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ExternalConversationID: ext, ExternalUserID: user, Metadata: "{}", CreatedAt: at, UpdatedAt: at}
		must(db.DB.Create(&conv).Error)
		must(db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: conv.ID, ExternalMessageID: pkg.NewUUID(), SenderType: "customer",
			Content: "hi", Attachments: "[]", RawData: "{}", SentAt: at.Add(-ago), CreatedAt: at}).Error)
		// The bot's later messages do not count as the customer writing.
		must(db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: tenant, ConversationID: conv.ID, ExternalMessageID: pkg.NewUUID(), SenderType: "agent",
			Content: "dạ", Attachments: "[]", RawData: "{}", SentAt: at, CreatedAt: at}).Error)
	}
	chat(oa, "oa-user-1", "oa-user-1", 50*time.Hour)
	chat(oldOA, "oa-user-1", "oa-user-1", 10*24*time.Hour)
	chat(personal, "user:"+sender, sender, 26*time.Hour)
	chat(oa, "grp-1", "", 3*time.Hour)
	chat(oa, "oa-user-2", "oa-user-2", time.Hour)
	t.Cleanup(func() {
		for _, m := range []any{&models.SalesMissionQuestion{}, &models.SalesMissionEvent{}, &models.SalesMission{}, &models.Message{}, &models.Conversation{}, &models.CRMGroup{},
			&models.PersonalZaloIdentityLink{}, &models.ZaloCustomer{}, &models.Channel{}} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	list, err := Contacts(ctx, tenant, "s084", alert.ID, "")
	must(err)
	var got []string
	for _, c := range list {
		got = append(got, c.Label())
		if strings.Contains(c.Key, "oa-user") || strings.Contains(c.Key, sender) || strings.Contains(c.Key, "grp-") {
			t.Fatalf("contact key shows a Zalo id: %s", c.Key)
		}
	}
	want := []string{"Zalo OA BBI · nhóm S084 - Thuần", "Zalo cá nhân Sale Lan · chat riêng", "Zalo OA BBI · chat riêng", "Zalo OA BBI cũ · chat riêng"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("contacts = %q, want %q", got, want)
	}
	// The bot does not open a conversation as a staff member.
	must(db.DB.Model(&models.Channel{}).Where("id = ?", personal).Update("metadata", `{"staff_account":true}`).Error)
	if left, err := Contacts(ctx, tenant, "s084", alert.ID, ""); err != nil || len(left) != len(list)-1 || slices.ContainsFunc(left, func(c Contact) bool { return c.ChannelID == personal }) {
		t.Errorf("with a staff member's own Zalo: %v %v", left, err)
	}
	must(db.DB.Model(&models.Channel{}).Where("id = ?", personal).Update("metadata", "{}").Error)
	if !list[2].Usable || list[3].Usable || !strings.Contains(list[3].Reason, "7 ngày") {
		t.Fatalf("OA within 7 days must be usable and the old one not: %+v", list)
	}

	m := models.SalesMission{ID: pkg.NewUUID(), TenantID: tenant, Title: "Xả FF800", CustomerCode: "S084", CustomerName: "Thuần", SKU: "FF800", ProductName: "LS2 FF800",
		Unit: "Cái", Quantity: 10, WholeLot: true, LotMode: LotSKU, OpeningPrice: 1_700_000, FloorPrice: 1_500_000, CurrentOffer: 1_700_000,
		Status: StatusActive, CloseMode: CloseCustomerConfirm, AlertGroupID: alert.ID, OpenFirst: true, CreatedAt: at, UpdatedAt: at}
	must(db.DB.Create(&m).Error)

	var sent []string
	savedWrite, savedOA, savedPersonal := writeOpening, sendOAText, SendPersonalZaloText
	t.Cleanup(func() { writeOpening, sendOAText, SendPersonalZaloText = savedWrite, savedOA, savedPersonal })
	opening := "Dạ chào anh Thuần, bên em có lô 10 mũ LS2 FF800 giá 1.700.000 đ/cái, anh lấy nguyên lô không ạ?"
	var wroteFor []string
	writeOpening = func(_ context.Context, got models.SalesMission, crmGroupID string) (string, error) {
		if strings.Contains(Brief(got, time.UTC), "1.500.000") {
			t.Fatal("the opening's input holds the floor price")
		}
		wroteFor = append(wroteFor, crmGroupID)
		return opening, nil
	}
	sendOAText = func(_ context.Context, ch models.Channel, userID, groupID, text string) error {
		sent = append(sent, ch.Name+"|"+userID+"|"+groupID+"|"+text)
		return nil
	}
	SendPersonalZaloText = func(_ context.Context, ch models.Channel, threadType, threadID, text string, _ time.Time) (string, error) {
		sent = append(sent, ch.Name+"|"+threadType+"|"+threadID+"|"+text)
		return "sent", nil
	}

	must(agentswitch.Set(db.DB, tenant, false))
	if _, err := SendOpening(ctx, tenant, m.ID, OpeningRequest{}); !errors.Is(err, agentswitch.ErrOff) || len(sent) != 0 {
		t.Fatalf("opening while AI Agents is off: %v, sent %q", err, sent)
	}
	must(agentswitch.Set(db.DB, tenant, true))
	// Turned off while the AI writes: nothing goes out. An automatic opening
	// waits for the switch, one a person asked for is given back to them.
	write, realNow := writeOpening, now
	now = func() time.Time { return at.Add(24 * time.Hour) } // the chat is quiet
	var writeErr error
	writeOpening = func(context.Context, models.SalesMission, string) (string, error) {
		must(agentswitch.Set(db.DB, tenant, false))
		return opening, writeErr
	}
	for i, auto := range []bool{true, false, true, false} {
		if i == 2 {
			writeErr = errors.New("model stopped too") // not reported as a failed opening
		}
		must(agentswitch.Set(db.DB, tenant, true))
		if !MarkOpening(ctx, tenant, m.ID) {
			t.Fatal("opening still claimed")
		}
		_, err := SendOpening(ctx, tenant, m.ID, OpeningRequest{Auto: auto})
		var held models.SalesMission
		must(db.DB.Where("id = ?", m.ID).Take(&held).Error)
		if want := map[bool]string{true: OpeningWaiting, false: ""}[auto]; !errors.Is(err, agentswitch.ErrOff) || len(sent) != 0 || held.OpeningStatus != want {
			t.Fatalf("auto=%t, switched off while writing: %v, sent %q, status %q", auto, err, sent, held.OpeningStatus)
		}
	}
	followUpWrite := writeFollowUp
	writeFollowUp = func(context.Context, models.SalesMission, models.SalesMissionQuestion) (string, error) {
		must(agentswitch.Set(db.DB, tenant, false))
		return "Dạ giá đó được ạ", nil
	}
	question := models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: tenant, MissionID: m.ID, Status: QuestionAnswered, ChatChannelID: oa, ChatUserID: "oa-user-1", AskedAt: at, ExpiresAt: at.Add(time.Hour)}
	must(db.DB.Create(&question).Error)
	must(agentswitch.Set(db.DB, tenant, true))
	followUp(ctx, question, m)
	must(db.DB.Where("id = ?", question.ID).Take(&question).Error)
	if len(sent) != 0 || question.FollowUp != "skipped" {
		t.Fatalf("follow-up switched off while writing: sent %q, follow_up %q", sent, question.FollowUp)
	}
	must(db.DB.Delete(&question).Error)
	writeOpening, writeFollowUp, now = write, followUpWrite, realNow
	must(agentswitch.Set(db.DB, tenant, true))

	if !MarkOpening(ctx, tenant, m.ID) || MarkOpening(ctx, tenant, m.ID) {
		t.Fatal("one opening at a time")
	}
	out, err := SendOpening(ctx, tenant, m.ID, OpeningRequest{})
	must(err)
	if len(sent) != 1 || sent[0] != "BBI||grp-1|"+opening {
		t.Fatalf("sent = %q, want the opening in the customer's group", sent)
	}
	// Written for the group it goes to: its profile is read with that group's permissions.
	if len(wroteFor) != 1 || wroteFor[0] == "" || "group:"+wroteFor[0] != list[0].Key {
		t.Fatalf("opening written for %q, want the group of %s", wroteFor, list[0].Key)
	}
	var row models.SalesMission
	must(db.DB.Where("id = ?", m.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningSent || row.OpeningText != opening || row.OpeningVia != "Zalo OA BBI · nhóm S084 - Thuần" || row.OpeningAt == nil || out.OpeningStatus != OpeningSent {
		t.Fatalf("opening not kept: %+v", row)
	}
	var events []models.SalesMissionEvent
	must(db.DB.Where("mission_id = ? AND kind = ?", m.ID, EventOpening).Find(&events).Error)
	if len(events) != 1 || events[0].Text != opening || events[0].Actor != ActorBot {
		t.Fatalf("opening event = %+v", events)
	}
	if brief := Brief(row, time.UTC); !strings.Contains(brief, "Bot đã nhắn chào hàng trước") || !strings.Contains(brief, "anh lấy nguyên lô không") {
		t.Fatalf("the agent must read what it said first:\n%s", brief)
	}

	// The manager picks the personal Zalo chat and writes the text.
	sent = nil
	personalKey := list[1].Key
	MarkOpening(ctx, tenant, m.ID)
	_, err = SendOpening(ctx, tenant, m.ID, OpeningRequest{Contact: personalKey, Text: "Anh Thuần ơi, lô FF800 giá tốt nè", UserID: "u1"})
	must(err)
	if len(sent) != 1 || sent[0] != "Sale Lan|user|"+sender+"|Anh Thuần ơi, lô FF800 giá tốt nè" {
		t.Fatalf("sent = %q", sent)
	}
	// A manager text naming the floor is refused; nothing is sent.
	sent = nil
	MarkOpening(ctx, tenant, m.ID)
	_, err = SendOpening(ctx, tenant, m.ID, OpeningRequest{Text: "giá chót 1tr5 nha anh", UserID: "u1"})
	var field *FieldError
	if !errors.As(err, &field) || len(sent) != 0 {
		t.Fatalf("floor in the text: err=%v sent=%q", err, sent)
	}
	// An AI text naming the floor is not sent either.
	writeOpening = func(context.Context, models.SalesMission, string) (string, error) {
		return "giá thấp nhất 1.500.000 đ", nil
	}
	MarkOpening(ctx, tenant, m.ID)
	if _, err := SendOpening(ctx, tenant, m.ID, OpeningRequest{}); err == nil || len(sent) != 0 {
		t.Fatalf("AI floor leak: err=%v sent=%q", err, sent)
	}
	must(db.DB.Where("id = ?", m.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningFailed || row.OpeningText != "Anh Thuần ơi, lô FF800 giá tốt nè" {
		t.Fatalf("a failed try keeps the last sent text: %+v", row)
	}
	// The OA chat older than 7 days cannot be chosen.
	MarkOpening(ctx, tenant, m.ID)
	writeOpening = func(context.Context, models.SalesMission, string) (string, error) { return opening, nil }
	if _, err := SendOpening(ctx, tenant, m.ID, OpeningRequest{Contact: list[3].Key}); !errors.Is(err, ErrNoContact) || len(sent) != 0 {
		t.Fatalf("old OA chat: err=%v sent=%q", err, sent)
	}

	// The test console writes the opening and sends nothing.
	sandbox := m
	sandbox.ID, sandbox.Sandbox, sandbox.OpeningStatus, sandbox.OpeningText = pkg.NewUUID(), true, "", ""
	must(db.DB.Create(&sandbox).Error)
	text, err := SandboxOpening(ctx, tenant, sandbox.ID, "")
	must(err)
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", sandbox.ID).Take(&row).Error)
	if text != opening || len(sent) != 0 || row.OpeningStatus != OpeningSent || row.OpeningVia != "Thử Sales agent" {
		t.Fatalf("console opening: text=%q sent=%q row=%+v", text, sent, row)
	}
	if _, err := SendOpening(ctx, tenant, sandbox.ID, OpeningRequest{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a sandbox mission never reaches a real chat: %v", err)
	}

	// Chat scope: a mission for 1:1 chats never offers the group, and the
	// other way round.
	private, err := Contacts(ctx, tenant, "S084", alert.ID, ScopePrivate)
	must(err)
	groups, err := Contacts(ctx, tenant, "S084", alert.ID, ScopeGroup)
	must(err)
	if len(private) != 3 || private[0].Kind != ContactPersonal || len(groups) != 1 || groups[0].Kind != ContactGroup {
		t.Fatalf("scope: private=%+v groups=%+v", private, groups)
	}

	// The user's follow-up ask (2026-12-07 12:21): when the bot cannot write
	// first (here the mission's OA chat is past Zalo's 7 days), it must not
	// fail quietly: it asks the person in charge with every way still open,
	// reads their answer and changes the mission itself.
	// The earlier customer-mapped fixture must never receive staff reports.
	if err := sendToGroup(ctx, m, "internal"); err == nil {
		t.Fatal("customer group accepted for a staff report")
	}
	must(db.DB.Model(&alert).Update("customer_code", "").Error)
	savedNow, savedGroup, savedRead := now, sendGroupMessage, readOpeningChoice
	t.Cleanup(func() { now, sendGroupMessage, readOpeningChoice = savedNow, savedGroup, savedRead })
	clock := at.Add(20 * time.Minute)
	now = func() time.Time { return clock }
	var staff []string
	sendGroupMessage = func(_ context.Context, _ models.Channel, groupID, text string) error {
		staff = append(staff, groupID+"|"+text)
		return nil
	}
	sent = nil
	m2 := m
	m2.ID, m2.OpeningStatus, m2.OpeningText, m2.OpeningVia, m2.OpeningAt = pkg.NewUUID(), "", "", "", nil
	m2.OpeningContact, m2.ChatScope, m2.OwnerUserID = list[3].Key, ScopePrivate, "owner-1"
	must(db.DB.Create(&m2).Error)
	if !StartOpening(ctx, tenant, m2.ID) || len(sent) != 0 {
		t.Fatalf("an unreachable chat sends nothing: %q", sent)
	}
	var qs []models.SalesMissionQuestion
	must(db.DB.Where("mission_id = ?", m2.ID).Find(&qs).Error)
	if len(qs) != 1 || qs[0].Kind != KindOpening || qs[0].Status != QuestionPending || len(qs[0].Options) != 5 {
		t.Fatalf("opening question = %+v", qs)
	}
	q := qs[0]
	options := optionLines(q.Options)
	for _, want := range []string{"1. Nhắn ở Zalo OA BBI · nhóm S084 - Thuần, bot sẽ tư vấn cả trong nhóm", "2. Nhắn ở Zalo cá nhân Sale Lan · chat riêng",
		"3. Nhắn ở Zalo OA BBI · chat riêng", "4. Không nhắn trước", "5. Tạm dừng nhiệm vụ"} {
		if !strings.Contains(options, want) {
			t.Fatalf("options miss %q:\n%s", want, options)
		}
	}
	if len(staff) != 1 || !strings.HasPrefix(staff[0], "grp-staff|") || !strings.Contains(staff[0], q.Code) ||
		!strings.Contains(staff[0], "Zalo OA BBI cũ · chat riêng không nhắn được") || !strings.Contains(staff[0], "7 ngày") || !strings.Contains(staff[0], "5. Tạm dừng") {
		t.Fatalf("question to the person in charge = %q", staff)
	}
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m2.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningNoContact {
		t.Fatalf("status = %q", row.OpeningStatus)
	}
	if len(WaitingQuestions(ctx, row)) != 0 {
		t.Fatal("the bot does not wait on a question about where to open")
	}
	// A retry does not ask twice.
	StartOpening(ctx, tenant, m2.ID)
	var count int64
	db.DB.Model(&models.SalesMissionQuestion{}).Where("mission_id = ?", m2.ID).Count(&count)
	if count != 1 || len(staff) != 1 {
		t.Fatalf("asked again: %d questions, %d messages", count, len(staff))
	}
	// An answer the AI cannot place keeps the question open.
	readOpeningChoice = func(_ context.Context, _ models.SalesMission, got models.SalesMissionQuestion, text string) (openingChoice, error) {
		return openingChoice{Reply: "Anh/chị muốn em nhắn ở đâu ạ?"}, nil
	}
	reply := HandleManagerReply(ctx, tenant, "owner-1", "ừm để xem", Chat{})
	if !reply.Handled || reply.Ack != "Anh/chị muốn em nhắn ở đâu ạ?" {
		t.Fatalf("unclear answer: %+v", reply)
	}
	// The person in charge answers in their own words; the AI picks the
	// group, the mission's chat scope widens and the greeting goes out.
	greeting := "Chào anh Thuần, lô FF800 về rồi nè anh"
	readOpeningChoice = func(_ context.Context, _ models.SalesMission, got models.SalesMissionQuestion, text string) (openingChoice, error) {
		if got.ID != q.ID || !strings.Contains(text, "nhóm") {
			t.Fatalf("AI input: %+v %q", got, text)
		}
		return openingChoice{Option: "1", Greeting: greeting, Reply: "Dạ em nhắn trong nhóm S084 ngay ạ."}, nil
	}
	reply = HandleManagerReply(ctx, tenant, "owner-1", "nhắn trong nhóm đi em, chào anh Thuần lô FF800 về rồi nè", Chat{})
	if !reply.Handled || reply.Ack != "Dạ em nhắn trong nhóm S084 ngay ạ." {
		t.Fatalf("answer: %+v", reply)
	}
	reply.FollowUp(ctx)
	if len(sent) != 1 || sent[0] != "BBI||grp-1|"+greeting {
		t.Fatalf("sent = %q", sent)
	}
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m2.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningSent || row.OpeningContact != list[0].Key || row.ChatScope != ScopeAll || !row.OpenFirst || row.OpeningText != greeting {
		t.Fatalf("mission not changed: %+v", row)
	}
	must(db.DB.Where("id = ?", q.ID).Take(&q).Error)
	if q.Status != QuestionAnswered {
		t.Fatalf("question = %+v", q)
	}

	// A chat that stays busy: the bot waits, then gives up after 2 hours and
	// asks; "chờ khách nhắn" turns the opening off.
	sent, staff = nil, nil
	clock = at.Add(time.Minute)
	m3 := m2
	m3.ID, m3.OpeningStatus, m3.OpeningText, m3.OpeningVia, m3.OpeningAt, m3.OpeningContact, m3.ChatScope = pkg.NewUUID(), "", "", "", nil, "", ScopeAll
	must(db.DB.Create(&m3).Error)
	StartOpening(ctx, tenant, m3.ID)
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m3.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningWaiting || row.OpeningNextAt == nil || !row.OpeningNextAt.Equal(at.Add(QuietGap)) || len(sent) != 0 {
		t.Fatalf("busy chat: %+v sent=%q", row, sent)
	}
	must(db.DB.Model(&models.SalesMission{}).Where("id = ?", m3.ID).Update("opening_wait_since", clock.Add(-OpeningMaxWait)).Error)
	StartOpening(ctx, tenant, m3.ID)
	qs = nil
	must(db.DB.Where("mission_id = ? AND status = ?", m3.ID, QuestionPending).Find(&qs).Error)
	if len(qs) != 1 || len(staff) != 1 || !strings.Contains(staff[0], "bận suốt 2 tiếng") || !strings.Contains(optionLines(qs[0].Options), "(thử lại chỗ này)") {
		t.Fatalf("give up: %+v %q", qs, staff)
	}
	readOpeningChoice = func(context.Context, models.SalesMission, models.SalesMissionQuestion, string) (openingChoice, error) {
		return openingChoice{Option: "4"}, nil
	}
	reply = HandleManagerReply(ctx, tenant, "owner-1", "thôi chờ khách nhắn đi", Chat{})
	reply.FollowUp(ctx)
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m3.ID).Take(&row).Error)
	if row.OpenFirst || len(sent) != 0 || !strings.Contains(reply.Ack, "Không nhắn trước") {
		t.Fatalf("wait choice: %+v ack=%q sent=%q", row, reply.Ack, sent)
	}
	// Without the AI a bare number still works; when the customer starts
	// talking the question about the opening is dropped.
	askOpening(ctx, row, "thử", "")
	readOpeningChoice = func(context.Context, models.SalesMission, models.SalesMissionQuestion, string) (openingChoice, error) {
		return openingChoice{}, errors.New("AI down")
	}
	if got, ok := pickOption(qs[0].Options, "số 5"); !ok || got.Key != choicePause {
		t.Fatalf("pickOption = %+v", got)
	}
	if _, err := Ask(ctx, tenant, m3.ID, AskInput{Question: "Khách trả 1.600.000 được không?", Price: 1_600_000}); err != nil {
		t.Fatal(err)
	}
	qs = nil
	must(db.DB.Where("mission_id = ? AND kind = ? AND status = ?", m3.ID, KindOpening, QuestionCancelled).Find(&qs).Error)
	if len(qs) != 1 {
		t.Fatalf("opening question not dropped when the bot asks about the deal: %+v", qs)
	}

	// The start time: a scheduled mission starts by itself and opens.
	sent = nil
	clock = at.Add(20 * time.Minute)
	m4 := m3
	m4.ID, m4.Status, m4.OpenFirst, m4.ChatScope, m4.OwnerUserID = pkg.NewUUID(), StatusScheduled, true, ScopePrivate, ""
	start := at
	m4.StartAt = &start
	must(db.DB.Create(&m4).Error)
	Tick(ctx)
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m4.ID).Take(&row).Error)
	if row.Status != StatusActive || row.OpeningStatus != OpeningSent || len(sent) != 1 || sent[0] != "Sale Lan|user|"+sender+"|"+opening {
		t.Fatalf("scheduled start: %+v sent=%q", row, sent)
	}
	// A customer who wrote first and is already being sold to gets no
	// opening.
	sent = nil
	m5 := m4
	m5.ID, m5.Status, m5.OpeningStatus, m5.Offers = pkg.NewUUID(), StatusActive, "", 1
	must(db.DB.Create(&m5).Error)
	StartOpening(ctx, tenant, m5.ID)
	row = models.SalesMission{}
	must(db.DB.Where("id = ?", m5.ID).Take(&row).Error)
	if row.OpeningStatus != OpeningSkipped || len(sent) != 0 {
		t.Fatalf("engaged customer: %+v sent=%q", row, sent)
	}
}
