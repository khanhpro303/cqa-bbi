package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

const (
	dongNghiepFixtureKey     = "0123456789abcdef0123456789abcdef"
	dongNghiepFixtureSecret  = "oa-webhook-fixture"
	dongNghiepFixtureOA      = "99222"
	dongNghiepFixtureManager = "99111"
	dongNghiepFixtureMia     = "99112"
)

// dongNghiepFixture is a workspace whose owner and one employee, Mia, chat
// with Đồng nghiệp on one Zalo channel.
type dongNghiepFixture struct {
	tenant, manager, mia string
	channel              models.Channel
	agent                agents.Agent
}

func newDongNghiepFixture(t *testing.T, channelType string) dongNghiepFixture {
	t.Helper()
	f := dongNghiepFixture{tenant: connectAgentsConsoleMySQL(t), manager: uuid.NewString(), mia: uuid.NewString()}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.DongNghiepSession{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkManagerReport{}, &models.InternalWorkAttachment{}, &models.CustomerCaseEvent{},
			&models.ManagedInternalWork{}, &models.InternalWorkBatch{}, &models.CustomerCase{}, &models.ZaloWhitelist{},
			&models.UserTenant{}, &models.AppSetting{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(model)
		}
		db.DB.Where("channel_id = ?", f.channel.ID).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Where("id IN ?", []string{f.manager, f.mia}).Delete(&models.User{})
	})
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"111","oa_id":"`+dongNghiepFixtureOA+`","access_token":"fixture"}`), dongNghiepFixtureKey)
	must(err)
	f.channel = models.Channel{ID: uuid.NewString(), TenantID: f.tenant, Name: "Đồng nghiệp", ChannelType: channelType, ExternalID: dongNghiepFixtureOA,
		IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: true, Metadata: "{}", CredentialsEncrypted: credentials}
	if channelType == "personal_zalo_import" {
		f.channel.Metadata = `{"sync_scope":"direct"}`
	}
	must(db.DB.Create(&f.channel).Error)
	for _, staff := range []struct{ id, zalo, name, role string }{
		{f.manager, dongNghiepFixtureManager, "Quản lý fixture", "owner"}, {f.mia, dongNghiepFixtureMia, "Bbi Mia Mỹ Anh", "member"},
	} {
		must(db.DB.Create(&models.User{ID: staff.id, Name: staff.name, Email: staff.id + "@example.test"}).Error)
		must(db.DB.Create(&models.UserTenant{TenantID: f.tenant, UserID: staff.id, Role: staff.role}).Error)
		must(db.DB.Create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: f.tenant, ChannelID: f.channel.ID, UserID: staff.id,
			ZaloUserID: staff.zalo, Name: staff.name, Avatar: "https://photo.zdn.vn/fixture.jpg", Status: "active"}).Error)
		if channelType == "personal_zalo_import" {
			must(db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: f.channel.ID, AccountExternalID: dongNghiepFixtureOA,
				ThreadType: personalZaloThreadUser, ThreadID: staff.zalo, Present: true, Status: personalZaloApproved,
				FirstSeenAt: time.Now().Add(-time.Hour)}).Error)
		}
	}
	f.agent, err = agents.SaveAgent(t.Context(), f.tenant, f.manager, agents.Agent{Key: "dong-nghiep-test", Name: "Đồng nghiệp",
		Audience: agents.AudienceStaff, IsActive: true, SystemPrompt: "Hỗ trợ việc nội bộ.",
		Tools: []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkFind, agents.ToolInternalWorkPlan,
			agents.ToolInternalWorkProgress, agents.ToolInternalWorkReminder}})
	must(err)
	team, err := agents.SaveTeam(t.Context(), f.tenant, f.manager, agents.TeamInput{Name: "Đồng nghiệp", DefaultAgentID: f.agent.ID,
		Members: []agents.MemberInput{{AgentID: f.agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&f.channel).Update("ai_team_id", team.ID).Error)
	must(agents.SetEnabled(t.Context(), f.tenant, f.manager, true))
	return f
}

// message is the token of one new message from sender.
func (f dongNghiepFixture) message(sender string) *engine.GroupPermissionContext {
	return &engine.GroupPermissionContext{TenantID: f.tenant, ChannelID: f.channel.ID, ZaloUserID: sender, AgentType: agents.TierPrivate,
		PersonalZalo: f.channel.ChannelType == "personal_zalo_import", VerifiedZaloOAInbox: f.channel.ChannelType == "zalo_oa",
		AgentKey: f.agent.Key, AgentTools: f.agent.Tools, InternalWorkTurnID: "m" + uuid.NewString()[:35]}
}

func (f dongNghiepFixture) count(t *testing.T, model any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.DB.Model(model).Where("tenant_id = ?", f.tenant).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// setDongNghiepFixtureEnv lets config.Load succeed with the fixture key.
func setDongNghiepFixtureEnv(t *testing.T) {
	t.Helper()
	for key, value := range map[string]string{"ENCRYPTION_KEY": dongNghiepFixtureKey, "JWT_SECRET": dongNghiepFixtureKey + dongNghiepFixtureKey,
		"DB_USER": "x", "DB_PASSWORD": "x", "DB_NAME": "x"} {
		t.Setenv(key, value)
	}
}

// useTestRedis points the app at the test Redis.
func useTestRedis(t *testing.T) string {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	previous := db.RedisClient
	db.RedisClient = redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = db.RedisClient.Close(); db.RedisClient = previous })
	if err := db.RedisClient.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// The chat history keeps no tool results, so by the time the assigner says
// "ok" the agent may no longer know the plan's ID.
func TestDongNghiepConfirmWithoutPlanIDMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "zalo_oa")
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	previousClock := dongNghiepClock
	dongNghiepClock = func() time.Time { return now }
	t.Cleanup(func() { dongNghiepClock = previousClock })
	call := func(p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
		t.Helper()
		return callDongNghiepTool(t, ctx, f.tenant, p, tool, args)
	}
	refuse := func(p *engine.GroupPermissionContext, args map[string]any, code string) map[string]any {
		t.Helper()
		body, refused := call(p, agents.ToolInternalWorkCommit, args)
		if !refused || body["error"] != code {
			t.Fatalf("commit %v = %v, want %s", args, body, code)
		}
		return body
	}
	plan := func(p *engine.GroupPermissionContext, assignee, title string) map[string]any {
		t.Helper()
		body, refused := call(p, agents.ToolInternalWorkPlan, map[string]any{"assignees": []string{assignee}, "title": title})
		if refused {
			t.Fatalf("plan = %v", body)
		}
		return body
	}

	refuse(f.message(dongNghiepFixtureManager), nil, "plan_not_found")
	drafting := f.message(dongNghiepFixtureManager)
	drafted := plan(drafting, "Mia", "Nhắc khách đặt hàng Lễ")
	// Not in the message that drafted it, with or without the ID.
	if body := refuse(drafting, nil, "confirm_in_a_later_message"); body["plan_id"] != nil {
		t.Fatalf("same message got the plan back: %v", body)
	}

	confirming := f.message(dongNghiepFixtureManager)
	for _, args := range []map[string]any{nil, {"plan_id": ""}, {"plan_id": "latest"}} {
		body := refuse(confirming, args, "plan_replaced_use_latest_plan_id")
		summary, _ := body["summary"].(map[string]any)
		if body["plan_id"] != drafted["plan_id"] || summary["title"] != "Nhắc khách đặt hàng Lễ" {
			t.Fatalf("commit %v gave back %v, want plan %v", args, body, drafted["plan_id"])
		}
	}
	if n := f.count(t, &models.ManagedInternalWork{}, "1 = 1"); n != 0 {
		t.Fatalf("work created without the plan ID: %d", n)
	}
	created, refused := call(confirming, agents.ToolInternalWorkCommit, map[string]any{"plan_id": drafted["plan_id"]})
	if refused || created["count"] != float64(1) {
		t.Fatalf("commit = %v", created)
	}

	// The reply failed and the queue runs the same message again: neither a
	// commit without the ID nor the same plan may create the work twice.
	again := *confirming
	again.Retry = true
	for _, repeated := range []map[string]any{
		func() map[string]any { body, _ := call(&again, agents.ToolInternalWorkCommit, nil); return body }(),
		plan(&again, "Mia", "Nhắc khách đặt hàng Lễ"),
	} {
		items, _ := repeated["created"].([]any)
		if repeated["already_created"] != true || repeated["batch_id"] != created["batch_id"] || len(items) != 1 ||
			items[0].(map[string]any)["title"] != "Nhắc khách đặt hàng Lễ" {
			t.Fatalf("message run again = %v, want batch %v", repeated, created["batch_id"])
		}
	}
	if n := f.count(t, &models.ManagedInternalWork{}, "1 = 1"); n != 1 {
		t.Fatalf("work after the retry = %d, want 1", n)
	}
	// It is this person's work, made on this channel.
	other := again
	other.ZaloUserID = dongNghiepFixtureMia
	refuse(&other, nil, "plan_not_found")
	if elsewhere, err := casework.ManagedBatchOfMessage(ctx, f.tenant, f.manager, uuid.NewString(), confirming.InternalWorkTurnID); err != nil || elsewhere.Repeated {
		t.Fatalf("batch of another channel's message = %+v, %v", elsewhere, err)
	}
	// New work asked for in that same message is still planned, and waits for
	// its own yes: someone unknown, a new deadline or another title.
	for _, args := range []map[string]any{
		{"assignees": []string{"Mia", "Không Có Ai"}, "title": "Nhắc khách đặt hàng Lễ"},
		{"assignees": []string{"Mia"}, "title": "Nhắc khách đặt hàng Lễ", "due_at": now.Add(48 * time.Hour).Format(time.RFC3339)},
	} {
		body, refused := call(&again, agents.ToolInternalWorkPlan, args)
		if refused || body["already_created"] != nil || body["already_created_by_this_message"] == nil || body["ready"] != (args["due_at"] != nil) {
			t.Fatalf("plan %v in a retried message = %v", args, body)
		}
	}
	extra := plan(&again, "Mia", "Chụp ảnh kệ hàng")
	if earlier, _ := extra["already_created_by_this_message"].(map[string]any); extra["ready"] != true || earlier["batch_id"] != created["batch_id"] {
		t.Fatalf("new work planned in a retried message = %v", extra)
	}
	if body := refuse(f.message(dongNghiepFixtureManager), nil, "plan_replaced_use_latest_plan_id"); body["plan_id"] != extra["plan_id"] {
		t.Fatalf("waiting plan = %v, want %v", body, extra["plan_id"])
	}
	if body, refused := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": extra["plan_id"]}); refused || body["count"] != float64(1) {
		t.Fatalf("commit of the new work = %v", body)
	}
	refuse(f.message(dongNghiepFixtureManager), nil, "plan_not_found")

	// The assigner asked for a change that is not complete: the old plan is
	// not offered any more, but its own ID still works as before.
	older := plan(f.message(dongNghiepFixtureManager), "Mia", "Báo giá mới")
	draftedAt := now
	now = now.Add(time.Minute)
	if changed := plan(f.message(dongNghiepFixtureManager), "Không Có Ai", "Báo giá mới"); changed["ready"] != false {
		t.Fatalf("plan for an unknown person = %v", changed)
	}
	var session models.DongNghiepSession
	if err := db.DB.Where("tenant_id = ?", f.tenant).Take(&session).Error; err != nil {
		t.Fatal(err)
	}
	if want := draftedAt.Add(dongNghiepDraftMinutes * time.Minute); !session.ExpiresAt.Equal(want) {
		t.Fatalf("the older plan expires at %v, want %v", session.ExpiresAt, want)
	}
	// A plan stored meanwhile is not the one the assigner moved on from.
	caller, ok := dongNghiepMCPScope(ctx, f.tenant, agents.TierPrivate, f.message(dongNghiepFixtureManager))
	if !ok {
		t.Fatal("the manager is not served")
	}
	if err := supersedeDongNghiepPlan(ctx, caller, "an earlier draft", now); err != nil {
		t.Fatal(err)
	}
	var after models.DongNghiepSession
	if err := db.DB.Where("tenant_id = ?", f.tenant).Take(&after).Error; err != nil || after.Draft != session.Draft {
		t.Fatalf("draft = %s, want %s (%v)", after.Draft, session.Draft, err)
	}
	refuse(f.message(dongNghiepFixtureManager), nil, "plan_not_found")
	if body, refused := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": older["plan_id"]}); refused || body["count"] != float64(1) {
		t.Fatalf("commit of the older plan by ID = %v", body)
	}

	plan(f.message(dongNghiepFixtureManager), "Mia", "Kiểm kho")
	now = now.Add((dongNghiepDraftMinutes + 1) * time.Minute)
	if body := refuse(f.message(dongNghiepFixtureManager), nil, "plan_expired"); body["plan_id"] != nil {
		t.Fatalf("expired plan offered: %v", body)
	}
}

// A reply that Zalo refuses makes the queue run the whole message again.
func TestDongNghiepRetriedMessageWritesOnceMySQL(t *testing.T) {
	useTestRedis(t)
	f := newDongNghiepFixture(t, "zalo_oa")
	ctx := t.Context()
	call := func(p *engine.GroupPermissionContext, tool string, args map[string]any) map[string]any {
		t.Helper()
		body, refused := callDongNghiepTool(t, ctx, f.tenant, p, tool, args)
		if refused {
			t.Fatalf("%s %v = %v", tool, args, body)
		}
		return body
	}
	for _, title := range []string{"Kiểm kho", "Lau kệ"} {
		plan := call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkPlan, map[string]any{"assignees": []string{"Mia"}, "title": title})
		call(f.message(dongNghiepFixtureManager), agents.ToolInternalWorkCommit, map[string]any{"plan_id": plan["plan_id"]})
	}
	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: f.tenant, UserID: f.manager})
	if err != nil || len(items) != 2 {
		t.Fatalf("work = %+v, %v", items, err)
	}
	ref, otherRef := items[0].DisplayRef(), items[1].DisplayRef()
	events := func() int64 { t.Helper(); return f.count(t, &models.CustomerCaseEvent{}, "1 = 1") }

	remind := f.message(dongNghiepFixtureManager)
	call(remind, agents.ToolInternalWorkReminder, map[string]any{"ref": ref, "now": true})
	before := events()
	again := *remind
	again.Retry = true
	if body := call(&again, agents.ToolInternalWorkReminder, map[string]any{"ref": ref, "now": true}); body["already_updated"] != true || events() != before {
		t.Fatalf("reminder of a retried message = %v, events %d want %d", body, events(), before)
	}

	note := func(p *engine.GroupPermissionContext, ref, text string, written bool) {
		t.Helper()
		before := events()
		body := call(p, agents.ToolInternalWorkProgress, map[string]any{"ref": ref, "note": text})
		if got := events(); written != (got > before) || written != (body["already_updated"] == nil) {
			t.Fatalf("note %q on %s = %v, events %d after %d, want written %v", text, ref, body, got, before, written)
		}
	}
	progress := f.message(dongNghiepFixtureMia)
	note(progress, ref, "còn 2 kệ", true)
	again = *progress
	again.Retry = true
	note(&again, ref, "còn 2 kệ", false)
	// What the first run did not get to is still written.
	note(&again, ref, "xong kệ 1", true)
	note(&again, otherRef, "còn 2 kệ", true)
	// So is the same note in another message, retried or not.
	next := f.message(dongNghiepFixtureMia)
	next.Retry = true
	note(next, ref, "còn 2 kệ", true)
	if body := call(&again, agents.ToolInternalWorkProgress, map[string]any{"ref": ref, "status": "resolved"}); body["already_updated"] != nil {
		t.Fatalf("status of a retried message = %v", body)
	}
}

// With staff ERP off a personal Zalo turn reaches the MCP server with a
// knowledge-only credential; internal work does not come from the ERP.
func TestDongNghiepWorksWithERPOffMySQL(t *testing.T) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, "personal_zalo_import")
	preview, err := engine.SignKnowledgePreviewToken(dongNghiepFixtureKey, f.tenant, agents.TierPrivate)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	find := func(p *engine.GroupPermissionContext) string {
		t.Helper()
		token := ""
		if p != nil {
			if token, err = engine.SignPermissionToken(*p, dongNghiepFixtureKey); err != nil {
				t.Fatal(err)
			}
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": agents.ToolInternalWorkFind, "arguments": map[string]any{}}})
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+f.tenant, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", preview)
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	if got := find(f.message(dongNghiepFixtureManager)); !strings.Contains(got, `\"count\":0`) || strings.Contains(got, `"isError":true`) {
		t.Fatalf("verified staff turn = %s", got)
	}
	for name, change := range map[string]func(*engine.GroupPermissionContext){
		"dry run":    func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"simulation": func(p *engine.GroupPermissionContext) { p.Simulate = true },
		"group":      func(p *engine.GroupPermissionContext) { p.GroupChat = true },
		"stranger":   func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99888" },
		"other tool": func(p *engine.GroupPermissionContext) { p.AgentTools = []string{agents.ToolInternalWorkCommit} },
	} {
		p := f.message(dongNghiepFixtureManager)
		change(p)
		if got := find(p); !strings.Contains(got, `"isError":true`) || strings.Contains(got, "count") {
			t.Errorf("%s = %s", name, got)
		}
	}
	if got := find(nil); !strings.Contains(got, "forbidden_token") {
		t.Errorf("no signed turn = %s", got)
	}
}

// Ordinary staff text waits for the bubbles that follow it and reaches the
// agent as one merged turn, which must keep Đồng nghiệp's tools.
func TestDongNghiepMergedOATurnMySQL(t *testing.T) {
	redisAddr := useTestRedis(t)
	f := newDongNghiepFixture(t, "zalo_oa")
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setDongNghiepFixtureEnv(t)
	for name, value := range map[string]string{"ai_provider": "openrouter", "ai_base_url": "https://model.test", "ai_api_key_openrouter": "fixture"} {
		must(db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: f.tenant, SettingKey: name, ValuePlain: value}).Error)
	}
	cfg := &config.Config{EncryptionKey: dongNghiepFixtureKey, ZaloOAWebhookSecret: dongNghiepFixtureSecret, ZaloWebhookSignature: "enforce",
		RedisURL: "redis://" + redisAddr, LangflowAPIURL: "https://langflow.test", LangflowFlowID: "private-flow", ChatbotSessionKeyword: "start"}

	// Langflow, the AI model and Zalo are stubs; what matters is the token of
	// the agent's turn and whether the classifier was asked before it.
	var grants []*engine.GroupPermissionContext
	prompt := "" // of the last agent turn
	classified, label, route := 0, "OUT_OF_SCOPE", f.agent.Key
	originalTransport := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"error":0,"data":{"message_id":"fixture"}}`
		switch {
		case r.URL.Host == "langflow.test" && strings.Contains(r.URL.Path, "/run/"):
			var input struct {
				Tweaks map[string]any `json:"tweaks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				return nil, err
			}
			token, _ := input.Tweaks["permission_token"].(string)
			grant, err := engine.VerifyPermissionToken(token, dongNghiepFixtureKey)
			if err != nil {
				return nil, err
			}
			grants = append(grants, grant)
			raw, _ := json.Marshal(input.Tweaks)
			prompt = string(raw)
			body = `{"outputs":[{"outputs":[{"text":"Dạ em ghi nhận."}]}]}`
		case r.URL.Host == "langflow.test":
			body = `{}`
		case r.URL.Host == "model.test":
			prompt, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			answer := map[string]string{"agent": route}
			if strings.Contains(string(prompt), "trợ lý lọc tin nhắn") {
				classified++
				answer = map[string]string{"label": label}
			}
			content, _ := json.Marshal(answer)
			reply, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
				"message": map[string]string{"role": "assistant", "content": string(content)}, "finish_reason": "stop"}}})
			body = string(reply)
		case r.URL.Host != "openapi.zalo.me":
			return nil, fmt.Errorf("unexpected request to %s", r.URL.Host)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	bubbles := 0 // messages the action sees with their own ID
	worker := workers.HandleZaloWebhookTaskWithDongNghiep(cfg, engine.NewLangflowClient(cfg),
		func(ctx context.Context, turn workers.ZaloOAInboxTurn) (bool, error) {
			if turn.MessageID != "" {
				bubbles++
			}
			return HandleZaloOADongNghiep(ctx, turn)
		})
	var received []workers.ZaloWebhookPayload
	previousSink := zaloWebhookSink
	zaloWebhookSink = func(payload workers.ZaloWebhookPayload) { received = append(received, payload) }
	t.Cleanup(func() { zaloWebhookSink = previousSink })
	gin.SetMode(gin.TestMode)
	webhook := gin.New()
	webhook.POST("/zalo", ZaloWebhookHandler(cfg))
	send := func(text string) {
		t.Helper()
		timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		body, err := json.Marshal(map[string]any{"app_id": "111", "event_name": "user_send_text", "timestamp": timestamp,
			"message": map[string]any{"msg_id": uuid.NewString(), "text": text},
			"sender":  map[string]string{"id": dongNghiepFixtureManager}, "recipient": map[string]string{"id": dongNghiepFixtureOA}})
		must(err)
		request := httptest.NewRequest(http.MethodPost, "/zalo", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-ZEvent-Signature", zaloMAC("111", string(body), timestamp, dongNghiepFixtureSecret))
		response := httptest.NewRecorder()
		webhook.ServeHTTP(response, request)
		if response.Code != http.StatusOK || len(received) == 0 {
			t.Fatalf("webhook status = %d, received = %d", response.Code, len(received))
		}
		task, err := workers.NewZaloWebhookTask(received[len(received)-1])
		must(err)
		must(worker(ctx, task))
	}
	// Another run may have left its own turns and tasks in this Redis.
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: redisAddr})
	queued := func(list func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error)) []*asynq.TaskInfo {
		tasks, err := list("default", asynq.PageSize(1000))
		if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
			t.Fatal(err)
		}
		return tasks
	}
	foreign := map[string]bool{}
	for _, task := range append(queued(inspector.ListPendingTasks), queued(inspector.ListScheduledTasks)...) {
		foreign[task.ID] = true
	}
	waiting, err := db.RedisClient.Keys(ctx, "zalo_turn:*").Result()
	must(err)
	for _, key := range waiting {
		foreign[key] = true
	}
	t.Cleanup(func() {
		for _, task := range append(queued(inspector.ListPendingTasks), queued(inspector.ListScheduledTasks)...) {
			if !foreign[task.ID] {
				_ = inspector.DeleteTask("default", task.ID)
			}
		}
		_ = inspector.Close()
	})
	// flush ends the quiet period and runs the merged turn.
	flush := func() {
		t.Helper()
		keys, err := db.RedisClient.Keys(ctx, "zalo_turn:*").Result()
		must(err)
		keys = slices.DeleteFunc(keys, func(key string) bool { return foreign[key] })
		if len(keys) != 1 {
			t.Fatalf("waiting turns = %v", keys)
		}
		raw, err := db.RedisClient.Get(ctx, keys[0]).Bytes()
		must(err)
		var state map[string]any
		must(json.Unmarshal(raw, &state))
		state["due_at_ms"] = time.Now().Add(-time.Second).UnixMilli()
		encoded, err := json.Marshal(state)
		must(err)
		must(db.RedisClient.Set(ctx, keys[0], encoded, time.Minute).Err())
		run := func(tasks []*asynq.TaskInfo, kind string, handler asynq.HandlerFunc) {
			t.Helper()
			for _, task := range tasks {
				if task.Type == kind && !foreign[task.ID] {
					must(handler(ctx, asynq.NewTask(task.Type, task.Payload)))
					must(inspector.DeleteTask("default", task.ID))
				}
			}
		}
		run(queued(inspector.ListScheduledTasks), "zalo:turn-flush", workers.HandleZaloTurnFlushTask(cfg))
		run(queued(inspector.ListPendingTasks), workers.TypeZaloWebhook, worker)
	}
	// answer is flush for a turn that reaches the agent.
	answer := func() *engine.GroupPermissionContext {
		t.Helper()
		before := len(grants)
		flush()
		if len(grants) != before+1 {
			t.Fatalf("agent turns = %d, want 1", len(grants)-before)
		}
		return grants[len(grants)-1]
	}
	tools := func(grant *engine.GroupPermissionContext) int {
		return len(visibleDongNghiepMCPTools(ctx, f.tenant, agents.TierPrivate, mcpTurn{permissions: grant}))
	}

	send("start")
	send("Giao Mia nhắc khách đặt hàng Lễ")
	send("hạn 16:00 ngày mai nhé")
	first := answer()
	if !first.VerifiedZaloOAInbox || first.InternalWorkTurnID == "" || first.StaffUserID != f.manager || tools(first) != 5 {
		t.Fatalf("merged staff turn: verified=%v turn=%q staff=%q tools=%d", first.VerifiedZaloOAInbox, first.InternalWorkTurnID, first.StaffUserID, tools(first))
	}
	if !strings.Contains(prompt, "ĐỒNG NGHIỆP: GIAO VIỆC") {
		t.Fatal("the merged turn has no guide to the work tools")
	}
	if bubbles != 3 {
		t.Fatalf("messages recorded for Đồng nghiệp = %d, want each of the 3 once", bubbles)
	}
	plan, refused := callDongNghiepTool(t, ctx, f.tenant, first, agents.ToolInternalWorkPlan,
		map[string]any{"assignees": []string{"Mia"}, "title": "Nhắc khách đặt hàng Lễ"})
	if refused || plan["ready"] != true {
		t.Fatalf("plan = %v", plan)
	}
	if body, refused := callDongNghiepTool(t, ctx, f.tenant, first, agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": plan["plan_id"]}); !refused || body["error"] != "confirm_in_a_later_message" {
		t.Fatalf("commit in the drafting turn = %v", body)
	}
	send("ok em")
	second := answer()
	if body, refused := callDongNghiepTool(t, ctx, f.tenant, second, agents.ToolInternalWorkCommit,
		map[string]any{"plan_id": plan["plan_id"]}); refused || body["count"] != float64(1) {
		t.Fatalf("commit in the next merged turn = %v", body)
	}

	if classified != 0 {
		t.Fatalf("classifier asked %d times about messages to Đồng nghiệp", classified)
	}

	// While another agent of the team holds the chat, the classifier and the
	// coordinator decide as they do for that agent's other messages.
	stock, err := agents.SaveAgent(ctx, f.tenant, f.manager, agents.Agent{Key: "kho-test", Name: "Kho", Audience: agents.AudienceStaff,
		IsActive: true, SystemPrompt: "Tra kho.", Tools: []string{"inventory_by_sku"}})
	must(err)
	team, err := agents.SaveTeam(ctx, f.tenant, f.manager, agents.TeamInput{Name: "Hai trợ lý", DefaultAgentID: stock.ID,
		Members: []agents.MemberInput{{AgentID: stock.ID, Enabled: true}, {AgentID: f.agent.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&f.channel).Update("ai_team_id", team.ID).Error)
	before := len(grants)
	send("Mai Sài Gòn mưa không")
	flush()
	if classified != 1 || len(grants) != before {
		t.Fatalf("off-topic message to another agent: classifier asked %d times, agent turns %d", classified, len(grants)-before)
	}
	label = "IN_SCOPE"
	send("Giao Mia lau kệ")
	if routed := answer(); classified != 2 || routed.AgentKey != f.agent.Key || tools(routed) != 5 {
		t.Fatalf("message routed to %q with %d tools, classifier asked %d times", routed.AgentKey, tools(routed), classified)
	}
	send("à khoan")
	if held := answer(); classified != 2 || held.AgentKey != f.agent.Key || tools(held) != 5 {
		t.Fatalf("next message answered by %q with %d tools, classifier asked %d times", held.AgentKey, tools(held), classified)
	}

	// Without Đồng nghiệp on the team a merged turn is still the sender's own
	// inbox, so the agent knows the internal groups, but gets no work tools and
	// no guide to them.
	alone, err := agents.SaveTeam(ctx, f.tenant, f.manager, agents.TeamInput{Name: "Chỉ có Kho", DefaultAgentID: stock.ID,
		Members: []agents.MemberInput{{AgentID: stock.ID, Enabled: true}}})
	must(err)
	must(db.DB.Model(&f.channel).Update("ai_team_id", alone.ID).Error)
	started := time.Now()
	send("còn FF901 không")
	between := time.Now()
	send("size L nhé")
	if plain := answer(); classified != 3 || plain.AgentKey != stock.Key || !plain.VerifiedZaloOAInbox || plain.InternalWorkTurnID == "" ||
		plain.InternalWorkTurnAt < started.UnixMilli() || plain.InternalWorkTurnAt > between.UnixMilli() ||
		tools(plain) != 0 || strings.Contains(prompt, "ĐỒNG NGHIỆP: GIAO VIỆC") ||
		len(visibleInternalGroupMCPTools(ctx, f.tenant, agents.TierPrivate, mcpTurn{permissions: plain})) != 1 {
		t.Fatalf("turn without Đồng nghiệp: %+v with %d work tools, classifier asked %d times", plain, tools(plain), classified)
	}
	// Only internal work waits for Đồng nghiệp: the same turn reads the app,
	// internal work included, as the sender may in the app.
	reads := func(grant *engine.GroupPermissionContext) string {
		tools := visibleAppReadMCPTools(ctx, f.tenant, agents.TierPrivate, mcpTurn{permissions: grant})
		if len(tools) != 1 {
			return ""
		}
		return tools[0].Description
	}
	if index := reads(grants[len(grants)-1]); !strings.Contains(index, "- internal_work: ") || !strings.Contains(index, "- service_quality: ") {
		t.Fatalf("merged turn without Đồng nghiệp reads %q", index)
	}
	must(db.DB.Model(&f.channel).Update("ai_team_id", team.ID).Error)

	// A staff member unlinked while their text waits is not verified.
	send("Giao thêm việc này nữa")
	must(db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, dongNghiepFixtureManager).
		Update("user_id", "").Error)
	if last := answer(); last.VerifiedZaloOAInbox || tools(last) != 0 || reads(last) != "" {
		t.Fatalf("unlinked staff turn: verified=%v tools=%d", last.VerifiedZaloOAInbox, tools(last))
	}
}
