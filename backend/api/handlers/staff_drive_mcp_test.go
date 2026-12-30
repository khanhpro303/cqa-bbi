package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// staffDriveGrant is the turn of a staff member's own chat on personal Zalo with
// an agent that has search_drive ticked, changed by edit.
func staffDriveGrant(tenant, channel, zalo string, edit func(*engine.GroupPermissionContext)) *engine.GroupPermissionContext {
	p := &engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPrivate, AgentKey: "noi-bo",
		AgentTools: []string{agents.ToolSearchDrive, knowledgeMCPToolName}, ChannelID: channel, ZaloUserID: zalo, PersonalZalo: true}
	if edit != nil {
		edit(p)
	}
	return p
}

// Only a staff member's own chat with an agent it is ticked on has search_drive.
func TestStaffDriveTurn(t *testing.T) {
	type grant = engine.GroupPermissionContext
	oa := func(p *grant) {
		p.PersonalZalo, p.StaffID, p.WebDealerPromotionOAStaffID = false, "staff", "staff"
	}
	for name, c := range map[string]struct {
		edit func(*grant)
		want bool
	}{
		"personal Zalo": {nil, true},
		"an OA":         {oa, true},
		"the console": {func(p *grant) {
			*p = grant{TenantID: "t", AgentType: "private", AgentKey: "a", AgentTools: p.AgentTools, StaffUserID: "u", DryRun: true}
		}, true},
		"a customer":                     {func(p *grant) { p.AgentType = agents.TierPublic }, false},
		"a group":                        {func(p *grant) { p.GroupChat = true }, false},
		"a Zalo group":                   {func(p *grant) { p.ZaloGroupID = "g" }, false},
		"an OA group":                    {func(p *grant) { oa(p); p.ZaloGroupID = "g" }, false},
		"an OA sender unchecked":         {func(p *grant) { oa(p); p.WebDealerPromotionOAStaffID = "" }, false},
		"an OA sender not staff":         {func(p *grant) { oa(p); p.StaffID, p.WebDealerPromotionOAStaffID = "", "" }, false},
		"another company":                {func(p *grant) { p.TenantID = "other" }, false},
		"without it ticked":              {func(p *grant) { p.AgentTools = []string{knowledgeMCPToolName} }, false},
		"without an agent":               {func(p *grant) { p.AgentKey = "" }, false},
		"a task":                         {func(p *grant) { p.AgentTaskID = "task" }, false},
		"the in-app chat":                {func(p *grant) { p.AppChatTurnID = "turn" }, false},
		"an Internbot draft":             {func(p *grant) { p.Simulate = true }, true},
		"an Internbot draft for a group": {func(p *grant) { p.Simulate, p.GroupChat, p.ZaloGroupID = true, true, "g" }, false},
		"nobody":                         {func(p *grant) { p.ZaloUserID = "" }, false},
		"the console as a channel":       {func(p *grant) { p.DryRun, p.StaffUserID = true, "u" }, false},
	} {
		p := staffDriveGrant("t", "c", "1", c.edit)
		if got := staffDriveTurn("t", p.AgentType, p); got != c.want {
			t.Errorf("%s = %t", name, got)
		}
	}
	if staffDriveTurn("t", agents.TierPrivate, nil) || staffDriveTurn("t", agents.TierPublic, staffDriveGrant("t", "c", "1", nil)) {
		t.Error("served without a grant, or to the token of the customer bot")
	}
}

// Someone who may also train the vault has one tool to search it, as in the app.
func TestSecondBrainAsksSearchDrive(t *testing.T) {
	for _, listed := range []bool{true, false} {
		tools := askSearchDrive(secondBrainTools(true), listed)
		if read := tools[0].Description; strings.Contains(read, engine.ToolBrainAskApp) != listed || strings.Contains(read, engine.ToolBrainAskZalo) == listed || !strings.Contains(read, "sent_files") {
			t.Errorf("search_drive listed %t: %s", listed, read)
		}
	}
}

// Through the MCP server both runtimes use: staff in their own Zalo chat find
// what everyone who works here may read, and nobody finds anything else.
func TestGoogleDriveSearchOnZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	personal, _ := personalZaloStaffChat(t, f)
	SetAgentTasks(agenttask.Toolbox{Drive: drivekb.New(&config.Config{})}, nil) // no vector store: by words
	tables := []any{&models.AIAgent{}, &models.KnowledgeDocument{}, &models.KnowledgeChunk{}, &models.KnowledgeDocumentImage{}, &models.KnowledgeAccessTag{}, &models.DriveKnowledgeSource{}, &models.DriveKnowledgeFile{}, &models.DriveKnowledgeChunk{}, &models.InternalWorkStaffProfile{}}
	if err := db.DB.AutoMigrate(append(tables, &models.GoogleIdentity{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetAgentTasks(agenttask.Toolbox{}, nil)
		for _, table := range append(tables, &models.CRMGroup{}) {
			db.DB.Unscoped().Where("tenant_id = ?", f.tenant).Delete(table)
		}
	})
	create := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: "ai_agent_erp_token_public", ValuePlain: "public-token-" + f.tenant})
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	rpc := func(p *engine.GroupPermissionContext, method string, params any) string {
		t.Helper()
		permission, err := engine.SignPermissionToken(*p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+f.tenant, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", p.AgentType+"-token-"+f.tenant)
		req.Header.Set("X-Permission-Token", permission)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", method, res.Code, res.Body)
		}
		return res.Body.String()
	}
	listed := func(p *engine.GroupPermissionContext) map[string]string {
		t.Helper()
		var out struct {
			Result struct{ Tools []erpMCPTool }
		}
		if err := json.Unmarshal([]byte(rpc(p, "tools/list", nil)), &out); err != nil {
			t.Fatal(err)
		}
		tools := map[string]string{}
		for _, tool := range out.Result.Tools {
			tools[tool.Name] = tool.Description
		}
		return tools
	}
	search := func(p *engine.GroupPermissionContext, args map[string]any) string {
		t.Helper()
		return rpc(p, "tools/call", map[string]any{"name": agents.ToolSearchDrive, "arguments": args})
	}
	staff := staffDriveGrant(f.tenant, personal.ID, "99112", nil)
	if tools := listed(staff); len(tools) == 0 || tools[agents.ToolSearchDrive] != "" {
		t.Errorf("before a folder is connected the turn has %v", tools)
	}

	create(&models.DriveKnowledgeSource{TenantID: f.tenant, Enabled: true, MaxFileKB: 1024})
	create(&[]models.KnowledgeAccessTag{
		{TenantID: f.tenant, Tag: "noi-bo", Audience: models.AccessInternal},
		{TenantID: f.tenant, Tag: "mua-hang", Audience: models.AccessDepartment, Departments: models.KnowledgeTagList{"mua hàng"}},
	})
	// The staff member may read the closed note in the app.
	create(&models.InternalWorkStaffProfile{TenantID: f.tenant, UserID: "user-2", Department: "Mua hàng"})
	now := time.Now()
	for id, note := range map[string][3]string{"phong": {"Cơ cấu", "noi-bo", "Công ty có 7 phòng ban"}, "gia": {"Giá nhập", "mua-hang", "Giá nhập phòng ban mua hàng 1 triệu"}} {
		create(&models.DriveKnowledgeFile{TenantID: f.tenant, FileID: id, Name: note[0] + ".md", Path: note[0] + ".md", Title: note[0], MD5: "a", TagsMD5: "a", LoadedMD5: "a",
			Version: id, ModifiedAt: now, AccessTags: models.KnowledgeTagList{note[1]}, LiveTags: models.KnowledgeTagList{note[1]}, LoadedAt: &now, ChunkCount: 1})
		create(&models.DriveKnowledgeChunk{ID: pkg.NewUUID(), TenantID: f.tenant, FileID: id, Version: id, Heading: note[0], Content: note[2], CreatedAt: now})
	}
	var oaStaff models.ZaloWhitelist
	if err := db.DB.Where("tenant_id = ? AND channel_id = ? AND user_id = ?", f.tenant, f.channel, "user-2").Take(&oaStaff).Error; err != nil {
		t.Fatal(err)
	}
	onOA := func(p *engine.GroupPermissionContext) {
		p.ChannelID, p.ZaloUserID, p.PersonalZalo, p.StaffID, p.WebDealerPromotionOAStaffID = f.channel, oaStaff.ZaloUserID, false, oaStaff.ID, oaStaff.ID
	}
	console := func(p *engine.GroupPermissionContext) {
		p.ChannelID, p.ZaloUserID, p.PersonalZalo, p.StaffUserID, p.DryRun = "", "", false, "user-2", true
	}
	ask := map[string]any{"query": "phòng ban"}
	for name, p := range map[string]*engine.GroupPermissionContext{
		"personal Zalo": staff, "Internbot": staffDriveGrant(f.tenant, personal.ID, "99112", func(p *engine.GroupPermissionContext) { p.Simulate = true }), "OA": staffDriveGrant(f.tenant, "", "", onOA), "console": staffDriveGrant(f.tenant, "", "", console),
	} {
		tools := listed(p)
		if !strings.Contains(tools[agents.ToolSearchDrive], "mở cho mọi nhân viên") || !strings.Contains(tools[knowledgeMCPToolName], "tìm tiếp bằng search_drive") {
			t.Errorf("%s: tools %v", name, tools)
		}
		if got := search(p, ask); !strings.Contains(got, "7 phòng ban") || strings.Contains(got, "1 triệu") || strings.Contains(got, "Giá nhập") {
			t.Errorf("%s found %s", name, got)
		}
		// Asked for by its name or its ID, a closed note is as if it were not there.
		for _, args := range []map[string]any{{"query": "giá nhập mua hàng"}, {"note_id": "gia"}} {
			if got := search(p, args); strings.Contains(got, "1 triệu") || !strings.Contains(got, "Hỏi CQA") {
				t.Errorf("%s, %v: %s", name, args, got)
			}
		}
	}

	// The guide about documents ends at the chatbot's. The line that sends the
	// bot on comes after it, and only where the turn has the tool.
	guided := staffDriveGrant(f.tenant, personal.ID, "99112", func(p *engine.GroupPermissionContext) {
		p.AgentGuideID, p.TurnID = pkg.NewUUID(), pkg.NewUUID()
		p.AgentTools = append(p.AgentTools, agents.ToolReadAgentPlaybook)
	})
	create(&models.AIAgent{ID: guided.AgentGuideID, TenantID: f.tenant, Key: guided.AgentKey, Name: "Trợ lý nội bộ", Audience: agents.AudienceStaff, Runtime: agents.RuntimeLangflow,
		Tools: `["search_drive","search_knowledge"]`, KnowledgeTags: "[]", Options: "{}", IsActive: true, CreatedAt: now, UpdatedAt: now})
	document := map[string]any{"name": knowledgeMCPToolName, "arguments": map[string]any{"query": "phòng ban"}}
	answer := rpc(guided, "tools/call", document)
	guide, line := strings.LastIndex(answer, "/huong_dan_nghiep_vu"), strings.LastIndex(answer, "tìm tiếp bằng search_drive")
	if guide < 0 || line < guide {
		t.Errorf("search_knowledge answers %s", answer)
	}
	unticked := staffDriveGrant(f.tenant, personal.ID, "99112", func(p *engine.GroupPermissionContext) { p.AgentTools = []string{knowledgeMCPToolName} })
	if answer := rpc(unticked, "tools/call", document); strings.Contains(answer, agents.ToolSearchDrive) {
		t.Errorf("without the tool search_knowledge answers %s", answer)
	}

	// Nobody else has it, whatever their token says it may use.
	create(&models.CRMGroup{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: personal.ID, ZaloGroupID: "5001", Name: "Nội bộ", BotInternal: true, CreatedAt: now, UpdatedAt: now})
	type grant = engine.GroupPermissionContext
	refused := func(name string, edit func(*grant)) {
		t.Helper()
		p := staffDriveGrant(f.tenant, personal.ID, "99112", edit)
		if got := search(p, ask); strings.Contains(got, "7 phòng ban") || strings.Contains(got, "1 triệu") {
			t.Errorf("%s reached a note: %s", name, got)
		}
	}
	for name, edit := range map[string]func(*grant){
		"a customer":              func(p *grant) { p.AgentType = agents.TierPublic },
		"a group":                 func(p *grant) { p.GroupChat, p.ZaloGroupID = true, "5001" },
		"an OA message unchecked": func(p *grant) { onOA(p); p.WebDealerPromotionOAStaffID = "" },
		"a task":                  func(p *grant) { p.AgentTaskID = "task" },
	} {
		refused(name, edit)
		if name == "a task" {
			continue // an agent's tasks are never signed with it (Agent.TaskTools)
		}
		if tools := listed(staffDriveGrant(f.tenant, personal.ID, "99112", edit)); tools[agents.ToolSearchDrive] != "" {
			t.Errorf("%s is offered it", name)
		}
	}
	// A turn signed as staff for someone who is not, or is no longer, on the list.
	refused("a stranger", func(p *grant) { p.ZaloUserID = "99999" })
	refused("staff of another channel", func(p *grant) { p.ZaloUserID = oaStaff.ZaloUserID })
	refused("someone else's staff record", func(p *grant) { p.StaffID = oaStaff.ID })
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, "99112").Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	refused("staff whose access was withdrawn", nil)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.channel).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	refused("staff on a channel that is off", onOA)

	if !slices.Contains((agents.Agent{OwnerUserID: "user-2", Tools: []string{agents.ToolSearchDrive}}).TaskTools(), agents.ToolSearchDrive) {
		t.Error("a personal assistant lost it")
	}
}
