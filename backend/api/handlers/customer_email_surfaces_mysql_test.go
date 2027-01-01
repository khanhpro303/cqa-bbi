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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
)

// companyDrive stands for the connected folder.
type companyDrive struct {
	files  map[string]drivekb.File
	data   map[string]string
	closed map[string]bool
	err    error
	asked  []string
}

func (d *companyDrive) FindFiles(_ context.Context, _ string, _ drivekb.Asker, query string, keep func(drivekb.File) bool, _ int) (found []drivekb.File, more, closed int, err error) {
	d.asked = append(d.asked, query)
	for id, f := range d.files {
		if d.closed[id] {
			closed++
		} else if keep(f) {
			found = append(found, f)
		}
	}
	return found, 0, closed, d.err
}

func (d *companyDrive) TakeFile(_ context.Context, _ string, _ drivekb.Asker, id string, most int64) (drivekb.File, []byte, error) {
	f, ok := d.files[id]
	switch {
	case d.err != nil:
		return f, nil, d.err
	case !ok:
		return f, nil, drivekb.ErrNoFile
	case d.closed[id]:
		return drivekb.File{}, nil, drivekb.ErrFileClosed
	case int64(len(d.data[id])) > most:
		return f, nil, drivekb.ErrFileTooLarge
	}
	return f, []byte(d.data[id]), nil
}

const (
	driveCatalogue = "cata000000001"
	driveCost      = "cost000000001"
)

// useCompanyDrive connects a folder with an open catalogue and a cost sheet
// the person may not have, and public links by file ID.
func useCompanyDrive(t *testing.T) (*companyDrive, map[string]string) {
	t.Helper()
	at := time.Date(2026, 11, 12, 3, 0, 0, 0, time.UTC)
	drive := &companyDrive{closed: map[string]bool{driveCost: true}, data: map[string]string{driveCatalogue: "%PDF ls2", driveCost: "%PDF von"},
		files: map[string]drivekb.File{
			driveCatalogue: {ID: driveCatalogue, Name: "Catalogue LS2.pdf", Path: "Kinh doanh/Catalogue LS2.pdf", Size: 8, ModifiedAt: at, Open: true},
			driveCost:      {ID: driveCost, Name: "Giá vốn.pdf", Path: "Giá vốn.pdf", Size: 8, ModifiedAt: at},
			"exe000000001": {ID: "exe000000001", Name: "setup.exe", Path: "setup.exe", Size: 8, ModifiedAt: at, Open: true},
		}}
	links := map[string]string{}
	savedDrive, savedPublic := customerEmailDrive, readPublicDriveFile
	customerEmailDrive = func() customerEmailFolder { return drive }
	readPublicDriveFile = func(_ context.Context, link drivekb.FileLink, _ int64) (string, []byte, error) {
		if data, ok := links[link.ID]; ok {
			return "Báo giá T1.xlsx", []byte(data), nil
		}
		return "", nil, drivekb.ErrLinkClosed
	}
	t.Cleanup(func() { customerEmailDrive, readPublicDriveFile = savedDrive, savedPublic })
	return drive, links
}

// On every kind of Zalo channel the person reads the whole email from the app
// itself, whatever the model says, and a bare "ok" reaches the agent and sends
// exactly that.
func TestCustomerEmailApprovalOnEverySurfaceMySQL(t *testing.T) {
	for _, surface := range []string{"zalo_oa", "zalo_oa_collected", "chatbot", "internbot", "internbot_complaints"} {
		t.Run(surface, func(t *testing.T) {
			f := newChatFixture(t)
			testRedis(t)
			drive, _ := useCompanyDrive(t)
			box := &customerMailbox{}
			SetAgentTasks(agenttask.Toolbox{Mailer: box}, nil)
			t.Cleanup(func() {
				SetAgentTasks(agenttask.Toolbox{}, nil)
				for _, m := range []any{&models.CustomerEmail{}, &models.DriveNoteDraft{}, &models.DriveKnowledgeSource{}, &models.SalesMissionQuestion{}, &models.AITeamMember{}, &models.AITeam{}, &models.AIAgent{}, &models.Message{}, &models.Conversation{}} {
					db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
				}
			})
			f.scope(t, "customers", "all")
			f.member(t, "user-2", `{"crm":"rw","second_brain":"rw","messages":"rw","company_zalo":"rw"}`)
			channel, message := personalZaloStaffChat(t, f)
			outgoing := useMessagesPage(t, f.cfg, f.tenant)
			internbot := strings.HasPrefix(surface, "internbot")
			// Complaints of an Internbot's turn are simulated: an email is not.
			simulated, tools := surface == "internbot_complaints", `["email_customer"]`
			if simulated {
				tools = `["email_customer","complaint_record"]`
			}
			if err := db.DB.Create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			// Another agent of the team, without the tool, takes what the
			// coordinator does not settle.
			team, agent, first := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
			for _, row := range []any{
				&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: 77, MA: "S701 - Huy", HO_VA_TEN: "Huy", EMAIL: "huy@shop.vn"},
				&models.AIAgent{ID: agent, TenantID: f.tenant, Key: "viet-mail", Name: "Viết mail", Audience: agents.AudienceStaff, IsActive: true, Runtime: agents.RuntimeNative,
					Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn viết mail.", Tools: tools, KnowledgeTags: "[]", Options: "{}"},
				&models.AIAgent{ID: first, TenantID: f.tenant, Key: "tra-hang", Name: "Tra cứu", Audience: agents.AudienceStaff, IsActive: true, Runtime: agents.RuntimeNative,
					Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn tra cứu.", Tools: `["find_customer"]`, KnowledgeTags: "[]", Options: "{}"},
				&models.AITeam{ID: team, TenantID: f.tenant, Name: "Nội bộ", IsActive: true, Options: "{}", DefaultAgentID: first},
				&models.AITeamMember{TeamID: team, AgentID: first, TenantID: f.tenant, Enabled: true},
				&models.AITeamMember{TeamID: team, AgentID: agent, TenantID: f.tenant, Enabled: true, Position: 1},
			} {
				if err := db.DB.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			answers := "viet-mail"
			label, route := "IN_SCOPE", "viet-mail" // what the classifier takes a message for, and whom the coordinator names
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"model": "openai/classifier",
					"choices": []any{map[string]any{"message": map[string]any{"content": `{"label":"` + label + `","agent":"` + route + `"}`}}}, "usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 3}})
			}))
			t.Cleanup(provider.Close)
			for key, value := range map[string]string{ai.ProviderAPIKeySettingKey("openrouter"): "key", ai.ProviderBaseURLSettingKey("openrouter"): provider.URL + "/v1",
				engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier: `{"provider":"openrouter","model":"openai/classifier"}`,
				engine.AITaskModelSettingPrefix + engine.PromptAgentRouter:      `{"provider":"openrouter","model":"openai/classifier"}`} {
				if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
					t.Fatal(err)
				}
			}

			// The agent: script is what it does with its tools and says.
			var script func(call func(args map[string]any) (map[string]any, bool)) string
			runs, lost := 0, false             // lost: Zalo does not take what is said
			var brain *engine.SecondBrainGrant // what the turn may do with the second brain
			old, _ := agents.RuntimeFor(agents.RuntimeNative)
			t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, old) })
			mcp, tool := ERPMCPHandler(), agents.ToolEmailCustomer
			agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
				runs++
				if in.Agent.Key != answers {
					t.Errorf("%s answers", in.Agent.Key)
				}
				if p, err := engine.VerifyPermissionToken(in.PermissionToken, f.cfg.EncryptionKey); err != nil {
					t.Error(err)
				} else if brain = p.SecondBrain; in.Agent.Key == "viet-mail" && (p.Simulate != simulated || p.Complaints != simulated) {
					t.Errorf("simulate = %v, complaints = %v", p.Simulate, p.Complaints)
				}
				if guide := engine.TaskPromptText(f.tenant, engine.PromptStaffAppTurn); strings.HasPrefix(surface, "zalo_oa") == strings.Contains(in.SystemPrompt+in.Input, guide) {
					t.Errorf("%s: the guide on the app's tools", surface)
				}
				text := script(func(args map[string]any) (map[string]any, bool) {
					body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp/erp/"+f.tenant, bytes.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("X-Permission-Token", in.PermissionToken)
					req.Header.Set("X-Agent-Token", in.AgentToken)
					res := httptest.NewRecorder()
					mcp.ServeHTTP(res, req)
					var out struct {
						Result struct {
							IsError bool
							Content []struct{ Text string }
						}
					}
					if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil || len(out.Result.Content) == 0 {
						t.Fatalf("%v: %d %s", args, res.Code, res.Body)
					}
					var answer map[string]any
					_ = json.Unmarshal([]byte(out.Result.Content[0].Text), &answer)
					return answer, out.Result.IsError
				})
				return agents.RunResult{Text: text, Usage: agents.Usage{Provider: "openai", Model: "gpt-5-mini", InputTokens: 10, OutputTokens: 5, HasUsage: true}}, nil
			}))

			// say sends a message as the staff member and returns what they read.
			var say func(text string) string
			switch surface {
			case "zalo_oa", "zalo_oa_collected":
				say = f.sayToOA(t, team, surface == "zalo_oa_collected", &lost)
			default:
				config := `{"casual_full_agent_turns":0,"session_keyword":"Chào Bull"}` // small talk never costs the agent a turn
				if internbot {
					raw, _ := json.Marshal(personalZaloInternbotConfig{Mode: personalZaloInternbotMode, Enabled: true, SupervisorGroupID: "5009", Version: "v1",
						ActivatedAt: time.Now().Add(-time.Hour), SupervisorAccountID: channel.ExternalID})
					config = strings.Replace(string(raw), "{", fmt.Sprintf(`{"casual_full_agent_turns":0,%q:%v,`, customercases.MetaEnabled, simulated), 1)
					if err := db.DB.Create(&models.PersonalZaloInternbotRoster{ChannelID: channel.ID, AccountExternalID: channel.ExternalID, CapturedAt: time.Now(), Groups: `[{"id":"5009","name":"Giám sát"}]`}).Error; err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PersonalZaloInternbotRoster{}) })
				}
				botAnswers(t, channel, config)
				if err := db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Updates(map[string]any{"ai_team_id": team, "personal_zalo_auto_reply_enabled": surface == "chatbot"}).Error; err != nil {
					t.Fatal(err)
				}
				gin.SetMode(gin.TestMode)
				router, handler := gin.New(), newPersonalZaloChatbotHandler(f.cfg, time.Now)
				router.POST("/turn", func(c *gin.Context) {
					c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
					handler(c)
				})
				sent := 0
				say = func(text string) string {
					t.Helper()
					sent++
					req := message("99112")
					req.SupportsInternbot, req.SupportsTurnCollection = true, true
					req.MessageID, req.Text = fmt.Sprint(7000+sent), text
					req.TurnCollectionMode = "chatbot"
					req.TurnMessages = []personalZaloRecentMessage{{MessageID: req.MessageID, SenderID: "99112", SentAt: req.SentAt, Text: text}}
					body, _ := json.Marshal(req)
					turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
					turn.Header.Set("X-Request-ID", req.RequestID)
					out := httptest.NewRecorder()
					router.ServeHTTP(out, turn)
					var answer struct {
						Reply   string `json:"reply"`
						Receipt string `json:"delivery_receipt"`
					}
					_ = json.Unmarshal(out.Body.Bytes(), &answer)
					if out.Code != http.StatusOK {
						t.Fatalf("%q: %d %s", text, out.Code, out.Body)
					}
					if lost {
						return ""
					}
					// What the gateway does once Zalo has the message.
					if answer.Receipt != "" {
						req.RequestID, req.DeliveryReceipt, req.DeliverySentAt = pkg.NewUUID(), answer.Receipt, time.Now()
						body, _ = json.Marshal(req)
						ack := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
						ack.Header.Set("X-Request-ID", req.RequestID)
						out = httptest.NewRecorder()
						if router.ServeHTTP(out, ack); out.Code != http.StatusNoContent {
							t.Fatalf("receipt: %d %s", out.Code, out.Body)
						}
					}
					return answer.Reply
				}
			}

			id := ""
			draft := func(files ...string) func(func(map[string]any) (map[string]any, bool)) string {
				return func(call func(map[string]any) (map[string]any, bool)) string {
					body, failed := call(map[string]any{"action": "draft", "customer_code": "S701", "subject": "Catalogue LS2", "body": "Kính gửi anh Huy,\nGửi anh catalogue mới.", "file_ids": files})
					if failed {
						t.Fatalf("draft = %v", body)
					}
					id = body["email_id"].(string)
					// Its own yes, in the same message.
					if body, _ := call(map[string]any{"action": "send", "email_id": id}); body["status"] != "nothing_sent" {
						t.Errorf("sent without a yes: %v", body)
					}
					return "Em đã soạn xong ạ."
				}
			}
			script = func(func(map[string]any) (map[string]any, bool)) string { return "Dạ em nghe ạ." }
			say("Chào Bull")
			script = draft("drive:" + driveCatalogue)
			reply := say("soạn mail gửi catalogue cho S701")
			for _, want := range []string{"Em đã soạn xong ạ.\n\n📧 MAIL CHỜ DUYỆT, CHƯA GỬI", "Tới: S701 - Huy (huy@shop.vn)", "Tiêu đề: Catalogue LS2\n", "Kính gửi anh Huy,\nGửi anh catalogue mới.",
				"File kèm:\n- Catalogue LS2.pdf (1 KB, Google Drive, sửa 12/11/2026)\n  https://drive.google.com/file/d/" + driveCatalogue + "/view\n", "đồng ý gửi mail này không?"} {
				if !strings.Contains(reply, want) {
					t.Errorf("the person does not read %q:\n%s", want, reply)
				}
			}

			// Changed: the new one is read too, also when the model says nothing
			// of it. What the file holds now does not matter any more.
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				draft("drive:" + driveCatalogue)(call)
				return strings.Repeat("dài dòng ", 220)
			}
			if reply = say("thêm lời chào"); !strings.HasPrefix(reply, "📧 MAIL CHỜ DUYỆT") || !strings.Contains(reply, "Gửi anh catalogue mới.") {
				t.Errorf("a long answer pushes the email out:\n%s", reply)
			}
			drive.data[driveCatalogue] = "khác"

			// Zalo did not take the next version: nobody read it, so their "ok"
			// sends nothing and brings it back, though the model says nothing.
			drive.data[driveCatalogue] = "%PDF ls2"
			script, lost = draft("drive:"+driveCatalogue), true
			say("đổi lại như cũ")
			drive.data[driveCatalogue], lost = "khác", false
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, _ := call(map[string]any{"action": "send", "email_id": id}); body["status"] != "nothing_sent" {
					t.Errorf("sent what was never read: %v", body)
				}
				return "[CQA_ZALO_NO_REPLY]"
			}
			label, route = "CASUAL", ""
			if reply = say("ok em"); !strings.HasPrefix(reply, "📧 MAIL CHỜ DUYỆT") {
				t.Errorf("not shown again: %q", reply)
			}
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)

			// "ok" is all they say; the agent no longer sees the email_id.
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				body, _ := call(map[string]any{"action": "send"})
				waiting, _ := body["waiting"].([]any)
				if len(waiting) != 1 || waiting[0].(map[string]any)["email_id"] != id {
					t.Fatalf("what waits = %v", body)
				}
				if body, failed := call(map[string]any{"action": "send", "email_id": id}); failed || body["status"] != models.WorkNoticeSent {
					t.Fatalf("send = %v", body)
				}
				return "Em đã gửi mail ạ."
			}
			before := runs
			// The chat went quiet meanwhile: its session is closed, and its agent
			// forgotten.
			for pattern, id := range map[string]string{"zalo_session:": f.channel, "personal_zalo_session:": "", "agent_sticky:": team} {
				keys, err := db.RedisClient.Keys(t.Context(), pattern+id+"*").Result()
				if err == nil && len(keys) > 0 {
					err = db.RedisClient.Del(t.Context(), keys...).Err()
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if reply = say("ok"); runs != before+1 || reply != "Em đã gửi mail ạ." {
				t.Fatalf("a bare ok did not reach the agent (%d runs): %q", runs-before, reply)
			}
			if len(box.sent) != 1 || len(box.sent[0].Files) != 1 || string(box.sent[0].Files[0].Data) != "%PDF ls2" || box.sent[0].Files[0].Name != "Catalogue LS2.pdf" {
				t.Fatalf("sent = %+v", box.sent)
			}
			var kept int64
			if db.DB.Model(&models.CustomerEmailFile{}).Where("email_id = ?", id).Count(&kept); kept != 0 {
				t.Error("the file is kept after the email went out")
			}

			// A note and an email in one answer: one question at a time, the note
			// first. The yes to the note is none to the email, whatever the model
			// makes of it.
			label, route = "IN_SCOPE", "viet-mail"
			both := func(code string) func(func(map[string]any) (map[string]any, bool)) string {
				return func(call func(map[string]any) (map[string]any, bool)) string {
					draft()(call)
					if brain == nil {
						t.Fatal("the turn does not train the second brain")
					}
					none, now := models.KnowledgeTagList{}, time.Now()
					if err := db.DB.Create(&models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: f.tenant, UserID: brain.UserID, Turn: brain.Turn, Code: code, Status: models.NoteDraft,
						Preview: "BẢN GHI CHÚ\nNhắn LƯU " + code + " để lưu.", TagsBefore: none, Tags: none, Done: none, Skipped: none, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
						t.Fatal(err)
					}
					return "Em đã soạn cả hai ạ."
				}
			}
			script = both("4821")
			if reply = say("ghi nhớ quy định đổi trả, và soạn mail báo S701"); !strings.Contains(reply, "Nhắn LƯU 4821 để lưu.") || strings.Contains(reply, "MAIL CHỜ DUYỆT") {
				t.Errorf("two questions at once, or no note:\n%s", reply)
			}
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, failed := call(map[string]any{"action": "send", "email_id": id}); !failed || !strings.Contains(body["message"].(string), "nói về lưu ghi chú") {
					t.Errorf("the yes to a note may send an email: %v", body)
				}
				return "Em đã lưu ghi chú ạ."
			}
			if reply = say("Ok lưu 4821"); !strings.HasPrefix(reply, "Em đã lưu ghi chú ạ.\n\n📧 MAIL CHỜ DUYỆT") {
				t.Errorf("the email is not next:\n%s", reply)
			}

			// Nor does the yes to the email answer the bot's question about a price.
			question := models.SalesMissionQuestion{ID: pkg.NewUUID(), TenantID: f.tenant, MissionID: pkg.NewUUID(), Code: "NVAAAA", OwnerUserID: "user-2",
				Status: salesmissions.QuestionPending, AskedAt: time.Now().Add(-time.Hour), ExpiresAt: time.Now().Add(time.Hour)}
			if err := db.DB.Create(&question).Error; err != nil {
				t.Fatal(err)
			}
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, failed := call(map[string]any{"action": "send", "email_id": id}); failed || body["status"] != models.WorkNoticeSent {
					t.Errorf("send = %v", body)
				}
				return "Em đã gửi mail ạ."
			}
			if reply = say("ok gửi đi"); reply != "Em đã gửi mail ạ." || len(box.sent) != 2 {
				t.Errorf("the yes to the email did not reach the agent (%d sent): %q", len(box.sent), reply)
			}
			if err := db.DB.Take(&question, "id = ?", question.ID).Error; err != nil || question.Status != salesmissions.QuestionPending {
				t.Errorf("the yes to an email answers a sales question: %+v, %v", question, err)
			}
			if err := db.DB.Delete(&question).Error; err != nil {
				t.Fatal(err)
			}

			// Another agent answers when the email is shown: the "ok" still goes
			// to the one that wrote it.
			script = both("4822")
			say("ghi nhớ thêm giờ làm, và soạn mail báo S701")
			script = func(func(map[string]any) (map[string]any, bool)) string { return "Em đã lưu ghi chú ạ." }
			route, answers = "tra-hang", "tra-hang"
			if reply = say("LƯU 4822"); !strings.Contains(reply, "📧 MAIL CHỜ DUYỆT") {
				t.Errorf("the email is not shown:\n%s", reply)
			}
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, failed := call(map[string]any{"action": "send", "email_id": id}); failed || body["status"] != models.WorkNoticeSent {
					t.Errorf("send = %v", body)
				}
				return "Em đã gửi mail ạ."
			}
			label, route, answers = "CASUAL", "", "viet-mail"
			if reply = say("ok"); reply != "Em đã gửi mail ạ." || len(box.sent) != 3 {
				t.Errorf("the yes did not reach the writer (%d sent): %q", len(box.sent), reply)
			}

			// A chat message waits, is shown and is agreed to the same way, with an
			// agent it is not ticked on.
			tool = agents.ToolMessageCustomer
			label, route, answers = "IN_SCOPE", "tra-hang", "tra-hang"
			anh := messagesPageChat(t, f.tenant, f.channel, "Lê Tuấn Anh")
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				body, failed := call(map[string]any{"action": "draft", "conversation_id": anh, "text": "Chào anh"})
				if failed {
					t.Fatalf("draft = %v", body)
				}
				id = body["draft_id"].(string)
				return "Em soạn tin Chào anh rồi ạ."
			}
			if reply = say("gửi tin Chào anh cho Lê Tuấn Anh giúp"); !strings.HasPrefix(reply, "Em soạn tin Chào anh rồi ạ.\n\n💬 TIN CHỜ DUYỆT, CHƯA GỬI\nTới: Lê Tuấn Anh\n") {
				t.Errorf("the message is not shown:\n%s", reply)
			}
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, failed := call(map[string]any{"action": "send", "draft_id": id}); failed || body["status"] != models.WorkNoticeSent {
					t.Errorf("send = %v", body)
				}
				return "Em đã gửi tin ạ."
			}
			label, route = "CASUAL", ""
			if reply = say("ok"); reply != "Em đã gửi tin ạ." || len(outgoing()) != 1 || outgoing()[0].Text != "Chào anh" || outgoing()[0].UserID != "user-2" {
				t.Errorf("the yes did not send the message (%+v): %q", outgoing(), reply)
			}

			// So does a button of a page of the app.
			group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, ZaloGroupID: "g-app-do", Name: "Nhóm Huy"}
			if err := db.DB.Create(&group).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.DB.Unscoped().Delete(&group) })
			tool = agents.ToolAppDo
			label, route = "IN_SCOPE", "tra-hang"
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				body, failed := call(map[string]any{"action": "group_edit", "id": group.ID, "fields": `{"name":"Nhóm anh Huy"}`})
				if failed {
					t.Fatalf("app_do = %v", body)
				}
				id = body["draft_id"].(string)
				return "Em soạn đổi tên nhóm rồi ạ."
			}
			if reply = say("đổi tên Nhóm Huy thành Nhóm anh Huy giúp"); !strings.HasPrefix(reply, "Em soạn đổi tên nhóm rồi ạ.\n\n⚙️ THAO TÁC CHỜ DUYỆT, CHƯA LÀM\n") || !strings.Contains(reply, "Nhóm Huy → Nhóm anh Huy") {
				t.Errorf("the action is not shown:\n%s", reply)
			}
			time.Sleep(customerEmailReadTime + 200*time.Millisecond)
			tool = agents.ToolAppCommit
			script = func(call func(map[string]any) (map[string]any, bool)) string {
				if body, failed := call(map[string]any{"draft_id": id}); failed || body["status"] != "done" {
					t.Errorf("app_commit = %v", body)
				}
				return "Em đã đổi tên nhóm ạ."
			}
			label, route = "CASUAL", ""
			if reply = say("ok"); reply != "Em đã đổi tên nhóm ạ." {
				t.Errorf("the yes did not reach the action: %q", reply)
			}
			if err := db.DB.Take(&group, "id = ?", group.ID).Error; err != nil || group.Name != "Nhóm anh Huy" {
				t.Errorf("the group is %q, %v", group.Name, err)
			}
		})
	}
}

// sayToOA sends messages of user-2 to an OA answered by team, and returns the
// text the OA answers with. With collected, a message in an open session comes
// as the turn that the message collector merges.
func (f chatFixture) sayToOA(t *testing.T, team string, collected bool, lost *bool) func(text string) string {
	t.Helper()
	const sender = "990022"
	f.link(t, sender, "user-2")
	oa := strconv.FormatInt(time.Now().UnixNano(), 10)
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+oa+`","access_token":"x"}`), f.cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.channel).Updates(map[string]any{"external_id": oa, "credentials_encrypted": credentials,
		"auto_reply_enabled": true, "ai_team_id": team, "metadata": `{"casual_full_agent_turns":0,"session_keyword":"Chào Bull"}`}).Error; err != nil {
		t.Fatal(err)
	}
	var said []string
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "127.0.0.1") {
			return transport.RoundTrip(r)
		}
		if r.URL.Host != "openapi.zalo.me" {
			return nil, errors.New("no network in this test")
		}
		if strings.HasSuffix(r.URL.Path, "/message/cs") {
			var body struct{ Message struct{ Text string } }
			_ = json.NewDecoder(r.Body).Decode(&body)
			if *lost {
				return nil, errors.New("connection reset")
			}
			said = append(said, body.Message.Text)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"` + pkg.NewUUID() + `"}}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	handle := workers.HandleZaloWebhookTaskWithDongNghiep(f.cfg, engine.NewLangflowClient(f.cfg), HandleZaloOADongNghiep, nil)
	return func(text string) string {
		t.Helper()
		var event workers.ZaloWebhookPayload
		event.AppID, event.OAID, event.EventName, event.SignatureVerified = "app", oa, "user_send_text", true
		event.Timestamp = strconv.FormatInt(time.Now().UnixMilli(), 10)
		event.Sender.ID, event.Recipient.ID, event.Message.MsgID, event.Message.Text = sender, oa, pkg.NewUUID(), text
		task, err := workers.NewZaloWebhookTask(event)
		if err != nil {
			t.Fatal(err)
		}
		if session := db.RedisClient.Get(t.Context(), engine.BuildSessionKey(f.channel, sender, "")).Val(); collected && session != "" {
			event.CollectedTurn, event.CollectedMsgIDs, event.CollectedSessionID = true, []string{event.Message.MsgID}, session
			event.CollectedSinceMS = time.Now().UnixMilli()
			body, _ := json.Marshal(event)
			var turn map[string]any
			_ = json.Unmarshal(body, &turn)
			turn["cqa_collected_timeline"] = []map[string]any{{"sent_at_ms": event.CollectedSinceMS, "text": text}}
			body, _ = json.Marshal(turn)
			task = asynq.NewTask(workers.TypeZaloWebhook, body)
		}
		said = nil
		if err := handle(t.Context(), task); (err != nil) != *lost {
			t.Fatalf("%q: %v", text, err)
		}
		return strings.Join(said, "")
	}
}

// Files on Google Drive: what is listed, what may go along, and why not.
func TestCustomerEmailDriveChatMySQL(t *testing.T) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, "personal_zalo_import")
	call := f.internalGroupCalls(t)
	later := showCustomerEmails(t, f.tenant)
	drive, links := useCompanyDrive(t)
	box := &customerMailbox{}
	SetAgentTasks(agenttask.Toolbox{Mailer: box}, nil)
	t.Cleanup(func() {
		SetAgentTasks(agenttask.Toolbox{}, nil)
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.CustomerEmail{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.CachedCustomer{})
	})
	for i, code := range []string{"S001 - Huy", "S002 - Lan"} {
		if err := db.DB.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: int64(i + 1), MA: code, HO_VA_TEN: "Khách", EMAIL: "khach@shop.vn"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	owner := func() *engine.GroupPermissionContext {
		p := f.chat(dongNghiepFixtureManager)
		p.AgentTools = append(p.AgentTools, agents.ToolEmailCustomer)
		p.Groups = []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "customers", IsEnabled: true, ScopeType: "all"}}}}
		return p
	}
	draft := func(code string, files ...string) map[string]any {
		return map[string]any{"action": "draft", "customer_code": code, "subject": "Báo giá", "body": "Kính gửi anh.", "file_ids": files}
	}
	refused := func(args map[string]any, reason string) {
		t.Helper()
		if body, failed := call(owner(), agents.ToolEmailCustomer, args); !failed || !strings.Contains(fmt.Sprint(body["message"]), reason) {
			t.Errorf("%v = %v, want %q", args, body, reason)
		}
	}

	body, failed := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "drive", "query": " catalogue "})
	files, _ := body["files"].([]any)
	if failed || len(files) != 1 || body["not_shared_with_person"] != 1.0 || drive.asked[0] != "catalogue" {
		t.Fatalf("drive = %v", body)
	}
	found := files[0].(map[string]any)
	if found["file_id"] != "drive:"+driveCatalogue || found["path"] != "Kinh doanh/Catalogue LS2.pdf" || found["modified"] != "12/11/2026" || found["link"] == nil {
		t.Errorf("found = %v", found)
	}
	refused(map[string]any{"action": "drive"}, "cần query")
	refused(draft("S001", "drive:"+driveCost), "chưa được Google Drive cho xem")
	refused(draft("S001", "drive:gone000000001"), "không còn thấy file")
	refused(draft("S001", "drive:exe000000001"), "chỉ gửi được PDF")
	const link = "https://docs.google.com/spreadsheets/d/link000000001/edit#gid=0"
	refused(draft("S001", link), "link chưa mở cho người có link xem")
	refused(draft("S001", "https://drive.google.com/drive/folders/link000000001"), "không phải link của một file")
	refused(draft("S001", "https://evil.test/file/d/link000000001"), "không phải link của một file")
	drive.data[driveCatalogue] = strings.Repeat("a", notifications.MaxEmailAttachmentBytes+1)
	refused(draft("S001", "drive:"+driveCatalogue), "quá 10 MB")
	drive.data[driveCatalogue] = "%PDF ls2"
	drive.err = drivekb.ErrNotConnected
	refused(map[string]any{"action": "drive", "query": "catalogue"}, "chưa kết nối")

	// A link that is open works with no folder connected, and a folder that is
	// down does not stop it; a file of the folder is told apart from none.
	links["link000000001"] = "PK gia"
	for _, err := range []error{drivekb.ErrNotConnected, errors.New("google is down"), nil} {
		drive.err = err
		if body, failed = call(owner(), agents.ToolEmailCustomer, draft("S001", link, link)); failed || fmt.Sprint(body["files"]) != "[Báo giá T1.xlsx (1 KB, link Google Drive)]" {
			t.Fatalf("draft with a link = %v", body)
		}
	}
	drive.err = errors.New("google is down")
	refused(draft("S001", "drive:"+driveCatalogue), "Google Drive đang lỗi")
	drive.err = nil

	// Not shown yet: no yes counts, however late.
	id := body["email_id"].(string)
	if body, _ := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "send", "email_id": id}); body["status"] != "nothing_sent" {
		t.Errorf("sent though the person was never shown it: %v", body)
	}
	later(customerEmailReadTime - time.Millisecond)
	if body, _ := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "send", "email_id": id}); body["status"] != "nothing_sent" {
		t.Errorf("sent on what was typed before they could read: %v", body)
	}
	later(time.Second)
	delete(links, "link000000001") // closed since: they approved what it held
	if body, failed := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "send", "email_id": id}); failed || body["status"] != models.WorkNoticeSent {
		t.Fatalf("send = %v", body)
	}
	if got := box.sent[0].Files; len(got) != 1 || got[0].Name != "Báo giá T1.xlsx" || string(got[0].Data) != "PK gia" {
		t.Errorf("sent %+v", got)
	}

	// Two in one message are shown together, or the second waits its turn.
	ask := owner()
	if body, failed := call(ask, agents.ToolEmailCustomer, draft("S001")); failed {
		t.Fatalf("draft = %v", body)
	}
	long := draft("S002")
	long["body"] = strings.Repeat("a", 1550)
	if body, failed := call(ask, agents.ToolEmailCustomer, long); !failed || !strings.Contains(fmt.Sprint(body["message"]), "đang chờ không hiện trọn") {
		t.Errorf("two that do not fit one answer: %v", body)
	}
	body, failed = call(ask, agents.ToolEmailCustomer, draft("S002"))
	if failed {
		t.Fatalf("draft = %v", body)
	}
	drafts := personalZaloCustomerEmails(personalZaloChatbotRequest{TenantID: f.tenant, ChannelID: f.channel.ID, ThreadType: personalZaloThreadUser, ThreadID: dongNghiepFixtureManager, SenderID: dongNghiepFixtureManager}).
		Drafted(t.Context(), ask.InternalWorkTurnID)
	if text := drafts.Under(""); strings.Count(text, "MAIL CHỜ DUYỆT") != 2 {
		t.Errorf("both are not shown: %s", text)
	}

	// Left for a later message: under a short answer, but never instead of one.
	next := personalZaloCustomerEmails(personalZaloChatbotRequest{TenantID: f.tenant, ChannelID: f.channel.ID, ThreadType: personalZaloThreadUser, ThreadID: dongNghiepFixtureManager, SenderID: dongNghiepFixtureManager})
	left := next.Drafted(t.Context(), "another-turn")
	if text := left.Under("Còn 5 cái."); !strings.HasPrefix(text, "Còn 5 cái.\n\n📧") || len(left.IDs()) != 2 {
		t.Errorf("not shown under the next answer: %s", text)
	}
	if long := strings.Repeat("tồn kho ", 200); left.Under(long) != long || !left.None() {
		t.Error("an email from before takes the place of the answer")
	}

	// They change their mind.
	id = body["email_id"].(string)
	if body, failed := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "cancel", "email_id": id}); failed || body["status"] != "cancelled" {
		t.Errorf("cancel = %v", body)
	}
	refused(map[string]any{"action": "cancel", "email_id": id}, "không có bản nháp")
	later(time.Minute)
	if body, _ := call(owner(), agents.ToolEmailCustomer, map[string]any{"action": "send", "email_id": id}); body["status"] != "nothing_sent" || len(box.sent) != 1 {
		t.Errorf("sent after it was dropped: %v", body)
	}

	// What nobody agreed to does not stay.
	if body, failed := call(owner(), agents.ToolEmailCustomer, draft("S001", "drive:"+driveCatalogue)); failed {
		t.Fatalf("draft = %v", body)
	}
	countKept := func() (n int64) {
		db.DB.Model(&models.CustomerEmailFile{}).Joins("JOIN customer_emails e ON e.id = customer_email_files.email_id").Where("e.tenant_id = ?", f.tenant).Count(&n)
		return n
	}
	engine.CleanupCustomerEmails(dongNghiepClock())
	before := countKept()
	if engine.CleanupCustomerEmails(dongNghiepClock().Add(2 * time.Hour)); before == 0 || countKept() != 0 {
		t.Errorf("kept files: %d, then %d", before, countKept())
	}
}

// In given work the approver finds the Google Drive file among the task's own.
func TestCustomerEmailDriveTaskMySQL(t *testing.T) {
	f := newProposalFixture(t)
	drive, links := useCompanyDrive(t)
	box := &customerMailbox{}
	SetAgentTasks(agenttask.Toolbox{Mailer: box, Proposer: AssistantProposals(f.cfg)}, nil)
	if err := db.DB.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND ma = ?", f.tenant, "S001 - Huy").Update("email", "huy@shop.vn").Error; err != nil {
		t.Fatal(err)
	}
	f.agent = f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Viết mail", map[string]any{"tools": []string{agents.ToolEmailCustomer}}), http.StatusOK)["id"].(string)
	links["link000000001"] = "PK gia"
	with := func(ids ...string) map[string]any {
		return map[string]any{"customer_code": "S001", "subject": "Catalogue", "body": "Gửi anh.", "file_ids": ids}
	}
	root := func(id string) models.AgentTask {
		t.Helper()
		var task models.AgentTask
		if err := db.DB.Where("id = ?", id).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		return task
	}

	// It looks, and the task goes on to propose.
	id := f.give(t)
	f.runOnce(t, id, func(call taskToolCall, _ []string) {
		text, failed := call(agents.ToolEmailCustomer, map[string]any{"action": "drive", "query": "catalogue"})
		if failed || !strings.Contains(text, `"drive:`+driveCatalogue) || agenttask.HoldsGivenFiles(root(id)) {
			t.Fatalf("drive = %s", text)
		}
		for range 2 { // proposed again: the task keeps one copy
			if text, failed := call(agents.ToolEmailCustomer, with("drive:"+driveCost)); !failed || !strings.Contains(text, "chưa được Google Drive cho xem") {
				t.Errorf("a file the giver may not have: %s", text)
			}
		}
		if text, failed := call(agents.ToolEmailCustomer, with("drive:"+driveCatalogue, "https://drive.google.com/file/d/link000000001/view")); failed {
			t.Fatalf("propose = %s", text)
		}
	})
	if q := f.held(t, id); !strings.Contains(q.Text, "Catalogue LS2.pdf (1 KB, Google Drive, sửa 12/11/2026)") || !strings.Contains(q.Text, "https://drive.google.com/file/d/link000000001/view") {
		t.Errorf("the approver reads %s", q.Text)
	}
	files, err := agenttask.Store{DB: db.DB}.Files(t.Context(), f.tenant, id)
	if err != nil || len(files) != 2 {
		t.Fatalf("files of the task = %+v, %v", files, err)
	}
	drive.data[driveCatalogue] = "khác"
	if text := f.approve(t, id); !strings.Contains(text, "Đã gửi mail") || len(box.sent) != 1 || len(box.sent[0].Files) != 2 || string(box.sent[0].Files[0].Data) != "%PDF ls2" {
		t.Errorf("approved: %q %+v", text, box.sent)
	}

	// What not everyone may open makes the task its giver's alone.
	drive.closed = nil
	id = f.give(t)
	f.propose(t, id, agents.ToolEmailCustomer, with("drive:"+driveCost))
	if !agenttask.HoldsGivenFiles(root(id)) {
		t.Error("colleagues read a file Google Drive does not show them")
	}
}
