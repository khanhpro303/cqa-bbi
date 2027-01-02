package chatmemory

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func historyTenant(t *testing.T, channelType string) (tenant, channel string) {
	t.Helper()
	connectTestMySQL(t)
	SetEnabled(true)
	tenant, channel = pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: channelType, Name: "Z", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		SetEnabled(false)
		for _, m := range []any{&models.Message{}, &models.Conversation{}, &models.ChatSession{}, &models.ChatSessionDeletion{}, &models.ChatCustomerProfile{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	return tenant, channel
}

func said(turns []RecentTurn) string {
	var out []string
	for _, turn := range turns {
		out = append(out, turn.Speaker+": "+turn.Text)
	}
	return strings.Join(out, " | ")
}

// The OA's history goes on across the sessions of one person in one role. It
// has what staff wrote from the OA, and nothing from a deleted session or from
// when the chat was with someone else.
func TestOAHistoryMySQL(t *testing.T) {
	tenant, channel := historyTenant(t, "zalo_oa")
	ctx := t.Context()
	now := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	tick := func() time.Time { now = now.Add(time.Minute); return now }
	turn := func(user, code, agentType string) Turn {
		return Turn{TenantID: tenant, ChannelID: channel, SessionID: pkg.NewUUID(), ZaloUserID: user, CustomerCode: code, AgentType: agentType}
	}
	n := 0
	customer := func(in Turn, text string) string {
		n++
		id := "in-" + in.SessionID[:8] + string(rune('a'+n))
		RecordInbound(ctx, in, Inbound{MessageID: id, Text: text, SentAt: tick()})
		return id
	}
	bot := func(in Turn, text string) {
		n++
		RecordOutbound(WithTurn(ctx, in), channel, channels.SentMessage{MessageID: "out-" + in.SessionID[:8] + string(rune('a'+n)), UserID: in.ZaloUserID, Text: text, SentAt: tick()})
	}
	line := func(user, text string, staff, outbound bool) {
		if err := RecordZaloOALine(ctx, GroupLine{TenantID: tenant, ChannelID: channel, ZaloUserID: user, SenderID: user, Staff: staff, Outbound: outbound,
			Inbound: Inbound{MessageID: pkg.NewUUID(), Text: text, SentAt: tick()}}); err != nil {
			t.Fatal(err)
		}
	}

	// The bot asks, the session closes, the customer opens another and answers.
	first := turn("u1", "S1", "public")
	customer(first, "FF800 còn size L không")
	long := "Dạ còn.\n- đen\n- trắng " + strings.Repeat("x", 2000)
	bot(first, long)
	line("u1", "Để mình giữ hàng cho bạn nha", true, true)
	line("u1", "Đơn #12 đã giao", false, true)
	line("u1", "ok shop", false, false)
	second := turn("u1", "S1", "public")
	current := customer(second, "chào bull, màu đen nha")
	got, since := OAHistory(ctx, OAChat{Turn: second, MessageIDs: []string{current}})
	want := "Khách: FF800 còn size L không | Bot: " + long + " | Nhân viên: Để mình giữ hàng cho bạn nha | Bot: [Tin OA đã gửi, không rõ tự động hay do nhân viên] Đơn #12 đã giao | Khách: ok shop"
	if said(got) != want || since.IsZero() {
		t.Fatalf("history since %v = %s", since, said(got))
	}
	// Before this step the new session knew nothing of it.
	if old := ConversationTurns(ctx, second.SessionID, current, "chào bull, màu đen nha", "", false); len(old) != 0 {
		t.Fatalf("the old reader = %s", said(old))
	}
	// Earlier messages of the turn itself are in the message, not the history,
	// and what came after it is a turn of its own.
	again := customer(second, "giao chiều nha")
	time.Sleep(5 * time.Millisecond)
	customer(second, "à thôi khỏi giao")
	if got, _ := OAHistory(ctx, OAChat{Turn: second, MessageIDs: []string{"turn-of-both", current, again}}); said(got) != want {
		t.Fatalf("collected turn = %s", said(got))
	}

	// A session deleted in the app is not read again.
	if err := db.DB.Model(&models.ChatSession{}).Where("id = ?", first.SessionID).Update("status", "skipped").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := DeleteClosedSession(ctx, tenant, first.SessionID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := OAHistory(ctx, OAChat{Turn: second, MessageIDs: []string{current}}); said(got) != "Bot: [Tin OA đã gửi, không rõ tự động hay do nhân viên] Đơn #12 đã giao | Khách: ok shop" {
		t.Fatalf("after deleting = %s", said(got))
	}

	// The chat was with staff, then with a customer of another code: each reads
	// only their own run, also of what was said between sessions.
	staff := turn("u2", "", "private")
	customer(staff, "công nợ S9 bao nhiêu")
	bot(staff, "S9 còn nợ 45 triệu")
	line("u2", "ghi chú nội bộ", false, false)
	before := turn("u2", "S1", "public")
	customer(before, "giá sỉ S1")
	other := turn("u2", "S2", "public")
	customer(other, "còn hàng không")
	last := customer(other, "alo")
	if got, _ := OAHistory(ctx, OAChat{Turn: other, MessageIDs: []string{last}}); said(got) != "Khách: còn hàng không" {
		t.Fatalf("another customer's = %s", said(got))
	}
	// The role changes while the session is open: what was said before is not for
	// the customer that the person is now, nor the other way round.
	open := turn("u7", "", "private")
	customer(open, "giá vốn FF800")
	bot(open, "giá vốn 1tr2")
	line("u7", "nhắc nội bộ", true, true)
	asCustomer := open
	asCustomer.AgentType, asCustomer.CustomerCode = "public", "S1"
	first7 := customer(asCustomer, "còn hàng không")
	if got, _ := OAHistory(ctx, OAChat{Turn: asCustomer, MessageIDs: []string{first7}}); got == nil || len(got) != 0 {
		t.Fatalf("the first message in another role read %s", said(got))
	}
	bot(asCustomer, "Dạ còn.")
	line("u7", "em giữ hàng nha", true, true)
	last = customer(asCustomer, "lấy 2 cái")
	if got, _ := OAHistory(ctx, OAChat{Turn: asCustomer, MessageIDs: []string{last}}); said(got) != "Khách: còn hàng không | Bot: Dạ còn. | Nhân viên: em giữ hàng nha" {
		t.Fatalf("in another role = %s", said(got))
	}
	if got, _ := OAHistory(ctx, OAChat{Turn: open, MessageIDs: []string{last}}); strings.Contains(said(got), "còn hàng") {
		t.Fatalf("as staff again = %s", said(got))
	}
	// So is an alert that came after their last session as staff, long ago.
	long8 := turn("u8", "", "private")
	customer(long8, "x")
	if err := db.DB.Model(&models.ChatSession{}).Where("id = ?", long8.SessionID).Updates(map[string]any{"started_at": time.Now().Add(-31 * time.Hour), "last_activity_at": time.Now().Add(-30 * time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	line("u8", "Cảnh báo nội bộ", false, true)
	now8 := turn("u8", "S1", "public")
	last = customer(now8, "alo")
	if got, _ := OAHistory(ctx, OAChat{Turn: now8, MessageIDs: []string{last}}); len(got) != 0 {
		t.Fatalf("an old alert = %s", said(got))
	}
	// Someone who was verified before is a guest now: this session alone.
	guest := turn("u2", "", "public")
	customer(guest, "cho hỏi")
	line("u2", "nhân viên trả lời", true, true)
	last = customer(guest, "shop ơi")
	if got, _ := OAHistory(ctx, OAChat{Turn: guest, Guest: true, MessageIDs: []string{last}}); said(got) != "Khách: cho hỏi" {
		t.Fatalf("a guest who had access = %s", said(got))
	}
	staffAgain := turn("u3", "", "private")
	last = customer(staffAgain, "x")
	if got, since := OAHistory(ctx, OAChat{Turn: staffAgain, MessageIDs: []string{last}}); got == nil || len(got) != 0 || !since.IsZero() {
		t.Fatalf("a first message = %v since %v", got, since)
	}

	// In a group each person reads their own exchange with the bot, not past
	// the day the group got its customer.
	group := func(user string) Turn {
		in := turn(user, "S1", "public")
		in.ZaloGroupID = "g1"
		return in
	}
	g := group("u4")
	customer(g, "u4 hỏi giá")
	RecordOutbound(WithTurn(ctx, g), channel, channels.SentMessage{MessageID: "g-out", GroupID: "g1", Text: "giá 2tr", SentAt: tick()})
	moved := tick()
	g5 := group("u5")
	customer(g5, "u5 hỏi khác")
	g2 := group("u4")
	customer(g2, "vậy lấy 2 cái")
	last = customer(g2, "nha")
	for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) { // a group reply is stored in the background
		var count int64
		if db.DB.Model(&models.Message{}).Where("tenant_id = ? AND external_message_id = 'g-out'", tenant).Count(&count); count == 1 {
			break
		}
	}
	got, _ = OAHistory(ctx, OAChat{Turn: g2, MessageIDs: []string{last}})
	if said(got) != "Khách: u4 hỏi giá | Bot: giá 2tr | Khách: vậy lấy 2 cái" {
		t.Fatalf("group = %s", said(got))
	}
	if got, _ := OAHistory(ctx, OAChat{Turn: g2, Since: moved, MessageIDs: []string{last}}); said(got) != "Khách: vậy lấy 2 cái" {
		t.Fatalf("group since it moved = %s", said(got))
	}
	SetEnabled(false)
	if got, _ := OAHistory(ctx, OAChat{Turn: second}); got != nil {
		t.Fatalf("with chat memory off = %v", got)
	}
}

// The summary of a session that the agent reads word for word is not told a
// second time; the profile card and older summaries stay.
func TestPromptContextLeavesOutWhatTheHistoryHasMySQL(t *testing.T) {
	tenant, channel := historyTenant(t, "zalo_oa")
	now := time.Now()
	started := now.Add(-2 * time.Hour)
	for _, row := range []any{
		&models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, SubjectType: "user", SubjectID: "u1", AgentType: "public", StartedAt: started, LastActivityAt: started.Add(time.Minute),
			Status: "summarized", SummarizedAt: &now, Summary: "Hỏi nón FF800.", Intents: "[]", Products: "[]", Issues: "[]", CreatedAt: now, UpdatedAt: now},
		&models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, SubjectType: "user", SubjectID: "u1", Profile: "{}", Card: "Gọi là anh Huy.", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	read := func(since time.Time) string {
		return PromptContext(WithHistorySince(t.Context(), since), tenant, channel, "user", "u1", "")
	}
	for name, c := range map[string]struct {
		since   time.Time
		summary bool
	}{"no history": {time.Time{}, true}, "history from inside it": {started.Add(time.Second), true}, "history from before it": {started.Add(-time.Second), false}} {
		if got := read(c.since); strings.Contains(got, "FF800") != c.summary || !strings.Contains(got, "anh Huy") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A personal Zalo chat is read back to when it was last with this person in
// this role, around what was deleted in the app.
func TestPersonalHistorySpanMySQL(t *testing.T) {
	tenant, channel := historyTenant(t, "personal_zalo_import")
	now := time.Now().Truncate(time.Second)
	ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	session := func(agentType, code string, from, to int) models.ChatSession {
		s := models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, SubjectType: "user", SubjectID: "456", AgentType: agentType, CustomerCode: code,
			Source: models.ChatSessionSourcePersonalZalo, StartedAt: ago(from), LastActivityAt: ago(to), Status: "skipped", Intents: "[]", Products: "[]", Issues: "[]", CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	turn := PersonalTurn{TenantID: tenant, ChannelID: channel, ThreadType: "user", ThreadID: "456", CustomerCode: "S1", AgentType: "public", At: now}
	day := now.Add(-HistoryWindow)
	span, ok := PersonalHistorySpan(t.Context(), turn, day)
	if !ok || !span.From.Equal(day) || !span.Has(ago(60)) || span.Has(day.Add(-time.Second)) {
		t.Fatalf("a chat with no sessions: %+v %v", span, ok)
	}
	session("private", "", 600, 500)
	session("public", "S1", 400, 390)
	gone := session("public", "S1", 300, 280)
	session("public", "S1", 100, 90)
	if _, _, err := DeleteClosedSession(t.Context(), tenant, gone.ID, false); err != nil {
		t.Fatal(err)
	}
	span, ok = PersonalHistorySpan(t.Context(), turn, day)
	var has []int
	for _, minutes := range []int{550, 450, 400, 350, 300, 270, 240, 95, 10} {
		if span.Has(ago(minutes)) {
			has = append(has, minutes)
		}
	}
	if !ok || !slices.Equal(has, []int{400, 350, 240, 95, 10}) {
		t.Fatalf("read %v minutes ago, ok=%v", has, ok)
	}
	turn.CustomerCode = "S2"
	if span, ok = PersonalHistorySpan(t.Context(), turn, day); !ok || span.Has(ago(1)) || !span.Has(now) {
		t.Fatalf("a customer new to the chat: %+v", span)
	}
	SetEnabled(false)
	if _, ok = PersonalHistorySpan(t.Context(), turn, day); ok {
		t.Fatal("known with chat memory off")
	}
}
