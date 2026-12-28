package browseragent

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type Site struct {
	EntryURL string              `json:"entry_url"`
	Actions  map[string][]string `json:"actions,omitempty"`
}

type Grant struct {
	Enabled bool     `json:"enabled"`
	Runtime string   `json:"runtime"`
	Entries []string `json:"entries"`
	Tools   []string `json:"tools"`
	FlowID  string   `json:"flow_id"`
	// Logins are the saved website sign-ins the agent may use.
	Logins []string `json:"logins,omitempty"`
}

type Settings struct {
	Grants        map[string]map[string]Grant  `json:"grants,omitempty"`
	MaxTokens     int                          `json:"-"`
	MaxSeconds    int                          `json:"-"`
	Sites         map[string][]Site            `json:"sites"`
	LangflowFlows map[string]map[string]string `json:"langflow_flows,omitempty"`
	// OpenSites lets the person who starts a task choose any public HTTPS
	// website. A website the task reaches later waits for a person's approval.
	OpenSites map[string]bool `json:"open_sites,omitempty"`
}

func ParseSettings(raw string) (Settings, error) {
	var settings Settings
	if strings.TrimSpace(raw) == "" {
		return settings, nil
	}
	if decodeObject(raw, &settings) != nil || len(settings.Sites) == 0 {
		return settings, errors.New("browser tasks require configured tenant sites")
	}
	for tenant, sites := range settings.Sites {
		if !localID(tenant) || len(sites) == 0 {
			return settings, errors.New("invalid browser task tenant")
		}
		for _, site := range sites {
			_, ok := configuredPage(site.EntryURL)
			if !ok {
				return settings, errors.New("invalid browser task entry URL")
			}
			for page, actions := range site.Actions {
				_, valid := configuredPage(page)
				if !valid || len(actions) == 0 {
					return settings, errors.New("invalid browser task action page")
				}
				for _, action := range actions {
					if !interactionTool(action) {
						return settings, errors.New("invalid browser task action tool")
					}
				}
			}
		}
	}
	for tenant, flows := range settings.LangflowFlows {
		if len(settings.Sites[tenant]) == 0 {
			return settings, errors.New("flow configured without browser sites")
		}
		for agent, flow := range flows {
			if !localID(agent) || !localID(flow) {
				return settings, errors.New("invalid browser task agent or flow ID")
			}
		}
	}
	return settings, nil
}

func localID(s string) bool {
	return len(s) > 0 && len(s) <= 64 && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) == -1
}

func configuredPage(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		!strings.ContainsAny(raw, " \\") && len(raw) <= 2048 && !sensitivePage(u)
}

func (s Settings) AllowsEntry(tenant, entry string) bool {
	return slices.ContainsFunc(s.Sites[tenant], func(site Site) bool { return site.EntryURL == entry })
}

// OpenEntry reports whether a person may start a task on this page although
// it is not a configured entry. The page's website becomes the task's first
// approved website.
func (s Settings) OpenEntry(tenant, entry string) bool {
	_, ok := PageOrigin(entry)
	return ok && s.OpenSites[tenant]
}

// A browser inserts "/" for an empty HTTPS path. Keep the remainder exact,
// including static query parameters and fragment routes.
func browserPage(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" {
		u.Path = "/"
		return u.String()
	}
	return raw
}

func (s Settings) AllowsAction(task models.BrowserTask, page, tool string) bool {
	grant := s.Grants[task.TenantID][task.AgentID]
	if !grant.Enabled || grant.Runtime != task.Runtime || !slices.Contains(grant.Tools, tool) {
		return false
	}
	// With open websites, the agent's own tool list and a person's approval of
	// each action replace the per-page action list.
	if s.OpenSites[task.TenantID] && s.AllowsTask(task) && taskAllowsPage(task, page) {
		return true
	}
	if !slices.Contains(grant.Entries, task.EntryURL) {
		return false
	}
	for _, site := range s.Sites[task.TenantID] {
		if site.EntryURL != task.EntryURL {
			continue
		}
		for allowed, tools := range site.Actions {
			if browserPage(allowed) == browserPage(page) && slices.Contains(tools, tool) {
				return true
			}
		}
	}
	return false
}

func ArtifactDirectory(base string, task models.BrowserTask) string {
	if !filepath.IsAbs(base) || !localID(task.TenantID) || !localID(task.ID) {
		return ""
	}
	return filepath.Join(base, task.TenantID, task.ID)
}

func (s Settings) AllowsAgent(tenant string, agent agents.Agent) bool {
	grant := s.Grants[tenant][agent.ID]
	return agent.IsActive && grant.Enabled && grant.Runtime == agent.Runtime &&
		(agent.Runtime == agents.RuntimeNative || agent.Runtime == agents.RuntimeLangflow && localID(grant.FlowID))
}

func (s Settings) ResolveModel(cfg *config.Config) func(context.Context, models.BrowserTask) (Model, error) {
	client := engine.NewBrowserLangflowClient(cfg)
	return func(ctx context.Context, task models.BrowserTask) (Model, error) {
		if !s.AllowsTask(task) {
			return nil, errors.New("browser task site is unavailable")
		}
		agent, err := agents.GetAgent(ctx, task.TenantID, task.AgentID)
		if err != nil || !s.AllowsAgent(task.TenantID, agent) || agent.Runtime != task.Runtime {
			return nil, errors.New("browser task agent is unavailable")
		}
		if agent.Runtime == agents.RuntimeNative {
			n, err := native.TenantModels(cfg)(ctx, task.TenantID, agent.Provider, agent.Model)
			if err != nil {
				return nil, err
			}
			return NativeModel{Caller: n.Client, Provider: n.Provider, Model: n.Model}, nil
		}
		flow := s.Grants[task.TenantID][agent.ID].FlowID
		lf, err := engine.LoadBrowserLangflowConfig(ctx, task.TenantID, cfg)
		if err != nil {
			return nil, err
		}
		if engine.ValidateBrowserFlow(ctx, task.TenantID, flow, lf) != nil || strings.EqualFold(flow, agent.LangflowFlowID) {
			return nil, errors.New("browser tasks require a dedicated Langflow flow")
		}
		return LangflowModel{Call: func(ctx context.Context, input string) (engine.LangflowResult, error) {
			return client.RunBrowserDecision(ctx, lf.APIURL, lf.APIKey, flow, input)
		}}, nil
	}
}

func (s Settings) FilterTools(task models.BrowserTask, tools []ai.ToolSpec) []ai.ToolSpec {
	result := make([]ai.ToolSpec, 0, len(tools))
	grant := s.Grants[task.TenantID][task.AgentID]
	open := s.OpenSites[task.TenantID] && s.AllowsTask(task)
	for _, tool := range tools {
		if tool.Name == "browser_snapshot" || tool.Name == "browser_navigate" ||
			open && interactionTool(tool.Name) && slices.Contains(grant.Tools, tool.Name) {
			result = append(result, tool)
			continue
		}
		for _, site := range s.Sites[task.TenantID] {
			if site.EntryURL != task.EntryURL {
				continue
			}
			for page := range site.Actions {
				if s.AllowsAction(task, page, tool.Name) {
					result = append(result, tool)
					break
				}
			}
		}
	}
	return result
}
