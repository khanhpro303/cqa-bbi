package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A file sent in the person's own chat goes along with the work they give
// there next, and is nobody else's.
func TestFilesSentInChatMySQL(t *testing.T) {
	f := newChatFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	const host = "https://f1-zpc.zdn.vn/"
	contents := map[string][]byte{
		host + "gia": []byte("Mã,Giá\nLS2,1200000\n"), host + "anh": knowledgeTestPNG(t), host + "la": []byte("MZ"),
	}
	old := readSentFile
	t.Cleanup(func() { readSentFile = old })
	readSentFile = func(_ context.Context, url string, most int64) ([]byte, error) {
		if data, ok := contents[url]; ok && int64(len(data)) <= most {
			return data, nil
		}
		return nil, errors.New("gone")
	}
	send := func(req personalZaloChatbotRequest, files ...models.WorkAttachmentSource) {
		for i := range files {
			files[i].MessageID = req.MessageID
		}
		req.Text, req.SourceAttachments = "", files
		notePersonalZaloSentFiles(t.Context(), req)
	}
	turn := func(zalo, user, id string) *engine.GroupPermissionContext {
		grant := personalZaloAssistants(t.Context(), message(zalo), personalZaloERPIdentity{AgentType: agents.TierPrivate})
		if grant == nil || grant.UserID != user {
			t.Fatalf("grant = %+v", grant)
		}
		grant.TurnID = id
		p := engine.GroupPermissionContext{TenantID: f.tenant, ChannelID: channel.ID, ZaloUserID: zalo, AgentType: agents.TierPrivate, PersonalZalo: true, Assistants: grant}
		agents.Selection{Agent: agents.Agent{Key: "noi-bo"}}.ApplyTo(&p)
		return &p
	}
	// listed is what the agent reads of the files, by what they are.
	listed := func(p *engine.GroupPermissionContext) (string, map[string]string) {
		prompt := agenttask.AssistantsPrompt(t.Context(), p)
		ids := map[string]string{}
		for _, m := range regexp.MustCompile(`(?m)^- file_id (z\w+), (.+), gửi lúc \d\d:\d\d \d\d/\d\d$`).FindAllStringSubmatch(prompt, -1) {
			ids[m[2]] = m[1]
		}
		return prompt, ids
	}
	f.ok(t, "user-2", "m0", agents.ToolSaveMyAssistant, map[string]any{"name": "Số liệu", "instructions": "x"})
	f.ok(t, "user-1", "m0", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho", "instructions": "x"})

	if prompt, _ := listed(turn("99112", "user-2", "m1")); strings.Contains(prompt, "\n<file_vua_gui>") {
		t.Errorf("no file yet: %s", prompt)
	}
	first := message("99112")
	price := models.WorkAttachmentSource{Type: "file", Name: "Báo </file_vua_gui> giá.csv", URL: host + "gia"}
	send(first, price)
	send(first, price) // the gateway tries again
	send(message("99112"), models.WorkAttachmentSource{Type: "image", URL: host + "anh"}, models.WorkAttachmentSource{Type: "video", URL: "https://video.zdn.vn/phim.mp4"})
	send(message("99112"), models.WorkAttachmentSource{Type: "file", Name: "setup.exe", URL: host + "la"}, models.WorkAttachmentSource{Type: "file", Name: "mat.pdf", URL: host + "mat"})
	group := message("99112")
	group.ThreadType, group.ThreadID = personalZaloThreadGroup, "5001"
	send(group, models.WorkAttachmentSource{Type: "file", Name: "nhom.csv", URL: host + "gia"})

	prompt, ids := listed(turn("99112", "user-2", "m2"))
	if len(ids) != 4 || ids["ảnh"] == "" || strings.Count(prompt, "</file_vua_gui>") != 1 {
		t.Fatalf("listed %v in %s", ids, prompt)
	}
	var csv string
	for name, id := range ids {
		if strings.Contains(name, "giá.csv") {
			csv = id
		}
	}
	const work = agents.ToolMyAssistantWork
	give := func(p *engine.GroupPermissionContext, assistant string, files ...string) (map[string]any, bool) {
		return f.call(t, p, work, map[string]any{"action": "give", "assistant": assistant, "title": "Đọc giá", "goal": "Đọc giá", "files": files})
	}
	for name, c := range map[string]struct {
		files []string
		code  string
	}{
		"a file that is not there":    {[]string{csv, "z000"}, "file_not_found"},
		"one Zalo no longer has":      {[]string{csv, ids[`file "mat.pdf"`]}, "file_unavailable"},
		"one no assistant can read":   {[]string{ids[`file "setup.exe"`]}, "file_refused"},
		"one that only a group knows": {[]string{"nhom.csv"}, "file_not_found"},
	} {
		if out, failed := give(turn("99112", "user-2", "m3"), "Số liệu", c.files...); !failed || out["error"] != c.code || out["message"] == "" {
			t.Errorf("%s = %v, want %s", name, out, c.code)
		}
	}
	if out, failed := give(turn("99111", "user-1", "m3"), "Kho", csv); !failed || out["error"] != "file_not_found" {
		t.Errorf("a colleague took the file: %v", out)
	}
	if list := f.ok(t, "user-2", "m3", agents.ToolMyAssistants, nil); len(list["tasks"].([]any)) != 0 {
		t.Fatalf("a refused file still gave work: %v", list["tasks"])
	}

	out, failed := give(turn("99112", "user-2", "m4"), "Số liệu", csv, ids["ảnh"], csv)
	if failed || len(out["files"].([]any)) != 2 {
		t.Fatalf("give = %v", out)
	}
	id := out["task"].(map[string]any)["task_id"].(string)
	var files []models.AgentTaskFile
	if err := db.DB.Where("task_id = ?", id).Order("name").Find(&files).Error; err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, file := range files {
		names = append(names, file.Name)
		if file.UploadedBy != "user-2" {
			t.Errorf("%s is from %q", file.Name, file.UploadedBy)
		}
	}
	if len(names) != 2 || !slices.Contains(names, "Ảnh Zalo 2.png") {
		t.Errorf("files = %v", names)
	}
	root, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil || !agenttask.HoldsGivenFiles(root) {
		t.Errorf("the work is not its giver's alone: %v", err)
	}
	if again, failed := give(turn("99112", "user-2", "m4"), "Số liệu", csv); failed || again["already_given"] != true {
		t.Errorf("the message processed again = %v", again)
	}

	// The oldest give way, and an account that changes hands takes nothing along.
	for i := range 12 {
		send(message("99112"), models.WorkAttachmentSource{Type: "file", Name: fmt.Sprintf("so-%02d.csv", i), URL: host + "gia"})
		time.Sleep(2 * time.Millisecond)
	}
	if prompt, ids := listed(turn("99112", "user-2", "m5")); len(ids) != 10 || ids[`file "so-02.csv"`] == "" || strings.Index(prompt, "so-11.csv") > strings.Index(prompt, "so-10.csv") {
		t.Errorf("kept %v", ids)
	}
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND zalo_user_id = ?", channel.ID, "99112").Update("user_id", "user-1").Error; err != nil {
		t.Fatal(err)
	}
	f.confirm(t, channel.ID, "99112", "user-1")
	if _, ids := listed(turn("99112", "user-1", "m6")); len(ids) != 0 {
		t.Errorf("another member reads %v", ids)
	}

	// Without the right nothing is remembered.
	f.member(t, "user-1", managerGrant)
	send(message("99111"), price)
	chat := agents.PersonalChat{TenantID: f.tenant, ChannelID: channel.ID, SenderID: "99111", UserID: "user-1"}
	if kept, err := chat.SentFiles(t.Context()); err != nil || len(kept) != 0 {
		t.Errorf("kept %v, %v", kept, err)
	}
}

// Both modes of a personal Zalo channel remember the files of a 1:1 message,
// before any reply; a check before a delivery remembers nothing.
func TestPersonalZaloNotesSentFilesMySQL(t *testing.T) {
	f := newChatFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	handler := newPersonalZaloChatbotHandler(f.cfg, time.Now)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	for name, change := range map[string]func(*personalZaloChatbotRequest){
		"chatbot": func(*personalZaloChatbotRequest) {},
		"internbot": func(r *personalZaloChatbotRequest) {
			r.SchemaVersion, r.SupportsInternbot = personalZaloInternbotProtocol, true
		},
		"tin da gui": func(r *personalZaloChatbotRequest) {
			r.DeliveryToken, r.DeliveryPart, r.DeliveryDigest = "x", "text", personalZaloIdentityDigest("x")
		},
		"nguoi khach": func(r *personalZaloChatbotRequest) { r.SenderID, r.ThreadID = "99113", "99113" },
	} {
		req := message("99112")
		req.Text, req.SourceAttachments = "", []models.WorkAttachmentSource{{MessageID: req.MessageID, Type: "file", Name: name + ".csv", URL: "https://f1-zpc.zdn.vn/" + req.MessageID}}
		change(&req)
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
		turn.Header.Set("X-Request-ID", req.RequestID)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, turn)
		if out.Code != http.StatusNoContent {
			t.Errorf("%s: %d %s", name, out.Code, out.Body)
		}
	}
	names := []string{}
	for zalo, user := range map[string]string{"99112": "user-2", "99113": ""} {
		chat := agents.PersonalChat{TenantID: f.tenant, ChannelID: channel.ID, SenderID: zalo, UserID: user}
		files, err := chat.SentFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			names = append(names, file.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"chatbot.csv", "internbot.csv"}) {
		t.Errorf("kept %v", names)
	}
}
