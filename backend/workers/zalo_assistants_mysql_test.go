package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"gorm.io/gorm"
)

// assistantChat is a company whose staff member (Zalo ID 10001) may have
// personal assistants and writes to the bot of channel; the clerk (10002)
// may not.
type assistantChat struct {
	db                   *gorm.DB
	tenant, staff, clerk string
	channel              models.Channel
}

func newAssistantChat(t *testing.T, channel models.Channel) assistantChat {
	t.Helper()
	testDB := chatMemoryScopeTestDB(t)
	// On its own: next to User, gorm takes user_tenants for a bare join table.
	if err := testDB.AutoMigrate(&models.UserTenant{}); err != nil {
		t.Fatal(err)
	}
	if err := testDB.AutoMigrate(&models.User{}, &models.AITeam{}, &models.AITeamMember{}, &models.AIAgent{}, &models.AIAgentRevision{}, &models.ZaloWhitelist{}, &models.AssistantChat{}, &models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}); err != nil {
		t.Fatal(err)
	}
	f := assistantChat{db: testDB, tenant: pkg.NewUUID(), staff: pkg.NewUUID(), clerk: pkg.NewUUID(), channel: channel}
	f.channel.ID, f.channel.TenantID, f.channel.ExternalID, f.channel.Name, f.channel.IsActive = pkg.NewUUID(), f.tenant, "16500", "Bot", true
	f.channel.Metadata, f.channel.CredentialsEncrypted = "{}", []byte("x")
	rows := []any{
		&models.Tenant{ID: f.tenant, Name: "assistants", Slug: "assistants-" + f.tenant[:8], Settings: "{}"}, &f.channel,
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: "ai_agent_erp_token_private", ValuePlain: "fixture"},
	}
	for user, c := range map[string]struct{ zalo, permissions string }{f.staff: {"10001", `{"personal_assistants":"rw"}`}, f.clerk: {"10002", `{"ai_agents":"rw"}`}} {
		rows = append(rows, &models.User{ID: user, Email: user + "@example.test", PasswordHash: "x", Name: "x"},
			&models.UserTenant{UserID: user, TenantID: f.tenant, Role: "member", Permissions: c.permissions},
			&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel.ID, UserID: user, ZaloUserID: c.zalo, Status: "active", UpdatedAt: time.Now().Add(-24 * time.Hour)})
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AssistantChat{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.AppSetting{}, &models.Channel{}} {
			testDB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
		testDB.Where("id IN ?", []string{f.staff, f.clerk}).Delete(&models.User{})
		testDB.Where("id = ?", f.tenant).Delete(&models.Tenant{})
	})
	for _, row := range rows {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := agents.SetEnabled(t.Context(), f.tenant, f.staff, true); err != nil {
		t.Fatal(err)
	}
	return f
}

// A staff member runs their assistants from their own chat with the OA, in a
// message that came alone or was collected from several; nobody else does,
// and nothing unsigned.
func TestZaloOAAssistantsMySQL(t *testing.T) {
	f := newAssistantChat(t, models.Channel{ChannelType: "zalo_oa"})
	testDB, tenant, channel, staff, clerk := f.db, f.tenant, f.channel, f.staff, f.clerk
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}
	message := func(id, sender string) ZaloWebhookPayload {
		p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = sender, "16500", id, "giao Kho đếm đơn"
		return p
	}
	collected := func(sender string, messages ...ZaloWebhookPayload) ZaloWebhookPayload {
		merged, ok := mergeZaloTurn(zaloTurnState{SessionID: "active", Messages: messages})
		if !ok {
			t.Fatal("could not collect the turn")
		}
		return merged
	}

	grant := zaloOAAssistants(t.Context(), message("m1", "10001"), channel, credentials, "active", staff)
	if grant == nil || grant.UserID != staff || grant.TurnID == "" {
		t.Fatalf("grant = %+v", grant)
	}
	if again := zaloOAAssistants(t.Context(), message("m1", "10001"), channel, credentials, "active", staff); again.TurnID != grant.TurnID {
		t.Error("the message processed again is another turn")
	}
	turn := collected("10001", message("m1", "10001"), message("m2", "10001"))
	if grant = zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant == nil || grant.UserID != staff {
		t.Fatalf("collected turn: grant = %+v", grant)
	}

	// Before a reply goes out: it is still for the person who confirmed.
	id, err := (agents.PersonalChat{TenantID: tenant, ChannelID: channel.ID, SenderID: "10001", UserID: staff}).AskToConfirm(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.Model(&models.AssistantChat{}).Where("id = ?", id).Update("confirmed_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	priced := message("m3", "10001")
	priced.Message.Text = "Xem https://gia.vn/mu nhé"
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		saved := db.RedisClient
		db.RedisClient = redis.NewClient(&redis.Options{Addr: addr})
		t.Cleanup(func() { _ = db.RedisClient.Close(); db.RedisClient = saved })
	}
	if grant = zaloOAAssistants(t.Context(), collected("10001", message("m1", "10001"), priced), channel, credentials, "active", ""); grant == nil || grant.ChatID == "" {
		t.Fatalf("after confirming: grant = %+v", grant)
	}
	if own, err := agents.IsOwnLink(t.Context(), tenant, staff, "https://gia.vn/mu"); err != nil || own != (db.RedisClient != nil) {
		t.Errorf("the link the person sent is theirs = %v, %v", own, err)
	}
	link := testDB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", tenant, "10001")
	for _, c := range []struct {
		user string
		want bool
	}{{staff, true}, {clerk, false}, {staff, true}} {
		if err := link.Session(&gorm.Session{}).Update("user_id", c.user).Error; err != nil {
			t.Fatal(err)
		}
		if ok, err := zaloOAAssistantsStill(t.Context(), channel, "10001", grant); err != nil || ok != c.want {
			t.Errorf("linked to %s: the reply may go out = %v (%v), want %v", c.user, ok, err, c.want)
		}
		if ok, err := zaloOAAssistantsStill(t.Context(), channel, "10001", nil); err != nil || !ok {
			t.Errorf("a turn without assistants was held back (%v)", err)
		}
	}

	// What was sent before the last of that is nobody's turn.
	if grant := zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant != nil {
		t.Errorf("sent before the account was linked: grant = %+v", grant)
	}
	turn = collected("10001", message("m1", "10001"), message("m2", "10001"))
	if grant := zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant == nil {
		t.Error("sent after the account was linked: no grant")
	}
	unsigned := turn
	unsigned.SignatureVerified = false
	for name, c := range map[string]struct {
		payload       ZaloWebhookPayload
		session, user string
	}{
		"alone and not verified":      {message("m3", "10001"), "active", ""},
		"collected, unsigned":         {unsigned, "active", ""},
		"collected, another session":  {turn, "closed", ""},
		"collected, a colleague":      {collected("10002", message("m4", "10002")), "active", ""},
		"a colleague without a right": {message("m5", "10002"), "active", clerk},
		"collected, a stranger":       {collected("10003", message("m6", "10003")), "active", ""},
	} {
		if grant := zaloOAAssistants(t.Context(), c.payload, channel, credentials, c.session, c.user); grant != nil {
			t.Errorf("%s: grant = %+v", name, grant)
		}
	}

	// The tools need the staff tier's ERP credential, and working agents.
	if err := testDB.Where("tenant_id = ? AND setting_key = ?", tenant, "ai_agent_erp_token_private").Delete(&models.AppSetting{}).Error; err != nil {
		t.Fatal(err)
	}
	if grant := zaloOAAssistants(t.Context(), turn, channel, credentials, "active", ""); grant != nil {
		t.Errorf("without the ERP credential: grant = %+v", grant)
	}
}

// A staff member trains the company's vault from the same chat, and saves with
// a code among the messages they sent together.
func TestZaloOASecondBrainMySQL(t *testing.T) {
	f := newAssistantChat(t, models.Channel{ChannelType: "zalo_oa"})
	if err := f.db.AutoMigrate(&models.DriveKnowledgeSource{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Where("tenant_id = ?", f.tenant).Delete(&models.DriveKnowledgeSource{}) })
	if err := f.db.Create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}
	message := func(id, sender, text string) ZaloWebhookPayload {
		p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = sender, "16500", id, text
		return p
	}
	grant := func(p ZaloWebhookPayload, user string) *engine.SecondBrainGrant {
		return zaloOASecondBrain(t.Context(), p, f.channel, credentials, "active", user)
	}
	if got := grant(message("m1", "10001", "LƯU 4821"), f.staff); got != nil {
		t.Fatalf("without the right: %+v", got)
	}
	if err := f.db.Model(&models.UserTenant{}).Where("user_id = ?", f.staff).Update("permissions", `{"second_brain":"rw"}`).Error; err != nil {
		t.Fatal(err)
	}
	turn, ok := mergeZaloTurn(zaloTurnState{SessionID: "active", Messages: []ZaloWebhookPayload{message("m1", "10001", "đúng rồi"), message("m2", "10001", "LƯU 4821")}})
	if !ok {
		t.Fatal("could not collect the turn")
	}
	for name, got := range map[string]*engine.SecondBrainGrant{"alone": grant(message("m3", "10001", "LƯU 4821"), f.staff), "collected": grant(turn, "")} {
		if got == nil || got.UserID != f.staff || len(got.Codes) != 1 || got.Codes[0] != "4821" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	unsigned := turn
	unsigned.SignatureVerified = false
	for name, got := range map[string]*engine.SecondBrainGrant{"unsigned": grant(unsigned, ""), "a colleague": grant(message("m4", "10002", "LƯU 4821"), f.clerk), "a stranger": grant(message("m5", "10003", "LƯU 4821"), "")} {
		if got != nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Another try is left to faults that pass by themselves, and to turns that are
// not about a note that waits.
func TestNoteTurnOver(t *testing.T) {
	trains := &engine.SecondBrainGrant{UserID: "u"}
	fault, late := errors.New("connection reset"), fmt.Errorf("model: %w", context.DeadlineExceeded)
	for name, c := range map[string]struct {
		grant *engine.SecondBrainGrant
		err   error
		want  bool
	}{
		"anyone else":           {nil, late, false},
		"a short fault":         {trains, fault, false},
		"out of time":           {trains, late, true},
		"the answer to a draft": {&engine.SecondBrainGrant{UserID: "u", Answered: true}, fault, true},
	} {
		if got := noteTurnOver(t.Context(), c.err, c.grant); got != c.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}

// noteDraftRuntime also draws a report, as the agents of the app may.
type noteDraftRuntime struct {
	recordingRuntime
	report []byte
	fail   error
}

func (r *noteDraftRuntime) Run(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
	out, err := r.recordingRuntime.Run(ctx, in)
	out.SePayReportPNG = r.report
	if r.fail != nil {
		return agents.RunResult{}, r.fail
	}
	return out, err
}

func (r *noteDraftRuntime) AuthorizeSePayReport(context.Context, agents.RunInput) bool { return true }

// Without a draft a reply is not touched.
func TestZaloOAReplyWithoutNoteDraft(t *testing.T) {
	for _, reply := range []string{"", " Dạ. \n", strings.Repeat("dài ", 2000)} {
		if first, second := withZaloOANoteDraft(reply, ""); first != reply || second != "" {
			t.Errorf("%.20q becomes %.20q and %q", reply, first, second)
		}
	}
}

// Whatever the agent says or sends on the OA, the draft it made follows whole,
// and nothing else of the turn is lost to it.
func TestZaloOAShowsNoteDraftMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	f := newAssistantChat(t, models.Channel{ChannelType: "zalo_oa", AutoReplyEnabled: true})
	tables := []any{&models.DriveNoteDraft{}, &models.DriveKnowledgeSource{}, &models.AITeamMember{}, &models.AITeam{}, &models.AIAgent{}, &models.Message{}, &models.Conversation{}}
	if err := f.db.AutoMigrate(append(tables, &models.CRMGroup{}, &models.ZaloCustomer{}, &models.ERPEndpoint{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range tables {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	const key = "12345678901234567890123456789012"
	oa := strconv.FormatInt(time.Now().UnixNano(), 10)
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+oa+`","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: oa, CredentialsEncrypted: credentials, Metadata: `{"session_keyword":"chào bull"}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.UserTenant{}).Where("user_id = ?", f.staff).Update("permissions", `{"second_brain":"rw"}`).Error; err != nil {
		t.Fatal(err)
	}
	// Switching the agents on made one for the staff.
	if err := f.db.Model(&models.AIAgent{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"runtime": agents.RuntimeNative, "provider": "openai", "model": "fixture"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	runtime, preview, menu := &noteDraftRuntime{}, "", false
	session := engine.BuildSessionKey(f.channel.ID, "10001", "")
	runtime.onRun = func(ctx context.Context) {
		p, err := engine.VerifyPermissionToken(runtime.inputs[len(runtime.inputs)-1].PermissionToken, key)
		if err != nil || p.SecondBrain == nil || p.SecondBrain.UserID != f.staff || p.SecondBrain.Turn == "" {
			t.Fatalf("the agent runs with %+v, %v", p, err)
		}
		now, none := time.Now(), models.KnowledgeTagList{}
		if err := f.db.Create(&models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: f.tenant, UserID: f.staff, Status: models.NoteDraft, Code: "4821", Turn: p.SecondBrain.Turn,
			Preview: preview, TagsBefore: none, Tags: none, Done: none, Skipped: none, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
		if menu {
			engine.RecordPromptDelivery(ctx, session, "", nil)
		}
	}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, nil) })
	var replies []string
	pictures, refuse := 0, "" // Zalo refuses the message that ends so
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		answer := `{"error":0,"data":{"attachment_id":"uploaded","message_id":"sent"}}`
		switch {
		case r.URL.Host != "openapi.zalo.me":
			return nil, fmt.Errorf("no network in this test: %s", r.URL)
		case strings.Contains(r.URL.Path, "/upload/"):
			pictures++
		case strings.Contains(r.URL.Path, "/message/"):
			var body struct {
				Message struct {
					Text       string
					Attachment any
				}
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Message.Attachment == nil {
				replies = append(replies, body.Message.Text)
				if refuse != "" && strings.HasSuffix(body.Message.Text, refuse) {
					answer = `{"error":-201,"message":"refused"}`
				}
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(answer))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), session) })
	var report bytes.Buffer
	if err := png.Encode(&report, image.NewRGBA(image.Rect(0, 0, 5, 7))); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{EncryptionKey: key}
	short := "Ghi chú mới: a.md\n\nNhắn LƯU 4821"
	long := "Ghi chú mới: a.md\n" + strings.Repeat("Đổi trong 7 ngày.\n", 60) + "\nNhắn LƯU 4821"
	answer := strings.TrimSpace(strings.Repeat("Mũ size L còn 12 cái ở kho chính.\n", 40))
	for _, c := range []struct {
		name, says, preview string
		report              []byte
		menu                bool
		refuse              string
		want                []string
	}{
		{name: "together", says: "Bạn xem giúp nhé.", preview: short, want: []string{"Bạn xem giúp nhé.\n\n" + short}},
		{name: "too long for one message", says: answer, preview: long, want: []string{answer, long}},
		// A retry would say the first part again.
		{name: "the draft is refused", says: answer, preview: long, refuse: "LƯU 4821", want: []string{answer, long}},
		{name: "with a picture", says: "Báo cáo đây.", preview: short, report: report.Bytes(), want: []string{"Báo cáo đây.\n\n" + short}},
		{name: "the agent says nothing", preview: short, want: []string{short}},
		{name: "the agent keeps quiet", says: engine.ZaloQuietReply, preview: short, want: []string{short}},
		{name: "after a menu", says: "[RICH_MESSAGE_SENT]", preview: short, menu: true, want: []string{short}},
	} {
		replies, pictures = nil, 0
		runtime.text, runtime.report, preview, menu, refuse = c.says, c.report, c.preview, c.menu, c.refuse
		if err := client.Set(t.Context(), session, pkg.NewUUID(), time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		p := ZaloWebhookPayload{AppID: "app", OAID: oa, EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = "10001", oa, pkg.NewUUID(), "ghi vào second brain: đổi trong 7 ngày"
		task, err := NewZaloWebhookTask(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)(t.Context(), task); (err != nil) != (c.refuse != "") || (err != nil && !errors.Is(err, asynq.SkipRetry)) {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(replies, c.want) || (pictures > 0) != (c.report != nil) {
			t.Errorf("%s: %d pictures, sent %q", c.name, pictures, replies)
		}
	}

	// send has the staff member write text in a chat that is closed or not.
	send := func(text string, open bool) {
		t.Helper()
		replies = nil
		if client.Del(t.Context(), session); open {
			client.Set(t.Context(), session, pkg.NewUUID(), time.Minute)
		}
		p := ZaloWebhookPayload{AppID: "app", OAID: oa, EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = "10001", oa, pkg.NewUUID(), text
		task, err := NewZaloWebhookTask(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)(t.Context(), task); err != nil && (runtime.fail == nil || !errors.Is(err, asynq.SkipRetry)) {
			t.Fatal(err)
		}
	}
	runtime.text, runtime.report, preview, menu, refuse = "Bạn xem giúp nhé.", nil, short, false, ""
	// The code of a draft that waits opens a closed chat, as the draft says.
	for _, c := range []struct {
		text, status string
		answered     bool
	}{{"LƯU 4821", models.NoteDraft, true}, {"LƯU 9999", models.NoteDraft, false}, {"LƯU 4821", models.NoteSaved, false}, {"đổi trong 7 ngày", models.NoteDraft, false}} {
		if err := f.db.Model(&models.DriveNoteDraft{}).Where("tenant_id = ?", f.tenant).Update("status", c.status).Error; err != nil {
			t.Fatal(err)
		}
		if send(c.text, false); (len(replies) == 1) != c.answered {
			t.Errorf("closed chat, %q while the draft is %s: sent %q", c.text, c.status, replies)
		}
	}
	// When the agent fails the person gets the draft it made, else a word at
	// once, on the first attempt.
	runtime.fail = errors.New("no answer from the model")
	if send("ghi vào second brain: đổi trong 7 ngày", true); !slices.Equal(replies, []string{short}) {
		t.Errorf("failed after the draft: sent %q", replies)
	}
	drafts := runtime.onRun
	runtime.onRun = nil
	// A workspace without an ERP code for its staff trains the vault too: the
	// agent still gets a token for the tools, one that opens nothing of the ERP.
	if err := f.db.Where("tenant_id = ? AND setting_key = ?", f.tenant, "ai_agent_erp_token_private").Delete(&models.AppSetting{}).Error; err != nil {
		t.Fatal(err)
	}
	if send("ghi vào second brain: đổi trong 7 ngày", true); !slices.Equal(replies, []string{agents.NoteTurnFailed(&engine.SecondBrainGrant{})}) {
		t.Errorf("failed before the draft: sent %q", replies)
	}
	runtime.onRun, runtime.fail = drafts, nil
	if token := runtime.inputs[len(runtime.inputs)-1].AgentToken; token == "" || token == "fixture" {
		t.Errorf("without an ERP code the agent has the token %q", token)
	}
	// "Ok" in front of the code is about the draft, not about a sales mission.
	question := models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: f.tenant, MissionID: pkg.NewUUID(), Code: "NVAAAA", OwnerUserID: f.staff,
		Status: salesmissions.QuestionPending, AskedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := f.db.AutoMigrate(&question); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&question).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Delete(&question) })
	runs := len(runtime.inputs)
	send("Ok lưu 4821", true)
	if err := f.db.Take(&question, "id = ?", question.ID).Error; err != nil || question.Status != salesmissions.QuestionPending || len(runtime.inputs) != runs+1 {
		t.Errorf("the yes to a draft answers a sales question: %+v, %v, sent %q", question, err, replies)
	}
	if err := f.db.Delete(&question).Error; err != nil {
		t.Fatal(err)
	}
	// A draft does not go to a Zalo account that became someone else's while the
	// agent worked, not after a menu either.
	link := func(user string) {
		if err := f.db.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, "10001").Updates(map[string]any{
			"user_id": user, "updated_at": time.Now().Add(-time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	run := runtime.onRun
	runtime.onRun = func(ctx context.Context) {
		run(ctx)
		link(f.clerk)
	}
	for _, menu = range []bool{false, true} {
		if runtime.text = "Bạn xem giúp nhé."; menu {
			runtime.text = "[RICH_MESSAGE_SENT]"
		}
		link(f.staff)
		runs = len(runtime.inputs)
		if send("ghi vào second brain: đổi trong 7 ngày", true); len(replies) != 0 || len(runtime.inputs) != runs+1 {
			t.Errorf("after a menu %v, sent to someone else: %q, %d runs", menu, replies, len(runtime.inputs)-runs)
		}
	}
}
