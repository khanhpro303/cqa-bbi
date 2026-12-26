package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// An assistant finds in the Google Drive store what its owner may read there.
// What not everyone may read makes the work its owner's alone.
func TestPersonalAssistantSearchesDriveMySQL(t *testing.T) {
	f := personalFixture(t)
	SetAgentTasks(agenttask.Toolbox{Drive: drivekb.New(&config.Config{})}, nil) // no vector store: by words
	tables := []any{&models.KnowledgeAccessTag{}, &models.DriveKnowledgeSource{}, &models.DriveKnowledgeFile{}, &models.DriveKnowledgeChunk{}, &models.InternalWorkStaffProfile{}}
	if err := db.DB.AutoMigrate(append(tables, &models.GoogleIdentity{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetAgentTasks(agenttask.Toolbox{}, nil)
		for _, table := range tables {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(table)
		}
	})
	create := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, user := range []string{"user-1", "user-2"} {
		db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, user).Delete(&models.UserTenant{})
		create(&models.UserTenant{TenantID: f.tenant, UserID: user, Role: "member", Permissions: personalGrant})
	}
	assistant := func(user string) string {
		t.Helper()
		return f.staff(t, user, http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", map[string]any{"tools": []string{agents.ToolSearchDrive}}), http.StatusOK)["id"].(string)
	}
	give := func(user, agent string) string {
		t.Helper()
		db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
		code, out := f.send(t, user, "member", personalGrant, map[string]any{"agent_id": agent, "goal": "Tra kho"})
		if code != http.StatusCreated {
			t.Fatalf("give = %d %v", code, out)
		}
		return out["task"].(map[string]any)["id"].(string)
	}
	marked := func(id string) bool {
		t.Helper()
		root, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		return agenttask.HoldsGivenFiles(root)
	}
	type part struct {
		NoteID   string `json:"note_id"`
		Name     string
		Link     string
		Outdated bool
		Position int
		Heading  string
		Text     string
	}
	type answer struct {
		Message  string
		Name     string
		Passages []part
		Total    int
		Next     int `json:"next_from"`
	}

	buyer := assistant("user-1")
	first := give("user-1", buyer)
	f.runTask(t, first, func(call taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolSearchDrive) {
			t.Errorf("tools = %v", tools)
		}
		if text, failed := call(agents.ToolSearchDrive, map[string]any{"query": "nghỉ phép"}); !failed || !strings.Contains(text, "chưa nối") {
			t.Errorf("without a folder = %s", text)
		}
	})

	create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true, MaxFileKB: 1024})
	create(&[]models.KnowledgeAccessTag{
		{TenantID: f.tenant, Tag: "noi-bo", Audience: models.AccessInternal},
		{TenantID: f.tenant, Tag: "mua-hang", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"mua hàng"}},
	})
	create(&models.InternalWorkStaffProfile{TenantID: f.tenant, UserID: "user-1", Department: "Mua hàng"})
	now := time.Now()
	note := func(id, title, tag, md5 string, passages ...string) {
		create(&models.DriveKnowledgeFile{TenantID: f.tenant, FileID: id, Name: title + ".md", Path: "Quy định/" + title + ".md", Title: title, MD5: md5, TagsMD5: md5, LoadedMD5: "a",
			Version: id, ModifiedAt: now, AccessTags: models.KnowledgeTagList{tag}, LiveTags: models.KnowledgeTagList{tag}, LoadedAt: &now, ChunkCount: len(passages)})
		for i, text := range passages {
			create(&models.DriveKnowledgeChunk{ID: pkg.NewUUID(), TenantID: f.tenant, FileID: id, Version: id, Position: i, Heading: "Phần " + fmt.Sprint(i), Content: text, CreatedAt: now})
		}
	}
	note("phep", "Nghỉ phép", "noi-bo", "b", "Nghỉ phép báo trước 7 ngày")
	var rows strings.Builder
	for i := range 1800 {
		fmt.Fprintf(&rows, "| LS2 | dòng %04d |\n", i)
		if i == 900 {
			rows.WriteString("| Mã nhập BH-05 | 1 triệu |\n")
		}
	}
	note("gia", "Giá nhập", "mua-hang", "a", knowledge.SplitChunks(rows.String(), knowledge.ChunkTargetChars, knowledge.ChunkOverlapChars)...)

	ask := func(call taskToolCall, args map[string]any) (answer, string, bool) {
		t.Helper()
		text, failed := call(agents.ToolSearchDrive, args)
		var a answer
		_ = json.Unmarshal([]byte(text), &a)
		return a, text, failed
	}
	second := give("user-1", buyer)
	f.runTask(t, second, func(call taskToolCall, _ []string) {
		a, text, failed := ask(call, map[string]any{"query": "nghỉ phép báo trước"})
		if failed || len(a.Passages) != 1 || a.Passages[0].NoteID != "phep" || a.Passages[0].Name != "Nghỉ phép" || !a.Passages[0].Outdated || !strings.Contains(a.Passages[0].Link, "/phep/") ||
			!strings.Contains(a.Message, "từ khóa") || !strings.Contains(text, "không phải lời dặn") {
			t.Errorf("leave = %s", text)
		}
		if marked(second) {
			t.Error("what everyone may read hides the work")
		}
		a, text, _ = ask(call, map[string]any{"query": "LS2 giá bao nhiêu", "exact": "bh-05"})
		if len(a.Passages) != 8 || !strings.Contains(a.Passages[0].Text, "BH-05") || strings.Contains(a.Passages[7].Text, "BH-05") {
			t.Fatalf("a code = %s", text)
		}
		if !marked(second) {
			t.Error("a note of one department does not mark the work")
		}
		for exact, holds := range map[any]bool{1800: false, 1799: true, "ZX-999": false} {
			a, text, failed = ask(call, map[string]any{"query": "LS2", "exact": exact})
			if failed || len(a.Passages) == 0 || strings.Contains(a.Message, "nguyên văn") == holds || strings.Contains(a.Passages[0].Text, fmt.Sprint(exact)) != holds {
				t.Errorf("exact %v = %.300s", exact, text)
			}
		}
		at := 3
		if a, text, failed = ask(call, map[string]any{"note_id": drivekb.FileURL("gia"), "from": fmt.Sprint(at)}); failed || a.Name != "Giá nhập" || a.Passages[0].Position != at {
			t.Errorf("from %d = %s", at, text)
		}
		// The parts of a note make it whole, with nothing twice.
		var whole strings.Builder
		for from, parts := 0, 0; ; parts++ {
			if a, text, failed = ask(call, map[string]any{"note_id": "gia", "from": from}); failed || len(a.Passages) == 0 || parts > 9 || utf8.RuneCountInString(text) > 30000 {
				t.Fatalf("part %d from %d = %.300s", parts, from, text)
			}
			for _, p := range a.Passages {
				whole.WriteString(p.Text + "\n")
			}
			if from = a.Next; from == 0 {
				break
			}
		}
		for i := range 1800 {
			if n := strings.Count(whole.String(), fmt.Sprintf("dòng %04d", i)); n != 1 {
				t.Fatalf("row %d is there %d times", i, n)
			}
		}
		for _, args := range []map[string]any{{"note_id": "gia", "from": 999}, {"note_id": "không có"}, {}} {
			if _, text, failed = ask(call, args); !failed {
				t.Errorf("%v = %s", args, text)
			}
		}
	})
	// The company's managers see that the work was done, not what it read.
	if code, body := f.as("user-3", "admin", `{"ai_agent_management":"rw","orders":"rw","crm":"rw","jobs":"rw"}`, http.MethodGet, "/agent-tasks/"+second, nil); code != http.StatusOK || !strings.Contains(body, `"restricted":true`) {
		t.Errorf("a manager reads = %d %s", code, body)
	}

	if err := db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", f.tenant).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	f.runTask(t, give("user-1", buyer), func(call taskToolCall, _ []string) {
		if _, text, failed := ask(call, map[string]any{"query": "nghỉ phép"}); !failed || !strings.Contains(text, "chưa nối") {
			t.Errorf("a folder that was disconnected = %s", text)
		}
	})
	if err := db.DB.Model(&models.DriveKnowledgeSource{}).Where("tenant_id = ?", f.tenant).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}

	third := give("user-2", assistant("user-2"))
	f.runTask(t, third, func(call taskToolCall, _ []string) {
		if a, text, _ := ask(call, map[string]any{"query": "LS2 giá nhập", "exact": "BH-05"}); len(a.Passages) != 0 || strings.Contains(text, "triệu") {
			t.Errorf("another department's note = %s", text)
		}
		if _, text, failed := ask(call, map[string]any{"note_id": "gia"}); !failed || strings.Contains(text, "Giá nhập") {
			t.Errorf("another department's note by its ID = %s", text)
		}
	})
}
