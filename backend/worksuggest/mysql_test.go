package worksuggest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Needs MySQL 8, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./worksuggest
func connectTestMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
}

// office is a company with a boss, two members of staff, and two internal
// groups on a personal Zalo account: both are in "Kho", only Lan in "Kế toán".
type office struct {
	tenant, channel  string
	boss, lan, minh  string
	store, books     string // CRM groups
	chats            map[string]string
	now              time.Time
	job              models.Job
	asked            []map[string]any // what the AI was given to suggest from
	answers          []string         // what it answers next
	matchAsked       []map[string]any
	matchAnswer      string
	told             int
	systems          []string
	runner           *Runner
	sentMessageCount int
}

const (
	storeZalo = "7000000000000000001"
	booksZalo = "7000000000000000002"
	botZalo   = "31001"
	lanZalo   = "31002"
	minhZalo  = "31003"
)

func newOffice(t *testing.T) *office {
	connectTestMySQL(t)
	o := &office{tenant: pkg.NewUUID(), channel: pkg.NewUUID(), boss: pkg.NewUUID(), lan: pkg.NewUUID(), minh: pkg.NewUUID(), store: pkg.NewUUID(), books: pkg.NewUUID(),
		chats: map[string]string{}, now: time.Now().UTC().Truncate(time.Millisecond), matchAnswer: `{"same":[]}`}
	t.Cleanup(func() {
		db.DB.Where("group_id IN ?", []string{o.store, o.books}).Delete(&models.CRMGroupEmployee{})
		db.DB.Where("channel_id = ?", o.channel).Delete(&models.PersonalZaloThreadApproval{})
		for _, row := range append(Models(), &models.Message{}, &models.Conversation{}, &models.InternalWorkMessageLink{}, &models.ManagedInternalWork{}, &models.CustomerCase{}, &models.InternalWorkBatch{},
			&models.JobRun{}, &models.Job{}, &models.AIUsageLog{}, &models.AppSetting{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}) {
			db.DB.Where("tenant_id = ?", o.tenant).Delete(row)
		}
		db.DB.Unscoped().Where("tenant_id = ?", o.tenant).Delete(&models.CRMGroup{})
		db.DB.Where("id = ?", o.tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{o.boss, o.lan, o.minh}).Delete(&models.User{})
	})
	o.insert(t, &models.Tenant{ID: o.tenant, Name: "Work suggestions", Slug: o.tenant, Settings: "{}"})
	o.insert(t, &models.AppSetting{ID: pkg.NewUUID(), TenantID: o.tenant, SettingKey: agentswitch.SettingKey, ValuePlain: "true"})
	metadata, _ := json.Marshal(map[string]any{"chatbot_mode": "chatbot", personalzaloalerts.ConfirmedGroupsKey: []string{storeZalo, booksZalo}})
	o.insert(t, &models.Channel{ID: o.channel, TenantID: o.tenant, Name: "Zalo văn phòng", ChannelType: "personal_zalo_import", ExternalID: botZalo, IsActive: true,
		Metadata: string(metadata), PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test")})
	staff := map[string]string{}
	for _, p := range []struct{ id, name, role, zalo string }{{o.boss, "Sếp", "owner", ""}, {o.lan, "Lan", "member", lanZalo}, {o.minh, "Minh", "member", minhZalo}} {
		o.insert(t, &models.User{ID: p.id, Name: p.name, Email: p.id + "@example.test"})
		o.insert(t, &models.UserTenant{TenantID: o.tenant, UserID: p.id, Role: p.role, Permissions: "{}"})
		if p.zalo != "" {
			w := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: o.tenant, ChannelID: o.channel, UserID: p.id, ZaloUserID: p.zalo, Name: p.name, Status: "active"}
			o.insert(t, &w)
			staff[p.id] = w.ID
			o.insert(t, &models.PersonalZaloThreadApproval{ChannelID: o.channel, AccountExternalID: botZalo, ThreadType: "user", ThreadID: p.zalo, Status: "approved", Present: true, FirstSeenAt: o.now})
		}
	}
	for _, g := range []struct {
		id, name, zalo string
		in             []string
	}{{o.store, "Kho", storeZalo, []string{o.lan, o.minh}}, {o.books, "Kế toán", booksZalo, []string{o.lan}}} {
		o.insert(t, &models.CRMGroup{ID: g.id, TenantID: o.tenant, ChannelID: o.channel, ZaloGroupID: g.zalo, Name: g.name, BotInternal: true})
		o.insert(t, &models.PersonalZaloThreadApproval{ChannelID: o.channel, AccountExternalID: botZalo, ThreadType: "group", ThreadID: g.zalo, DisplayName: g.name, Status: "approved", Present: true, FirstSeenAt: o.now})
		for _, user := range g.in {
			o.insert(t, &models.CRMGroupEmployee{GroupID: g.id, ZaloWhitelistID: staff[user]})
		}
		chat := pkg.NewUUID()
		o.insert(t, &models.Conversation{ID: chat, TenantID: o.tenant, ChannelID: o.channel, ExternalConversationID: "group:" + g.zalo, CustomerName: g.name, Metadata: "{}", CreatedAt: o.now, UpdatedAt: o.now})
		o.chats[g.id] = chat
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.store, o.books}) }); err != nil {
		t.Fatal(err)
	}
	o.job = models.Job{ID: pkg.NewUUID(), TenantID: o.tenant, Name: "test", JobType: JobType, InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", ScheduleType: "cron", ScheduleCron: DefaultCron, CreatedAt: o.now, UpdatedAt: o.now}
	o.insert(t, &o.job)
	o.runner = &Runner{Now: func() time.Time { return o.now },
		Tools: func(context.Context, string) []Tool {
			return []Tool{{Name: "internal_work_plan", Does: "Giao việc nội bộ"}}
		},
		Tell: func(context.Context, models.JobRun) { o.told++ },
		Ask: func(_ context.Context, _, task, system, input string) (string, error) {
			var in map[string]any
			if err := json.Unmarshal([]byte(input), &in); err != nil {
				return "", err
			}
			if task == engine.PromptWorkSuggestionMatch {
				o.matchAsked = append(o.matchAsked, in)
				return o.matchAnswer, nil
			}
			o.asked, o.systems = append(o.asked, in), append(o.systems, system)
			if len(o.answers) == 0 {
				return `{"note":"","suggestions":[],"settled":[]}`, nil
			}
			next := o.answers[0]
			if o.answers = o.answers[1:]; strings.HasPrefix(next, "!") {
				return "", errors.New(next[1:])
			}
			return next, nil
		}}
	return o
}

func (o *office) insert(t *testing.T, row any) {
	t.Helper()
	if err := db.DB.Create(row).Error; err != nil {
		t.Fatalf("%T: %v", row, err)
	}
}

// writes puts a message in a group's chat, two minutes ago.
func (o *office) writes(t *testing.T, group, zalo, name, content, kind string) string {
	t.Helper()
	o.sentMessageCount++
	at := o.now.Add(-2*time.Minute + time.Duration(o.sentMessageCount)*time.Millisecond)
	m := models.Message{ID: pkg.NewUUID(), TenantID: o.tenant, ConversationID: o.chats[group], ExternalMessageID: fmt.Sprintf("m%d", o.sentMessageCount), SenderType: "customer", SenderName: name,
		Content: content, ContentType: kind, Attachments: "[]", RawData: fmt.Sprintf(`{"sender_uid":%q}`, zalo), SentAt: at, CreatedAt: at} // as the gateway sends it
	if zalo == botZalo {
		m.SenderType = "agent"
	}
	o.insert(t, &m)
	return m.ID
}

func (o *office) run(t *testing.T) summary {
	t.Helper()
	run, err := o.runner.Run(context.Background(), o.job)
	if run == nil {
		t.Fatalf("run: %v", err)
	}
	var sum summary
	if err := json.Unmarshal([]byte(run.Summary), &sum); err != nil {
		t.Fatal(err)
	}
	return sum
}

func (o *office) list(t *testing.T, user, state string) []View {
	t.Helper()
	list, err := List(context.Background(), Viewer{o.tenant, user}, state, "")
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (o *office) problem(t *testing.T, group string) string {
	t.Helper()
	var row models.WorkSuggestionGroup
	if err := db.DB.Where("tenant_id = ? AND group_id = ?", o.tenant, group).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Problem
}

const reminderCard = `{"title":"Kiểm kho quý 1","description":"Thứ Hai, 04 Tháng 1 lúc 09:00","params":"{\"actions\":[{\"actionId\":\"action.open.reminder\",\"data\":\"{\\\"startTime\\\":1767492000000,\\\"repeat\\\":0}\"}]}"}`

func suggest(title, same string, at string, sure bool, messages ...string) string {
	raw, _ := json.Marshal(map[string]any{"note": "kho chuẩn bị kiểm kê", "settled": []string{}, "suggestions": []map[string]any{{"same_as": same, "title": title, "why": "Nhóm có thẻ nhắc hẹn",
		"todo": "Giao việc kiểm kho cho nhóm Kho", "tool": "internal_work_plan", "at": at, "sure": sure, "messages": messages}}})
	return string(raw)
}

// A reminder card of a group becomes a suggestion for those of the group, with
// the card's own words as what it rests on, once.
func TestWorkSuggestionsFromReminderMySQL(t *testing.T) {
	o := newOffice(t)
	card := o.writes(t, o.store, lanZalo, "Lan", reminderCard, "contact_card")
	o.writes(t, o.store, minhZalo, "Minh", "ok chị", "text")
	o.answers = []string{suggest("Giao việc kiểm kho cho nhóm Kho lúc 9:00 thứ Hai", "", "2027-01-04 09:00", true, "M1")}
	// The groups come in the order of their IDs: the other has nothing new.
	sum := o.run(t)
	if sum.New != 1 || sum.Read != 2 || sum.Messages != 2 || o.told != 1 || len(o.asked) != 1 {
		t.Fatalf("summary = %+v, told %d, asked %d", sum, o.told, len(o.asked))
	}
	if given, _ := json.Marshal(o.asked[0]["messages"]); !strings.Contains(string(given), "1767492000000") || !strings.Contains(string(given), "Kiểm kho quý 1") {
		t.Errorf("the AI was not given the whole card: %s", given)
	}
	if tools, _ := json.Marshal(o.asked[0]["tools"]); !strings.Contains(string(tools), "internal_work_plan") {
		t.Errorf("tools = %s", tools)
	}
	for _, who := range []string{o.boss, o.lan, o.minh} {
		list := o.list(t, who, StateOpen)
		if len(list) != 1 {
			t.Fatalf("%s sees %d", who, len(list))
		}
		s := list[0]
		if s.Tool != "internal_work_plan" || s.At == nil || s.At.UTC().Format(whenLayout) != "2027-01-04 02:00" || s.Group.Name != "Kho" || s.Unsure || s.Done {
			t.Errorf("suggestion = %+v", s)
		}
		if len(s.Evidence) != 1 || s.Evidence[0].MessageID != card || s.Evidence[0].Text != "Kiểm kho quý 1\nThứ Hai, 04 Tháng 1 lúc 09:00" || s.Evidence[0].From != "Lan" {
			t.Errorf("evidence = %+v", s.Evidence)
		}
	}

	// Nothing new: the AI is not asked and nobody is told again.
	if again := o.run(t); again.New != 0 || again.Messages != 0 || len(o.asked) != 1 || o.told != 1 {
		t.Errorf("second run = %+v, asked %d, told %d", again, len(o.asked), o.told)
	}

	// The same thing comes up again: it goes on with the first one.
	o.writes(t, o.store, minhZalo, "Minh", "sáng thứ Hai ai kiểm kho vậy?", "text")
	o.answers = []string{suggest("Chọn người kiểm kho", "S1", "", false, "M1")}
	if sum := o.run(t); sum.New != 0 || sum.Again != 1 || o.told != 1 {
		t.Errorf("third run = %+v, told %d", sum, o.told)
	}
	if suggested, _ := json.Marshal(o.asked[1]["suggested"]); !strings.Contains(string(suggested), `"state":"open"`) {
		t.Errorf("suggested = %s", suggested)
	}
	if notes, _ := json.Marshal(o.asked[1]["notes"]); !strings.Contains(string(notes), "kho chuẩn bị kiểm kê") {
		t.Errorf("notes = %s", notes)
	}
	list := o.list(t, o.boss, StateOpen)
	if len(list) != 1 || len(list[0].Evidence) != 2 || !list[0].Unsure || list[0].At == nil || !strings.HasPrefix(list[0].Title, "Giao việc kiểm kho") {
		t.Errorf("after it came up again = %+v", list)
	}
}

// Nobody sees what a group they are not in led to, whatever they ask for.
func TestWorkSuggestionsStayInTheirGroupMySQL(t *testing.T) {
	ctx := context.Background()
	o := newOffice(t)
	o.writes(t, o.books, lanZalo, "Lan", "chưa chốt công nợ tháng 12", "text")
	o.answers = []string{suggest("Chốt công nợ tháng 12", "", "", true, "M1")}
	o.run(t)
	if len(o.list(t, o.boss, StateOpen)) != 1 || len(o.list(t, o.lan, StateOpen)) != 1 {
		t.Fatal("the boss and the one in the group do not see it")
	}
	if list := o.list(t, o.minh, StateOpen); len(list) != 0 {
		t.Fatalf("someone outside the group sees %+v", list)
	}
	id := o.list(t, o.boss, StateOpen)[0].ID
	minh := Viewer{o.tenant, o.minh}
	if _, err := One(ctx, minh, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("One outside the group = %v", err)
	}
	if _, err := Mark(ctx, minh, id, MarkDone); !errors.Is(err, ErrNotFound) {
		t.Errorf("Mark outside the group = %v", err)
	}
	if _, err := One(ctx, Viewer{pkg.NewUUID(), o.boss}, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("One from another company = %v", err)
	}

	// The group is given a customer: it is no internal one any more, and what
	// was read there is for nobody.
	if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", o.books).Update("customer_code", "KH001").Error; err != nil {
		t.Fatal(err)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 0 {
		t.Errorf("a customer's group still shows %+v", list)
	}
	o.writes(t, o.books, lanZalo, "Lan", "tin mới", "text")
	before := len(o.asked)
	if o.run(t); len(o.asked) != before || o.problem(t, o.books) == "" {
		t.Errorf("a customer's group was read; problem %q", o.problem(t, o.books))
	}
}

// Someone who is no colleague wrote in the group: nothing of it goes to the AI.
func TestWorkSuggestionsStopAtStrangersMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "giao hàng giúp chị", "text")
	o.writes(t, o.store, botZalo, "Zalo văn phòng", "đã nhận", "text")
	stranger := o.writes(t, o.store, "99999", "Khách lạ", "shop ơi", "text")
	sum := o.run(t)
	if len(o.asked) != 0 || o.problem(t, o.store) != ProblemStranger || sum.Problems[ProblemStranger] != 1 || sum.Read != 1 {
		t.Fatalf("summary = %+v, asked %d, problem %q", sum, len(o.asked), o.problem(t, o.store))
	}
	// Once the stranger is known as staff, the same messages are read.
	o.insert(t, &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: o.tenant, ChannelID: o.channel, UserID: o.boss, ZaloUserID: "99999", Name: "Sếp", Status: "active"})
	if sum := o.run(t); sum.Messages != 3 || len(o.asked) != 1 || o.problem(t, o.store) != "" {
		t.Errorf("after %s is staff: %+v, problem %q", stranger, sum, o.problem(t, o.store))
	}
}

// A failed reading leaves its messages to the next run; an answer that cannot
// be used is asked for once more.
func TestWorkSuggestionsReadAgainAfterFailureMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai nhớ gọi bên vận chuyển", "text")
	o.answers = []string{"!timeout"}
	if sum := o.run(t); sum.Messages != 0 || o.problem(t, o.store) != ProblemAI {
		t.Fatalf("after a timeout: %+v, %q", sum, o.problem(t, o.store))
	}
	// No message, then none that exists, then the answer is kept for what it has.
	o.answers = []string{"Xin chào", suggest("Gọi bên vận chuyển", "", "", true, "M9")}
	if sum := o.run(t); sum.New != 0 || sum.Dropped != 1 || len(o.asked) != 3 || o.problem(t, o.store) != "" {
		t.Fatalf("unusable then without a message: %+v, asked %d, %q", sum, len(o.asked), o.problem(t, o.store))
	}
	if !strings.Contains(o.systems[2], "Lần trả lời trước chưa dùng được") {
		t.Error("the second try does not say what was wrong")
	}

	// The day's budget: nothing is asked once it is used up.
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return SaveSettings(tx, o.tenant, Settings{BudgetUSD: 0.5}) }); err != nil {
		t.Fatal(err)
	}
	// Half at a known price, half of a model without one: 50.000 tokens of it
	// count as a large model's.
	o.insert(t, &models.AIUsageLog{ID: pkg.NewUUID(), TenantID: o.tenant, Task: engine.PromptWorkSuggestions, Provider: "openai", Model: "gpt-known", CostUSD: 0.25, CreatedAt: o.now})
	o.insert(t, &models.AIUsageLog{ID: pkg.NewUUID(), TenantID: o.tenant, Task: engine.PromptWorkSuggestions, Provider: "openai", Model: "cx/khong-ro-gia", InputTokens: 50_000, CreatedAt: o.now})
	o.writes(t, o.store, lanZalo, "Lan", "thêm việc nữa", "text")
	if o.run(t); len(o.asked) != 3 || o.problem(t, o.store) != ProblemBudget {
		t.Errorf("over budget: asked %d, %q", len(o.asked), o.problem(t, o.store))
	}
	if settings, err := LoadSettings(context.Background(), db.DB, o.tenant); err != nil || settings.BudgetUSD != 0.5 {
		t.Errorf("settings = %+v, %v", settings, err)
	}
}

// The word of one person hides it from them, "done" closes it for all, and the
// next reading hears of both.
func TestWorkSuggestionMarksMySQL(t *testing.T) {
	ctx := context.Background()
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	o.answers = []string{suggest("Kiểm kho", "", "", true, "M1")}
	o.run(t)
	id := o.list(t, o.boss, StateOpen)[0].ID
	lan, boss := Viewer{o.tenant, o.lan}, Viewer{o.tenant, o.boss}
	if view, err := Mark(ctx, lan, id, MarkNotNeeded); err != nil || view.Mark != MarkNotNeeded || view.Done {
		t.Fatalf("not needed = %+v, %v", view, err)
	}
	if len(o.list(t, o.lan, StateOpen)) != 0 || len(o.list(t, o.lan, StateClosed)) != 1 || len(o.list(t, o.minh, StateOpen)) != 1 {
		t.Error("one person's word hides it from the wrong ones")
	}
	if _, err := Mark(ctx, lan, id, "sao cũng được"); !errors.Is(err, ErrMark) {
		t.Errorf("unknown mark = %v", err)
	}
	if view, err := Mark(ctx, boss, id, MarkDone); err != nil || !view.Done || view.DoneBy != "Sếp" {
		t.Fatalf("done = %+v, %v", view, err)
	}
	if len(o.list(t, o.minh, StateOpen)) != 0 || len(o.list(t, o.minh, StateClosed)) != 1 {
		t.Error("done is not done for everyone")
	}
	o.writes(t, o.store, minhZalo, "Minh", "đã kiểm xong", "text")
	o.run(t)
	if suggested, _ := json.Marshal(o.asked[1]["suggested"]); !strings.Contains(string(suggested), `"state":"done"`) || !strings.Contains(string(suggested), `"not_needed":1`) {
		t.Errorf("the next reading hears %s", suggested)
	}
	// Lan takes back what she said alone: what the boss closed stays closed.
	if view, err := Mark(ctx, lan, id, MarkOpen); err != nil || !view.Done || view.Mark != "" {
		t.Errorf("Lan's word taken back = %+v, %v", view, err)
	}
	// Opened by another than who closed it, it is open for that one too.
	if view, err := Mark(ctx, lan, id, MarkOpen); err != nil || view.Done || view.Mark != "" {
		t.Errorf("opened again = %+v, %v", view, err)
	}
	if len(o.list(t, o.boss, StateOpen)) != 1 {
		t.Error("the boss does not see what was opened again")
	}

	// Doing it in the chat closes it, with the tool it names and no other.
	if err := Take(db.DB, lan, id); err != nil {
		t.Fatal(err)
	}
	if err := Did(ctx, lan, id, "remember"); err != nil || o.list(t, o.boss, StateOpen)[0].TakenBy != "Lan" {
		t.Errorf("another tool closed it: %v", err)
	}
	if !o.list(t, o.lan, StateOpen)[0].TakenByMe || o.list(t, o.boss, StateOpen)[0].TakenByMe {
		t.Error("who has it prepared reads as another")
	}
	db.DB.Model(&models.WorkSuggestion{}).Where("id = ?", id).Update("taken_at", time.Now().Add(-takenFor-time.Minute))
	if by := o.list(t, o.boss, StateOpen)[0].TakenBy; by != "" {
		t.Errorf("a card nobody confirmed still says %q is at it", by)
	}
	if err := Did(ctx, lan, id, "internal_work_plan"); err != nil || len(o.list(t, o.boss, StateOpen)) != 0 {
		t.Errorf("its tool did not close it: %v", err)
	}

	// It comes up again although it is closed: a new one, or nobody would see it.
	o.writes(t, o.store, minhZalo, "Minh", "kho vẫn chưa kiểm xong kệ B", "text")
	o.answers = []string{suggest("Kiểm nốt kệ B", "S1", "", true, "M1")}
	if sum := o.run(t); sum.New != 1 || sum.Again != 0 {
		t.Errorf("a closed one that comes up again = %+v", sum)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || list[0].ID == id {
		t.Errorf("open = %+v", list)
	}
}

// The groups a run did not get to come first in the next one, and a group that
// is left out meanwhile is not read, nor is anything of it kept.
func TestWorkSuggestionsTakeTurnsMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "kho", "text")
	o.writes(t, o.books, lanZalo, "Lan", "sổ", "text")
	db.DB.Model(&models.WorkSuggestionGroup{}).Where("group_id = ?", o.store).Update("read_at", o.now.Add(-2*time.Hour))
	db.DB.Model(&models.WorkSuggestionGroup{}).Where("group_id = ?", o.books).Update("read_at", o.now.Add(-time.Hour))
	group := func(i int) any { return o.asked[i]["group"] }
	ask := o.runner.Ask
	o.runner.Ask = func(ctx context.Context, tenant, task, system, input string) (string, error) {
		_, _ = ask(ctx, tenant, task, system, input)
		return "", fmt.Errorf("%w: hết hạn mức", ErrNoAI)
	}
	o.run(t)
	if len(o.asked) != 1 || group(0) != "Kho" || o.problem(t, o.store) != ProblemQuota || o.problem(t, o.books) != ProblemQuota {
		t.Fatalf("asked %d, %q, %q", len(o.asked), o.problem(t, o.store), o.problem(t, o.books))
	}
	o.runner.Ask = func(ctx context.Context, tenant, task, system, input string) (string, error) {
		answer, err := ask(ctx, tenant, task, system, input)
		if group(len(o.asked)-1) == "Kho" { // the owner leaves it out while the AI reads
			if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.books}) }); err != nil {
				t.Error(err)
			}
		}
		return answer, err
	}
	o.answers = []string{suggest("Việc của kho", "", "", true, "M1"), suggest("Việc của sổ", "", "", true, "M1")}
	sum := o.run(t)
	if len(o.asked) != 3 || group(1) != "Kho" || group(2) != "Kế toán" || sum.Groups != 1 || sum.Read != 1 || sum.New != 1 {
		t.Errorf("asked %d, %+v", len(o.asked), sum)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || list[0].Title != "Việc của sổ" {
		t.Errorf("kept of a group that was left out: %+v", list)
	}
}

// A second answer with less in it does not take away what the first one had.
func TestWorkSuggestionsKeepTheFullerAnswerMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	first := strings.Replace(suggest("Kiểm kho", "", "", true, "M1"), `"suggestions":[`, `"suggestions":[{"title":"Không có tin","todo":"x","messages":["M7"]},`, 1)
	o.answers = []string{first, `{"note":"","suggestions":[],"settled":[]}`}
	if sum := o.run(t); sum.New != 1 || sum.Dropped != 1 || len(o.asked) != 2 {
		t.Errorf("summary = %+v, asked %d", sum, len(o.asked))
	}
}

// A suggestion somebody has as work already says so, with the work's words for
// those who may see it only. A group that is left out loses what it led to.
func TestWorkSuggestionsMatchOpenWorkMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	work, batch := pkg.NewUUID(), pkg.NewUUID()
	o.insert(t, &models.CustomerCase{ID: work, TenantID: o.tenant, CaseKind: casework.Kind, Images: "[]", Title: "Kiểm kê kho quý 1", Status: "open", AssigneeID: o.lan, CreatedAt: o.now, UpdatedAt: o.now})
	o.insert(t, &models.InternalWorkBatch{ID: batch, TenantID: o.tenant, CreatorUserID: o.boss, IdempotencyKey: batch, CreatedAt: o.now})
	o.insert(t, &models.ManagedInternalWork{CaseID: work, TenantID: o.tenant, BatchID: batch})
	o.answers, o.matchAnswer = []string{suggest("Kiểm kho", "", "", true, "M1")}, `{"same":[{"suggestion":"S1","work":"W1"},{"suggestion":"S9","work":"W1"}]}`
	o.run(t)
	if len(o.matchAsked) != 1 {
		t.Fatalf("compared %d times", len(o.matchAsked))
	}
	if same := o.list(t, o.boss, StateOpen)[0].SameWork; same == nil || same.Title != "Kiểm kê kho quý 1" || same.ID != work {
		t.Errorf("the boss reads %+v", same)
	}
	if same := o.list(t, o.minh, StateOpen)[0].SameWork; same == nil || same.Title != "" || same.ID != "" {
		t.Errorf("someone who may not see the work reads %+v", same)
	}
	// What a bot recorded in a customer's chat does not go to the AI, what it
	// recorded in the group does.
	for subject, title := range map[string]string{"khach-1": "Việc của khách", "g-" + o.store: "Việc trong nhóm"} {
		o.insert(t, &models.CustomerCase{ID: pkg.NewUUID(), TenantID: o.tenant, ChannelID: o.channel, CaseKind: casework.Kind, Images: "[]", Title: title, Status: "open", SubjectType: "group", SubjectID: subject, CreatedAt: o.now, UpdatedAt: o.now})
	}
	var store models.CRMGroup
	db.DB.Take(&store, "id = ?", o.store)
	db.DB.Model(&models.CustomerCase{}).Where("tenant_id = ? AND subject_id = ?", o.tenant, "g-"+o.store).Update("subject_id", store.ZaloGroupID)
	works, err := casework.OpenWorks(context.Background(), o.tenant, []string{o.store}, 10)
	titles := []string{}
	for _, w := range works {
		titles = append(titles, w.Title)
	}
	slices.Sort(titles)
	if err != nil || !slices.Equal(titles, []string{"Kiểm kê kho quý 1", "Việc trong nhóm"}) {
		t.Errorf("compared with %q, %v", titles, err)
	}
	// Called off, the work no longer stands for the suggestion, which is
	// compared again.
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", work).Update("status", "cancelled")
	if same := o.list(t, o.boss, StateOpen)[0].SameWork; same != nil {
		t.Errorf("cancelled work still stands for it: %+v", same)
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.books}) }); err != nil {
		t.Fatal(err)
	}
	chosen, err := Chosen(context.Background(), o.tenant)
	if err != nil || len(chosen) != 1 || chosen[0].GroupID != o.books || len(o.list(t, o.boss, StateOpen)) != 0 {
		t.Errorf("after the group is left out: %+v, %v", chosen, err)
	}
}

// The switch of the AI agents stops the reading, and two runs of a company
// never read side by side.
func TestWorkSuggestionsRunGuardsMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	release, err := lock(context.Background(), o.tenant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.runner.Run(context.Background(), o.job); !errors.Is(err, ErrRunning) {
		t.Errorf("beside another run = %v", err)
	}
	release()
	if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", o.tenant, agentswitch.SettingKey).Update("value_plain", "false").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := o.runner.Run(context.Background(), o.job); err == nil || err.Error() != ErrOff.Error() || len(o.asked) != 0 {
		t.Errorf("with the switch off = %v, asked %d", err, len(o.asked))
	}
	var run models.JobRun
	if err := db.DB.Where("job_id = ?", o.job.ID).Take(&run).Error; err != nil || run.Status != "error" || run.FinishedAt == nil {
		t.Errorf("run = %+v, %v", run, err)
	}

	// Stopped on the jobs page, a run reads no further group and stays noted so.
	if err := agentswitch.Set(db.DB, o.tenant, true); err != nil {
		t.Fatal(err)
	}
	o.writes(t, o.books, lanZalo, "Lan", "chốt sổ", "text")
	ask := o.runner.Ask
	o.runner.Ask = func(ctx context.Context, tenant, task, system, input string) (string, error) {
		db.DB.Model(&models.JobRun{}).Where("job_id = ? AND status = 'running'", o.job.ID).Update("status", "cancelled")
		return ask(ctx, tenant, task, system, input)
	}
	if sum := o.run(t); len(o.asked) != 1 || sum.Read+sum.Problems[ProblemWaiting] != 2 {
		t.Errorf("after a stop: asked %d, %+v", len(o.asked), sum)
	}
	var stopped int64
	if db.DB.Model(&models.JobRun{}).Where("job_id = ? AND status = 'cancelled'", o.job.ID).Count(&stopped); stopped != 1 {
		t.Errorf("%d runs noted as stopped", stopped)
	}
}
