package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func (a BrowserTaskAPI) current(ctx context.Context, tenant string) (browseragent.Settings, error) {
	if a.Policies == nil {
		return a.Settings, nil
	}
	return a.Policies.Current(ctx, tenant)
}

func configError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"error": "browser_configuration", "message": message})
}

func (a BrowserTaskAPI) savePolicy(c *gin.Context, p *browseragent.Policy) bool {
	saved, err := a.Policies.Save(c.Request.Context(), middleware.GetTenantID(c), *p)
	if errors.Is(err, browseragent.ErrVersion) {
		configError(c, 409, err.Error())
		return false
	}
	if err != nil {
		configError(c, 500, "Không lưu được cấu hình trình duyệt.")
		return false
	}
	*p = saved
	return true
}

func (a BrowserTaskAPI) settings(c *gin.Context) {
	tenant := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	policy, err := a.Policies.Load(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	status, healthErr := a.Client.Health(ctx)
	var keys browseragent.Keys
	if a.Browsers != nil {
		if keys, err = a.Browsers.Keys(ctx, tenant); err != nil {
			browserTaskError(c, err)
			return
		}
	}
	if c.Request.Method == http.MethodPut {
		var next browseragent.Policy
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
		if c.ShouldBindJSON(&next) != nil {
			configError(c, 400, "Cấu hình không hợp lệ.")
			return
		}
		if next.Enabled && healthErr != nil {
			configError(c, 503, "Dịch vụ trình duyệt trên máy chủ chưa phản hồi. Thử lại sau, hoặc tắt Trình duyệt MCP rồi lưu.")
			return
		}
		if next.Enabled && status.RemoteOnly && !keys.Any() {
			configError(c, 400, "Hãy lưu key Steel hoặc Kitesurf trước khi bật Trình duyệt MCP.")
			return
		}
		if next.Vendor == "" {
			next.Vendor = policy.Vendor // a page loaded before this choice existed
		}
		if next.Enabled && !status.RemoteAuth && keys.Vendor(next.Vendor) == browseragent.VendorKitesurf {
			configError(c, 400, runnerWithoutKitesurf)
			return
		}
		origins := status.Origins
		if keys.Any() {
			// A vendor opens the websites of each task. The runner's own list
			// applies only to its own Chromium.
			origins = next.Origins()
		}
		if err := next.Validate(origins, status.TaskOrigins); err != nil {
			configError(c, 400, err.Error())
			return
		}
		// Only the agent endpoint may grant access. Removing a site also removes its grants.
		next.Grants = policy.Grants
		for id, g := range next.Grants {
			g.Entries = slices.DeleteFunc(g.Entries, func(entry string) bool {
				return !slices.ContainsFunc(next.Sites, func(site browseragent.Site) bool { return site.EntryURL == entry })
			})
			if len(g.Entries) == 0 && !next.OpenSites {
				g.Enabled = false
			}
			next.Grants[id] = g
		}
		if !a.savePolicy(c, &next) {
			return
		}
		policy = next
	}
	var health any
	if healthErr == nil {
		health = gin.H{"active": status.Active, "parked": status.Parked, "capacity": status.Capacity, "parked_capacity": status.ParkedCapacity, "task_origins": status.TaskOrigins}
	}
	var steel, kitesurf any
	if a.Browsers != nil {
		steel = gin.H{"has_key": keys.Steel != "", "required": healthErr == nil && status.RemoteOnly}
		kitesurf = gin.H{"has_key": keys.Kitesurf.Set()}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"version": policy.Version, "enabled": policy.Enabled, "max_tokens": policy.MaxTokens, "max_seconds": policy.MaxSeconds, "open_sites": policy.OpenSites, "sites": policy.Sites, "health": health, "steel": steel, "kitesurf": kitesurf, "vendor": keys.Vendor(policy.Vendor)})
}

func (a BrowserTaskAPI) grant(c *gin.Context) {
	tenant, id := middleware.GetTenantID(c), c.Param("agentId")
	ctx := c.Request.Context()
	agent, err := agents.GetAgent(ctx, tenant, id)
	action := "r"
	if c.Request.Method == http.MethodPut {
		action = "w"
	}
	if err != nil || !browserAgentAllowed(c, agent, action) {
		configError(c, 404, "Không tìm thấy agent.")
		return
	}
	p, err := a.Policies.Load(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	grant := p.Grants[id]
	if grant.Runtime != agent.Runtime {
		grant = browseragent.Grant{Runtime: agent.Runtime}
	}
	if c.Request.Method == http.MethodPut {
		var input struct {
			Version string `json:"version"`
			browseragent.Grant
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
		if c.ShouldBindJSON(&input) != nil {
			configError(c, 400, "Quyền trình duyệt không hợp lệ.")
			return
		}
		grant = input.Grant
		if err := p.ValidateGrant(agent, grant); err != nil {
			configError(c, 400, err.Error())
			return
		}
		if err := a.checkLogins(ctx, tenant, &grant); err != nil {
			if errors.Is(err, errDuplicateLogin) {
				configError(c, 400, "Mỗi website chỉ chọn một đăng nhập cho agent.")
				return
			}
			browserTaskError(c, err)
			return
		}
		if grant.Enabled && agent.Runtime == agents.RuntimeLangflow {
			lf, err := engine.LoadBrowserLangflowConfig(ctx, tenant, a.Config)
			if err != nil || lf.APIURL == "" {
				configError(c, 400, "Kiểm tra URL và API key Langflow trong AI Engines.")
				return
			}
			if err := engine.ValidateBrowserFlow(ctx, tenant, grant.FlowID, lf); err != nil {
				configError(c, 400, "Dùng URL và API key riêng của tenant trong AI Engines, cùng Flow ID riêng cho trình duyệt.")
				return
			}
		}
		if agent.Runtime == agents.RuntimeNative {
			grant.FlowID = ""
		}
		p.Version = input.Version
		p.Grants[id] = grant
		if !a.savePolicy(c, &p) {
			return
		}
	}
	logins, err := a.loginOptions(c)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	grant.Logins = slices.DeleteFunc(slices.Clone(grant.Logins), func(id string) bool {
		return !slices.ContainsFunc(logins, func(login gin.H) bool { return login["id"] == id })
	})
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"logins": append([]string{}, grant.Logins...), "login_options": logins, "version": p.Version, "enabled": grant.Enabled, "runtime": agent.Runtime, "entries": append([]string{}, grant.Entries...), "tools": append([]string{}, grant.Tools...), "flow_id": grant.FlowID, "sites": p.Sites, "tenant_enabled": p.Enabled, "open_sites": p.OpenSites})
}

func (a BrowserTaskAPI) test(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	tenant, id := middleware.GetTenantID(c), c.Param("agentId")
	var input struct {
		Entry string `json:"entry_url"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if c.ShouldBindJSON(&input) != nil {
		configError(c, 400, "Chọn trang bắt đầu.")
		return
	}
	settings, err := a.current(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	agent, err := agents.GetAgent(ctx, tenant, id)
	if err != nil || !browserAgentAllowed(c, agent, "w") {
		configError(c, 404, "Không tìm thấy agent.")
		return
	}
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: id, Runtime: agent.Runtime, EntryURL: input.Entry}
	if !settings.AllowsTask(task) {
		configError(c, 403, "Hãy bật quyền và lưu trang cho agent trước khi kiểm tra.")
		return
	}
	model, err := settings.ResolveModel(a.Config)(ctx, task)
	if err != nil {
		configError(c, 400, "Không khởi tạo được model. Kiểm tra agent, API key và Flow ID.")
		return
	}
	session, err := a.open(ctx, task)
	var setup browseragent.SetupError
	if errors.As(err, &setup) {
		steelError(c, err)
		return
	}
	if errors.Is(err, playwright.ErrCapacity) {
		configError(c, 429, "Runner đang bận. Vui lòng thử lại.")
		return
	}
	if err != nil {
		configError(c, 503, "Không mở được trình duyệt. Vui lòng thử lại.")
		return
	}
	defer session.Close()
	tools, err := session.ListTools(ctx)
	if err != nil {
		configError(c, 502, "Không đọc được danh sách công cụ MCP.")
		return
	}
	args, _ := json.Marshal(map[string]string{"url": input.Entry})
	result, err := session.CallTool(ctx, "browser_navigate", args)
	if err != nil || result.IsError {
		configError(c, 502, "Không mở được trang bắt đầu. Kiểm tra các miền chuyển hướng và proxy.")
		return
	}
	page, allowed, err := browseragent.Probe(ctx, session, tools, model, settings, task)
	if err != nil {
		configError(c, 502, err.Error())
		return
	}
	c.JSON(200, gin.H{"ok": true, "page": page, "interaction_allowed": allowed})
}

// open starts the browser for a connection test, the way a task gets one.
func (a BrowserTaskAPI) open(ctx context.Context, task models.BrowserTask) (browseragent.Browser, error) {
	lease := playwright.Lease{TenantID: task.TenantID, TaskID: task.ID, LeaseID: "1", Origins: browseragent.TaskOrigins(task)}
	if a.Browsers != nil {
		return a.Browsers.Open(ctx, task, lease)
	}
	return a.Client.Open(ctx, lease)
}

func (a BrowserTaskAPI) list(c *gin.Context) {
	ctx := c.Request.Context()
	tenant := middleware.GetTenantID(c)
	settings, err := a.current(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	agentsList, err := agents.ListAgents(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	options := []gin.H{}
	var visibleIDs []string
	for _, agent := range agentsList {
		if !browserAgentAllowed(c, agent, "r") {
			continue
		}
		visibleIDs = append(visibleIDs, agent.ID)
		if !settings.AllowsAgent(tenant, agent) {
			continue
		}
		var entries []string
		for _, entry := range settings.Grants[tenant][agent.ID].Entries {
			if settings.AllowsEntry(tenant, entry) {
				entries = append(entries, entry)
			}
		}
		open := settings.OpenSites[tenant]
		if len(entries) > 0 || open {
			options = append(options, gin.H{"agent_id": agent.ID, "entries": entries, "open_sites": open})
		}
	}
	var rows []models.BrowserTask
	query := a.Store.DB.WithContext(ctx)
	if !middleware.HasTenantPermission(c, models.PermSalesAgentManagement, "r") {
		query = query.Where("agent_id IN ?", visibleIDs)
	}
	err = query.Select("id", "agent_id", "runtime", "goal", "status", "entry_url", "error_code", "created_at", "updated_at").
		Where("tenant_id = ?", tenant).Order("status IN ('waiting_for_human','needs_review') DESC, updated_at DESC, id").Limit(100).Find(&rows).Error
	if err != nil {
		browserTaskError(c, err)
		return
	}
	tasks := []gin.H{}
	for _, t := range rows {
		tasks = append(tasks, gin.H{"id": t.ID, "agent_id": t.AgentID, "runtime": t.Runtime, "goal": t.Goal, "status": t.Status, "entry_url": t.EntryURL, "error_code": t.ErrorCode, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"tasks": tasks, "agents": options})
}

func (a BrowserTaskAPI) review(c *gin.Context) {
	var input struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if c.ShouldBindJSON(&input) != nil || input.Decision != "acknowledge" || strings.TrimSpace(input.Note) == "" || len([]rune(input.Note)) > 160 {
		configError(c, 400, "Nhập kết quả kiểm tra, tối đa 160 ký tự.")
		return
	}
	if _, err := a.accessibleTask(c, "w"); err != nil {
		browserTaskError(c, err)
		return
	}
	err := a.Store.Acknowledge(c.Request.Context(), middleware.GetTenantID(c), c.Param("taskId"), middleware.GetUserID(c), strings.TrimSpace(input.Note))
	if err != nil {
		browserTaskError(c, err)
		return
	}
	c.Status(204)
}
