package agentsession

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// testNamer names runs on the writer's goroutine with answer and keeps what it
// was asked.
func testNamer(t *testing.T, answer func(NameRequest) string) *[]NameRequest {
	t.Helper()
	var asked []NameRequest
	namer.Store(&naming{slots: make(chan struct{}, 1), inline: true, name: func(_ context.Context, r NameRequest) string {
		asked = append(asked, r)
		return answer(r)
	}})
	t.Cleanup(func() { EnableNaming(nil) })
	return &asked
}

func TestRecordedRunsAreNamedAfterTheirTopicMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, signals := testWriter(t, db)
	tenant := uuid.NewString()
	title := func(run *Run) string {
		t.Helper()
		flush()
		var row models.AgentSession
		if err := db.Where("id = ?", run.ID()).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Title
	}
	names := map[string]string{"Chào em, FF800 size L còn không?": "Tồn kho FF800 size L", "còn màu đen không em": "Tồn kho FF800 màu đen"}
	asked := testNamer(t, func(r NameRequest) string { return names[r.Ask] })

	// What the agent reads is composed around the person's words: those name it.
	key := TokenKey("one-" + tenant)
	first := Start(tenant, key, Meta{Brief: "<tin_nhom>\nLan: hi\n</tin_nhom>\n[Lan (khách)]: Chào em, FF800 size L còn không?",
		Ask: "Chào em, FF800 size L còn không?", ConversationKey: "chat-1", RequesterName: "Lan"})
	if got := title(first); got != "Tồn kho FF800 size L" {
		t.Fatalf("title = %q", got)
	}
	if len(*asked) != 1 || (*asked)[0].TenantID != tenant || (*asked)[0].Before != "" || (*asked)[0].Meta.RequesterName != "Lan" {
		t.Fatalf("asked = %+v", *asked)
	}
	if len(*signals) == 0 {
		t.Fatal("the page was not told")
	}

	// A follow-up is named with the name of the run before it in the same chat;
	// a run of another chat, or much later, is not one.
	if got := title(Start(tenant, "two-"+tenant, Meta{Brief: "còn màu đen không em", ConversationKey: "chat-1"})); got != "Tồn kho FF800 màu đen" {
		t.Fatalf("follow-up = %q", got)
	}
	title(Start(tenant, "three-"+tenant, Meta{Brief: "còn màu đen không em", ConversationKey: "chat-2"}))
	if err := db.Model(&models.AgentSession{}).Where("tenant_id = ? AND conversation_key = ?", tenant, "chat-1").
		UpdateColumns(map[string]any{"updated_at": time.Now().Add(-followUpWithin - time.Minute), "started_at": time.Now().Add(-followUpWithin - time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	title(Start(tenant, "four-"+tenant, Meta{Brief: "còn màu đen không em", ConversationKey: "chat-1"}))
	var before []string
	for _, r := range *asked {
		before = append(before, r.Before)
	}
	if got := strings.Join(before, "|"); got != "|Tồn kho FF800 size L||" {
		t.Fatalf("names told of the run before = %q", got)
	}

	// The same turn tried again keeps its name without another call.
	calls := len(*asked)
	if got := title(Start(tenant, key, Meta{Brief: "x", Ask: "Chào em, FF800 size L còn không?", ConversationKey: "chat-1"})); got != "Tồn kho FF800 size L" || len(*asked) != calls {
		t.Fatalf("retry = %q after %d calls", got, len(*asked)-calls)
	}

	// No name came back: the first line of what was asked stays, and nothing is
	// asked for a run without a request.
	if got := title(Start(tenant, "", Meta{Brief: "<tin_nhom>", Ask: "Báo giá giúp chị\nmẫu A"})); got != "Báo giá giúp chị" {
		t.Fatalf("unnamed = %q", got)
	}
	calls = len(*asked)
	if got := title(Start(tenant, "", Meta{})); got != "" || len(*asked) != calls {
		t.Fatalf("no request = %q", got)
	}

	// Naming does not move a run in the list, and its request is still found.
	var row models.AgentSession
	if err := db.Where("id = ?", first.ID()).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := nameSession(db, op{tenantID: tenant, sessionID: first.ID(), first: row.Title, title: "Tên khác"}); err != nil {
		t.Fatal(err)
	}
	var moved models.AgentSession
	if err := db.Where("id = ?", first.ID()).Take(&moved).Error; err != nil || moved.Title != "Tên khác" || !moved.UpdatedAt.Equal(row.UpdatedAt) {
		t.Fatalf("named = %q at %s, was at %s, %v", moved.Title, moved.UpdatedAt, row.UpdatedAt, err)
	}
	for text, want := range map[string]int{"FF800 size L còn": 1, "tin_nhom": 0} { // what others said in the group finds nothing
		found, err := Recorded{DB: db}.List(context.Background(), Viewer{TenantID: tenant}, Query{Text: text, Limit: 10})
		if err != nil || len(found) != want || want == 1 && found[0].ID != first.ID() {
			t.Fatalf("%q found %+v, %v", text, found, err)
		}
	}
}

func TestRecordedWorkKeepsItsNameMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	asked := testNamer(t, func(NameRequest) string { return "Đối soát công nợ tháng 11" })
	run := func(token, title string) string {
		t.Helper()
		r := Start(tenant, token+tenant, Meta{Source: SourceTask, Brief: "# Việc của bạn (mã 1)", Ask: "Em lập file đối soát công nợ tháng 11 giúp anh", Title: title, ConversationKey: "agent-task:1"})
		flush()
		var row models.AgentSession
		if err := db.Where("id = ?", r.ID()).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.Title
	}
	if got := run("a", "Đối soát cuối tháng"); got != "Đối soát cuối tháng" || len(*asked) != 0 {
		t.Fatalf("named work = %q after %d calls", got, len(*asked))
	}
	if err := db.Where("tenant_id = ?", tenant).Delete(&models.AgentSession{}).Error; err != nil {
		t.Fatal(err)
	}
	// Work without a name is named once, for all its runs.
	for _, token := range []string{"b", "c"} {
		if got := run(token, ""); got != "Đối soát công nợ tháng 11" {
			t.Fatalf("run %s = %q", token, got)
		}
	}
	if len(*asked) != 1 || (*asked)[0].Ask != "Em lập file đối soát công nợ tháng 11 giúp anh" {
		t.Fatalf("asked = %+v", *asked)
	}
	// The heading its runs were listed under before is not a name to take.
	if err := db.Model(&models.AgentSession{}).Where("tenant_id = ?", tenant).UpdateColumn("title", "# Việc của bạn (mã 1)").Error; err != nil {
		t.Fatal(err)
	}
	if got := run("d", ""); got != "Đối soát công nợ tháng 11" || len(*asked) != 2 {
		t.Fatalf("run after an old one = %q, %d calls", got, len(*asked))
	}
}

// A viewer without the sales grant does not see the runs of sales agents: the
// name of another agent's run must not tell what they were about.
func TestRecordedNameLeavesOutAnotherKindOfAgentMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	ids := map[string]string{}
	for key, kind := range map[string]string{"ban-hang": "sales", "kho": "", "don-hang": ""} {
		agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: key, Name: key, Kind: kind, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
		if err := db.Create(&agent).Error; err != nil {
			t.Fatal(err)
		}
		ids[key] = agent.ID
	}
	asked := testNamer(t, func(r NameRequest) string { return "Tên của " + r.Ask })
	for i, turn := range []struct{ agent, person, ask, before string }{
		{"ban-hang", "lan", "giá sàn lô A", ""},
		{"kho", "lan", "còn không em", ""},
		{"kho", "minh", "công nợ của anh", ""}, // someone else in the same group
		{"don-hang", "lan", "lấy 2 cái", "Tên của còn không em"},
	} {
		Start(tenant, turn.ask+tenant, Meta{AgentID: ids[turn.agent], AgentKey: turn.agent, RequesterID: turn.person, Brief: turn.ask, ConversationKey: "chat"})
		flush()
		if got := (*asked)[i]; got.Ask != turn.ask || got.Before != turn.before {
			t.Fatalf("turn %d asked %+v", i, got)
		}
		time.Sleep(2 * time.Millisecond) // rows are ordered by the millisecond
	}
}

func TestNamingFaultStaysOutOfTheCaller(t *testing.T) {
	testNamer(t, func(NameRequest) string { panic("no model") })
	NameLater(func(ctx context.Context, name Namer) { name(ctx, NameRequest{}) })
	EnableNaming(nil)
	NameLater(func(context.Context, Namer) { t.Fatal("named without a namer") })
}
