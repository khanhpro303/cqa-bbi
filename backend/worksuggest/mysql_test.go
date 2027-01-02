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

// office is a company with an owner, an admin, two members of staff, and two
// internal groups on a personal Zalo account: both members are in "Kho", only
// Lan in "Kế toán". The members may read messages, and have no suggestions of
// their own until a test lets them.
type office struct {
	tenant, channel        string
	boss, admin, lan, minh string
	store, books           string // CRM groups
	chats                  map[string]string
	now                    time.Time
	job                    models.Job
	asked                  []map[string]any // what the AI was given in each round
	answers                []string         // what it answers next
	matchAsked             []map[string]any
	matchAnswer            string
	told                   int
	systems                []string
	rounds                 []Round
	looking                func(Round) // while the AI is at it
	runner                 *Runner
	sentMessageCount       int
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
	o := &office{tenant: pkg.NewUUID(), channel: pkg.NewUUID(), boss: pkg.NewUUID(), admin: pkg.NewUUID(), lan: pkg.NewUUID(), minh: pkg.NewUUID(), store: pkg.NewUUID(), books: pkg.NewUUID(),
		chats: map[string]string{}, now: time.Now().UTC().Truncate(time.Millisecond), matchAnswer: `{"same":[]}`}
	t.Cleanup(func() {
		db.DB.Where("group_id IN ?", []string{o.store, o.books}).Delete(&models.CRMGroupEmployee{})
		db.DB.Where("channel_id = ?", o.channel).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Unscoped().Where("tenant_id = ?", o.tenant).Delete(&models.CRMGroup{})
		for _, row := range append(Models(), &models.Message{}, &models.Conversation{}, &models.InternalWorkMessageLink{}, &models.ManagedInternalWork{}, &models.CustomerCase{}, &models.InternalWorkBatch{},
			&models.JobRun{}, &models.Job{}, &models.AIUsageLog{}, &models.AppSetting{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}) {
			db.DB.Where("tenant_id = ?", o.tenant).Delete(row)
		}
		db.DB.Where("id = ?", o.tenant).Delete(&models.Tenant{})
		db.DB.Where("id IN ?", []string{o.boss, o.admin, o.lan, o.minh}).Delete(&models.User{})
	})
	o.insert(t, &models.Tenant{ID: o.tenant, Name: "Work suggestions", Slug: o.tenant, Settings: "{}"})
	o.insert(t, &models.AppSetting{ID: pkg.NewUUID(), TenantID: o.tenant, SettingKey: agentswitch.SettingKey, ValuePlain: "true"})
	metadata, _ := json.Marshal(map[string]any{"chatbot_mode": "chatbot", personalzaloalerts.ConfirmedGroupsKey: []string{storeZalo, booksZalo}})
	o.insert(t, &models.Channel{ID: o.channel, TenantID: o.tenant, Name: "Zalo văn phòng", ChannelType: "personal_zalo_import", ExternalID: botZalo, IsActive: true,
		Metadata: string(metadata), PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test")})
	staff := map[string]string{}
	for _, p := range []struct{ id, name, role, zalo string }{{o.boss, "Sếp", "owner", ""}, {o.admin, "An", "admin", ""}, {o.lan, "Lan", "member", lanZalo}, {o.minh, "Minh", "member", minhZalo}} {
		o.insert(t, &models.User{ID: p.id, Name: p.name, Email: p.id + "@example.test"})
		o.insert(t, &models.UserTenant{TenantID: o.tenant, UserID: p.id, Role: p.role, Permissions: `{"messages":"r"}`})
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
	o.app(t, false)
	o.job = models.Job{ID: pkg.NewUUID(), TenantID: o.tenant, Name: "test", JobType: JobType, InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", ScheduleType: "cron", ScheduleCron: DefaultCron, CreatedAt: o.now, UpdatedAt: o.now}
	o.insert(t, &o.job)
	o.runner = &Runner{Now: func() time.Time { return o.now },
		Tools: func(context.Context, Person) []Tool {
			return []Tool{{Name: "internal_work_plan", Does: "Giao việc nội bộ"}}
		},
		Tell: func(context.Context, models.JobRun) { o.told++ },
		Ask: func(_ context.Context, _, task, _, input string) (string, error) {
			var in map[string]any
			if task != engine.PromptWorkSuggestionMatch {
				return "", fmt.Errorf("asked %s without tools", task)
			}
			o.matchAsked = append(o.matchAsked, in)
			return o.matchAnswer, json.Unmarshal([]byte(input), &in)
		},
		Explore: func(_ context.Context, round Round) (string, error) {
			in := map[string]any{}
			if err := json.Unmarshal([]byte(round.Input), &in); err != nil {
				return "", err
			}
			o.asked, o.systems, o.rounds = append(o.asked, in), append(o.systems, round.System), append(o.rounds, round)
			if o.looking != nil {
				o.looking(round)
			}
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

// app lets the AI look through the app, or read the groups alone.
func (o *office) app(t *testing.T, on bool) {
	t.Helper()
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return SaveSettings(tx, o.tenant, Settings{BudgetUSD: 1, App: on}) }); err != nil {
		t.Fatal(err)
	}
}

// lets gives a member the rights permissions names.
func (o *office) lets(t *testing.T, user, permissions string) {
	t.Helper()
	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", o.tenant, user).Update("permissions", permissions).Error; err != nil {
		t.Fatal(err)
	}
}

// messages are what a round was given of the groups.
func (o *office) messages(round int) string {
	raw, _ := json.Marshal(o.asked[round]["groups"])
	return string(raw)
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
		"todo": "Giao việc kiểm kho cho nhóm Kho", "tool": "internal_work_plan", "at": at, "sure": sure, "because": messages}}})
	return string(raw)
}

// A reminder card of a group becomes a suggestion for the managers, with the
// card's own words as what it rests on, once.
func TestWorkSuggestionsFromReminderMySQL(t *testing.T) {
	o := newOffice(t)
	card := o.writes(t, o.store, lanZalo, "Lan", reminderCard, "contact_card")
	o.writes(t, o.store, minhZalo, "Minh", "ok chị", "text")
	o.answers = []string{suggest("Giao việc kiểm kho cho nhóm Kho lúc 9:00 thứ Hai", "", "2027-01-04 09:00", true, "M1")}
	sum := o.run(t)
	if sum.New != 1 || sum.Looked != 1 || sum.Read != 2 || sum.Messages != 2 || o.told != 1 || len(o.asked) != 1 {
		t.Fatalf("summary = %+v, told %d, asked %d", sum, o.told, len(o.asked))
	}
	if given, _ := o.messages(0), error(nil); !strings.Contains(given, "1767492000000") || !strings.Contains(given, "Kiểm kho quý 1") {
		t.Errorf("the AI was not given the whole card: %s", given)
	}
	if tools, _ := json.Marshal(o.asked[0]["tools"]); !strings.Contains(string(tools), "internal_work_plan") {
		t.Errorf("tools = %s", tools)
	}
	if len(o.list(t, o.lan, StateOpen)) != 0 {
		t.Error("a member sees what the AI wrote for the managers")
	}
	for _, who := range []string{o.boss, o.admin} {
		list := o.list(t, who, StateOpen)
		if len(list) != 1 {
			t.Fatalf("%s sees %d", who, len(list))
		}
		s := list[0]
		if s.Tool != "internal_work_plan" || s.At == nil || s.At.UTC().Format(whenLayout) != "2027-01-04 02:00" || s.Group.Name != "Kho" || s.Unsure || s.Done {
			t.Errorf("suggestion = %+v", s)
		}
		if len(s.Evidence) != 1 || s.Evidence[0].MessageID != card || s.Evidence[0].Text != "Kiểm kho quý 1\nThứ Hai, 04 Tháng 1 lúc 09:00" || s.Evidence[0].From != "Lan" || s.Evidence[0].Group != "Kho" || s.Evidence[0].Customer || !slices.Equal(s.Sources, []string{"Kho"}) {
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

// A member has the AI look for them alone, in the groups they are in, and sees
// what came of it while they may still read what it read by.
func TestWorkSuggestionsOfAMemberMySQL(t *testing.T) {
	ctx := context.Background()
	o := newOffice(t)
	o.lets(t, o.lan, `{"messages":"r","work_suggestions":"rw"}`)
	o.lets(t, o.minh, `{"messages":"r","work_suggestions":"rw"}`)
	o.writes(t, o.books, lanZalo, "Lan", "chưa chốt công nợ tháng 12", "text")
	o.looking = func(round Round) { // what it says depends on whom it looks for
		o.answers = nil
		if round.Person.UserID == o.lan || round.Person.Role == "admin" {
			o.answers = []string{suggest("Chốt công nợ cho "+round.Person.Role, "", "", true, "M1")}
		}
	}
	sum := o.run(t)
	if sum.Looks != 3 || sum.Looked != 3 || sum.New != 2 || len(o.asked) != 2 {
		t.Fatalf("summary = %+v, asked %d", sum, len(o.asked)) // Minh has nothing to read
	}
	for who, title := range map[string]string{o.boss: "Chốt công nợ cho admin", o.admin: "Chốt công nợ cho admin", o.lan: "Chốt công nợ cho member"} {
		if list := o.list(t, who, StateOpen); len(list) != 1 || list[0].Title != title || list[0].Shared != (who != o.lan) {
			t.Errorf("%s sees %+v", title, list)
		}
	}
	id, minh := o.list(t, o.lan, StateOpen)[0].ID, Viewer{o.tenant, o.minh}
	if len(o.list(t, o.minh, StateOpen)) != 0 {
		t.Error("someone outside the group sees what came of it")
	}
	for _, v := range []Viewer{minh, {o.tenant, o.boss}, {pkg.NewUUID(), o.lan}} {
		if _, err := One(ctx, v, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("another reads Lan's: %v", err)
		}
	}
	if _, err := Mark(ctx, minh, id, MarkDone); !errors.Is(err, ErrNotFound) {
		t.Errorf("another marks Lan's: %v", err)
	}
	if again := o.run(t); again.Messages != 0 || len(o.asked) != 2 {
		t.Errorf("what was read is read again: %+v", again)
	}

	// Without the right to read messages, what was read by it is not hers any
	// more, nor are the notes.
	o.lets(t, o.lan, `{"work_suggestions":"rw"}`)
	if list := o.list(t, o.lan, StateOpen); len(list) != 0 {
		t.Errorf("after the right is gone: %+v", list)
	}
	o.lets(t, o.lan, `{"messages":"r","work_suggestions":"rw"}`)
	if err := db.DB.Where("group_id = ?", o.books).Delete(&models.CRMGroupEmployee{}).Error; err != nil {
		t.Fatal(err)
	}
	if list := o.list(t, o.lan, StateOpen); len(list) != 0 {
		t.Errorf("out of the group she still sees %+v", list)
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

// Suggestions from when the AI read one group at a time stay with who is in the
// group, until the managers' look goes on with one.
func TestWorkSuggestionsFromOneGroupMySQL(t *testing.T) {
	o := newOffice(t)
	message := o.writes(t, o.books, lanZalo, "Lan", "chưa chốt công nợ tháng 12", "text")
	old := models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, GroupID: o.books, ConversationID: o.chats[o.books], Title: "Chốt công nợ", Todo: "Chốt", Evidence: []byte(`["` + message + `"]`), SeenAt: o.now, CreatedAt: o.now}
	o.insert(t, &old)
	db.DB.Model(&models.WorkSuggestionGroup{}).Where("group_id = ?", o.books).Update("notes", `[{"day":"`+o.now.Format(whenLayout)+`","note":"kế toán đang chốt sổ"}]`)
	for who, sees := range map[string]int{o.boss: 1, o.lan: 1, o.minh: 0} {
		list := o.list(t, who, StateOpen)
		if len(list) != sees || sees == 1 && (len(list[0].Evidence) != 1 || list[0].Evidence[0].MessageID != message || list[0].Group.Name != "Kế toán") {
			t.Errorf("sees %+v, want %d", list, sees)
		}
	}
	o.lets(t, o.lan, `{}`)
	if len(o.list(t, o.lan, StateOpen)) != 0 {
		t.Error("it quotes messages to somebody who may not read them")
	}
	o.lets(t, o.lan, `{"messages":"r"}`)

	o.writes(t, o.store, minhZalo, "Minh", "kho gửi số cho kế toán rồi", "text")
	o.answers = []string{suggest("Chốt công nợ", "S1", "", true, "M1", "M2")}
	if sum := o.run(t); sum.Again != 1 || sum.New != 0 {
		t.Errorf("summary = %+v", sum)
	}
	if notes, _ := json.Marshal(o.asked[0]["notes"]); !strings.Contains(string(notes), "kế toán đang chốt sổ") {
		t.Errorf("notes = %s", notes)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || list[0].ID != old.ID || len(list[0].Evidence) != 2 || !slices.Equal(list[0].Sources, []string{"Kế toán", "Kho"}) {
		t.Errorf("the boss sees %+v", list)
	}
	if list := o.list(t, o.lan, StateOpen); len(list) != 0 {
		t.Errorf("what is now of two groups is still shown in one: %+v", list)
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
	// No answer, then none that exists, then the answer is kept for what it has.
	o.answers = []string{"Xin chào", suggest("Gọi bên vận chuyển", "", "", true, "M9")}
	if sum := o.run(t); sum.New != 0 || sum.Dropped != 1 || len(o.asked) != 3 || o.problem(t, o.store) != "" {
		t.Fatalf("unusable then without a message: %+v, asked %d, %q", sum, len(o.asked), o.problem(t, o.store))
	}
	if !strings.Contains(o.systems[2], "Lần trước chưa dùng được") {
		t.Error("the second try does not say what was wrong")
	}

	// The day's budget: nothing is asked once it is used up.
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return SaveSettings(tx, o.tenant, Settings{BudgetUSD: 0.5, App: true}) }); err != nil {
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
	if settings, err := LoadSettings(context.Background(), db.DB, o.tenant); err != nil || settings.BudgetUSD != 0.5 || !settings.App {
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
	an, boss := Viewer{o.tenant, o.admin}, Viewer{o.tenant, o.boss}
	if view, err := Mark(ctx, an, id, MarkNotNeeded); err != nil || view.Mark != MarkNotNeeded || view.Done {
		t.Fatalf("not needed = %+v, %v", view, err)
	}
	if len(o.list(t, o.admin, StateOpen)) != 0 || len(o.list(t, o.admin, StateClosed)) != 1 || len(o.list(t, o.boss, StateOpen)) != 1 {
		t.Error("one person's word hides it from the wrong ones")
	}
	if _, err := Mark(ctx, an, id, "sao cũng được"); !errors.Is(err, ErrMark) {
		t.Errorf("unknown mark = %v", err)
	}
	if view, err := Mark(ctx, boss, id, MarkDone); err != nil || !view.Done || view.DoneBy != "Sếp" {
		t.Fatalf("done = %+v, %v", view, err)
	}
	if len(o.list(t, o.boss, StateOpen)) != 0 || len(o.list(t, o.boss, StateClosed)) != 1 {
		t.Error("done is not done for everyone")
	}
	o.writes(t, o.store, minhZalo, "Minh", "đã kiểm xong", "text")
	o.run(t)
	if suggested, _ := json.Marshal(o.asked[1]["suggested"]); !strings.Contains(string(suggested), `"state":"done"`) || !strings.Contains(string(suggested), `"not_needed":1`) {
		t.Errorf("the next reading hears %s", suggested)
	}
	// An takes back what they said alone: what the boss closed stays closed.
	if view, err := Mark(ctx, an, id, MarkOpen); err != nil || !view.Done || view.Mark != "" {
		t.Errorf("An's word taken back = %+v, %v", view, err)
	}
	// Opened by another than who closed it, it is open for that one too.
	if view, err := Mark(ctx, an, id, MarkOpen); err != nil || view.Done || view.Mark != "" {
		t.Errorf("opened again = %+v, %v", view, err)
	}
	if len(o.list(t, o.boss, StateOpen)) != 1 {
		t.Error("the boss does not see what was opened again")
	}

	// Doing it in the chat closes it, with the tool it names and no other.
	if err := Take(db.DB, an, id); err != nil {
		t.Fatal(err)
	}
	if err := Did(ctx, an, id, "remember"); err != nil || o.list(t, o.boss, StateOpen)[0].TakenBy != "An" {
		t.Errorf("another tool closed it: %v", err)
	}
	if !o.list(t, o.admin, StateOpen)[0].TakenByMe || o.list(t, o.boss, StateOpen)[0].TakenByMe {
		t.Error("who has it prepared reads as another")
	}
	db.DB.Model(&models.WorkSuggestion{}).Where("id = ?", id).Update("taken_at", time.Now().Add(-takenFor-time.Minute))
	if by := o.list(t, o.boss, StateOpen)[0].TakenBy; by != "" {
		t.Errorf("a card nobody confirmed still says %q is at it", by)
	}
	if err := Did(ctx, an, id, "internal_work_plan"); err != nil || len(o.list(t, o.boss, StateOpen)) != 0 {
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
	o.answers = []string{"!" + "hết hạn mức"}
	quota := o.runner.Explore
	o.runner.Explore = func(ctx context.Context, round Round) (string, error) {
		_, _ = quota(ctx, round)
		return "", fmt.Errorf("%w: hết hạn mức", ErrNoAI)
	}
	o.run(t)
	if given := o.messages(0); len(o.asked) != 1 || strings.Index(given, `"Kho"`) > strings.Index(given, `"Kế toán"`) || o.problem(t, o.store) != ProblemQuota || o.problem(t, o.books) != ProblemQuota {
		t.Fatalf("asked %d, %s, %q, %q", len(o.asked), given, o.problem(t, o.store), o.problem(t, o.books))
	}
	o.runner.Explore = quota
	o.looking = func(Round) { // the owner leaves one out while the AI reads
		if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.books}) }); err != nil {
			t.Error(err)
		}
	}
	both := strings.Replace(suggest("Việc của kho", "", "", true, "M1"), `"suggestions":[`, `"suggestions":[{"title":"Việc của sổ","why":"x","todo":"x","because":["M2"]},`, 1)
	o.answers = []string{both}
	sum := o.run(t)
	if len(o.asked) != 2 || sum.Groups != 1 || sum.Read != 1 || sum.New != 1 {
		t.Errorf("asked %d, %+v", len(o.asked), sum)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || list[0].Title != "Việc của sổ" {
		t.Errorf("kept of a group that was left out: %+v", list)
	}
	o.looking = nil
	o.writes(t, o.books, lanZalo, "Lan", "sổ tiếp", "text")
	o.run(t)
	if notes, _ := json.Marshal(o.asked[2]["notes"]); strings.Contains(string(notes), "kiểm kê") {
		t.Errorf("a note from a group that was left out is kept: %s", notes)
	}
}

// A second answer with less in it does not take away what the first one had.
func TestWorkSuggestionsKeepTheFullerAnswerMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	first := strings.Replace(suggest("Kiểm kho", "", "", true, "M1"), `"suggestions":[`, `"suggestions":[{"title":"Không có tin","todo":"x","because":["M7"]},`, 1)
	o.answers = []string{first, `{"note":"","suggestions":[],"settled":[]}`}
	if sum := o.run(t); sum.New != 1 || sum.Dropped != 1 || len(o.asked) != 2 {
		t.Errorf("summary = %+v, asked %d", sum, len(o.asked))
	}
}

// A suggestion somebody has as work already says so, with the work's words for
// those who may see it only. A group that is left out loses what it led to.
func TestWorkSuggestionsMatchOpenWorkMySQL(t *testing.T) {
	o := newOffice(t)
	message := o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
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
	o.insert(t, &models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, GroupID: o.store, ConversationID: o.chats[o.store], Title: "Kiểm kho", WorkID: work,
		Evidence: []byte(`["` + message + `"]`), SeenAt: o.now.Add(-time.Hour), CreatedAt: o.now})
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

	// Stopped on the jobs page, a run looks no further and stays noted so.
	if err := agentswitch.Set(db.DB, o.tenant, true); err != nil {
		t.Fatal(err)
	}
	o.writes(t, o.books, lanZalo, "Lan", "chốt sổ", "text")
	o.app(t, true)
	o.looking = func(Round) {
		db.DB.Model(&models.JobRun{}).Where("job_id = ? AND status = 'running'", o.job.ID).Update("status", "cancelled")
	}
	o.answers = []string{`{"suggestions":[],"more":"xem tiếp khiếu nại"}`}
	if sum := o.run(t); len(o.asked) != 1 || sum.Looked != 0 || sum.Problems[ProblemWaiting] != 1 {
		t.Errorf("after a stop: asked %d, %+v", len(o.asked), sum)
	}
	var stopped int64
	if db.DB.Model(&models.JobRun{}).Where("job_id = ? AND status = 'cancelled'", o.job.ID).Count(&stopped); stopped != 1 {
		t.Errorf("%d runs noted as stopped", stopped)
	}
}

// The AI looks around the app in rounds, each told of what the last found, and
// cites what it was shown: a message it cites is the message itself to people,
// and what it was not shown is no reason.
func TestWorkSuggestionsLookThroughTheAppMySQL(t *testing.T) {
	o := newOffice(t)
	o.app(t, true)
	o.lets(t, o.lan, `{"messages":"r","cases":"r","work_suggestions":"rw"}`)
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, nil) }); err != nil {
		t.Fatal(err)
	}
	customer, message := pkg.NewUUID(), pkg.NewUUID()
	o.insert(t, &models.Conversation{ID: customer, TenantID: o.tenant, ChannelID: o.channel, ExternalConversationID: "user:555", ExternalUserID: "555", CustomerName: "Chị Hoa", Metadata: "{}", CreatedAt: o.now, UpdatedAt: o.now})
	o.insert(t, &models.Message{ID: message, TenantID: o.tenant, ConversationID: customer, ExternalMessageID: "kh1", SenderType: "customer", SenderName: "Chị Hoa", Content: "sao giao thiếu hoài vậy", ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: o.now, CreatedAt: o.now})
	o.runner.Glance = func(_ context.Context, person Person, trail *Trail) []Page {
		code := trail.Add(Source{Title: "Khiếu nại", Page: "chat-memory?tab=cases", Text: `{"active":4}`})
		return []Page{{Code: code, Page: "Khiếu nại", Says: json.RawMessage(`{"active":4}`)}}
	}
	o.looking = func(round Round) {
		if round.Person.Role != "admin" {
			o.answers = []string{`{"suggestions":[]}`}
			return
		}
		switch len(o.asked) {
		case 1:
			code := round.Trail.Add(Source{Title: "Tin nhắn", Page: "messages", Text: `{"messages":[{"id":"` + message + `"}]}`})
			answer, failed, done := round.Suggest(json.RawMessage(`{"suggestions":[
				{"title":"Soát khâu đóng hàng","why":"4 khiếu nại giao thiếu","todo":"Thêm bước chụp ảnh khi đóng","because":[{"source":"L1","saw":"4 khiếu nại đang mở"},{"source":"` + code + `","id":"` + message + `","saw":"khách nói giao thiếu hoài"}]},
				{"title":"Bịa","why":"x","todo":"x","because":[{"source":"L9","saw":"không có"}]}],"more":"xem đơn giao thiếu"}`))
			if failed || done || !strings.Contains(answer, `"kept":1`) || !strings.Contains(answer, "Bịa") {
				t.Errorf("the AI hears %s", answer)
			}
			o.answers = []string{"xong"}
		case 2:
			if o.asked[1]["more"] != "xem đơn giao thiếu" || len(o.asked[1]["app"].([]any)) != 0 || len(o.asked[1]["suggested"].([]any)) != 1 {
				t.Errorf("the second round is told %v", o.asked[1])
			}
			o.answers = []string{`{"suggestions":[],"more":"xem nữa"}`}
		}
	}
	sum := o.run(t)
	if sum.Looked != 2 || sum.New != 1 || len(o.asked) != 3 { // two for the managers, one for Lan
		t.Fatalf("summary = %+v, asked %d", sum, len(o.asked))
	}
	list := o.list(t, o.boss, StateOpen)
	if len(list) != 1 || len(list[0].Evidence) != 2 || list[0].ConversationID != customer || !slices.Equal(list[0].Sources, []string{"Khiếu nại", "Tin nhắn"}) {
		t.Fatalf("suggestions = %+v", list)
	}
	page, said := list[0].Evidence[0], list[0].Evidence[1]
	if page.Saw != "4 khiếu nại đang mở" || page.Page != "chat-memory?tab=cases" || page.Customer {
		t.Errorf("the page = %+v", page)
	}
	if said.MessageID != message || said.Text != "sao giao thiếu hoài vậy" || !said.Customer || said.Page != "messages?conv="+customer {
		t.Errorf("the message = %+v", said)
	}
	looks, err := Looks(context.Background(), o.tenant)
	if err != nil || len(looks) != 2 {
		t.Fatalf("looks = %+v, %v", looks, err)
	}
	for _, l := range looks {
		if l.LookedAt == nil || l.Problem != "" || l.Audience == Managers && !strings.Contains(string(l.Pages), "Tin nhắn") {
			t.Errorf("look = %+v, %s", l, l.Pages)
		}
	}

	// Once the chat is with a colleague, its message is no reason any more. And
	// looking again on the same day is one round for each.
	o.insert(t, &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: o.tenant, ChannelID: o.channel, UserID: o.boss, ZaloUserID: "555", Name: "Hoa", Status: "active"})
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || len(list[0].Evidence) != 1 || list[0].Evidence[0].MessageID != "" {
		t.Errorf("a colleague's message is still shown: %+v", list)
	}
	o.looking, o.answers = nil, []string{`{"suggestions":[],"more":"xem nữa"}`, `{"suggestions":[],"more":"xem nữa"}`}
	if o.run(t); len(o.asked) != 5 {
		t.Errorf("looked %d times again on the same day", len(o.asked)-3)
	}
}

// The budget ends a look that is under way: what it found is kept, and what it
// read of the groups is read again.
func TestWorkSuggestionsCutOffMySQL(t *testing.T) {
	o := newOffice(t)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	o.looking = func(round Round) { round.Suggest(json.RawMessage(suggest("Kiểm kho", "", "", true, "M1"))) }
	explore := o.runner.Explore
	o.runner.Explore = func(ctx context.Context, round Round) (string, error) {
		_, _ = explore(ctx, round)
		return "", ErrSpent
	}
	if sum := o.run(t); sum.New != 1 || sum.Messages != 0 || sum.Problems[ProblemBudget] != 2 || o.problem(t, o.store) != ProblemBudget {
		t.Errorf("summary = %+v, problem %q", sum, o.problem(t, o.store))
	}
	o.runner.Explore, o.looking = explore, nil
	if sum := o.run(t); sum.Messages != 1 || len(o.asked) != 2 || o.problem(t, o.store) != "" {
		t.Errorf("the next run = %+v, asked %d", sum, len(o.asked))
	}
}

// Leaving a group out takes what came of it along and nothing else, and a
// company that set this up for groups alone has to say that the AI may look
// through the app.
func TestWorkSuggestionSettingsKeepMySQL(t *testing.T) {
	ctx := context.Background()
	o := newOffice(t)
	o.insert(t, &models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, Audience: Managers, Title: "Từ trang", Todo: "x", Evidence: []byte(`[{"title":"Khiếu nại","saw":"4"}]`), SeenAt: o.now, CreatedAt: o.now})
	o.insert(t, &models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, Audience: Managers, Title: "Từ kho", Todo: "x", GroupIDs: []byte(`["` + o.store + `"]`), Evidence: []byte(`[{"title":"Khiếu nại","saw":"4"}]`), SeenAt: o.now, CreatedAt: o.now})
	if len(o.list(t, o.boss, StateOpen)) != 2 {
		t.Fatal("not both are shown")
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.books}) }); err != nil {
		t.Fatal(err)
	}
	if list := o.list(t, o.boss, StateOpen); len(list) != 1 || list[0].Title != "Từ trang" {
		t.Errorf("after the store is left out: %+v", list)
	}
	db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", o.tenant, settingsKey).Update("value_plain", `{"budget_usd":2}`)
	if settings, err := LoadSettings(ctx, db.DB, o.tenant); err != nil || settings.App || settings.BudgetUSD != 2 {
		t.Errorf("a company from before = %+v, %v", settings, err)
	}
	if settings, err := LoadSettings(ctx, db.DB, pkg.NewUUID()); err != nil || !settings.App {
		t.Errorf("a new company = %+v, %v", settings, err)
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, nil) }); err != nil {
		t.Fatal(err)
	}
	if run, err := o.runner.Run(ctx, o.job); err == nil || run.ErrorMessage != ErrNothing.Error() {
		t.Errorf("with nothing to read = %+v, %v", run, err)
	}
}

// Who was looked for in part gives their turn to the others, or a budget that
// one look uses up would leave them waiting for ever.
func TestWorkSuggestionsEveryoneHasATurnMySQL(t *testing.T) {
	o := newOffice(t)
	o.app(t, true)
	o.lets(t, o.lan, `{"work_suggestions":"rw"}`)
	o.looking = func(round Round) { o.answers = []string{`{"suggestions":[],"more":"xem tiếp"}`} }
	explore := o.runner.Explore
	o.runner.Explore = func(ctx context.Context, round Round) (string, error) {
		if round.Person.Role == "admin" && len(o.asked)%2 == 1 { // the second round finds the money gone
			return "", ErrSpent
		}
		return explore(ctx, round)
	}
	o.run(t)
	looked := func(audience string) bool {
		var row models.WorkSuggestionLook
		db.DB.Where("tenant_id = ? AND audience = ?", o.tenant, audience).Limit(1).Find(&row)
		return row.LookedAt != nil
	}
	if !looked(Managers) || looked(o.lan) {
		t.Fatalf("after the first day: managers %v, Lan %v", looked(Managers), looked(o.lan))
	}
	o.now = o.now.AddDate(0, 0, 1)
	if o.run(t); !looked(o.lan) {
		t.Error("the managers go first again and Lan is never looked for")
	}
}

// What is seen in the app by reading cannot end the server, nor the run.
func TestWorkSuggestionsSurviveAPanicMySQL(t *testing.T) {
	o := newOffice(t)
	o.app(t, true)
	o.lets(t, o.lan, `{"work_suggestions":"rw"}`)
	o.looking = func(round Round) {
		if round.Person.Role == "admin" {
			panic("a page is broken")
		}
	}
	if sum := o.run(t); sum.Looked != 1 || sum.Problems[ProblemApp] != 1 {
		t.Errorf("summary = %+v", sum)
	}
}

// Coming from when the AI read one group at a time, a member is not suggested
// again what was: not the messages that were read, nor what came of them.
func TestWorkSuggestionsGoOnForMembersMySQL(t *testing.T) {
	o := newOffice(t)
	message := o.writes(t, o.store, minhZalo, "Minh", "mai kiểm kho", "text")
	if err := db.DB.Model(&models.WorkSuggestionGroup{}).Where("group_id = ?", o.store).Updates(map[string]any{"read_to": o.now, "read_to_id": "zz"}).Error; err != nil {
		t.Fatal(err)
	}
	old := models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, GroupID: o.store, ConversationID: o.chats[o.store], Title: "Kiểm kho", Todo: "Kiểm", Evidence: []byte(`["` + message + `"]`), SeenAt: o.now, CreatedAt: o.now}
	o.insert(t, &old)
	o.lets(t, o.lan, `{"messages":"r","work_suggestions":"rw"}`)
	o.now = o.now.Add(time.Hour)
	o.writes(t, o.store, minhZalo, "Minh", "kiểm xong chưa mọi người", "text")
	o.looking = func(round Round) { o.answers = []string{suggest("Kiểm kho", "s1", "", true, "[m1]")} }
	o.runner.Explore = func(next Explore) Explore {
		return func(ctx context.Context, round Round) (string, error) {
			if round.Person.Role == "admin" { // the managers' look is not what this is about
				return `{"suggestions":[]}`, nil
			}
			return next(ctx, round)
		}
	}(o.runner.Explore)
	if sum := o.run(t); len(o.asked) != 1 || sum.New != 0 || sum.Again != 1 {
		t.Fatalf("summary = %+v, asked %d", sum, len(o.asked))
	}
	if given := o.messages(0); strings.Contains(given, "mai kiểm kho") || !strings.Contains(given, "kiểm xong chưa") {
		t.Errorf("Lan's first look reads %s", given)
	}
	if list := o.list(t, o.lan, StateOpen); len(list) != 1 || list[0].ID != old.ID {
		t.Errorf("Lan sees %+v", list)
	}
}

// A group's messages are for who may read messages, and what the AI wrote down
// of a group goes when it is left out, also from a round that was cut off.
func TestWorkSuggestionsKeepToTheGroupsMySQL(t *testing.T) {
	o := newOffice(t)
	o.app(t, true)
	o.lets(t, o.lan, `{"work_suggestions":"rw"}`)
	o.writes(t, o.books, lanZalo, "Lan", "chưa chốt công nợ", "text")
	explore := o.runner.Explore
	o.runner.Explore = func(ctx context.Context, round Round) (string, error) {
		_, _ = explore(ctx, round)
		if round.Person.UserID == o.lan {
			return `{"suggestions":[]}`, nil
		}
		round.Suggest(json.RawMessage(`{"suggestions":[{"title":"Chốt nợ","why":"x","todo":"x","because":["M1"]}],"note":"sổ chưa chốt"}`))
		return "", ErrSpent
	}
	o.run(t)
	o.now = o.now.AddDate(0, 0, 1)
	o.run(t)
	for i, round := range o.rounds {
		if round.Person.UserID == o.lan && strings.Contains(o.messages(i), "công nợ") {
			t.Error("the group is read for somebody without the right to messages")
		}
	}
	notes := func() string {
		var row models.WorkSuggestionLook
		db.DB.Where("tenant_id = ? AND audience = ?", o.tenant, Managers).Take(&row)
		return string(row.Notes)
	}
	if !strings.Contains(notes(), "sổ chưa chốt") {
		t.Fatalf("the note of a round that was cut off is lost: %s", notes())
	}
	if err := db.DB.Transaction(func(tx *gorm.DB) error { return Choose(tx, o.tenant, []string{o.store}) }); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(notes(), "sổ chưa chốt") {
		t.Error("the note outlives its group")
	}
}

// Two who were suggested the same thing see that the other is at it. A chat that
// is a colleague's by now is nothing to lead to, and what customers wrote is
// said to be theirs, also when the page alone is cited.
func TestWorkSuggestionsBesideEachOtherMySQL(t *testing.T) {
	o := newOffice(t)
	o.lets(t, o.lan, `{"messages":"r","work_suggestions":"rw"}`)
	message, chat := o.writes(t, o.store, minhZalo, "Minh", "mai kiểm kho", "text"), pkg.NewUUID()
	o.insert(t, &models.Conversation{ID: chat, TenantID: o.tenant, ChannelID: o.channel, ExternalConversationID: "user:555", ExternalUserID: "555", CustomerName: "Chị Hoa", Metadata: "{}", CreatedAt: o.now, UpdatedAt: o.now})
	row := func(audience, title, evidence string) string {
		id := pkg.NewUUID()
		o.insert(t, &models.WorkSuggestion{ID: id, TenantID: o.tenant, Audience: audience, Title: title, Todo: "x", Tool: "internal_work_plan", GroupIDs: []byte(`["` + o.store + `"]`), Evidence: []byte(evidence), SeenAt: time.Now(), CreatedAt: o.now})
		return id
	}
	same := `[{"message_id":"` + message + `","conversation_id":"` + o.chats[o.store] + `","group_id":"` + o.store + `"}]`
	managers := row(Managers, "Kiểm kho", same)
	row(o.lan, "Kiểm kho cho Lan", same)
	if err := Take(db.DB, Viewer{o.tenant, o.boss}, managers); err != nil {
		t.Fatal(err)
	}
	if list := o.list(t, o.lan, StateOpen); len(list) != 1 || list[0].TakenBy != "Sếp" || list[0].TakenByMe {
		t.Errorf("Lan sees %+v", list)
	}
	row(Managers, "Gọi lại chị Hoa", `[{"title":"Tin nhắn","page":"messages","saw":"khách chờ","conversation_id":"`+chat+`","customer":true}]`)
	at := func() int {
		return slices.IndexFunc(o.list(t, o.boss, StateOpen), func(v View) bool { return v.Title == "Gọi lại chị Hoa" })
	}
	if i := at(); i < 0 || !o.list(t, o.boss, StateOpen)[i].Evidence[0].Customer {
		t.Error("what a customer wrote is not said to be")
	}
	o.insert(t, &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: o.tenant, ChannelID: o.channel, UserID: o.boss, ZaloUserID: "555", Name: "Hoa", Status: "active"})
	if at() >= 0 {
		t.Error("it leads to a chat between colleagues")
	}
}

// What the AI means counts, and not how it writes it.
func TestTakeReadsWhatIsMeant(t *testing.T) {
	trail := &Trail{}
	trail.Add(Source{Title: "Khiếu nại", Page: "chat-memory?tab=cases", Text: `{"id":"abcd-1"}`, Customers: true})
	p := &pad{lines: map[string]Because{"M1": {MessageID: "m1"}}, trail: trail, earlier: map[string]string{"S1": "old"}, tools: []Tool{{Name: "app_do:channel_sync"}}, zone: time.UTC}
	answer, failed, done := p.Suggest(json.RawMessage(`{"suggestions":[
		{"same_as":"[S1]","title":"A","why":"4 khiếu nại","todo":"x","tool":"channel_sync","at":"2027-01-04T09:00","because":["[L1]",{"source":"m1"}]},
		{"same_as":"s1","title":"B","why":"khác","todo":"x","because":[{"source":"L1","id":"abcd-1"}]}],"settled":["s1"]}`))
	if failed || !done || !strings.Contains(answer, `"kept":2`) {
		t.Fatalf("answer = %s", answer)
	}
	a, b := p.answer.found[0], p.answer.found[1]
	if a.same != "old" || a.tool != "app_do:channel_sync" || a.at == nil || len(a.because) != 2 || a.because[0].Saw != "4 khiếu nại" || !a.because[0].Customer || a.because[1].MessageID != "m1" {
		t.Errorf("A = %+v", a)
	}
	if b.same != "" || b.because[0].id != "abcd-1" {
		t.Errorf("a second one that goes on with the same is lost: %+v", b)
	}
	if !slices.Equal(p.answer.settled, []string{"old"}) {
		t.Errorf("settled = %v", p.answer.settled)
	}
	// What it has to leave empty it says, and the round goes on.
	answer, _, done = p.Suggest(json.RawMessage(`{"suggestions":[{"title":"C","why":"y","todo":"x","tool":"bay_len_trang","at":"thứ hai","because":["L1"]},{"title":"D","why":"y","todo":"x","because":["L9"]}]}`))
	if done || !strings.Contains(answer, "bay_len_trang") && !strings.Contains(answer, `\"tool\"`) || !strings.Contains(answer, "changed") || !strings.Contains(answer, "left_out") || len(p.answer.found) != 3 {
		t.Errorf("answer = %s", answer)
	}
}

// Who had the whole budget of a day and got nowhere lets the others go first
// tomorrow; who came when it was nearly gone keeps their place.
func TestWorkSuggestionsBudgetGoesRoundMySQL(t *testing.T) {
	o := newOffice(t)
	o.app(t, true)
	o.lets(t, o.lan, `{"work_suggestions":"rw"}`)
	o.runner.Explore = func(_ context.Context, round Round) (string, error) {
		o.rounds = append(o.rounds, round)
		o.insert(t, &models.AIUsageLog{ID: pkg.NewUUID(), TenantID: o.tenant, Task: engine.PromptWorkSuggestions, Provider: "openai", Model: "m", CostUSD: 0.6, CreatedAt: time.Now()})
		if len(o.rounds) == 1 {
			return `{"suggestions":[]}`, nil
		}
		return "", ErrSpent
	}
	waiting := func() (out []string) {
		db.DB.Model(&models.WorkSuggestionLook{}).Where("tenant_id = ? AND looked_at IS NULL", o.tenant).Pluck("audience", &out)
		return out
	}
	if o.run(t); len(o.rounds) != 2 || !slices.Equal(waiting(), []string{o.lan}) {
		t.Fatalf("after %d rounds waiting: %v", len(o.rounds), waiting())
	}
	db.DB.Where("tenant_id = ?", o.tenant).Delete(&models.AIUsageLog{}) // a new day
	o.now = o.now.AddDate(0, 0, 1)
	if o.run(t); o.rounds[2].Person.UserID != o.lan || len(waiting()) != 0 {
		t.Errorf("the next day begins with %s, waiting: %v", o.rounds[2].Person.UserID, waiting())
	}
}

// Many open suggestions do not hide that something is done, and what goes on is
// not settled.
func TestWorkSuggestionsRemembersWhatIsDoneMySQL(t *testing.T) {
	o := newOffice(t)
	done := o.now.AddDate(0, 0, -1)
	row := func(title string, seen time.Time, at *time.Time) {
		o.insert(t, &models.WorkSuggestion{ID: pkg.NewUUID(), TenantID: o.tenant, Audience: Managers, Title: title, Todo: "x", Evidence: []byte(`[{"title":"Tác vụ","page":"jobs","saw":"x"}]`), SeenAt: seen, CreatedAt: seen, DoneAt: at})
	}
	for i := range pastOpen + pastDone {
		row(fmt.Sprintf("Việc %d", i), o.now.AddDate(0, 0, -3), nil)
	}
	row("Đã làm hôm qua", o.now.AddDate(0, 0, -5), &done)
	o.writes(t, o.store, lanZalo, "Lan", "mai kiểm kho", "text")
	o.answers = []string{strings.Replace(suggest("Việc mới hơn", "S1", "", true, "M1"), `"settled":[]`, `"settled":["S1","S2"]`, 1)}
	sum := o.run(t)
	if given, _ := json.Marshal(o.asked[0]["suggested"]); !strings.Contains(string(given), "Đã làm hôm qua") {
		t.Error("it is not told that something is done")
	}
	if sum.Again != 1 || sum.Settled != 1 || sum.New != 0 {
		t.Errorf("summary = %+v", sum)
	}
}

// Putting one right keeps what was said of it and is not said again.
func TestTakePutsOneRight(t *testing.T) {
	p := &pad{lines: map[string]Because{"M1": {MessageID: "m1"}}, trail: &Trail{}, earlier: map[string]string{"S1": "old"}, zone: time.UTC}
	p.Suggest(json.RawMessage(`{"suggestions":[{"same_as":"S1","title":"A","why":"y","todo":"x","at":"mai","because":["M1"]}],"more":"xem đơn"}`))
	if _, _, done := p.Suggest(json.RawMessage(`{"suggestions":[{"title":"A","why":"y","todo":"x","at":"2027-01-04 09:00","because":["M1"]}]}`)); !done {
		t.Error("still not right")
	}
	if got := p.answer; len(got.found) != 1 || got.found[0].same != "old" || got.found[0].at == nil || got.more != "xem đơn" {
		t.Errorf("answer = %+v", got)
	}
	if p.Suggest(json.RawMessage(`{"suggestions":[],"more":""}`)); p.answer.more != "" {
		t.Error("it cannot say that it has seen enough")
	}
}

// A customer's words are said to be theirs also where a message of staff is
// what they were seen by.
func TestEvidenceSaysWhoseWordsItHas(t *testing.T) {
	m := models.Message{ID: "m1", ConversationID: "c1", SenderType: "agent", Content: "dạ em chuyển"}
	e, ok := Because{MessageID: "m1", ConversationID: "c1", Saw: "khách viết: ...", Customer: true}.shown(map[string]heldMessage{"m1": {m, models.Conversation{ID: "c1"}, true}}, nil, nil)
	if !ok || !e.Customer {
		t.Errorf("evidence = %+v", e)
	}
}
