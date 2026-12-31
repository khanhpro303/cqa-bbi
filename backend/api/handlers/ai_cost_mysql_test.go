package handlers

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type aiCostFixture struct {
	t      *testing.T
	tenant string
}

func (f aiCostFixture) log(at time.Time, row models.AIUsageLog) {
	f.t.Helper()
	row.ID, row.TenantID, row.CreatedAt = pkg.NewUUID(), f.tenant, at
	if row.InputTokens == 0 {
		row.InputTokens, row.OutputTokens = 10, 1
	}
	if err := db.DB.Create(&row).Error; err != nil {
		f.t.Fatal(err)
	}
}

func (f aiCostFixture) ask(query url.Values) map[string]any {
	f.t.Helper()
	w, out := agentsTestRequest(f.t, GetAICostAnalytics, http.MethodGet, "?"+query.Encode(), f.tenant, "owner", nil)
	if w.Code != http.StatusOK {
		f.t.Fatalf("%v: status %d: %s", query, w.Code, w.Body.String())
	}
	return out
}

func aiCostOf(value any) float64 {
	return math.Round(value.(map[string]any)["total_cost"].(float64)*1e6) / 1e6
}

func aiCostByLabel(out map[string]any) map[string]float64 {
	got := map[string]float64{}
	for _, row := range out["rows"].([]any) {
		got[row.(map[string]any)["label"].(string)] = aiCostOf(row)
	}
	return got
}

func (f aiCostFixture) same(what string, got, want any) {
	f.t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		f.t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// Staff write to a bot from the Zalo an admin linked and from their own one,
// each under a number only that channel knows. The spend is that person's, and
// the same number on another channel is somebody else.
func TestAICostOfStaffOnTheirOwnZaloMySQL(t *testing.T) {
	f := aiCostFixture{t, connectAgentsConsoleMySQL(t)}
	now := time.Now()
	save := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	user := models.User{ID: "cost-user-" + f.tenant[:8], Email: f.tenant[:8] + "@example.test", Name: "Lan", CreatedAt: now, UpdatedAt: now}
	t.Cleanup(func() {
		for _, model := range []any{&models.AIUsageLog{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(model)
		}
		db.DB.Where("id = ?", user.ID).Delete(&models.User{})
	})
	save(&user, &models.UserTenant{UserID: user.ID, TenantID: f.tenant, Role: "member"})
	channel := func(name, metadata string) models.Channel {
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: name, ChannelType: "personal_zalo_import", ExternalID: pkg.NewUUID(), CredentialsEncrypted: []byte("x"), Metadata: metadata, IsActive: true}
		save(&ch)
		return ch
	}
	bot, second, own := channel("Bot", `{"chatbot_mode":"chatbot"}`), channel("Bot 2", `{"chatbot_mode":"chatbot"}`), channel("Zalo Lan", `{}`)
	if err := db.DB.Model(&own).Update("metadata", fmt.Sprintf(`{"staff_account":true,"account_owners":[{"account_external_id":%q,"user_id":%q}]}`, own.ExternalID, user.ID)).Error; err != nil {
		t.Fatal(err)
	}
	record := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: bot.ID, UserID: user.ID, ZaloUserID: "zalo-lan", Name: "Lan kho", Status: "active"}
	save(&record)
	link := func(kind, sender, target, account string) {
		save(&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: bot.ID, AccountExternalID: bot.ExternalID, Kind: kind, TargetID: target, TargetAccountID: account, SenderID: &sender, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now})
	}
	link("staff", "linked", record.ID, "")
	link(models.PersonalZaloSiblingIdentity, "own", own.ID, own.ExternalID)
	for _, call := range []struct {
		channel, sender string
		cost            float64
	}{{bot.ID, "zalo-lan", 1}, {bot.ID, "linked", 2}, {bot.ID, "own", 4}, {second.ID, "own", 8}} {
		f.log(now, models.AIUsageLog{Source: "chatbot", ChannelID: call.channel, SenderExternalID: call.sender, SenderName: "Zalo " + call.sender, AgentType: "private", Provider: "openai", Model: "gpt-a", CostUSD: call.cost})
	}
	f.same("people", aiCostByLabel(f.ask(url.Values{"group_by": {"employee"}, "limit": {"100"}})), map[string]float64{"Lan": 7, "Zalo own": 8})
	f.same("opening Lan", aiCostOf(f.ask(url.Values{"employee": {user.ID}})["total"]), 7.0)
	f.same("opening the other one", aiCostOf(f.ask(url.Values{"employee": {"own"}})["total"]), 8.0)
}

// The spend opens from kinds of work to tasks to who, where and which model.
// Every split of a slice adds up to the slice, and the log lists its calls.
func TestAICostDrillDownMySQL(t *testing.T) {
	f := aiCostFixture{t, connectAgentsConsoleMySQL(t)}
	now := time.Now()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.Channel{})
		db.DB.Where("id LIKE ?", "cost-user-%").Delete(&models.User{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.UserTenant{})
	})
	channel := func(name string) models.Channel {
		ch := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: name, ChannelType: "zalo_oa", ExternalID: pkg.NewUUID(), CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
		if err := db.DB.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
		return ch
	}
	oa, second := channel("BBI OA"), channel("BBI OA 2")
	user := models.User{ID: "cost-user-" + f.tenant[:8], Email: f.tenant[:8] + "@example.test", Name: "Lan", CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	stranger := models.User{ID: "cost-user-la" + f.tenant[:8], Email: "la-" + f.tenant[:8] + "@example.test", Name: "Người công ty khác", CreatedAt: now, UpdatedAt: now}
	for _, row := range []any{&stranger, &models.UserTenant{UserID: user.ID, TenantID: f.tenant, Role: "member"}} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Lan is on the list of two channels: her calls must not count twice.
	for _, ch := range []models.Channel{oa, second} {
		if err := db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: ch.ID, UserID: user.ID, ZaloUserID: "zalo-lan", Name: "Lan kho", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.Create(&models.AIAgent{ID: pkg.NewUUID(), TenantID: f.tenant, Key: "rieng", Name: "Bí mật của Lan", Audience: "staff", Kind: agents.KindPersonal, OwnerUserID: user.ID,
		Tools: "[]", KnowledgeTags: "[]", Options: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}

	f.log(now, models.AIUsageLog{Source: "chatbot", ChannelID: oa.ID, SenderExternalID: "khach-1", SenderName: "Khách Một", AgentType: "public", Provider: "openai", Model: "gpt-a", CostUSD: 2})
	f.log(now, models.AIUsageLog{Source: "chatbot", ChannelID: oa.ID, SenderExternalID: "zalo-lan", AgentType: "private", Provider: "openai", Model: "gpt-a", CostUSD: 1})
	f.log(now, models.AIUsageLog{Source: "chatbot", ChannelID: oa.ID, SenderExternalID: "khach-1", Task: engine.PromptIntentClassifier, Provider: "gemini", Model: "flash", CostUSD: 0.5})
	f.log(now, models.AIUsageLog{Source: "job", SenderExternalID: user.ID, AgentKey: "rieng", Task: agentTaskCostTask, Provider: "openai", Model: "gpt-a", CostUSD: 0.75})
	f.log(now, models.AIUsageLog{Source: "job", Task: engine.AITaskQC, Provider: "gemini", Model: "flash", CostUSD: 0.25})
	f.log(now, models.AIUsageLog{Source: "job", CostUSD: 0.1})
	f.log(now, models.AIUsageLog{Source: "job", Provider: "openai", Model: "GPT-a", CostUSD: 0.01}) // its own part, so its own filter
	f.log(now, models.AIUsageLog{Source: "job", Task: "tac_vu_la", CostUSD: 0.05})

	home := f.ask(url.Values{})
	f.same("the first split", home["group_by"], "area")
	f.same("areas", aiCostByLabel(home), map[string]float64{"Bot trả lời": 3, "Trợ lý và agent": 0.75, "Xử lý tin nhắn": 0.5, "Phân tích": 0.25, "Chưa phân loại": 0.16})
	f.same("total", aiCostOf(home["total"]), 4.66)

	byTask := f.ask(url.Values{"group_by": {"task"}, "limit": {"100"}})
	f.same("tasks", aiCostByLabel(byTask), map[string]float64{"Bot trả lời khách, nhóm chat": 2, "Bot trả lời nhân viên": 1, "Việc giao cho agent": 0.75, "Phân loại tin nhắn 1:1": 0.5,
		"Chấm điểm chất lượng CSKH": 0.25, "Tác vụ chạy nền (dữ liệu cũ)": 0.11, "tac_vu_la": 0.05})

	// The same person in a Zalo chat and in the app is one person.
	people := f.ask(url.Values{"group_by": {"employee"}, "limit": {"100"}})
	f.same("people", aiCostByLabel(people), map[string]float64{"Khách Một": 2.5, "Lan": 1.75, "Hệ thống tự chạy": 0.41})
	f.same("agents", aiCostByLabel(f.ask(url.Values{"group_by": {"agent"}})), map[string]float64{"Trợ lý riêng của Lan": 0.75, "Không qua agent": 3.91})
	f.same("channels", aiCostByLabel(f.ask(url.Values{"group_by": {"channel"}})), map[string]float64{"BBI OA": 3.5, noChannelCostLabel: 1.16})
	f.same("models", aiCostByLabel(f.ask(url.Values{"group_by": {"model"}})), map[string]float64{"gpt-a": 3.75, "GPT-a": 0.01, "flash": 0.75, "Không rõ model": 0.15})

	// Opening a part splits it by the next thing that tells its calls apart.
	reply := f.ask(url.Values{"area": {"reply"}})
	f.same("inside a kind of work", []any{reply["group_by"], aiCostByLabel(reply)}, []any{"task", map[string]float64{"Bot trả lời khách, nhóm chat": 2, "Bot trả lời nhân viên": 1}})
	for _, open := range [][3]string{{"area", "reply", "Bot trả lời"}, {"employee", "khach-1", "Khách Một"}, {"employee", user.ID, "Lan"}, {"channel", "", noChannelCostLabel}, {"agent", "rieng", "Trợ lý riêng của Lan"}} {
		f.same("its name in the path", f.ask(url.Values{open[0]: {open[1]}})["filters"].([]any)[0].(map[string]any)["label"], open[2])
	}

	// An address with the ID of someone of another company does not name them.
	f.same("a stranger", f.ask(url.Values{"employee": {stranger.ID}})["filters"].([]any)[0].(map[string]any)["label"], unknownSenderLabel(stranger.ID))

	// Whatever is opened, the parts add up and the log has the same calls.
	for _, by := range aiCostDimensions {
		for _, part := range f.ask(url.Values{"group_by": {by}, "limit": {"100"}})["rows"].([]any) {
			row := part.(map[string]any)
			slice := url.Values{by: {row["key"].(string)}, "limit": {"100"}}
			w, logs := agentsTestRequest(t, ListCostLogs, http.MethodGet, "?"+slice.Encode(), f.tenant, "owner", nil)
			if w.Code != http.StatusOK || logs["total"] != row["call_count"] {
				t.Errorf("log of %v: status %d, %v calls, the chart says %v", slice, w.Code, logs["total"], row["call_count"])
			}
			for _, inside := range aiCostDimensions {
				slice.Set("group_by", inside)
				out := f.ask(slice)
				sum := 0.0
				for _, r := range out["rows"].([]any) {
					sum += r.(map[string]any)["total_cost"].(float64)
				}
				if math.Abs(sum-row["total_cost"].(float64)) > 1e-9 || math.Abs(aiCostOf(out["total"])-aiCostOf(row)) > 1e-9 {
					t.Errorf("%v split by %s = %v of %v, want %v", slice, inside, sum, out["total"], row["total_cost"])
				}
			}
		}
	}

	w, logs := agentsTestRequest(t, ListCostLogs, http.MethodGet, "?task="+agentTaskCostTask, f.tenant, "owner", nil)
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	line := logs["data"].([]any)[0].(map[string]any)
	f.same("a line of the log", []any{line["purpose"], line["area_label"], line["cost_usd"], line["model"]},
		[]any{map[string]any{"key": agentTaskCostTask, "label": "Việc giao cho agent", "area": "assistant"}, "Trợ lý và agent", 0.75, "gpt-a"})

	for _, bad := range []string{"group_by=day", "source=x", "segment=x", "from=2026-13-01", "from=2026-12-02&to=2026-12-01", "from=0001-01-01"} {
		if w, _ := agentsTestRequest(t, GetAICostAnalytics, http.MethodGet, "?"+bad, f.tenant, "owner", nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", bad, w.Code)
		}
	}
	other := f
	other.tenant = pkg.NewUUID()
	f.same("another company", len(other.ask(url.Values{})["rows"].([]any)), 0)
}

// People wear the photo CQA has of them, as everywhere else in the app.
func TestAICostPeopleHavePhotosMySQL(t *testing.T) {
	f := aiCostFixture{t, connectAgentsConsoleMySQL(t)}
	now, other := time.Now(), pkg.NewUUID()
	id := func(name string) string { return "face-" + name + "-" + f.tenant[:8] }
	t.Cleanup(func() {
		for _, tenant := range []string{f.tenant, other} {
			db.DB.Where("group_id = ?", id("group")).Delete(&models.CRMGroupZaloMember{})
			db.DB.Unscoped().Where("id = ?", id("group")).Delete(&models.CRMGroup{})
			for _, m := range []any{&models.ZaloWhitelist{}, &models.ZaloCustomer{}, &models.Channel{}, &models.UserTenant{}} {
				db.DB.Where("tenant_id = ?", tenant).Delete(m)
			}
		}
		db.DB.Where("id LIKE ?", "face-%-"+f.tenant[:8]).Delete(&models.User{})
		db.DB.Where("id = ?", other).Delete(&models.Tenant{})
	})
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	photo := func(name string) string { return "https://img.example/" + name + ".jpg" }
	person := func(name, avatar string) *models.User {
		return &models.User{ID: id(name), Email: id(name) + "@example.test", Name: name, Avatar: avatar, CreatedAt: now, UpdatedAt: now}
	}
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, Name: "Zalo", ChannelType: "personal_zalo_import", ExternalID: "900", CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	staff := func(tenant, zalo, user, avatar, status string) *models.ZaloWhitelist {
		return &models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, UserID: user, ZaloUserID: zalo, Name: zalo, Avatar: avatar, Status: status, CreatedAt: now, UpdatedAt: now}
	}
	create(&models.Tenant{ID: other, Name: "Other", Slug: "face-" + other[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}, &channel,
		person("own", "mascot:robot"), person("linked", ""), person("stranger", "mascot:robot"),
		&models.UserTenant{UserID: id("own"), TenantID: f.tenant, Role: "member"}, &models.UserTenant{UserID: id("linked"), TenantID: f.tenant, Role: "member"},
		&models.UserTenant{UserID: id("stranger"), TenantID: other, Role: "member"},
		staff(f.tenant, "501", id("own"), photo("own"), "active"), staff(f.tenant, "502", id("linked"), photo("linked"), "active"),
		staff(f.tenant, "503", "", photo("staff"), "active"), staff(f.tenant, "504", "", "http://img.example/plain.jpg", "active"),
		staff(other, "505", "", photo("elsewhere"), "active"),
		&models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ZaloUserID: "506", Name: "Khách", Avatar: photo("customer"), CreatedAt: now, UpdatedAt: now},
		&models.CRMGroup{ID: id("group"), TenantID: f.tenant, ChannelID: channel.ID, ZaloGroupID: "777", Name: "Nhóm", CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupZaloMember{GroupID: id("group"), SenderID: "507", ZaloGroupID: "777", AccountExternalID: "900", ChannelID: channel.ID, Name: "Trong nhóm", Avatar: photo("member")})

	want := map[string]any{id("own"): "mascot:robot", id("linked"): photo("linked"), id("stranger"): nil, "": nil,
		"503": photo("staff"), "504": nil, "505": nil, "506": photo("customer"), "507": photo("member")}
	for key := range want {
		f.log(now, models.AIUsageLog{Source: "job", SenderExternalID: key, CostUSD: 1})
	}
	got := map[string]any{}
	for _, part := range f.ask(url.Values{"group_by": {"employee"}, "limit": {"100"}})["rows"].([]any) {
		row := part.(map[string]any)
		got[row["key"].(string)] = row["avatar"]
	}
	f.same("photos", got, want)
	f.same("the photo in the path", f.ask(url.Values{"employee": {"506"}})["filters"].([]any)[0].(map[string]any)["avatar"], photo("customer"))
}

// Hundreds of parts stay five and one: the rest are one sum, over time too.
// Days are the company's days, and the period is held against the one before.
func TestAICostTrendMySQL(t *testing.T) {
	f := aiCostFixture{t, connectAgentsConsoleMySQL(t)}
	day := func(d, hour, minute int) time.Time { return time.Date(2026, 11, d, hour, minute, 0, 0, pkg.VNLocation) }
	for i := range 120 {
		f.log(day(10+i%3, 12, 0), models.AIUsageLog{Source: "chatbot", SenderExternalID: fmt.Sprintf("khach-%03d", i), SenderName: fmt.Sprintf("Khách %03d", i), CostUSD: float64(200-i) / 1000})
	}
	f.log(day(10, 0, 0), models.AIUsageLog{Source: "chatbot", SenderExternalID: "khach-000", CostUSD: 10})
	f.log(day(12, 23, 59), models.AIUsageLog{Source: "chatbot", SenderExternalID: "khach-000", CostUSD: 20})
	f.log(day(13, 0, 0), models.AIUsageLog{Source: "chatbot", SenderExternalID: "khach-000", CostUSD: 500}) // the day after
	f.log(day(9, 23, 59), models.AIUsageLog{Source: "chatbot", SenderExternalID: "khach-001", CostUSD: 7})
	f.log(day(6, 23, 59), models.AIUsageLog{Source: "chatbot", SenderExternalID: "khach-001", CostUSD: 900}) // two periods back

	out := f.ask(url.Values{"group_by": {"employee"}, "from": {"2026-11-10"}, "to": {"2026-11-12"}})
	rows, others, points := out["rows"].([]any), out["others"].(map[string]any), out["points"].([]any)
	f.same("listed and not", []any{len(rows), others["count"], len(points)}, []any{5, 115, 3})
	f.same("total", []any{aiCostOf(out["total"]), out["total"].(map[string]any)["previous_cost"], out["total"].(map[string]any)["call_count"]}, []any{46.86, 7, 122})
	f.same("first", []any{rows[0].(map[string]any)["label"], aiCostOf(rows[0])}, []any{"Khách 000", 30.2})
	sum := 0.0
	for i, point := range points {
		p := point.(map[string]any)
		f.same("day", []any{p["date"], p["end_date"], len(p["values"].([]any))}, []any{fmt.Sprintf("2026-11-%d", 10+i), fmt.Sprintf("2026-11-%d", 10+i), 5})
		sum += p["others"].(float64)
		for _, value := range p["values"].([]any) {
			sum += value.(float64)
		}
	}
	f.same("the columns together", math.Round(sum*1000)/1000, 46.86)
	f.same("first part by day", []any{points[0].(map[string]any)["values"].([]any)[0], points[1].(map[string]any)["values"].([]any)[0], points[2].(map[string]any)["values"].([]any)[0]}, []any{10.2, 0, 20})

	all := f.ask(url.Values{"group_by": {"employee"}, "from": {"2026-11-10"}, "to": {"2026-11-12"}, "limit": {"500"}, "trend": {"0"}})
	f.same("the whole list", []any{len(all["rows"].([]any)), all["others"].(map[string]any)["count"], len(all["points"].([]any))}, []any{120, 0, 0})

	w, logs := agentsTestRequest(t, ListCostLogs, http.MethodGet, "?from=2026-11-10&to=2026-11-12&per_page=1", f.tenant, "owner", nil)
	f.same("the log of these days", []any{w.Code, logs["total"], logs["data"].([]any)[0].(map[string]any)["cost_usd"]}, []any{200, 122, 20})

	for _, c := range []struct {
		from, to string
		columns  int
		first    string
	}{{"2026-10-01", "2026-11-14", 45, "2026-10-01"}, {"2026-10-01", "2026-11-15", 7, "2026-10-04"}, {"2026-01-15", "2026-12-31", 12, "2026-01-31"}} {
		points := f.ask(url.Values{"from": {c.from}, "to": {c.to}})["points"].([]any)
		f.same(c.from+" to "+c.to, []any{len(points), points[0].(map[string]any)["end_date"], points[len(points)-1].(map[string]any)["end_date"]}, []any{c.columns, c.first, c.to})
	}
}

// A period still running is held against the same hours of the one before.
func TestAICostPeriod(t *testing.T) {
	at := func(d, hour int) time.Time { return time.Date(2026, 12, d, hour, 0, 0, 0, pkg.VNLocation) }
	p := newAICostPeriod(at(22, 0), at(29, 0), at(28, 15), pkg.VNLocation)
	if !p.previousFrom.Equal(at(15, 0)) || !p.previousTo.Equal(at(21, 15)) {
		t.Errorf("running = %+v", p)
	}
	if p = newAICostPeriod(at(8, 0), at(15, 0), at(28, 15), pkg.VNLocation); !p.previousFrom.Equal(at(1, 0)) || !p.previousTo.Equal(at(8, 0)) {
		t.Errorf("over = %+v", p)
	}
}
