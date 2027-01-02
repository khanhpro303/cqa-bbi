package handlers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Specialist agents and the coordinator teams ("Bộ điều phối") that answer
// through each Zalo OA or personal Zalo account. See docs/admin/agents.md.

// agentSettingsResponse is the state of the tenant's AI Agents switch
// (package agentswitch).
type agentSettingsResponse struct {
	Enabled   bool `json:"enabled"`
	HasAgents bool `json:"has_agents"`
}

func agentSettings(ctx context.Context, tenantID string) (agentSettingsResponse, error) {
	list, err := agents.ListAgents(ctx, tenantID)
	if err != nil {
		return agentSettingsResponse{}, err
	}
	enabled, err := agents.Enabled(ctx, tenantID)
	if err != nil {
		return agentSettingsResponse{}, err
	}
	return agentSettingsResponse{Enabled: enabled, HasAgents: len(list) > 0}, nil
}

// GetAIAgentSettings returns whether the tenant's agents may work.
func GetAIAgentSettings(c *gin.Context) {
	out, err := agentSettings(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		agentServerError(c, "get settings", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// SaveAIAgentSettings turns the tenant's agents, and with them every bot, on
// or off. Turning on the first time makes the first two agents.
func SaveAIAgentSettings(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !switchAIAgents(c, *req.Enabled) {
		return
	}
	out, err := agentSettings(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		agentServerError(c, "get settings", err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// mayTurnAgentsOn is the grant that PUT /settings/ai-agents asks for: turning
// on makes the first agents and lets them answer every chat. Anyone who may
// edit AI Engines can still stop them, from the Dashboard.
func mayTurnAgentsOn(c *gin.Context) bool {
	return middleware.IsTenantManager(c) && middleware.HasTenantPermission(c, models.PermAIAgentManagement, "w") &&
		middleware.HasTenantPermission(c, models.PermAIEngines, "r")
}

// switchAIAgents stores the switch and logs who used it; false means the
// error response is written.
func switchAIAgents(c *gin.Context, enabled bool) bool {
	if enabled && !mayMakeFirstAgents(c) {
		return false
	}
	if err := agents.SetEnabled(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), enabled); err != nil {
		agentError(c, "set enabled", err)
		return false
	}
	state := "off"
	if enabled {
		state = "on"
	}
	logAgentActivity(c, "ai.agents_switched", "settings", agentswitch.SettingKey, "Agents "+state)
	return true
}

// mayMakeFirstAgents checks, before a workspace gets its first agents, that
// the default model they run on has an API key: without one the switch would
// look on and every chat stay silent. False means the response is written.
func mayMakeFirstAgents(c *gin.Context) bool {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	list, err := agents.ListAgents(ctx, tenantID)
	if err != nil {
		agentServerError(c, "list", err)
		return false
	}
	// Sales agents only work on missions, so they do not count as the first.
	if slices.ContainsFunc(list, func(a agents.Agent) bool { return a.Kind == "" }) {
		return true
	}
	model, err := engine.TenantDefaultAIModel(tenantID)
	if err != nil {
		agentServerError(c, "read the default model", err)
		return false
	}
	move, err := loadNativeMove()
	if err != nil {
		agentServerError(c, "read the configuration", err)
		return false
	}
	problem, err := move.modelProblem(ctx, tenantID, model.Provider, model.Model)
	if err != nil {
		agentServerError(c, "check the default model", err)
		return false
	}
	if problem != "" {
		agentError(c, "check the default model", nativeMoveRefused(problem))
		return false
	}
	return true
}

// GetChatbotStatus returns the AI Agents switch for the pages that show or
// depend on it, with the channels whose own bot is on: the ones that stop or
// start together with it.
func GetChatbotStatus(c *gin.Context) {
	tenantID, ctx := middleware.GetTenantID(c), c.Request.Context()
	active, err := agents.Enabled(ctx, tenantID)
	var channels []models.Channel
	if err == nil {
		err = db.DB.WithContext(ctx).Select("id", "name", "channel_type", "is_active", "auto_reply_enabled", "personal_zalo_auto_reply_enabled", "metadata").
			Where("tenant_id = ? AND channel_type IN ? AND is_active = ?", tenantID, agents.ChatChannelTypes, true).
			Order("name, id").Find(&channels).Error
	}
	if err != nil {
		log.Printf("[agents] read the AI Agents switch tenant=%s: %v", tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "settings_load_failed"})
		return
	}
	bots := []gin.H{}
	for _, ch := range channels {
		if bot := channelBot(ch); bot != "" {
			bots = append(bots, gin.H{"id": ch.ID, "name": ch.Name, "channel_type": ch.ChannelType, "bot": bot})
		}
	}
	c.JSON(http.StatusOK, gin.H{"active": active, "channels": bots})
}

// channelBot is the bot the channel's own switches turn on ("" for none):
// the chatbot, or Internbot on a personal Zalo account.
func channelBot(ch models.Channel) string {
	if channelAutoReplyEnabled(ch) {
		return personalZaloChatbotMode
	}
	if ch.ChannelType == "personal_zalo_import" {
		if bot, err := decodePersonalZaloInternbotConfig(ch.Metadata); err == nil && bot.Mode == personalZaloInternbotMode && bot.Enabled {
			return personalZaloInternbotMode
		}
	}
	return ""
}

// refuseWhileAgentsOff answers a request that only makes sense while AI
// Agents is on, such as turning a channel's bot on or giving an agent a task:
// it would look accepted and nothing would happen.
func refuseWhileAgentsOff(c *gin.Context) bool {
	on, err := agents.Enabled(c.Request.Context(), middleware.GetTenantID(c))
	switch {
	case err != nil:
		agentServerError(c, "read the AI Agents switch", err)
	case !on:
		agentsOffError(c)
	default:
		return false
	}
	return true
}

func agentsOffError(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{"error": "ai_agents_off", "message": "Agents AI đang tắt nên mọi bot dừng. Bật Agents AI trước rồi làm lại."})
}

// MigrateAIAgents makes the tenant's first two agents without turning them
// on, to edit and try them before.
func MigrateAIAgents(c *gin.Context) {
	if !mayMakeFirstAgents(c) {
		return
	}
	created, err := agents.EnsureDefaults(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c))
	if err != nil {
		agentError(c, "create the first agents", err)
		return
	}
	if created {
		logAgentActivity(c, "ai.agents_migrated", "ai_agent", "", "created=true")
	}
	c.JSON(http.StatusOK, gin.H{"created": created})
}

func agentRuntimes() []string {
	out := []string{agents.RuntimeLangflow}
	if agents.RuntimeAvailable(agents.RuntimeNative) {
		out = append(out, agents.RuntimeNative)
	}
	return out
}

// agentPermission is the permission group that governs agents (and teams)
// of a kind: Sales agents and the sales coordinator have their own.
func agentPermission(kind string) string {
	if kind == agents.KindSales {
		return models.PermSalesAgentManagement
	}
	return models.PermAIAgentManagement
}

// mayAccessAgentKind reports whether the user may read ("r") or change
// ("w") agents and teams of kind.
func mayAccessAgentKind(c *gin.Context, kind, action string) bool {
	return middleware.HasTenantPermission(c, agentPermission(kind), action)
}

func denyAgentKind(c *gin.Context) {
	c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
}

// ListAIAgents returns the tenant's agents without their prompts: only the
// kinds the user may see.
func ListAIAgents(c *gin.Context) {
	list, err := agents.ListAgents(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		agentServerError(c, "list", err)
		return
	}
	out := make([]agents.Agent, 0, len(list))
	for _, a := range list {
		if mayAccessAgentKind(c, a.Kind, "r") {
			out = append(out, a)
		}
	}
	c.JSON(http.StatusOK, gin.H{"agents": out})
}

// GetAIAgent returns one agent with its prompt.
func GetAIAgent(c *gin.Context) {
	a, err := agents.GetAgent(c.Request.Context(), middleware.GetTenantID(c), c.Param("agentId"))
	if err != nil {
		agentError(c, "get", err)
		return
	}
	if !mayAccessAgentKind(c, a.Kind, "r") {
		denyAgentKind(c)
		return
	}
	c.JSON(http.StatusOK, a)
}

// CreateAIAgent adds an agent.
func CreateAIAgent(c *gin.Context) { saveAIAgent(c, "") }

// UpdateAIAgent saves an agent; its key never changes.
func UpdateAIAgent(c *gin.Context) { saveAIAgent(c, c.Param("agentId")) }

func saveAIAgent(c *gin.Context, id string) {
	var in agents.Agent
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	in.ID = id
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	kind := strings.TrimSpace(in.Kind)
	runtime := "" // the saved agent's
	var oldModel engine.AITaskModel
	if id != "" {
		current, err := agents.GetAgent(ctx, tenantID, id)
		if err != nil {
			agentError(c, "get", err)
			return
		}
		kind, runtime = current.Kind, current.Runtime
		oldModel = engine.AITaskModel{Provider: current.Provider, Model: current.Model}
		// SaveAgent keeps both; the guide tool mapping reads the agent as saved.
		in.Key, in.Kind = current.Key, current.Kind
	}
	if !mayAccessAgentKind(c, kind, "w") {
		denyAgentKind(c)
		return
	}
	if strings.TrimSpace(in.Runtime) == "" {
		in.Runtime = cmp.Or(runtime, agents.RuntimeNative)
	}
	if err := checkAgentRuntime(ctx, tenantID, runtime, in); err != nil {
		agentError(c, "validate runtime", err)
		return
	}
	if runtime == agents.RuntimeLangflow && strings.TrimSpace(in.Runtime) == agents.RuntimeNative {
		if err := checkNativeAnswers(ctx, tenantID, in); err != nil {
			agentError(c, "check the move to native", err)
			return
		}
	}
	// Topics whose tools nobody picked are mapped by the tenant's AI.
	in = agents.PrepareAgentGuideTools(ctx, tenantID, in)
	saved, err := agents.SaveAgent(ctx, tenantID, middleware.GetUserID(c), in)
	if err != nil {
		agentError(c, "save", err)
		return
	}
	if oldModel != (engine.AITaskModel{Provider: saved.Provider, Model: saved.Model}) {
		engine.ForgetAIModelFailures(ctx, tenantID, oldModel)
	}
	action := "ai.agent_updated"
	if id == "" {
		action = "ai.agent_created"
	} else if saved.Runtime != runtime {
		if err := moveBrowserGrant(ctx, tenantID, saved.ID, saved.Runtime); err != nil {
			log.Printf("[agents] tenant=%s agent=%s: browser permission did not follow to %s: %v", tenantID, saved.ID, saved.Runtime, err)
		}
	}
	// Never log prompt text: a short hash shows that it changed.
	logAgentActivity(c, action, "ai_agent", saved.ID,
		fmt.Sprintf("%s tools=%s prompt=%s", saved.Key, strings.Join(saved.Tools, ","), shortHash(saved.SystemPrompt)))
	c.JSON(http.StatusOK, saved)
}

// checkAgentRuntime refuses settings the chat path cannot honour: a runtime
// that is not installed, a customer-facing agent on the staff flow (the AI
// Engine keeps those flows apart and so do agents), or a move to Langflow
// (previous is the saved agent's runtime, "" for a new one) when its flow
// does not answer: that agent would be silent.
func checkAgentRuntime(ctx context.Context, tenantID, previous string, a agents.Agent) error {
	runtime := strings.TrimSpace(a.Runtime)
	if !agents.RuntimeAvailable(runtime) {
		return &agents.ValidationError{Field: "runtime", Message: "runtime " + runtime + " chưa được cài đặt trên máy chủ"}
	}
	if runtime == agents.RuntimeLangflow && previous != agents.RuntimeLangflow {
		if err := checkLangflowAnswers(ctx, tenantID, a); err != nil {
			return err
		}
	}
	flowID := strings.TrimSpace(a.LangflowFlowID)
	audience := strings.TrimSpace(a.Audience)
	// A native agent keeps its flow id only for a way back.
	if runtime == agents.RuntimeNative || flowID == "" || audience == agents.AudienceStaff {
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, engine.LangflowSettingKeys...)
	if err != nil {
		return err
	}
	flow := engine.ResolveTenantLangflowConfig(settings, cfg)
	if flow.FlowID != "" && canonicalAIFlowID(flowID) == canonicalAIFlowID(flow.FlowID) {
		return &agents.ValidationError{Field: "langflow_flow_id", Message: "agent phục vụ khách không được chạy trên flow nội bộ"}
	}
	return nil
}

// checkLangflowAnswers makes sure the flows an agent would run on are there.
func checkLangflowAnswers(ctx context.Context, tenantID string, a agents.Agent) error {
	connection, _, err := loadAIFlowOwnership(ctx, tenantID)
	if err != nil {
		return err
	}
	customer, _ := connection.FlowFor(agents.TierPublic)
	staff, _ := connection.FlowFor(agents.TierPrivate)
	var flows []string
	switch own := strings.TrimSpace(a.LangflowFlowID); {
	case own != "":
		flows = []string{own}
	case strings.TrimSpace(a.Audience) == agents.AudienceStaff:
		flows = []string{staff}
	case strings.TrimSpace(a.Audience) == agents.AudienceCustomer:
		flows = []string{customer}
	default:
		flows = slices.Compact([]string{customer, staff})
	}
	for _, flow := range flows {
		if check := engine.CheckLangflowFlow(ctx, connection.APIURL, connection.APIKey, flow); !check.OK {
			log.Printf("[agents] tenant=%s: flow %q refused for an agent: %s %s", tenantID, flow, check.Problem, check.Detail)
			return &agents.ValidationError{Field: "runtime", Message: "Langflow không trả lời nên agent sẽ im lặng. Hãy cho agent chạy native."}
		}
	}
	return nil
}

// DeleteAIAgent removes an agent that no team uses.
func DeleteAIAgent(c *gin.Context) {
	id := c.Param("agentId")
	current, err := agents.GetAgent(c.Request.Context(), middleware.GetTenantID(c), id)
	if err != nil {
		agentError(c, "get", err)
		return
	}
	if !mayAccessAgentKind(c, current.Kind, "w") {
		denyAgentKind(c)
		return
	}
	if err := agents.DeleteAgent(c.Request.Context(), middleware.GetTenantID(c), id); err != nil {
		agentError(c, "delete", err)
		return
	}
	logAgentActivity(c, "ai.agent_deleted", "ai_agent", id, "")
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// ListAIAgentRevisions returns an agent's saved versions, newest first.
func ListAIAgentRevisions(c *gin.Context) {
	tenantID, id := middleware.GetTenantID(c), c.Param("agentId")
	ctx := c.Request.Context()
	current, err := agents.GetAgent(ctx, tenantID, id)
	if err != nil {
		agentError(c, "get", err)
		return
	}
	if !mayAccessAgentKind(c, current.Kind, "r") {
		denyAgentKind(c)
		return
	}
	revs, err := agents.ListRevisions(ctx, tenantID, id)
	if err != nil {
		agentServerError(c, "revisions", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"revisions": revs})
}

// ListAITeams returns the coordinator teams with members and channels.
func ListAITeams(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	all, err := agents.ListTeams(ctx, tenantID)
	if err != nil {
		agentServerError(c, "list teams", err)
		return
	}
	teams := make([]agents.TeamDetail, 0, len(all))
	for _, t := range all {
		if mayAccessAgentKind(c, t.Kind, "r") {
			teams = append(teams, t)
		}
	}
	if cfg, err := config.Load(); err == nil {
		enrichAITeamAvatars(ctx, tenantID, teams, cfg.PersonalZaloGatewayBaseURL)
	}
	c.JSON(http.StatusOK, gin.H{"teams": teams})
}

func enrichAITeamAvatars(ctx context.Context, tenantID string, teams []agents.TeamDetail, gatewayBaseURL string) {
	var channelIDs []string
	for _, team := range teams {
		for _, ch := range team.Channels {
			if ch.ChannelType == "personal_zalo_import" {
				channelIDs = append(channelIDs, ch.ID)
			}
		}
	}
	avatars := personalZaloChannelAvatars(ctx, tenantID, channelIDs, gatewayBaseURL)
	for _, team := range teams {
		for i := range team.Channels {
			if avatar := avatars[team.Channels[i].ID]; avatar != "" {
				team.Channels[i].AvatarURL = avatar
			}
		}
	}
}

// CreateAITeam adds a coordinator team.
func CreateAITeam(c *gin.Context) { saveAITeam(c, "") }

// UpdateAITeam saves a team and replaces its members.
func UpdateAITeam(c *gin.Context) { saveAITeam(c, c.Param("teamId")) }

func saveAITeam(c *gin.Context, id string) {
	var in agents.TeamInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	in.ID = id
	kind := ""
	if id != "" {
		current, err := agents.TeamByID(c.Request.Context(), middleware.GetTenantID(c), id)
		if err != nil {
			agentError(c, "get team", err)
			return
		}
		kind = current.Kind
	}
	if !mayAccessAgentKind(c, kind, "w") {
		denyAgentKind(c)
		return
	}
	saved, err := agents.SaveTeam(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), in)
	if err != nil {
		agentError(c, "save team", err)
		return
	}
	action := "ai.team_updated"
	if id == "" {
		action = "ai.team_created"
	}
	keys := make([]string, 0, len(saved.Members))
	for _, m := range saved.Members {
		keys = append(keys, m.Key)
	}
	logAgentActivity(c, action, "ai_team", saved.ID, fmt.Sprintf("%s members=%s persona=%s", saved.Name, strings.Join(keys, ","), shortHash(saved.PersonaPrompt)))
	c.JSON(http.StatusOK, saved)
}

// DeleteAITeam removes a team no channel uses; the default team stays.
func DeleteAITeam(c *gin.Context) {
	id := c.Param("teamId")
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	team, err := agents.TeamByID(ctx, tenantID, id)
	if err != nil {
		agentError(c, "get team", err)
		return
	}
	if !mayAccessAgentKind(c, team.Kind, "w") {
		denyAgentKind(c)
		return
	}
	if err := agents.DeleteTeam(ctx, tenantID, id); err != nil {
		agentError(c, "delete team", err)
		return
	}
	logAgentActivity(c, "ai.team_deleted", "ai_team", id, "")
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// SetDefaultAITeam makes a team the default for channels without their own.
func SetDefaultAITeam(c *gin.Context) {
	id := c.Param("teamId")
	if err := agents.SetDefaultTeam(c.Request.Context(), middleware.GetTenantID(c), id); err != nil {
		agentError(c, "set default team", err)
		return
	}
	logAgentActivity(c, "ai.team_default_set", "ai_team", id, "")
	c.JSON(http.StatusOK, gin.H{"message": "saved"})
}

// SetChannelAITeam points a Zalo OA or personal Zalo channel at a team;
// an empty team_id returns it to the default team.
func SetChannelAITeam(c *gin.Context) {
	var req struct {
		TeamID string `json:"team_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	channelID := c.Param("channelId")
	teamID := strings.TrimSpace(req.TeamID)
	if err := agents.SetChannelTeam(c.Request.Context(), middleware.GetTenantID(c), channelID, teamID); err != nil {
		agentError(c, "set channel team", err)
		return
	}
	if teamID == "" {
		teamID = "default"
	}
	logAgentActivity(c, "ai.channel_team_set", "channel", channelID, "team="+teamID)
	c.JSON(http.StatusOK, gin.H{"message": "saved"})
}

func agentError(c *gin.Context, op string, err error) {
	var verr *agents.ValidationError
	switch {
	case errors.As(err, &verr):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_agent", "field": verr.Field, "message": verr.Message})
	case errors.Is(err, agents.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case errors.Is(err, agents.ErrInUse):
		c.JSON(http.StatusConflict, gin.H{"error": "in_use"})
	default:
		agentServerError(c, op, err)
	}
}

func agentServerError(c *gin.Context, op string, err error) {
	log.Printf("[agents] %s tenant=%s: %v", op, middleware.GetTenantID(c), err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "agents_unavailable"})
}

func logAgentActivity(c *gin.Context, action, resourceType, resourceID, detail string) {
	db.LogActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c),
		action, resourceType, resourceID, detail, "", c.ClientIP())
}
