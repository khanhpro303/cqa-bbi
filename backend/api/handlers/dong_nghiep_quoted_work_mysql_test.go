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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
)

// quotedWorkChat is a Zalo bot whose private chats need an opening keyword and
// whose team answers with another agent than Đồng nghiệp unless told otherwise.
type quotedWorkChat struct {
	dongNghiepFixture
	router *gin.Engine                      // personal Zalo
	oa     func(workers.ZaloWebhookPayload) // Zalo OA
	team   string
	down   bool   // the agent fails for good
	routed string // whom the coordinator picks

	// answer is what the agent does in a turn, given its prompt.
	answer  func(call func(tool string, args map[string]any) (map[string]any, bool), prompt string) string
	agents  []string // who answered each turn
	prompt  string   // of the last turn
	asked   int      // calls of the classifier or the coordinator
	written []string // what the OA said
}

var quotedWorkRef = regexp.MustCompile(`(?s)<viec_dang_tra_loi>\n(.*)\n</viec_dang_tra_loi>`)

func newQuotedWorkChat(t *testing.T, channelType string) *quotedWorkChat {
	t.Helper()
	redisAddr := useTestRedis(t)
	f := newDongNghiepFixture(t, channelType)
	setDongNghiepFixtureEnv(t)
	chat := &quotedWorkChat{dongNghiepFixture: f, routed: "tra-cuu"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.InternalWorkAlertMessage{}, &models.InternalWorkMessageLink{}, &models.Message{}, &models.Conversation{}, &models.ActivityLog{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(model)
		}
	})
	// The team starts from an agent without the work tools.
	other, err := agents.SaveAgent(t.Context(), f.tenant, f.manager, agents.Agent{Key: "tra-cuu", Name: "Tra cứu", Audience: agents.AudienceStaff,
		IsActive: true, SystemPrompt: "Bạn tra cứu.", Tools: []string{"find_customer"}})
	must(err)
	must(db.DB.Model(&models.AIAgent{}).Where("tenant_id = ?", f.tenant).
		Updates(map[string]any{"runtime": agents.RuntimeNative, "provider": "openai", "model": "gpt-5-mini"}).Error)
	team, err := agents.SaveTeam(t.Context(), f.tenant, f.manager, agents.TeamInput{Name: "Nội bộ", DefaultAgentID: other.ID,
		Members: []agents.MemberInput{{AgentID: other.ID, Enabled: true}, {AgentID: f.agent.ID, Enabled: true}}})
	must(err)
	chat.team = team.ID
	must(db.DB.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Updates(map[string]any{"ai_team_id": team.ID,
		"metadata": `{"sync_scope":"direct","session_keyword":"bot ơi"}`}).Error)
	for key, value := range map[string]string{ai.ProviderAPIKeySettingKey("openrouter"): "key", ai.ProviderBaseURLSettingKey("openrouter"): "https://model.test/v1",
		engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier: `{"provider":"openrouter","model":"openai/classifier"}`,
		engine.AITaskModelSettingPrefix + engine.PromptAgentRouter:      `{"provider":"openrouter","model":"openai/classifier"}`} {
		must(db.DB.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error)
	}

	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = chatbotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"error":0,"data":{"message_id":"` + uuid.NewString() + `"}}`
		switch r.URL.Host {
		case "model.test":
			// Whatever is asked: small talk, and by default the wrong agent.
			chat.asked++
			body = `{"model":"openai/classifier","choices":[{"message":{"content":"{\"label\":\"CASUAL\",\"agent\":\"` + chat.routed + `\"}"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`
		case "openapi.zalo.me":
			if strings.HasSuffix(r.URL.Path, "/message/cs") || strings.HasSuffix(r.URL.Path, "/group/message") {
				var sent struct{ Message struct{ Text string } }
				_ = json.NewDecoder(r.Body).Decode(&sent)
				chat.written = append(chat.written, sent.Message.Text)
			}
		default:
			return nil, errors.New("no network in this test: " + r.URL.Host)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	previous, _ := agents.RuntimeFor(agents.RuntimeNative)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, previous) })
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		grant, err := engine.VerifyPermissionToken(in.PermissionToken, dongNghiepFixtureKey)
		if err != nil {
			return agents.RunResult{}, err
		}
		chat.agents, chat.prompt = append(chat.agents, in.Agent.Key), in.SystemPrompt
		if chat.down {
			return agents.RunResult{}, fmt.Errorf("the model is down: %w", agents.ErrPermanent)
		}
		text := "Dạ em nghe ạ."
		if chat.answer != nil {
			text = chat.answer(func(tool string, args map[string]any) (map[string]any, bool) {
				return callDongNghiepTool(t, ctx, f.tenant, grant, tool, args)
			}, in.SystemPrompt)
		}
		return agents.RunResult{Text: text}, nil
	}))

	cfg := &config.Config{EncryptionKey: dongNghiepFixtureKey, RedisURL: "redis://" + redisAddr, ChatbotSessionWelcomeMessage: "Bot xin chào"}
	worker := workers.HandleZaloWebhookTaskWithDongNghiep(cfg, engine.NewLangflowClient(cfg), HandleZaloOADongNghiep)
	chat.oa = func(payload workers.ZaloWebhookPayload) {
		t.Helper()
		task, err := workers.NewZaloWebhookTask(payload)
		must(err)
		if err := worker(t.Context(), task); err != nil && !chat.down {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	chat.router = gin.New()
	chat.router.POST("/chatbot", func(c *gin.Context) { c.Set("internal_request_id", "fixture"); c.Next() }, NewPersonalZaloChatbotHandler(cfg))
	return chat
}

// say sends a message of Mia that quotes a message of the bot (or none) and
// returns what the bot answers.
func (chat *quotedWorkChat) say(t *testing.T, messageID, quoted, text string) string {
	t.Helper()
	now := time.Now()
	if chat.channel.ChannelType == "zalo_oa" {
		var event workers.ZaloWebhookPayload
		event.AppID, event.OAID, event.EventName, event.SignatureVerified = "111", dongNghiepFixtureOA, "user_send_text", true
		event.Timestamp = strconv.FormatInt(now.UnixMilli(), 10)
		event.Sender.ID, event.Recipient.ID = dongNghiepFixtureMia, dongNghiepFixtureOA
		event.Message.MsgID, event.Message.QuoteMsgID, event.Message.Text = messageID, quoted, text
		chat.written = nil
		chat.oa(event)
		return strings.Join(chat.written, "\n")
	}
	return chat.sayAll(t, quotedWorkMessage(messageID, quoted, text))
}

func quotedWorkMessage(id, quoted, text string) personalZaloRecentMessage {
	message := personalZaloRecentMessage{MessageID: id, SenderID: dongNghiepFixtureMia, SentAt: time.Now(), Text: text}
	if quoted != "" {
		message.ZaloReply = &engine.ZaloReply{MessageID: quoted}
	}
	return message
}

// sayAll sends a collected turn of a personal Zalo chat.
func (chat *quotedWorkChat) sayAll(t *testing.T, messages ...personalZaloRecentMessage) string {
	t.Helper()
	last := messages[len(messages)-1]
	req := personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, RequestID: "fixture", TenantID: chat.tenant, ChannelID: chat.channel.ID,
		AccountExternalID: dongNghiepFixtureOA, ThreadType: personalZaloThreadUser, ThreadID: dongNghiepFixtureMia, SenderID: dongNghiepFixtureMia,
		SenderName: "Mia", MessageID: last.MessageID, SentAt: last.SentAt, Text: last.Text, ZaloReply: last.ZaloReply,
		SupportsInternbot: true, SupportsTurnCollection: true, TurnCollectionMode: "chatbot", TurnMessages: messages}
	if len(messages) == 1 && last.ZaloReply != nil {
		req.TurnMessages = nil // as it arrives: the answer does not wait for more messages
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	chat.router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/chatbot", bytes.NewReader(body)))
	if res.Code != http.StatusOK && res.Code != http.StatusNoContent {
		t.Fatalf("%q: %d %s", last.Text, res.Code, res.Body)
	}
	var answer struct{ Reply string }
	_ = json.Unmarshal(res.Body.Bytes(), &answer)
	return answer.Reply
}

// assign gives Mia a work whose reminder is the bot's message reminderID.
func (chat *quotedWorkChat) assign(t *testing.T, title, reminderID string) models.CustomerCase {
	t.Helper()
	batch, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: chat.tenant, CreatorUserID: chat.manager,
		IdempotencyKey: title, Title: title, AssigneeUserIDs: []string{chat.mia}, At: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	work := batch.Work[0].CustomerCase
	chat.link(t, work, reminderID)
	return work
}

func (chat *quotedWorkChat) link(t *testing.T, work models.CustomerCase, messageID string) {
	t.Helper()
	if err := casework.SaveAlertMessage(t.Context(), work, chat.channel.ID, dongNghiepFixtureMia, messageID); err != nil {
		t.Fatal(err)
	}
}

func (chat *quotedWorkChat) status(t *testing.T, work models.CustomerCase) string {
	t.Helper()
	if err := db.DB.Take(&work, "id = ?", work.ID).Error; err != nil {
		t.Fatal(err)
	}
	return work.Status
}

// report moves the works named in the prompt to status, as the agent is told.
func (chat *quotedWorkChat) report(t *testing.T, status string) {
	chat.answer = func(call func(string, map[string]any) (map[string]any, bool), prompt string) string {
		block := quotedWorkRef.FindStringSubmatch(prompt)
		if block == nil {
			t.Fatalf("the agent is not told which work the message is about:\n%s", prompt)
		}
		var refs []string
		for _, line := range strings.Split(block[1], "\n") {
			ref, _, _ := strings.Cut(strings.TrimPrefix(line, "- ref: "), " | ")
			if body, refused := call(agents.ToolInternalWorkProgress, map[string]any{"ref": ref, "status": status}); refused {
				t.Fatalf("progress %s = %v", ref, body)
			}
			refs = append(refs, ref)
		}
		return "Đã cập nhật " + strings.Join(refs, ", ")
	}
}

// Replying "xong rồi" to a reminder closes exactly that work: no session, no
// keyword, no guess among the other open works, and once per message.
func TestReplyToReminderUpdatesItsWorkMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			first, second := chat.assign(t, "Báo khách 3 CTKM", "801"), chat.assign(t, "Kiểm kho nón LS2", "802")
			chat.report(t, "resolved")

			if reply := chat.say(t, "901", "", "xong rồi"); reply != "" || len(chat.agents) != 0 {
				t.Fatalf("an ordinary message opened the closed chat: %q", reply)
			}
			reply := chat.say(t, "902", "802", "xong rồi")

			if reply != "Đã cập nhật "+second.DisplayRef() || !slices.Equal(chat.agents, []string{chat.agent.Key}) || chat.asked != 0 {
				t.Fatalf("reply=%q agents=%v models asked=%d", reply, chat.agents, chat.asked)
			}
			if chat.status(t, first) != "open" || chat.status(t, second) != "resolved" {
				t.Fatalf("first=%s second=%s", chat.status(t, first), chat.status(t, second))
			}
			if strings.Contains(chat.prompt, first.DisplayRef()) || !strings.Contains(chat.prompt, "việc: Kiểm kho nón LS2 | trạng thái: Cần làm") ||
				!strings.Contains(chat.prompt, `tin trả lời: "xong rồi"`) {
				t.Fatalf("prompt:\n%s", chat.prompt)
			}
			if n := chat.count(t, &models.InternalWorkManagerReport{}, "batch_id = (SELECT batch_id FROM managed_internal_works WHERE case_id = ?) AND kind = 'progress' AND next_run_at IS NOT NULL", second.ID); n != 1 {
				t.Fatalf("reports to the assigner = %d", n)
			}

			// Run again: the work is done already, and nothing is written twice.
			written := len(caseEvents(t, second.ID))
			chat.answer = func(call func(string, map[string]any) (map[string]any, bool), prompt string) string {
				if !strings.Contains(prompt, "ref: "+second.DisplayRef()+" | việc: Kiểm kho nón LS2 | trạng thái: Đã xong") {
					t.Errorf("prompt:\n%s", prompt)
				}
				call(agents.ToolInternalWorkProgress, map[string]any{"ref": second.DisplayRef(), "status": "resolved"})
				return "Việc này đã xong rồi ạ."
			}
			chat.say(t, "902", "802", "xong rồi")
			if events := caseEvents(t, second.ID); len(events) != written || chat.status(t, second) != "resolved" {
				t.Fatalf("the same message was written twice: %+v", events)
			}

			// In the open chat a reply is still about its own work.
			chat.report(t, "in_progress")
			if reply := chat.say(t, "903", "801", "đang làm nha"); reply != "Đã cập nhật "+first.DisplayRef() || chat.status(t, first) != "in_progress" || chat.asked != 0 {
				t.Fatalf("reply=%q first=%s models asked=%d", reply, chat.status(t, first), chat.asked)
			}
		})
	}
}

// A reply about work a bot recorded is noted with the giver told, as on a
// channel without Đồng nghiệp, and the agent only moves its status.
func TestReplyToRecordedWorkAlertIsNotedAndUpdatedMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			work := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
			chat.link(t, work, "811")
			chat.report(t, "resolved")

			// The second run of the message changes nothing: the card is closed already.
			for _, under := range []string{"", "\n\nTrạng thái trên thẻ lúc này: việc #" + work.DisplayRef() + " đang ở Đã xong."} {
				if reply := chat.say(t, "911", "811", "soạn xong rồi nha"); reply != "Đã cập nhật "+work.DisplayRef()+under {
					t.Fatalf("reply=%q", reply)
				}
			}

			events := caseEvents(t, work.ID)
			if chat.status(t, work) != "resolved" || len(events) != 2 || events[0].Text != "soạn xong rồi nha" && events[1].Text != "soạn xong rồi nha" {
				t.Fatalf("status=%s events=%+v", chat.status(t, work), events)
			}
			if !strings.Contains(chat.prompt, "bot tự ghi từ chat") || !strings.Contains(chat.prompt, "đã ghi chú tin này vào việc") {
				t.Fatalf("prompt:\n%s", chat.prompt)
			}
		})
	}
}

// "Đã xong" under a work notice, and an agent that says the work is closed
// without having called a tool (T085781031133, 31/12/2026): the person reads how
// the card really stands, whoever gave the work.
func TestReplyDoneThatTheAgentDidNotWriteMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			recorded := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Kiểm tra khai nhập dây đeo LS2")
			chat.link(t, recorded, "871")
			assigned := chat.assign(t, "Kiểm kho nón LS2", "872")
			claims := func(work models.CustomerCase) string {
				return "Dạ, việc **" + work.DisplayRef() + "** đã đóng."
			}

			for quoted, work := range map[string]models.CustomerCase{"871": recorded, "872": assigned} {
				chat.answer = func(func(string, map[string]any) (map[string]any, bool), string) string { return claims(work) }

				reply := chat.say(t, "97"+quoted, quoted, "Đã xong")

				// Zalo draws no Markdown.
				want := strings.ReplaceAll(claims(work), "**", "") + "\n\n" + "Trạng thái trên thẻ lúc này: việc #" + work.DisplayRef() + " đang ở Cần làm.\n" +
					"Việc đã xong thì bạn trả lời (trích dẫn) lại tin báo việc, hoặc đổi trạng thái ở trang Việc nội bộ nhé."
				if reply != want || chat.status(t, work) != "open" {
					t.Fatalf("status=%s reply=%q\nwant %q", chat.status(t, work), reply, want)
				}
				// What the agent reads tells what the person said from how the card stands.
				if !strings.Contains(chat.prompt, "trạng thái: Cần làm (thẻ đang mở)") || !strings.Contains(chat.prompt, `tin trả lời: "Đã xong"`) {
					t.Fatalf("prompt:\n%s", chat.prompt)
				}
			}
			if events := caseEvents(t, recorded.ID); len(events) != 1 || events[0].Text != "Đã xong" {
				t.Fatalf("events=%+v", events)
			}

			// A note is not a change of the card either.
			chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
				call(agents.ToolInternalWorkProgress, map[string]any{"ref": assigned.DisplayRef(), "note": "Đã xong"})
				return claims(assigned)
			}
			if reply := chat.say(t, "974", "872", "Đã xong"); !strings.Contains(reply, "việc #"+assigned.DisplayRef()+" đang ở Cần làm") {
				t.Fatalf("reply=%q", reply)
			}
			// An expected time is.
			chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
				if body, refused := call(agents.ToolInternalWorkProgress, map[string]any{"ref": assigned.DisplayRef(), "eta": time.Now().Add(48 * time.Hour).Format("2006-01-02 15:04")}); refused {
					t.Fatalf("progress = %v", body)
				}
				return "Đã ghi giờ hẹn."
			}
			if reply := chat.say(t, "975", "872", "mốt em xong"); reply != "Đã ghi giờ hẹn." {
				t.Fatalf("reply=%q", reply)
			}
			// However long the answer, the card's status is in the message.
			chat.answer = func(func(string, map[string]any) (map[string]any, bool), string) string {
				return strings.Repeat("Dạ việc đã đóng. ", 130)
			}
			if reply := chat.say(t, "978", "871", "Đã xong"); !strings.Contains(reply, "việc #"+recorded.DisplayRef()+" đang ở Cần làm") ||
				channelType == "personal_zalo_import" && personalZaloUTF16Len(reply) > personalZaloTextLimit {
				t.Fatalf("%d units, reply=%q", personalZaloUTF16Len(reply), reply)
			}
			// A work that was over before says so too, without asking for more.
			chat.report(t, "resolved")
			if reply := chat.say(t, "976", "872", "Đã xong"); reply != "Đã cập nhật "+assigned.DisplayRef() || chat.status(t, assigned) != "resolved" {
				t.Fatalf("reply=%q status=%s", reply, chat.status(t, assigned))
			}
			chat.answer = func(func(string, map[string]any) (map[string]any, bool), string) string {
				return "Việc này đã đóng từ trước ạ."
			}
			if reply := chat.say(t, "977", "872", "Đã xong"); reply != "Việc này đã đóng từ trước ạ.\n\nTrạng thái trên thẻ lúc này: việc #"+assigned.DisplayRef()+" đang ở Đã xong." ||
				!strings.Contains(chat.prompt, "trạng thái: Đã xong (thẻ đã đóng)") {
				t.Fatalf("reply=%q prompt:\n%s", reply, chat.prompt)
			}
		})
	}
}

// The status is in the message whatever has to give way: on an OA nothing does.
func TestWithQuotedWorkStatus(t *testing.T) {
	status, long := "việc #T1 đang ở Cần làm.", strings.Repeat("Dạ việc đã đóng. ", 200)
	for name, c := range map[string]struct {
		reply                  string
		oneMessage, draftBelow bool
		want                   string
	}{
		"quiet":              {"", true, false, ""},
		"an OA":              {long, false, false, strings.TrimSpace(long) + "\n\n" + status},
		"personal":           {"Dạ.", true, false, "Dạ.\n\n" + status},
		"personal and draft": {"Dạ.", true, true, status + "\n\nDạ."},
	} {
		if got := withQuotedWorkStatus(c.reply, status, c.oneMessage, c.draftBelow); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := withQuotedWorkStatus("Dạ.", "", true, false); got != "Dạ." {
		t.Errorf("nothing to add: %q", got)
	}
	if got := withQuotedWorkStatus(long, status, true, false); !strings.HasSuffix(got, status) || personalZaloUTF16Len(got) > personalZaloTextLimit {
		t.Errorf("a long answer: %d units, %q", personalZaloUTF16Len(got), got)
	}
	draft := strings.Repeat("Nội dung ghi chú. ", 95) + "LƯU 4821"
	if got := agents.AddNoteDraft(withQuotedWorkStatus(long, status, true, true), draft); !strings.HasPrefix(got, status) || !strings.HasSuffix(got, draft) ||
		personalZaloUTF16Len(got) > personalZaloTextLimit {
		t.Errorf("over a draft: %d units, %q", personalZaloUTF16Len(got), got)
	}
}

// Where no Đồng nghiệp agent serves the chat, the reply is noted and the
// assigner hears of it. So is the person told who the work went to since.
func TestReplyToReminderWithoutDongNghiepMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			work := chat.assign(t, "Kiểm kho nón LS2", "821")
			moved := chat.assign(t, "Gọi đại lý Minh Phát", "822")
			if err := db.DB.Model(&moved).UpdateColumns(map[string]any{"assignee_id": chat.manager, "assignee_name": "Chị Linh"}).Error; err != nil {
				t.Fatal(err)
			}
			if reply := chat.say(t, "921", "822", "xong rồi"); !strings.Contains(reply, "do Chị Linh phụ trách") || len(chat.agents) != 0 {
				t.Fatalf("reply=%q agents=%v", reply, chat.agents)
			}

			if err := db.DB.Model(&models.AIAgent{}).Where("id = ?", chat.agent.ID).Update("tools", `["find_customer"]`).Error; err != nil {
				t.Fatal(err)
			}
			reply := chat.say(t, "922", "821", "chiều mai em xong")

			if !strings.Contains(reply, "Đã ghi chú vào việc #"+work.DisplayRef()+" để Quản lý fixture theo dõi.") || len(chat.agents) != 0 || chat.status(t, work) != "open" {
				t.Fatalf("reply=%q agents=%v status=%s", reply, chat.agents, chat.status(t, work))
			}
			var report models.InternalWorkManagerReport
			if err := db.DB.Where("tenant_id = ? AND kind = ?", chat.tenant, casework.ManagedReportProgress).Take(&report).Error; err != nil {
				t.Fatal(err)
			}
			if changes := casework.DecodeManagedReportChanges(report.Changes); len(changes) != 1 || changes[0].CaseID != work.ID || changes[0].Note != "chiều mai em xong" || report.NextRunAt == nil {
				t.Fatalf("report=%+v", report)
			}
		})
	}
}

// The message is on its work whatever becomes of the agent, and the person is
// told so.
func TestReplyToRecordedWorkAlertWhileTheAgentIsDownMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			work := recordedWork(t, chat.tenant, chat.channel.ID, chat.mia, "Bbi Mia Mỹ Anh", "Soạn 2 áo FF399")
			chat.link(t, work, "841")
			chat.down = true

			reply := chat.say(t, "941", "841", "soạn xong rồi nha")

			if !strings.HasPrefix(reply, "Đã ghi chú vào việc #"+work.DisplayRef()) || !strings.Contains(reply, "Việc vẫn đang mở") || chat.status(t, work) != "open" {
				t.Fatalf("reply=%q status=%s", reply, chat.status(t, work))
			}
			if events := caseEvents(t, work.ID); len(events) != 1 || events[0].Text != "soạn xong rồi nha" {
				t.Fatalf("events=%+v", events)
			}
		})
	}
}

// Quoting a message about a work answers that and nothing else: the agent that
// has the chat keeps it where the team does not hand chats over, and a question
// that waits still waits.
func TestReplyToReminderLeavesTheRestOfTheChatMySQL(t *testing.T) {
	for _, channelType := range []string{"zalo_oa", "personal_zalo_import"} {
		t.Run(channelType, func(t *testing.T) {
			chat := newQuotedWorkChat(t, channelType)
			first, second := chat.assign(t, "Báo khách 3 CTKM", "851"), chat.assign(t, "Kiểm kho nón LS2", "852")
			chat.report(t, "resolved")
			holder := func() string {
				t.Helper()
				keys, err := db.RedisClient.Keys(t.Context(), "agent_sticky:"+chat.team+":*").Result()
				if err != nil || len(keys) > 1 {
					t.Fatalf("keys=%v err=%v", keys, err)
				}
				if len(keys) == 0 {
					return ""
				}
				return db.RedisClient.Get(t.Context(), keys[0]).Val()
			}
			if err := db.DB.Model(&models.AITeam{}).Where("id = ?", chat.team).Update("options", `{"disable_handoff":true}`).Error; err != nil {
				t.Fatal(err)
			}

			chat.say(t, "951", "851", "xong rồi")

			if chat.status(t, first) != "resolved" || holder() != "" {
				t.Fatalf("status=%s holder=%q", chat.status(t, first), holder())
			}

			if err := db.DB.Model(&models.AITeam{}).Where("id = ?", chat.team).Update("options", `{}`).Error; err != nil {
				t.Fatal(err)
			}
			workKey := engine.BuildSessionKey(chat.channel.ID, dongNghiepFixtureMia, "")
			engine.StoreAwaitingFollowup(t.Context(), workKey, 5)
			chat.say(t, "952", "852", "xong rồi")
			if chat.status(t, second) != "resolved" || holder() != chat.agent.Key || !engine.TakeAwaitingFollowup(t.Context(), workKey) {
				t.Fatalf("status=%s holder=%q, or the question no longer waits", chat.status(t, second), holder())
			}
		})
	}
}

// No tool takes files, so those sent with the reply go on the work here.
func TestReplyToReminderKeepsItsFilesMySQL(t *testing.T) {
	chat := newQuotedWorkChat(t, "personal_zalo_import")
	work := chat.assign(t, "Kiểm kho nón LS2", "861")
	read := func(userID string) int {
		t.Helper()
		quoted, err := engine.ReadQuotedWork(t.Context(), casework.AlertReply{TenantID: chat.tenant, ChannelID: chat.channel.ID, SenderID: dongNghiepFixtureMia,
			QuotedID: "861", TurnID: "961", Attachments: []models.WorkAttachmentSource{{MessageID: "961", Type: "image", URL: "https://photo.zdn.vn/kho.jpg"}}}, userID)
		if err != nil || quoted == nil {
			t.Fatalf("quoted=%v err=%v", quoted, err)
		}
		return quoted.Files
	}

	for range 2 { // the same message twice
		if files := read(chat.mia); files != 1 {
			t.Fatalf("files=%d", files)
		}
	}
	if n := chat.count(t, &models.InternalWorkAttachment{}, "case_id = ?", work.ID); n != 1 {
		t.Fatalf("files on the work = %d", n)
	}

	// A work that is over takes no more from its assignee.
	if err := db.DB.Model(&work).Update("status", "resolved").Error; err != nil {
		t.Fatal(err)
	}
	if files := read(chat.mia); files != 0 {
		t.Fatalf("files=%d on a closed work", files)
	}
}

// One turn may answer several reminders, and say something else too.
func TestRepliesToSeveralRemindersInOneTurnMySQL(t *testing.T) {
	chat := newQuotedWorkChat(t, "personal_zalo_import")
	first, second := chat.assign(t, "Báo khách 3 CTKM", "831"), chat.assign(t, "Kiểm kho nón LS2", "832")
	chat.report(t, "in_progress")

	reply := chat.sayAll(t, quotedWorkMessage("931", "831", "cái này đang làm"), quotedWorkMessage("932", "832", "cái này cũng đang làm"))

	if reply != "Đã cập nhật "+first.DisplayRef()+", "+second.DisplayRef() || chat.status(t, first) != "in_progress" || chat.status(t, second) != "in_progress" || chat.asked != 0 {
		t.Fatalf("reply=%q first=%s second=%s models asked=%d", reply, chat.status(t, first), chat.status(t, second), chat.asked)
	}
	if !strings.Contains(chat.prompt, `tin trả lời: "cái này đang làm"`) || !strings.Contains(chat.prompt, `tin trả lời: "cái này cũng đang làm"`) {
		t.Fatalf("prompt:\n%s", chat.prompt)
	}

	// With something else beside them, the coordinator picks who answers. Đồng
	// nghiệp still gets the work.
	chat.routed = chat.agent.Key
	chat.report(t, "resolved")
	if reply := chat.sayAll(t, quotedWorkMessage("933", "", "chị ơi"), quotedWorkMessage("934", "831", "xong rồi")); reply != "Đã cập nhật "+first.DisplayRef() || chat.asked == 0 {
		t.Fatalf("reply=%q models asked=%d", reply, chat.asked)
	}
	// Another agent cannot write it, so the reply is noted.
	chat.routed, chat.answer = "tra-cuu", nil
	if reply := chat.sayAll(t, quotedWorkMessage("935", "", "tìm giúp em đại lý Minh Phát"), quotedWorkMessage("936", "832", "mai em xong")); reply != "Dạ em nghe ạ." {
		t.Fatalf("the answer of an agent that knows nothing of the work speaks of it: %q", reply)
	}
	events := caseEvents(t, second.ID)
	if last := chat.agents[len(chat.agents)-1]; last != "tra-cuu" || chat.status(t, second) != "in_progress" ||
		!slices.ContainsFunc(events, func(e models.CustomerCaseEvent) bool { return e.Text == "mai em xong" }) {
		t.Fatalf("agent=%s status=%s events=%+v", last, chat.status(t, second), events)
	}
}

// Beside a quoted work, the last message of a turn still settles what waits for
// it: an order draft, or a question of a sales mission.
func TestPersonalZaloSettlesSomethingElseMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	if err := db.DB.AutoMigrate(&models.SalesMissionQuestion{}); err != nil {
		t.Fatal(err)
	}
	staff := uuid.NewString()
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.SalesMissionQuestion{}) })
	quote := quotedWorkMessage("1", "871", "xong rồi")
	turn := func(messages ...personalZaloRecentMessage) personalZaloChatbotRequest {
		last := messages[len(messages)-1]
		return personalZaloChatbotRequest{TenantID: tenant, SenderID: dongNghiepFixtureMia, MessageID: last.MessageID, Text: last.Text,
			ZaloReply: last.ZaloReply, InternbotTurnMessages: messages}
	}
	check := func(name string, req personalZaloChatbotRequest, want bool) {
		t.Helper()
		if got, err := personalZaloSettlesSomethingElse(t.Context(), req, staff, req.Text); err != nil || got != want {
			t.Errorf("%s: %v (%v), want %v", name, got, err, want)
		}
	}
	check("order confirmed after a work", turn(quote, quotedWorkMessage("2", "", "xác nhận")), true)
	check("small talk after a work", turn(quote, quotedWorkMessage("2", "", "cảm ơn em")), false)
	check("work answered with the order's words", turn(quotedWorkMessage("2", "", "chị ơi"), quotedWorkMessage("3", "871", "xác nhận")), false)

	question := models.SalesMissionQuestion{ID: uuid.NewString(), TenantID: tenant, OwnerUserID: staff, Status: salesmissions.QuestionPending,
		AskedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.DB.Create(&question).Error; err != nil {
		t.Fatal(err)
	}
	check("a mission waits", turn(quote, quotedWorkMessage("2", "", "giảm 5% nhé")), true)
	check("only works while a mission waits", turn(quote), false)
}
