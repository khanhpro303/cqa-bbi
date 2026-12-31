package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

const (
	groupWorkFixtureGroup = "700900"
	groupWorkFixtureChau  = "700803"
)

// groupWorkChat is an internal group that takes work updates, with Mia, the
// manager and Châu in it.
type groupWorkChat struct {
	*quotedWorkChat
	group models.CRMGroup
	tools []string // the agent was offered in the last turn
	chau  string
	when  time.Time
}

func newGroupWorkChat(t *testing.T, channelType string) *groupWorkChat {
	t.Helper()
	chat := &groupWorkChat{quotedWorkChat: newQuotedWorkChat(t, channelType), chau: uuid.NewString()}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.Create(&models.User{ID: chat.chau, Name: "Châu", Email: chat.chau + "@example.test"}).Error)
	t.Cleanup(func() { db.DB.Where("id = ?", chat.chau).Delete(&models.User{}) })
	must(db.DB.Create(&models.UserTenant{TenantID: chat.tenant, UserID: chat.chau, Role: "member"}).Error)
	must(db.DB.Create(&models.ZaloWhitelist{ID: uuid.NewString(), TenantID: chat.tenant, ChannelID: chat.channel.ID, UserID: chat.chau,
		ZaloUserID: groupWorkFixtureChau, Name: "Bbi Châu", Avatar: "https://photo.zdn.vn/fixture.jpg", Status: "active"}).Error)
	chat.group = chat.dongNghiepFixture.group(t, "Nhóm kho", groupWorkFixtureGroup, dongNghiepFixtureMia, dongNghiepFixtureManager, groupWorkFixtureChau)
	chat.takes(t, true)
	must(db.DB.Model(&models.Channel{}).Where("id = ?", chat.channel.ID).Update("metadata",
		`{"sync_scope":"all","personal_zalo_group_reply_enabled":true,"session_keyword":"bot ơi","group_bot_names":"bot"}`).Error)
	if channelType == "personal_zalo_import" {
		must(db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: chat.channel.ID, AccountExternalID: dongNghiepFixtureOA,
			ThreadType: personalZaloThreadGroup, ThreadID: groupWorkFixtureGroup, Present: true, Status: personalZaloApproved,
			FirstSeenAt: time.Now().Add(-time.Hour)}).Error)
	}

	mcp := gin.New()
	mcp.POST("/mcp/erp/:tenantId", ERPMCP)
	client := native.MCPClient{Handler: mcp}
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		chat.agents, chat.prompt = append(chat.agents, in.Agent.Key), in.SystemPrompt
		if chat.down {
			return agents.RunResult{}, fmt.Errorf("the model is down: %w", agents.ErrPermanent)
		}
		auth := native.Auth{AgentToken: in.AgentToken, PermissionToken: in.PermissionToken}
		listed, err := client.ListTools(ctx, in.Agent.TenantID, auth)
		if err != nil {
			return agents.RunResult{}, err
		}
		chat.tools = nil
		for _, tool := range listed {
			chat.tools = append(chat.tools, tool.Name)
		}
		slices.Sort(chat.tools)
		if chat.answer == nil {
			return agents.RunResult{Text: "Dạ em nghe ạ."}, nil
		}
		return agents.RunResult{Text: chat.answer(func(tool string, args map[string]any) (map[string]any, bool) {
			raw, _ := json.Marshal(args)
			result, err := client.CallTool(ctx, in.Agent.TenantID, auth, tool, raw)
			if err != nil {
				t.Errorf("%s: %v", tool, err)
				return nil, true
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(result.Text), &body); err != nil {
				t.Errorf("%s: %v in %s", tool, err, result.Text)
			}
			return body, result.IsError
		}, in.SystemPrompt)}, nil
	}))
	cfg := &config.Config{EncryptionKey: dongNghiepFixtureKey, RedisURL: "redis://" + db.RedisClient.Options().Addr}
	worker := workers.HandleZaloWebhookTaskWithGroupWork(cfg, engine.NewLangflowClient(cfg), HandleZaloOAGroupWork(cfg))
	chat.oa = func(payload workers.ZaloWebhookPayload) {
		t.Helper()
		task, err := workers.NewZaloWebhookTask(payload)
		must(err)
		must(worker(t.Context(), task))
	}
	return chat
}

// takes turns the group's switch.
func (chat *groupWorkChat) takes(t *testing.T, updates bool) {
	t.Helper()
	if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", chat.group.ID).UpdateColumn("bot_work_updates", updates).Error; err != nil {
		t.Fatal(err)
	}
}

// write sends a message of sender to the group and returns what the bot
// answers there. A call for the bot is its tag.
func (chat *groupWorkChat) write(t *testing.T, sender, messageID, quoted, text string, called bool) string {
	t.Helper()
	at := time.Now()
	if chat.channel.ChannelType == "zalo_oa" {
		var event workers.ZaloWebhookPayload
		event.AppID, event.OAID, event.EventName, event.SignatureVerified = "111", dongNghiepFixtureOA, "user_send_group_text", true
		event.Timestamp = strconv.FormatInt(at.UnixMilli(), 10)
		event.Sender.ID, event.Recipient.ID = sender, groupWorkFixtureGroup
		if called {
			text = "[@" + dongNghiepFixtureOA + "] " + text
		}
		event.Message.MsgID, event.Message.QuoteMsgID, event.Message.Text = messageID, quoted, text
		chat.written = nil
		chat.oa(event)
		return strings.Join(chat.written, "\n")
	}
	req := chat.request(sender, personalZaloRecentMessage{MessageID: messageID, SentAt: at, Text: text})
	req.BotMentioned = called
	if quoted != "" {
		req.ZaloReply = &engine.ZaloReply{MessageID: quoted}
	}
	return chat.post(t, req)
}

func (chat *groupWorkChat) request(sender string, last personalZaloRecentMessage) personalZaloChatbotRequest {
	return personalZaloChatbotRequest{SchemaVersion: "personal-zalo-chatbot-v2", RequestID: "fixture", TenantID: chat.tenant, ChannelID: chat.channel.ID,
		AccountExternalID: dongNghiepFixtureOA, ThreadType: personalZaloThreadGroup, ThreadID: groupWorkFixtureGroup, SenderID: sender,
		SenderName: "Người trong nhóm", MessageID: last.MessageID, SentAt: last.SentAt, Text: last.Text, ZaloReply: last.ZaloReply}
}

func (chat *groupWorkChat) post(t *testing.T, req personalZaloChatbotRequest) string {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	chat.router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/chatbot", bytes.NewReader(body)))
	if res.Code != http.StatusOK && res.Code != http.StatusNoContent {
		t.Fatalf("%q: %d %s", req.Text, res.Code, res.Body)
	}
	var answer struct {
		Reply         string
		DeliveryToken string `json:"delivery_token"`
	}
	_ = json.Unmarshal(res.Body.Bytes(), &answer)
	if answer.Reply != "" && answer.DeliveryToken == "" {
		t.Fatalf("the reply %q has no delivery token", answer.Reply)
	}
	return answer.Reply
}

// line archives a message of the group, as the channel does with what is said
// there.
func (chat *groupWorkChat) line(t *testing.T, id, senderType, sender, text string) {
	t.Helper()
	conversation := models.Conversation{TenantID: chat.tenant, ChannelID: chat.channel.ID, ExternalConversationID: groupWorkFixtureGroup}
	if chat.channel.ChannelType == "personal_zalo_import" {
		conversation.ExternalConversationID = composeImportConversationID(personalZaloThreadGroup, groupWorkFixtureGroup)
	}
	if err := db.DB.Where(&conversation).Attrs(models.Conversation{ID: uuid.NewString(), Metadata: "{}"}).FirstOrCreate(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Message{ID: uuid.NewString(), TenantID: chat.tenant, ConversationID: conversation.ID, ExternalMessageID: id,
		SenderType: senderType, SenderName: sender, Content: text, ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: time.Now().Add(-time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
}

// give has the manager assign Mia a work sent to the group as messageID.
func (chat *groupWorkChat) give(t *testing.T, title, messageID string) models.CustomerCase {
	t.Helper()
	batch, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: chat.tenant, CreatorUserID: chat.manager,
		IdempotencyKey: title, Title: title, AssigneeUserIDs: []string{chat.mia}, At: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	work := batch.Work[0].CustomerCase
	if err := db.DB.Model(&models.ManagedInternalWork{}).Where("case_id = ?", work.ID).Updates(map[string]any{
		"delivery_group_id": chat.group.ID, "delivery_group_zalo_id": groupWorkFixtureGroup, "delivery_group_oa_id": chat.channel.ID}).Error; err != nil {
		t.Fatal(err)
	}
	chat.told(t, work, messageID)
	return work
}

func (chat *groupWorkChat) told(t *testing.T, work models.CustomerCase, messageID string) {
	t.Helper()
	if err := casework.SaveGroupAlertMessage(t.Context(), work, chat.channel.ID, groupWorkFixtureGroup, messageID); err != nil {
		t.Fatal(err)
	}
}

var groupWorkRefs = regexp.MustCompile(`(?m)^- ref: (T\d{12}) \| `)

// reports has the agent set status on every work it is told about. refused are
// the answers of the tool that turned it down.
func (chat *groupWorkChat) reports(status string) (refused *[]map[string]any) {
	refused = &[]map[string]any{}
	chat.answer = func(call func(string, map[string]any) (map[string]any, bool), prompt string) string {
		_, works, _ := strings.Cut(prompt, "<viec_trong_nhom>")
		var refs []string
		for _, match := range groupWorkRefs.FindAllStringSubmatch(works, -1) {
			if body, failed := call(agents.ToolInternalWorkProgress, map[string]any{"ref": match[1], "status": status}); failed {
				*refused = append(*refused, body)
				return fmt.Sprint(body["message"])
			}
			refs = append(refs, match[1])
		}
		return "Đã cập nhật " + strings.Join(refs, ", ")
	}
	return refused
}

func eachZaloGroupChannel(t *testing.T, test func(t *testing.T, chat *groupWorkChat)) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) { test(t, newGroupWorkChat(t, channelType)) })
	}
}

// The person in charge replies to what the bot sent the group about a work:
// that work changes, once per message, with nothing but the two work tools.
func TestGroupWorkReplyUpdatesItsWorkMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		first, second := chat.give(t, "Báo khách 3 CTKM", "801"), chat.give(t, "Kiểm kho nón LS2", "802")
		chat.reports("resolved")

		if reply := chat.write(t, dongNghiepFixtureMia, "901", "", "xong rồi cả nhà ơi", false); reply != "" || len(chat.agents) != 0 {
			t.Fatalf("talk among colleagues reached the agent: %q %v", reply, chat.agents)
		}
		reply := chat.write(t, dongNghiepFixtureMia, "902", "802", "xong rồi", false)

		if reply != "Đã cập nhật "+second.DisplayRef() || !slices.Equal(chat.agents, []string{chat.agent.Key}) || chat.asked != 0 {
			t.Fatalf("reply=%q agents=%v models asked=%d", reply, chat.agents, chat.asked)
		}
		if chat.status(t, first) != "open" || chat.status(t, second) != "resolved" {
			t.Fatalf("first=%s second=%s", chat.status(t, first), chat.status(t, second))
		}
		if !slices.Equal(chat.tools, []string{agents.ToolInternalWorkFind, agents.ToolInternalWorkProgress}) {
			t.Fatalf("tools=%v", chat.tools)
		}
		if strings.Contains(chat.prompt, first.DisplayRef()) || !strings.Contains(chat.prompt, "việc: Kiểm kho nón LS2 | trạng thái: Cần làm") ||
			!strings.Contains(chat.prompt, `tin trả lời: "xong rồi"`) || !strings.Contains(chat.prompt, "Người đang nhắn: Bbi Mia Mỹ Anh") {
			t.Fatalf("prompt:\n%s", chat.prompt)
		}
		written := len(caseEvents(t, second.ID))
		chat.write(t, dongNghiepFixtureMia, "902", "802", "xong rồi", false)
		if events := caseEvents(t, second.ID); len(events) != written || chat.status(t, second) != "resolved" {
			t.Fatalf("the same message was written twice: %+v", events)
		}

		// The assigner may report too, and anyone in charge by naming the work.
		chat.reports("in_progress")
		if reply := chat.write(t, dongNghiepFixtureManager, "903", "801", "Mia đang làm nhé", false); reply != "Đã cập nhật "+first.DisplayRef() || chat.status(t, first) != "in_progress" {
			t.Fatalf("reply=%q first=%s", reply, chat.status(t, first))
		}
		chat.reports("resolved")
		if reply := chat.write(t, dongNghiepFixtureMia, "904", "", strings.ToLower(first.DisplayRef())+" xong rồi nha", true); reply != "Đã cập nhật "+first.DisplayRef() || chat.status(t, first) != "resolved" {
			t.Fatalf("reply=%q first=%s", reply, chat.status(t, first))
		}
	})
}

// A colleague cannot report for the person in charge, and hears who that is.
func TestGroupWorkRefusesOthersMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "811")
		refused := chat.reports("resolved")

		reply := chat.write(t, groupWorkFixtureChau, "911", "811", "xong rồi nha", false)

		if len(*refused) != 1 || (*refused)[0]["error"] != "not_in_charge" || (*refused)[0]["assignee"] != "Bbi Mia Mỹ Anh" || !strings.Contains(reply, "do Bbi Mia Mỹ Anh phụ trách") ||
			chat.status(t, work) != "open" || len(caseEvents(t, work.ID)) != 0 {
			t.Fatalf("reply=%q refused=%v status=%s", reply, *refused, chat.status(t, work))
		}
		if !strings.HasSuffix(reply, "việc #"+work.DisplayRef()+" đang ở Cần làm.") {
			t.Fatalf("a colleague is not told how the card stands, or is asked to report on it: %q", reply)
		}

		// Nor is a work cancelled or opened again in the group, whoever asks.
		for _, status := range []string{"cancelled", "open"} {
			refused = chat.reports(status)
			chat.write(t, dongNghiepFixtureManager, "912-"+status, "811", "đổi trạng thái giúp", false)
			if len(*refused) != 1 || (*refused)[0]["error"] != "not_in_group" || chat.status(t, work) != "open" {
				t.Fatalf("%s: refused=%v status=%s", status, *refused, chat.status(t, work))
			}
		}
		chat.reports("resolved")
		chat.write(t, dongNghiepFixtureMia, "913", "811", "xong", false)
		refused = chat.reports("in_progress")
		chat.write(t, dongNghiepFixtureManager, "914", "811", "làm lại nhé", false)
		if len(*refused) != 1 || (*refused)[0]["error"] != "not_in_group" || chat.status(t, work) != "resolved" {
			t.Fatalf("refused=%v status=%s", *refused, chat.status(t, work))
		}
	})
}

// Everyone in the group reads the answer, so only the group's own work is in
// reach there, without its notes.
func TestGroupWorkSeesOnlyItsGroupMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		shared, private := chat.give(t, "Kiểm kho nón LS2", "821"), chat.assign(t, "Gọi đại lý Minh Phát", "822")
		recorded := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
		announced := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Giao 3 thùng cho kho")
		chat.told(t, announced, "823")
		if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", shared.ID).UpdateColumn("detail", "Lý do chỉ quản lý biết").Error; err != nil {
			t.Fatal(err)
		}

		if reply := chat.write(t, dongNghiepFixtureMia, "921", "", "bot ơi "+private.DisplayRef()+" xong rồi", true); !strings.Contains(reply, "không thấy việc #"+private.DisplayRef()+" trong nhóm này") || len(chat.agents) != 0 {
			t.Fatalf("reply=%q agents=%v", reply, chat.agents)
		}
		var found, inside map[string]any
		var refused []string
		chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
			found, _ = call(agents.ToolInternalWorkFind, map[string]any{"scope": "all", "mine": "assigned_to_me", "source": "assigned"})
			inside, _ = call(agents.ToolInternalWorkFind, map[string]any{"scope": "all", "query": "chỉ quản lý biết"})
			for _, work := range []models.CustomerCase{private, recorded} {
				body, _ := call(agents.ToolInternalWorkProgress, map[string]any{"ref": work.DisplayRef(), "status": "resolved"})
				refused = append(refused, fmt.Sprint(body["error"]))
			}
			for _, tool := range []string{agents.ToolInternalWorkCommit, agents.ToolInternalWorkPlan, agents.ToolInternalWorkReminder, "search_knowledge"} {
				body, failed := call(tool, map[string]any{})
				if !failed {
					t.Errorf("%s ran in the group: %v", tool, body)
				}
			}
			return "Nhóm có 2 việc."
		}
		chat.write(t, dongNghiepFixtureMia, "922", "821", "nhóm mình còn việc gì", false)

		var refs []string
		if inside["count"] != float64(0) {
			t.Errorf("a word that is only in the instructions finds %v", inside)
		}
		items, _ := found["items"].([]any)
		for _, item := range items {
			fields := item.(map[string]any)
			refs = append(refs, fields["ref"].(string))
			for _, hidden := range []string{"detail", "last_note", "notes", "instructions", "assigner", "delivery"} {
				if _, ok := fields[hidden]; ok {
					t.Errorf("the group reads %s of %v", hidden, fields)
				}
			}
		}
		slices.Sort(refs)
		want := []string{shared.DisplayRef(), announced.DisplayRef()}
		slices.Sort(want)
		if !slices.Equal(refs, want) || !slices.Equal(refused, []string{"not_found", "not_found"}) {
			t.Fatalf("found %v, want %v; refused=%v", refs, want, refused)
		}
	})
}

// A group whose switch is off, and any group with a customer in it, keeps doing
// what it did.
func TestGroupWorkStaysOffMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "831")
		chat.reports("resolved")
		quiet := func(name string) {
			t.Helper()
			for i, called := range []bool{false, true} {
				reply := chat.write(t, dongNghiepFixtureMia, fmt.Sprintf("93-%s-%d", name, i), "831", work.DisplayRef()+" xong rồi", called)
				if slices.Contains(chat.agents, chat.agent.Key) || strings.Contains(reply, work.DisplayRef()) || chat.status(t, work) != "open" || len(caseEvents(t, work.ID)) != 0 {
					t.Fatalf("%s: reply=%q agents=%v status=%s", name, reply, chat.agents, chat.status(t, work))
				}
			}
		}
		chat.takes(t, false)
		quiet("off")

		chat.takes(t, true)
		if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", chat.group.ID).
			UpdateColumns(map[string]any{"bot_internal": false, "customer_code": "KH001"}).Error; err != nil {
			t.Fatal(err)
		}
		quiet("customer")

		// The same group, linked to a customer through another account of the
		// company, which knows it by another number.
		if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", chat.group.ID).
			UpdateColumns(map[string]any{"bot_internal": true, "customer_code": "", "zalo_global_id": "g-" + chat.group.ID}).Error; err != nil {
			t.Fatal(err)
		}
		elsewhere := chat.channel
		elsewhere.ID, elsewhere.ExternalID = uuid.NewString(), "700555"
		if err := db.DB.Create(&elsewhere).Error; err != nil {
			t.Fatal(err)
		}
		theirs := models.CRMGroup{ID: uuid.NewString(), TenantID: chat.tenant, ChannelID: elsewhere.ID, Name: "Nhóm khách",
			ZaloGroupID: "700999", ZaloGlobalID: "g-" + chat.group.ID, CustomerCode: "KH001"}
		if err := db.DB.Create(&theirs).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Unscoped().Delete(&theirs) })
		quiet("customer elsewhere")

		if err := db.DB.Model(&theirs).UpdateColumn("customer_code", "").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Model(&theirs).UpdateColumn("bot_internal", true).Error; err != nil {
			t.Fatal(err)
		}
		if reply := chat.write(t, dongNghiepFixtureMia, "939", "831", "xong rồi", false); chat.status(t, work) != "resolved" {
			t.Fatalf("internal through both accounts: reply=%q status=%s", reply, chat.status(t, work))
		}
	})
}

// The group, its switch and the sender are checked again when a tool writes.
func TestGroupWorkChecksAgainWhenItWritesMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "841")
		for i, change := range []struct {
			name     string
			do, undo func() error
		}{
			{"switch", func() error { chat.takes(t, false); return nil }, func() error { chat.takes(t, true); return nil }},
			{"customer", func() error {
				return db.DB.Model(&models.CRMGroup{}).Where("id = ?", chat.group.ID).UpdateColumn("customer_code", "KH001").Error
			}, func() error {
				return db.DB.Model(&models.CRMGroup{}).Where("id = ?", chat.group.ID).UpdateColumn("customer_code", "").Error
			}},
			{"staff", func() error {
				return db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", chat.tenant, dongNghiepFixtureMia).Update("status", "revoked").Error
			}, func() error {
				return db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", chat.tenant, dongNghiepFixtureMia).Update("status", "active").Error
			}},
			{"agent", func() error {
				return db.DB.Model(&models.AIAgent{}).Where("id = ?", chat.agent.ID).Update("is_active", false).Error
			}, func() error {
				return db.DB.Model(&models.AIAgent{}).Where("id = ?", chat.agent.ID).Update("is_active", true).Error
			}},
		} {
			turned := false
			chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
				if err := change.do(); err != nil {
					t.Fatal(err)
				}
				if body, failed := call(agents.ToolInternalWorkProgress, map[string]any{"ref": work.DisplayRef(), "status": "resolved"}); !failed {
					t.Errorf("%s: written after the change: %v", change.name, body)
				}
				turned = true
				return "Chưa ghi được."
			}
			chat.write(t, dongNghiepFixtureMia, fmt.Sprintf("94%d", i), "841", "xong rồi", false)
			if err := change.undo(); err != nil {
				t.Fatal(err)
			}
			if !turned || chat.status(t, work) != "open" {
				t.Fatalf("%s: turned=%v status=%s", change.name, turned, chat.status(t, work))
			}
		}
	})
}

// Staff whose Zalo has no CQA account are told so, and nothing is written.
func TestGroupWorkNeedsAnAccountMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "851")
		if err := db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", chat.tenant, dongNghiepFixtureMia).Update("user_id", "").Error; err != nil {
			t.Fatal(err)
		}
		if reply := chat.write(t, dongNghiepFixtureMia, "951", "851", "xong rồi", false); reply != groupWorkNoAccountReply || len(chat.agents) != 0 || chat.status(t, work) != "open" {
			t.Fatalf("reply=%q agents=%v status=%s", reply, chat.agents, chat.status(t, work))
		}
	})
}

// Where no Đồng nghiệp agent can answer, the reply of the person in charge is
// noted, and other people's remarks are left alone unless they call the bot.
func TestGroupWorkWithoutDongNghiepMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "861")
		if err := db.DB.Model(&models.AIAgent{}).Where("id = ?", chat.agent.ID).Update("tools", `["find_customer"]`).Error; err != nil {
			t.Fatal(err)
		}
		if reply := chat.write(t, groupWorkFixtureChau, "961", "861", "cố lên nha", false); reply != "" {
			t.Fatalf("reply=%q", reply)
		}
		reply := chat.write(t, dongNghiepFixtureMia, "962", "861", "chiều mai em xong", false)
		if events := caseEvents(t, work.ID); !strings.Contains(reply, "Đã ghi chú vào việc #"+work.DisplayRef()) || len(chat.agents) != 0 ||
			chat.status(t, work) != "open" || len(events) != 1 || events[0].Text != "chiều mai em xong" {
			t.Fatalf("reply=%q agents=%v events=%+v", reply, chat.agents, events)
		}
	})
}

// An agent that says a work is done without having written it: the group reads
// how the card stands, of the works that did not change and of no other.
func TestGroupWorkDoneThatTheAgentDidNotWriteMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		first, second := chat.give(t, "Báo khách 3 CTKM", "801"), chat.give(t, "Kiểm kho nón LS2", "802")
		claim := "Dạ, việc " + first.DisplayRef() + " đã đóng."
		chat.answer = func(func(string, map[string]any) (map[string]any, bool), string) string { return claim }

		reply := chat.write(t, dongNghiepFixtureMia, "901", "801", "Đã xong", false)

		if reply != claim+"\n\nTrạng thái trên thẻ lúc này: việc #"+first.DisplayRef()+" đang ở Cần làm.\nViệc đã xong thì bạn trả lời (trích dẫn) lại tin báo việc, hoặc đổi trạng thái ở trang Việc nội bộ nhé." ||
			chat.status(t, first) != "open" {
			t.Fatalf("status=%s reply=%q", chat.status(t, first), reply)
		}
		if !strings.Contains(chat.prompt, "trạng thái: Cần làm (thẻ đang mở)") || !strings.Contains(chat.prompt, `tin trả lời: "Đã xong"`) {
			t.Fatalf("prompt:\n%s", chat.prompt)
		}

		// Of two works, the one that the agent forgot.
		chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
			if body, refused := call(agents.ToolInternalWorkProgress, map[string]any{"ref": first.DisplayRef(), "status": "resolved"}); refused {
				t.Errorf("progress = %v", body)
			}
			return "Cả hai việc đã xong."
		}
		reply = chat.write(t, dongNghiepFixtureMia, "902", "", first.DisplayRef()+" với "+second.DisplayRef()+" xong rồi nha", true)
		if !strings.Contains(reply, "việc #"+second.DisplayRef()+" đang ở Cần làm") || strings.Contains(reply, "#"+first.DisplayRef()) || chat.status(t, first) != "resolved" {
			t.Fatalf("first=%s reply=%q", chat.status(t, first), reply)
		}
	})
}

// The bot says so when the agent fails, and stays quiet when the agent finds
// nothing to answer.
func TestGroupWorkAgentFailsOrStaysQuietMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "871")
		chat.answer = func(func(string, map[string]any) (map[string]any, bool), string) string { return engine.ZaloQuietReply }
		if reply := chat.write(t, dongNghiepFixtureMia, "971", "871", "ok chị", false); reply != "" || len(chat.agents) != 1 {
			t.Fatalf("reply=%q agents=%v", reply, chat.agents)
		}
		chat.down = true
		if reply := chat.write(t, dongNghiepFixtureMia, "972", "871", "xong rồi", false); !strings.Contains(reply, "xem lại việc #"+work.DisplayRef()) || chat.status(t, work) != "open" {
			t.Fatalf("reply=%q status=%s", reply, chat.status(t, work))
		}
	})
}

// What the bot said earlier in the group names its work too, although nothing
// links that message.
func TestGroupWorkReplyToWhatTheBotSaidMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := chat.give(t, "Kiểm kho nón LS2", "881")
		chat.line(t, "bot-1", "agent", chatmemory.BotSenderName, "Đã ghi việc "+work.DisplayRef()+": đang làm.")
		chat.line(t, "chau-1", "customer", "Bbi Châu", "Mia ơi "+work.DisplayRef()+" tới đâu rồi")
		chat.reports("resolved")

		if reply := chat.write(t, dongNghiepFixtureMia, "981", "chau-1", "xong rồi chị", false); reply != "" || len(chat.agents) != 0 {
			t.Fatalf("an answer to a colleague reached the agent: %q", reply)
		}
		if reply := chat.write(t, dongNghiepFixtureMia, "982", "bot-1", "xong rồi", false); reply != "Đã cập nhật "+work.DisplayRef() || chat.status(t, work) != "resolved" {
			t.Fatalf("reply=%q status=%s", reply, chat.status(t, work))
		}
	})
}

// A message updates only the works it is about: under a list of the bot's, the
// one the sender names. Files sent under a list are on none of its works.
func TestGroupWorkUpdatesOnlyWhatTheMessageIsAboutMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		first, second, other := chat.give(t, "Báo khách 3 CTKM", "801"), chat.give(t, "Kiểm kho nón LS2", "802"), chat.give(t, "Dán tem kệ A", "803")
		chat.line(t, "bot-2", "agent", chatmemory.BotSenderName, "Nhóm còn "+first.DisplayRef()+" và "+second.DisplayRef()+".")
		chat.reports("resolved")
		if reply := chat.write(t, dongNghiepFixtureMia, "983", "bot-2", first.DisplayRef()+" xong rồi", false); reply != "Đã cập nhật "+first.DisplayRef() || chat.status(t, second) != "open" {
			t.Fatalf("reply=%q second=%s", reply, chat.status(t, second))
		}

		var refused map[string]any
		chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
			refused, _ = call(agents.ToolInternalWorkProgress, map[string]any{"ref": other.DisplayRef(), "status": "resolved"})
			return "Bạn nói việc nào ạ?"
		}
		if chat.channel.ChannelType == "zalo_oa" {
			chat.write(t, dongNghiepFixtureMia, "984", "bot-2", "xong rồi", false)
		} else {
			photo := quotedWorkMessage("984", "bot-2", "xong rồi")
			req := chat.request(dongNghiepFixtureMia, photo)
			req.SourceAttachments = []models.WorkAttachmentSource{{MessageID: "984", Type: "image", URL: "https://photo.zdn.vn/kho.jpg"}}
			chat.post(t, req)
			if strings.Count(chat.prompt, "tệp gửi kèm chưa được lưu vào việc |")+strings.Count(chat.prompt, "tệp gửi kèm chưa được lưu vào việc\n") != 2 ||
				chat.count(t, &models.InternalWorkAttachment{}, "case_id IN ?", []string{first.ID, second.ID}) != 0 {
				t.Fatalf("whose photo it is was guessed:\n%s", chat.prompt)
			}
		}
		if refused["error"] != "not_in_message" || chat.status(t, other) != "open" || !strings.Contains(chat.prompt, first.DisplayRef()) || !strings.Contains(chat.prompt, second.DisplayRef()) {
			t.Fatalf("refused=%v other=%s prompt:\n%s", refused, chat.status(t, other), chat.prompt)
		}
	})
}

// Work a bot recorded is noted with the message, and its status follows.
func TestGroupWorkOnRecordedWorkMySQL(t *testing.T) {
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		work := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
		chat.told(t, work, "891")
		chat.reports("resolved")
		if reply := chat.write(t, dongNghiepFixtureMia, "991", "891", "soạn xong rồi nha", false); reply != "Đã cập nhật "+work.DisplayRef() {
			t.Fatalf("reply=%q", reply)
		}
		events := caseEvents(t, work.ID)
		if chat.status(t, work) != "resolved" || !slices.ContainsFunc(events, func(e models.CustomerCaseEvent) bool { return e.Text == "soạn xong rồi nha" }) {
			t.Fatalf("status=%s events=%+v", chat.status(t, work), events)
		}
	})
}

// Several messages of one person can come as one turn, each about its own work
// and with its own files.
func TestGroupWorkInACollectedTurnMySQL(t *testing.T) {
	chat := newGroupWorkChat(t, "personal_zalo_import")
	first, second := chat.give(t, "Báo khách 3 CTKM", "801"), chat.give(t, "Kiểm kho nón LS2", "802")
	chat.reports("resolved")
	message := func(id, quoted, text string) personalZaloRecentMessage {
		m := quotedWorkMessage(id, quoted, text)
		m.SenderID = dongNghiepFixtureMia
		return m
	}
	spoken, photo := message("901", "801", "cái này xong rồi"), message("902", "802", "")
	photo.SourceAttachments = []models.WorkAttachmentSource{{MessageID: "902", Type: "image", URL: "https://photo.zdn.vn/kho.jpg"}}
	last := message("903", "", "xong hết rồi nha chị")
	req := chat.request(dongNghiepFixtureMia, last)
	req.SupportsTurnCollection, req.TurnCollectionMode = true, "chatbot"
	req.TurnMessages = []personalZaloRecentMessage{spoken, photo, last}

	reply := chat.post(t, req)

	if reply != "Đã cập nhật "+first.DisplayRef()+", "+second.DisplayRef() || chat.status(t, first) != "resolved" || chat.status(t, second) != "resolved" {
		t.Fatalf("reply=%q first=%s second=%s", reply, chat.status(t, first), chat.status(t, second))
	}
	if chat.count(t, &models.InternalWorkAttachment{}, "case_id = ?", first.ID) != 0 || chat.count(t, &models.InternalWorkAttachment{}, "case_id = ?", second.ID) != 1 ||
		!strings.Contains(chat.prompt, "đã lưu 1 tệp gửi kèm vào việc") {
		t.Fatalf("the photo is not on the work it was sent for:\n%s", chat.prompt)
	}
}

// What else the sender asked the bot in a collected turn is not dropped without
// a word where no agent reads it.
func TestGroupWorkSaysWhatItLeftOutMySQL(t *testing.T) {
	chat := newGroupWorkChat(t, "personal_zalo_import")
	work := chat.give(t, "Kiểm kho nón LS2", "801")
	if err := db.DB.Model(&models.AIAgent{}).Where("id = ?", chat.agent.ID).Update("tools", `["find_customer"]`).Error; err != nil {
		t.Fatal(err)
	}
	turn := func(id string, called bool) string {
		t.Helper()
		asked, last := quotedWorkMessage(id+"1", "", "chính sách đổi trả thế nào"), quotedWorkMessage(id+"2", "801", "chiều em xong")
		asked.SenderID, last.SenderID = dongNghiepFixtureMia, dongNghiepFixtureMia
		req := chat.request(dongNghiepFixtureMia, last)
		req.SupportsTurnCollection, req.TurnCollectionMode, req.BotMentioned = true, "chatbot", called
		req.TurnMessages = []personalZaloRecentMessage{asked, last}
		return chat.post(t, req)
	}
	for _, called := range []bool{true, false} {
		reply := turn(map[bool]string{true: "91", false: "92"}[called], called)
		if !strings.Contains(reply, "Đã ghi chú vào việc #"+work.DisplayRef()) || strings.Contains(reply, groupWorkRestReply) != called {
			t.Errorf("called=%v: reply=%q", called, reply)
		}
	}
}
