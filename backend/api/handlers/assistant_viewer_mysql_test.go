package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/imagefit"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// sees has the workspace's image model answer with what answer makes of each
// request, at usd a call.
func (f *taskERPFixture) sees(t *testing.T, usd float64, answer func(request string) (status int, text string)) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(body) > imagefit.RelayBytes {
			t.Errorf("a request of %d bytes", len(body))
		}
		status, text := answer(string(body))
		raw, _ := json.Marshal(text)
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"model":"fixture-vision","choices":[{"message":{"content":%s}}],"usage":{"prompt_tokens":900,"completion_tokens":50,"cost":%v}}`, raw, usd)
	}))
	t.Cleanup(server.Close)
	for key, value := range map[string]string{
		engine.AITaskModelSettingPrefix + engine.PromptImageReader: `{"provider":"openai","model":"fixture-vision"}`,
		ai.ProviderBaseURLSettingKey("openai"):                     server.URL,
		ai.ProviderAPIKeySettingKey("openai"):                      "fixture-key",
	} {
		if err := db.DB.Where("tenant_id = ? AND setting_key = ?", f.tenant, key).Delete(&models.AppSetting{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := agentTaskToolbox
	agentTaskToolbox.Viewer = AssistantViewer{Config: f.cfg}
	t.Cleanup(func() { agentTaskToolbox = previous })
}

// scanPDF is a PDF of pages without any text.
func scanPDF(pages int) string {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[")
	for i := range pages {
		fmt.Fprintf(&b, "%d 0 R ", 3+i)
	}
	fmt.Fprintf(&b, "]/Count %d>>endobj\n", pages)
	for i := range pages {
		fmt.Fprintf(&b, "%d 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]>>endobj\n", 3+i)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\n%%%%EOF\n", 3+pages)
	return b.String()
}

type lookResult struct {
	Error, Message string
	Pages          int
	Next           int `json:"next_page"`
	Seen           []struct {
		Page        int
		Text, Error string
	}
}

// A photo and a scan are looked at by the image model, within the budget of
// the work and on its account.
func TestAssistantLooksAtPicturesMySQL(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm is not installed")
	}
	f := personalFixture(t)
	var lock sync.Mutex
	var asked []string
	f.sees(t, 0.1, func(request string) (int, string) {
		lock.Lock()
		defer lock.Unlock()
		asked = append(asked, request)
		return http.StatusOK, "Phiếu thu 1.500.000"
	})
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", nil), http.StatusOK)["id"].(string)
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 60, 40))); err != nil {
		t.Fatal(err)
	}
	code, out := f.send(t, "user-1", "member", personalGrant, map[string]any{"agent_id": mine, "goal": "Đọc phiếu", "budget_usd": 0.55},
		givenFile{"phiếu.PNG", photo.String()}, givenFile{"bản scan.pdf", scanPDF(5)})
	if code != http.StatusCreated {
		t.Fatalf("give = %d %v", code, out)
	}
	id := out["task"].(map[string]any)["id"].(string)
	files, err := AgentTaskStore().Files(t.Context(), f.tenant, id)
	if err != nil || len(files) != 2 || files[0].Name != "phiếu.png" || files[0].ContentType != "image/png" {
		t.Fatalf("files = %+v, %v", files, err)
	}
	f.runTask(t, id, func(call taskToolCall, _ []string) {
		look := func(args map[string]any) (got lookResult, failed bool) {
			t.Helper()
			text, failed := call(agents.ToolReadFile, args)
			if err := json.Unmarshal([]byte(text), &got); err != nil {
				t.Fatalf("%v: %s", args, text)
			}
			return got, failed
		}
		got, failed := look(map[string]any{"file_id": files[0].ID, "look": "Tổng tiền là bao nhiêu?"})
		if failed || got.Pages != 1 || got.Next != 0 || len(got.Seen) != 1 || got.Seen[0].Text != "Phiếu thu 1.500.000" {
			t.Errorf("the photo = %+v", got)
		}
		if len(asked) != 1 || !strings.Contains(asked[0], "Câu hỏi: Tổng tiền là bao nhiêu?") || !strings.Contains(asked[0], "data:image/jpeg;base64,") || !strings.Contains(asked[0], "cho trợ lý đang làm việc") {
			t.Errorf("the model was asked %.300q", asked)
		}
		if got, failed = look(map[string]any{"file_id": files[1].ID, "page": 9}); !failed || got.Error != "file_unreadable" || !strings.Contains(got.Message, "không có trang") {
			t.Errorf("a page that is not there = %+v", got)
		}
		got, failed = look(map[string]any{"file_id": files[1].ID})
		if failed || got.Pages != 5 || got.Next != 4 || len(got.Seen) != 3 || got.Seen[2].Page != 3 || got.Seen[2].Text == "" {
			t.Errorf("the scan = %+v", got)
		}
		got, failed = look(map[string]any{"file_id": files[1].ID, "page": 5, "pages": 3})
		if failed || got.Next != 0 || len(got.Seen) != 1 || got.Seen[0].Page != 5 {
			t.Errorf("its last page = %+v", got)
		}
		// 0.50 of 0.55 is spent: one more look, then none.
		if got, failed = look(map[string]any{"file_id": files[1].ID, "page": 4}); failed {
			t.Errorf("a look within the budget = %+v", got)
		}
		if got, failed = look(map[string]any{"file_id": files[1].ID, "page": 4}); !failed || !strings.Contains(got.Message, "chi phí tối đa") || len(asked) != 6 {
			t.Errorf("a look over the budget = %+v after %d calls", got, len(asked))
		}
		root, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
		if err != nil || root.SpentUSD < 0.599 || root.SpentUSD > 0.601 {
			t.Errorf("spent %v, %v", root.SpentUSD, err)
		}
	})
	var logged []models.AIUsageLog
	if err := db.DB.Where("tenant_id = ? AND task = ?", f.tenant, engine.PromptAssistantFileReader).Find(&logged).Error; err != nil || len(logged) != 6 {
		t.Errorf("%d looks are in the cost logs, %v", len(logged), err)
	}
}

// An image model that fails says so to the assistant, without its details.
func TestAssistantLookFailsMySQL(t *testing.T) {
	f := personalFixture(t)
	f.sees(t, 0.1, func(string) (int, string) { return http.StatusBadRequest, "secret detail" })
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", nil), http.StatusOK)["id"].(string)
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 60, 40))); err != nil {
		t.Fatal(err)
	}
	code, out := f.send(t, "user-1", "member", personalGrant, map[string]any{"agent_id": mine, "goal": "Đọc phiếu"}, givenFile{"a.png", photo.String()})
	if code != http.StatusCreated {
		t.Fatalf("give = %d %v", code, out)
	}
	id := out["task"].(map[string]any)["id"].(string)
	files, _ := AgentTaskStore().Files(t.Context(), f.tenant, id)
	f.runTask(t, id, func(call taskToolCall, _ []string) {
		if text, failed := call(agents.ToolReadFile, map[string]any{"file_id": files[0].ID}); !failed || !strings.Contains(text, "thử lại sau") || strings.Contains(text, "secret") {
			t.Errorf("a look that failed = %s", text)
		}
	})
}
