package handlers

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// promptPage is the AI Engine page of one company, over MySQL.
type promptPage struct {
	t      *testing.T
	tenant string
	router *gin.Engine
}

func openPromptPage(t *testing.T) promptPage {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	page := promptPage{t: t, tenant: pkg.NewUUID(), router: gin.New()}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", page.tenant).Delete(&models.AppSetting{})
		db.DB = saved
	})
	gin.SetMode(gin.TestMode)
	page.router.Use(func(c *gin.Context) {
		c.Set("tenant_id", page.tenant)
		c.Set("tenant_role", "owner")
		c.Next()
	})
	page.router.GET("/prompts", ListTaskPrompts)
	page.router.PUT("/prompts/:key", SaveTaskPrompt)
	page.router.POST("/mcp/erp/:tenantId", ERPMCP)
	return page
}

func (p promptPage) send(method, path string, body any, header http.Header) string {
	p.t.Helper()
	code, text := p.request(method, path, body, header)
	if code != http.StatusOK {
		p.t.Fatalf("%s %s = %d: %s", method, path, code, text)
	}
	return text
}

func (p promptPage) refused(key, value string) {
	p.t.Helper()
	if code, text := p.request(http.MethodPut, "/prompts/"+key, gin.H{"value": value}, nil); code != http.StatusBadRequest || !strings.Contains(text, "prompt_missing_required") {
		p.t.Errorf("saving %q = %d: %s", value, code, text)
	}
}

func (p promptPage) request(method, path string, body any, header http.Header) (int, string) {
	raw, _ := json.Marshal(body)
	request := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	request.Header = header.Clone()
	if request.Header == nil {
		request.Header = http.Header{}
	}
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	p.router.ServeHTTP(response, request)
	return response.Code, response.Body.String()
}

func (p promptPage) save(key, value string) {
	p.t.Helper()
	p.send(http.MethodPut, "/prompts/"+key, gin.H{"value": value}, nil)
}

func (p promptPage) view(key string) taskPromptView {
	p.t.Helper()
	var list struct {
		Data []taskPromptView `json:"data"`
	}
	if err := json.Unmarshal([]byte(p.send(http.MethodGet, "/prompts", nil, nil)), &list); err != nil {
		p.t.Fatal(err)
	}
	return list.Data[slices.IndexFunc(list.Data, func(v taskPromptView) bool { return v.Key == key })]
}

// Each tool text, edited on the AI Engine page, is what the bots of that
// company read about the tools it words, on every surface that lists them, and
// about no other tool. Back to the default, they read what they read before.
func TestToolTextEditsReachTheBotsMySQL(t *testing.T) {
	page := openPromptPage(t)
	const mark = "[sửa thử]"
	// The texts that are in the prompt of a turn, beside a description or alone.
	inPrompts := []string{engine.PromptToolRouting, engine.PromptToolIncomingStock, engine.PromptToolPromotionsStaff, engine.PromptToolPromotionsPublic, engine.PromptToolSePayGuide}
	for _, prompt := range engine.TaskPrompts() {
		if strings.HasPrefix(prompt.Key, "tool_rules_") {
			inPrompts = append(inPrompts, prompt.Key)
		}
	}
	before := toolTextSurfaces(t, page.tenant)
	for _, prompt := range engine.TaskPrompts() {
		if prompt.Kind != engine.TaskKindTool {
			continue
		}
		page.save(prompt.Key, prompt.Instructions+" "+mark)
		after := toolTextSurfaces(t, page.tenant)
		page.save(prompt.Key, "")

		var changed []string
		for _, surface := range slices.Sorted(maps.Keys(before)) {
			for i, tool := range after[surface] {
				was := before[surface][i]
				if tool == was {
					continue
				}
				changed = append(changed, tool.Name)
				if strings.HasPrefix(surface, "prompt/") {
					if !slices.Contains(inPrompts, prompt.Key) {
						t.Errorf("%s changed the rules of %s", prompt.Key, surface)
					}
					continue
				}
				if !slices.Contains(prompt.DescribesTools, tool.Name) || strings.Replace(tool.Description, " "+mark, "", 1) != was.Description || tool.Schema != was.Schema {
					t.Errorf("%s: %s of %s reads\n%s\nit was\n%s", prompt.Key, tool.Name, surface, tool.Description, was.Description)
				}
			}
		}
		if len(changed) == 0 {
			t.Errorf("%s: no bot reads the edit", prompt.Key)
		}
		if slices.Contains(inPrompts, prompt.Key) {
			continue
		}
		for _, name := range prompt.DescribesTools {
			if !slices.Contains(changed, name) {
				t.Errorf("%s: the bots with %s do not read the edit", prompt.Key, name)
			}
		}
	}
	for surface, tools := range toolTextSurfaces(t, page.tenant) {
		if !slices.Equal(tools, before[surface]) {
			t.Errorf("%s is not what it was before the edits", surface)
		}
	}
}

// The same through the MCP endpoint: the company's bots read its edit, another
// company's do not.
func TestToolTextEditIsServedByMCPMySQL(t *testing.T) {
	page := openPromptPage(t)
	other := pkg.NewUUID()
	now := time.Now()
	for _, tenant := range []string{page.tenant, other} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: "pub-" + tenant, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", other).Delete(&models.AppSetting{}) })
	described := func(tenant string) string {
		var listed struct {
			Result struct {
				Tools []erpMCPTool `json:"tools"`
			} `json:"result"`
		}
		body := page.send(http.MethodPost, "/mcp/erp/"+tenant, gin.H{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, http.Header{"X-Agent-Token": {"pub-" + tenant}})
		if err := json.Unmarshal([]byte(body), &listed); err != nil {
			t.Fatal(err)
		}
		return listed.Result.Tools[slices.IndexFunc(listed.Result.Tools, func(tool erpMCPTool) bool { return tool.Name == "find_customer" })].Description
	}
	standard := engine.DefaultToolText(engine.PromptToolFindCustomer, nil)
	page.save(engine.PromptToolFindCustomer, "Tìm khách theo tên.")
	if got := described(page.tenant); got != "Tìm khách theo tên." {
		t.Errorf("after the edit the bot reads %q", got)
	}
	if got := described(other); got != standard {
		t.Errorf("another company's bot reads %q", got)
	}
	page.save(engine.PromptToolFindCustomer, "")
	if got := described(page.tenant); got != standard {
		t.Errorf("back to the default the bot reads %q", got)
	}
}

// An edit saved before the app kept its default goes on as it is and shows no
// notice. Once the default changes, the page shows the old one until the
// company keeps its text or takes the new default.
func TestChangedDefaultIsShownMySQL(t *testing.T) {
	page := openPromptPage(t)
	const key, edit = engine.PromptDeliveryTool, "Tra bảng kê, không có thì tra vận đơn."
	prompt, _ := engine.LookupTaskPrompt(key)
	now := time.Now()
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: page.tenant, SettingKey: prompt.SettingKey(), ValuePlain: edit, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	expect := func(step, value, changed string) {
		t.Helper()
		if view := page.view(key); view.Value != value || view.Customized != (value == edit) || view.ChangedBase != changed {
			t.Errorf("%s: the page shows %q, customized %t, changed base %q", step, view.Value, view.Customized, view.ChangedBase)
		}
		if got := engine.TaskPromptInstructions(page.tenant, key); got != value {
			t.Errorf("%s: the bot reads %q", step, got)
		}
	}
	expect("saved by an older version", edit, "")
	for range 2 { // every start of the app
		if err := engine.NoteTaskPromptBases(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	expect("after the update", edit, "")
	if base := getPlainSetting(page.tenant, prompt.BaseKey()); base != strings.TrimSpace(prompt.Instructions) {
		t.Fatalf("noted default = %q", base)
	}

	older := func() {
		t.Helper()
		if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", page.tenant, prompt.BaseKey()).Update("value_plain", "Bản gốc cũ.").Error; err != nil {
			t.Fatal(err)
		}
		if err := engine.NoteTaskPromptBases(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	older()
	expect("the default changed", edit, "Bản gốc cũ.")
	page.save(key, edit)
	expect("the company kept its text", edit, "")
	// A text that lacks a part the app gained since can be kept too, and only
	// as it is: the bot reads the part after it.
	const tool, short = engine.PromptToolInventoryLine, "Tra tồn cả dòng {ten_dong}."
	words, _ := engine.LookupTaskPrompt(tool)
	for _, row := range [][2]string{{words.SettingKey(), short}, {words.BaseKey(), "Bản gốc cũ."}} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: page.tenant, SettingKey: row[0], ValuePlain: row[1], CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	page.save(tool, short)
	if view := page.view(tool); view.Value != short || view.ChangedBase != "" {
		t.Errorf("kept without the new part: %+v", view)
	}
	if got := engine.LoadToolTexts(t.Context(), page.tenant).Text(tool, nil); !strings.HasPrefix(got, "Tra tồn cả dòng (line_name") || !strings.HasSuffix(got, "\nKho hệ thống đang đọc: 1.KHO-TONG") {
		t.Errorf("the bot reads %q", got)
	}
	page.refused(tool, "Tra tồn dòng {ten_dong}.")
	page.save(tool, "")
	older()
	// An edit the app took over as its default leaves nothing to choose.
	if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", page.tenant, prompt.SettingKey()).Update("value_plain", prompt.Instructions).Error; err != nil {
		t.Fatal(err)
	}
	if view := page.view(key); view.ChangedBase != "" {
		t.Errorf("the edit is the new default, yet the page asks: %q", view.ChangedBase)
	}
	page.save(key, "")
	expect("the company took the default", prompt.Instructions, "")
	var left int64
	db.DB.Model(&models.AppSetting{}).Where("tenant_id = ?", page.tenant).Count(&left)
	if left != 0 {
		t.Errorf("%d settings left", left)
	}
}

// The rule of a turn that may only reconcile KiotViet stands in its prompt.
func TestKiotVietRuleEditReachesTheTurnMySQL(t *testing.T) {
	page := openPromptPage(t)
	prompt := func() string {
		t.Helper()
		var read string
		flow := sePayFixtureFlow(func(_ context.Context, _, _, _, _, _, _, _, _, _, prompt string) (engine.LangflowResult, error) {
			read = prompt
			return engine.LangflowResult{Text: "Dạ."}, nil
		})
		grant := personalZaloDirectGrant{flow: engine.LangflowConfig{APIURL: "http://flow.test", PublicFlowID: "flow"}, flowID: "flow", prompt: "nền", kiotViet: true, skipStockPick: true}
		if _, _, err := grant.run(t.Context(), flow, models.Channel{TenantID: page.tenant}, personalZaloChatbotRequest{TenantID: page.tenant, Text: "đối soát"}); err != nil {
			t.Fatal(err)
		}
		return read
	}
	rule, _ := engine.LookupTaskPrompt(engine.PromptToolKiotVietRule)
	before := prompt()
	if !strings.Contains(before, " "+engine.DefaultToolText(rule.Key, nil)) {
		t.Fatalf("the turn reads %s", before)
	}
	page.save(rule.Key, rule.Instructions+" [sửa thử]")
	if after := prompt(); after != strings.Replace(before, engine.DefaultToolText(rule.Key, nil), engine.DefaultToolText(rule.Key, nil)+" [sửa thử]", 1) {
		t.Errorf("with the edit the turn reads %s", after)
	}
}
