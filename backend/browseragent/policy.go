package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const policyKey = "browser_tasks_policy"

var ErrVersion = errors.New("Cấu hình đã thay đổi. Hãy tải lại trước khi lưu.")

type Policy struct {
	Version    string `json:"version"`
	Enabled    bool   `json:"enabled"`
	MaxTokens  int    `json:"max_tokens"`
	MaxSeconds int    `json:"max_seconds"`
	OpenSites  bool   `json:"open_sites"`
	// Vendor is the browser vendor for tasks without a saved sign-in. Empty
	// means the one the company has a key for, and Steel when it has both.
	Vendor string           `json:"vendor,omitempty"`
	Sites  []Site           `json:"sites"`
	Grants map[string]Grant `json:"grants"`
}

type Policies struct {
	DB       *gorm.DB
	Defaults Settings
}

func (p Policies) Load(ctx context.Context, tenant string) (Policy, error) {
	var row models.AppSetting
	err := p.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenant, policyKey).Take(&row).Error
	if err == nil {
		var current Policy
		if json.Unmarshal([]byte(row.ValuePlain), &current) != nil || current.Grants == nil {
			return Policy{}, errors.New("invalid stored browser configuration")
		}
		return current, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return Policy{}, err
	}
	sites := p.Defaults.Sites[tenant]
	cfg := Policy{Enabled: len(sites) > 0, OpenSites: p.Defaults.OpenSites[tenant], MaxTokens: maxTokens, MaxSeconds: int(taskDuration.Seconds()), Sites: append([]Site{}, sites...), Grants: map[string]Grant{}}
	for id, g := range p.Defaults.Grants[tenant] {
		g.Entries = slices.Clone(g.Entries)
		cfg.Grants[id] = g
	}
	// Preserve explicit legacy Langflow mappings. Native agents require opt-in.
	for id, flow := range p.Defaults.LangflowFlows[tenant] {
		if _, ok := cfg.Grants[id]; ok {
			continue
		}
		g := Grant{Enabled: true, Runtime: agents.RuntimeLangflow, FlowID: flow}
		for _, site := range sites {
			g.Entries = append(g.Entries, site.EntryURL)
			for _, tools := range site.Actions {
				for _, tool := range tools {
					if !slices.Contains(g.Tools, tool) {
						g.Tools = append(g.Tools, tool)
					}
				}
			}
		}
		cfg.Grants[id] = g
	}
	return cfg, nil
}

// Serialize edits from the two settings screens and reject stale forms.
func (p Policies) Save(ctx context.Context, tenant string, policy Policy) (Policy, error) {
	err := p.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.AppSetting
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key = ?", tenant, policyKey).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if policy.Version != "" {
				return ErrVersion
			}
			row = models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: policyKey}
		} else if err != nil {
			return err
		} else {
			var stored Policy
			if json.Unmarshal([]byte(row.ValuePlain), &stored) != nil || stored.Version != policy.Version {
				return ErrVersion
			}
		}
		policy.Version = uuid.NewString()
		raw, err := json.Marshal(policy)
		if err != nil {
			return err
		}
		if len(raw) > 64000 {
			return errors.New("browser settings too large")
		}
		row.ValuePlain = string(raw)
		return tx.Save(&row).Error
	})
	return policy, err
}

// MoveGrant keeps an agent's browser permission when the agent moves to
// another runtime: a permission counts only on the runtime it names. The
// flow id stays stored for a move back to Langflow; native does not read it.
func (p Policies) MoveGrant(ctx context.Context, tenant, agentID, runtime string) error {
	const attempts = 3 // another settings screen may save in between
	for attempt := 1; ; attempt++ {
		policy, err := p.Load(ctx, tenant)
		if err != nil {
			return err
		}
		grant, ok := policy.Grants[agentID]
		if !ok || grant.Runtime == runtime {
			return nil
		}
		grant.Runtime = runtime
		policy.Grants = maps.Clone(policy.Grants)
		policy.Grants[agentID] = grant
		if _, err = p.Save(ctx, tenant, policy); !errors.Is(err, ErrVersion) || attempt == attempts {
			return err
		}
	}
}

func (p Policy) Settings(tenant string) Settings {
	s := Settings{MaxTokens: p.MaxTokens, MaxSeconds: p.MaxSeconds}
	if p.Enabled {
		s.Sites = map[string][]Site{tenant: p.Sites}
		s.Grants = map[string]map[string]Grant{tenant: p.Grants}
		s.OpenSites = map[string]bool{tenant: p.OpenSites}
	}
	return s
}

func (p Policies) Current(ctx context.Context, tenant string) (Settings, error) {
	policy, err := p.Load(ctx, tenant)
	return policy.Settings(tenant), err
}

func (s Settings) AllowsTask(task models.BrowserTask) bool {
	if !s.OpenSites[task.TenantID] && len(TaskOrigins(task)) > 1 {
		return false
	}
	g := s.Grants[task.TenantID][task.AgentID]
	if !g.Enabled || g.Runtime != task.Runtime {
		return false
	}
	return slices.Contains(g.Entries, task.EntryURL) && s.AllowsEntry(task.TenantID, task.EntryURL) || s.OpenEntry(task.TenantID, task.EntryURL)
}

func sensitivePage(u *url.URL) bool {
	for _, raw := range []string{u.RawQuery, u.Fragment} {
		if _, value, ok := strings.Cut(raw, "?"); ok {
			raw = value
		}
		values, err := url.ParseQuery(raw)
		if err != nil {
			return true
		}
		for key := range values {
			switch strings.ToLower(key) {
			case "code", "token", "access_token", "id_token", "refresh_token", "password", "api_key", "key", "session", "secret", "authorization":
				return true
			}
		}
	}
	return false
}

// Origins lists the websites of the configured pages.
func (p Policy) Origins() []string {
	var origins []string
	for _, site := range p.Sites {
		for _, page := range append(slices.Collect(maps.Keys(site.Actions)), site.EntryURL) {
			if u, ok := configuredPage(page); ok && !slices.Contains(origins, "https://"+u.Host) {
				origins = append(origins, "https://"+u.Host)
			}
		}
	}
	return origins
}

// Validate checks a policy against the runner. origins are the websites every
// browser may reach; perTask reports whether the runner can also open the
// websites approved for one task.
func (p Policy) Validate(origins []string, perTask bool) error {
	if p.MaxTokens < 1000 || p.MaxTokens > maxTokens || p.MaxSeconds < 30 || p.MaxSeconds > int(taskDuration.Seconds()) {
		return errors.New("Giới hạn mỗi tác vụ từ 1.000 đến 40.000 token và 30 đến 600 giây.")
	}
	if !slices.Contains([]string{"", VendorSteel, VendorKitesurf}, p.Vendor) {
		return errors.New("Nhà cung cấp trình duyệt không hợp lệ.")
	}
	if len(p.Sites) > 32 || p.Enabled && len(p.Sites) == 0 && !p.OpenSites {
		return errors.New("Hãy chọn từ 1 đến 32 trang bắt đầu.")
	}
	if p.Enabled && p.OpenSites && !perTask {
		return errors.New("Runner chưa hỗ trợ mở website theo từng tác vụ. Hãy cập nhật browser-mcp-runner.")
	}
	seen := map[string]bool{}
	for _, site := range p.Sites {
		if seen[site.EntryURL] || len(site.Actions) > 32 {
			return errors.New("Trang bắt đầu bị trùng hoặc có quá 32 trang thao tác.")
		}
		seen[site.EntryURL] = true
		pages := []string{site.EntryURL}
		for page, tools := range site.Actions {
			if len(tools) == 0 {
				return errors.New("Chọn thao tác được phép cho từng trang.")
			}
			for _, tool := range tools {
				if !interactionTool(tool) {
					return errors.New("Thao tác trình duyệt không hợp lệ.")
				}
			}
			pages = append(pages, page)
		}
		for _, page := range pages {
			u, ok := configuredPage(page)
			if !ok {
				return errors.New("Dùng URL HTTPS đầy đủ, không kèm thông tin đăng nhập hoặc token.")
			}
			if p.Enabled && !slices.Contains(origins, "https://"+u.Host) {
				return errors.New("Tên miền chưa được cấp phép trên runner. Kiểm tra BROWSER_MCP_ALLOWED_ORIGINS.")
			}
		}
	}
	return nil
}

func (p Policy) ValidateGrant(agent agents.Agent, g Grant) error {
	if !g.Enabled {
		return nil
	}
	if g.Runtime != agent.Runtime || len(g.Entries) == 0 && !p.OpenSites {
		return errors.New("Lưu runtime của agent và chọn trang bắt đầu.")
	}
	if g.Runtime == agents.RuntimeLangflow && (!localID(g.FlowID) || strings.EqualFold(g.FlowID, agent.LangflowFlowID)) {
		return errors.New("Chọn một Flow ID riêng cho tác vụ trình duyệt.")
	}
	for _, entry := range g.Entries {
		if !slices.ContainsFunc(p.Sites, func(s Site) bool { return s.EntryURL == entry }) {
			return errors.New("Trang bắt đầu chưa được cấu hình trong AI Engines.")
		}
	}
	for _, tool := range g.Tools {
		if !interactionTool(tool) {
			return errors.New("Công cụ trình duyệt không hợp lệ.")
		}
	}
	return nil
}
