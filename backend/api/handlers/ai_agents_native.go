package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Moving the agents that still run on a Langflow flow to the native runtime.
// Nothing moves on its own: an admin sees each agent with the model it would
// run on, and an agent moves only once that model has answered a request.
// See docs/admin/langflow-to-native.md.

const (
	// nativeMoveProbeTimeout bounds the trial request to one model.
	nativeMoveProbeTimeout = 45 * time.Second
	// nativeMoveFlowTimeout bounds reading the models of the flows: a
	// Langflow server that is already gone must not hold the page.
	nativeMoveFlowTimeout = 8 * time.Second
	maxNativeMoveAgents   = 50
)

// Why an agent cannot move, for the UI to explain.
const (
	nativeMoveNoPrompt      = "prompt"        // its instructions live in the flow only
	nativeMoveNoKey         = "key"           // no API key for the model's vendor
	nativeMoveNoModel       = "model"         // no usable model chosen
	nativeMoveBrowserTasks  = "browser_tasks" // tasks under way run on the flow
	nativeMoveKeyRejected   = "key_rejected"
	nativeMoveModelMissing  = "model_missing"
	nativeMoveQuota         = "quota"
	nativeMoveModelFailed   = "model_failed"
	nativeMoveNotAllowed    = "permission_denied"
	nativeMoveNotFound      = "not_found"
	nativeMoveSaveFailed    = "save_failed"
	nativeMoveGrantNotMoved = "browser_grant"
)

// langflowVendors maps the vendor names of Langflow's model nodes to ours.
var langflowVendors = map[string]string{
	"openai": "openai", "anthropic": "claude", "google generative ai": "gemini", "google": "gemini", "openrouter": "openrouter",
}

// NativeMove serves the move of agents from Langflow to the native runtime.
type NativeMove struct {
	// Models resolves the model chosen for an agent, without its backups.
	Models native.ModelResolver
}

// ownAgentModel resolves an agent's model as the native runtime does, but
// never lets a backup model answer for the one being tried.
func ownAgentModel(cfg *config.Config) native.ModelResolver {
	return func(_ context.Context, tenantID, provider, model string) (native.Model, error) {
		own, err := engine.ResolveTenantOwnAIModel(tenantID, cfg, provider, model)
		if err != nil {
			return native.Model{}, err
		}
		caller, ok := own.Client.(ai.ToolCaller)
		if !ok {
			return native.Model{}, fmt.Errorf("provider %s cannot call tools", own.Provider)
		}
		return native.Model{Client: caller, Provider: own.Provider, Model: own.Model}, nil
	}
}

// NewNativeMove uses the tenant's AI settings.
func NewNativeMove(cfg *config.Config) NativeMove {
	return NativeMove{Models: ownAgentModel(cfg)}
}

// loadNativeMove is NewNativeMove for handlers that are not given a config.
func loadNativeMove() (NativeMove, error) {
	cfg, err := config.Load()
	if err != nil {
		return NativeMove{}, err
	}
	return NewNativeMove(cfg), nil
}

// nativeMoveRefusals says, by code, which field of the agent editor is wrong
// and what to do about it.
var nativeMoveRefusals = map[string]agents.ValidationError{
	nativeMoveNoPrompt:     {Field: "system_prompt", Message: "Agent chưa có system prompt vì đang dùng prompt trong flow. Nhập prompt trước."},
	nativeMoveNoKey:        {Field: "provider", Message: "Chưa lưu API key của nhà cung cấp này. Lưu ở Cài đặt, mục Cấu hình AI, hoặc chọn nhà cung cấp khác."},
	nativeMoveNoModel:      {Field: "model", Message: "Chưa có model. Chọn nhà cung cấp và model ở Cài đặt, mục Cấu hình AI."},
	nativeMoveBrowserTasks: {Field: "runtime", Message: "Agent còn việc trình duyệt chưa xong. Chờ xong hoặc dừng việc đó rồi chuyển."},
	nativeMoveKeyRejected:  {Field: "provider", Message: "Nhà cung cấp từ chối API key đã lưu. Kiểm tra key ở Cài đặt, mục Cấu hình AI."},
	nativeMoveModelMissing: {Field: "model", Message: "Nhà cung cấp không có model này. Chọn model khác."},
	nativeMoveQuota:        {Field: "provider", Message: "Tài khoản nhà cung cấp hết hạn mức hoặc hết tiền. Nạp thêm hoặc chọn nhà cung cấp khác."},
	nativeMoveModelFailed:  {Field: "model", Message: "Model không trả lời khi gọi thử. Thử lại hoặc chọn model khác."},
}

func nativeMoveRefused(code string) error {
	refusal := nativeMoveRefusals[code]
	return &refusal
}

// checkNativeAnswers holds a move to native in the agent editor to the same
// checks as the move card: the agent can leave its flow and the model answers.
func checkNativeAnswers(ctx context.Context, tenantID string, a agents.Agent) error {
	move, err := loadNativeMove()
	if err != nil {
		return err
	}
	blockers, err := nativeMoveBlockers(ctx, tenantID, a)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return nativeMoveRefused(blockers[0])
	}
	chosen, _ := engine.NormalizeAITaskModel(engine.AITaskModel{Provider: a.Provider, Model: a.Model})
	problem, err := move.modelProblem(ctx, tenantID, chosen.Provider, chosen.Model)
	if err != nil {
		return err
	}
	if problem == "" {
		pending := map[engine.AITaskModel]string{chosen: ""}
		move.tryModels(ctx, tenantID, pending)
		problem = pending[chosen]
	}
	if problem != "" {
		return nativeMoveRefused(problem)
	}
	return nil
}

type nativeMoveRow struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Audience string `json:"audience"`
	Kind     string `json:"kind"`
	IsActive bool   `json:"is_active"`
	// FlowModel is what the agent's flow runs on now ("" when not readable).
	FlowModel string `json:"flow_model"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	// SameModel reports that the suggested model is the flow's.
	SameModel bool     `json:"same_model"`
	Blockers  []string `json:"blockers"`
}

// Preview lists the agents that still run on Langflow and that the user may
// change, each with the model it would run on and what stands in the way.
func (m NativeMove) Preview(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	list, err := langflowAgents(ctx, tenantID, func(kind string) bool { return mayAccessAgentKind(c, kind, "w") })
	if err != nil {
		agentServerError(c, "list agents on Langflow", err)
		return
	}
	rows := make([]nativeMoveRow, 0, len(list))
	if len(list) > 0 {
		fallback, err := engine.TenantDefaultAIModel(tenantID)
		if err != nil {
			agentServerError(c, "read the default model", err)
			return
		}
		flows := readFlowModels(ctx, tenantID, list)
		for _, a := range list {
			row, err := m.previewRow(ctx, tenantID, a, flows[a.ID], fallback)
			if err != nil {
				agentServerError(c, "preview the move to native", err)
				return
			}
			rows = append(rows, row)
		}
	}
	c.JSON(http.StatusOK, gin.H{"agents": rows, "native_available": agents.RuntimeAvailable(agents.RuntimeNative)})
}

func (m NativeMove) previewRow(ctx context.Context, tenantID string, a agents.Agent, flow engine.LangflowFlowModel, fallback engine.AITaskModel) (nativeMoveRow, error) {
	row := nativeMoveRow{ID: a.ID, Key: a.Key, Name: a.Name, Audience: a.Audience, Kind: a.Kind, IsActive: a.IsActive,
		FlowModel: flow.Model, Provider: fallback.Provider, Model: fallback.Model, Blockers: []string{}}
	if vendor := langflowVendors[strings.ToLower(strings.TrimSpace(flow.Provider))]; vendor != "" && flow.Model != "" {
		problem, err := m.modelProblem(ctx, tenantID, vendor, flow.Model)
		if err != nil {
			return row, err
		}
		if problem == "" {
			row.Provider, row.Model, row.SameModel = vendor, flow.Model, true
		}
	}
	blockers, err := nativeMoveBlockers(ctx, tenantID, a)
	if err != nil {
		return row, err
	}
	row.Blockers = append(row.Blockers, blockers...)
	if !row.SameModel {
		problem, err := m.modelProblem(ctx, tenantID, row.Provider, row.Model)
		if err != nil {
			return row, err
		}
		if problem != "" {
			row.Blockers = append(row.Blockers, problem)
		}
	}
	return row, nil
}

// modelProblem reports, without calling the vendor, why the native runtime
// could not run provider/model: no model, or no key for the vendor.
func (m NativeMove) modelProblem(ctx context.Context, tenantID, provider, model string) (string, error) {
	chosen, err := engine.NormalizeAITaskModel(engine.AITaskModel{Provider: provider, Model: model})
	if err != nil || chosen.Provider == "" || chosen.Model == "" {
		return nativeMoveNoModel, nil
	}
	_, err = m.Models(ctx, tenantID, chosen.Provider, chosen.Model)
	if errors.Is(err, engine.ErrLoadTenantAISettings) {
		return "", err
	}
	if err != nil {
		return nativeMoveNoKey, nil
	}
	return "", nil
}

// nativeMoveBlockers is what in the agent itself stands in the way.
func nativeMoveBlockers(ctx context.Context, tenantID string, a agents.Agent) ([]string, error) {
	var out []string
	if strings.TrimSpace(a.SystemPrompt) == "" {
		out = append(out, nativeMoveNoPrompt)
	}
	// A browser task keeps the runtime it started on and fails on another.
	var open int64
	if err := db.DB.WithContext(ctx).Model(&models.BrowserTask{}).
		Where("tenant_id = ? AND agent_id = ? AND runtime = ? AND status IN ?", tenantID, a.ID, agents.RuntimeLangflow,
			[]string{browseragent.Queued, browseragent.Running, browseragent.WaitingForHuman}).Count(&open).Error; err != nil {
		return nil, fmt.Errorf("count open browser tasks: %w", err)
	}
	if open > 0 {
		out = append(out, nativeMoveBrowserTasks)
	}
	return out, nil
}

// langflowAgents returns the company's agents that run on Langflow, with
// their prompts, of the kinds allowed accepts.
func langflowAgents(ctx context.Context, tenantID string, allowed func(kind string) bool) ([]agents.Agent, error) {
	list, err := agents.ListAgents(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var out []agents.Agent
	for _, a := range list {
		if a.Runtime == agents.RuntimeNative || !allowed(a.Kind) {
			continue
		}
		full, err := agents.GetAgent(ctx, tenantID, a.ID)
		if errors.Is(err, agents.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, full)
	}
	return out, nil
}

// readFlowModels reads the model each agent's flow runs on, by agent id. A
// flow that cannot be read has none: the move then suggests the default.
func readFlowModels(ctx context.Context, tenantID string, list []agents.Agent) map[string]engine.LangflowFlowModel {
	out := make(map[string]engine.LangflowFlowModel, len(list))
	connection, _, err := loadAIFlowOwnership(ctx, tenantID)
	if err != nil || connection.APIURL == "" {
		if err != nil {
			log.Printf("[agents] move to native tenant=%s: Langflow settings: %v", tenantID, err)
		}
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, nativeMoveFlowTimeout)
	defer cancel()
	read := map[string]engine.LangflowFlowModel{}
	for _, a := range list {
		flowID, source := connection.FlowFor(agents.TierPublic)
		if a.Audience == agents.AudienceStaff {
			flowID, source = connection.FlowFor(agents.TierPrivate)
		}
		if a.LangflowFlowID != "" {
			flowID, source = a.LangflowFlowID, engine.LangflowSourceTenant
		}
		// The shared server key only reads the server's own flows.
		if flowID == "" || (connection.APIKeySource == engine.LangflowSourceEnv && source != engine.LangflowSourceEnv) {
			continue
		}
		flow, ok := read[flowID]
		if !ok {
			if flow, err = engine.ReadLangflowFlowModel(ctx, connection.APIURL, connection.APIKey, flowID); err != nil {
				log.Printf("[agents] move to native tenant=%s: read flow %s: %v", tenantID, flowID, err)
				flow = engine.LangflowFlowModel{}
			}
			read[flowID] = flow
		}
		out[a.ID] = flow
	}
	return out
}

type nativeMoveRequest struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type nativeMoveResult struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	// Error is one of the nativeMove codes.
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
	// Warning names what did not come along although the agent moved.
	Warning string `json:"warning,omitempty"`
}

// Apply moves the given agents to the native runtime. Each is judged on its
// own: one that cannot move stays on its flow as it was. The flow id stays
// with the agent, so its revisions can take it back while Langflow is up.
func (m NativeMove) Apply(c *gin.Context) {
	var req struct {
		Agents []nativeMoveRequest `json:"agents"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Agents) == 0 || len(req.Agents) > maxNativeMoveAgents {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !agents.RuntimeAvailable(agents.RuntimeNative) {
		c.JSON(http.StatusConflict, gin.H{"error": "native_unavailable"})
		return
	}
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	results := make([]nativeMoveResult, len(req.Agents))
	pending := map[engine.AITaskModel]string{}
	for i, in := range req.Agents {
		chosen, _ := engine.NormalizeAITaskModel(engine.AITaskModel{Provider: in.Provider, Model: in.Model})
		req.Agents[i].Provider, req.Agents[i].Model = chosen.Provider, chosen.Model
		a, problem, err := m.movable(c, in.ID, chosen)
		if err != nil {
			agentServerError(c, "check the move to native", err)
			return
		}
		results[i] = nativeMoveResult{ID: in.ID, Name: a.Name, Error: problem, OK: problem == "" && a.Runtime == agents.RuntimeNative}
		if problem == "" && !results[i].OK {
			pending[chosen] = ""
		}
	}
	m.tryModels(ctx, tenantID, pending)
	for i, in := range req.Agents {
		if results[i].OK || results[i].Error != "" {
			continue
		}
		if problem := pending[engine.AITaskModel{Provider: in.Provider, Model: in.Model}]; problem != "" {
			results[i].Error = problem
			continue
		}
		results[i] = m.move(c, in, results[i])
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}

// movable loads an agent the user wants to move and reports what stands in
// the way ("" for nothing, or for one that is native already).
func (m NativeMove) movable(c *gin.Context, id string, chosen engine.AITaskModel) (agents.Agent, string, error) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	a, err := agents.GetAgent(ctx, tenantID, id)
	if errors.Is(err, agents.ErrNotFound) {
		return a, nativeMoveNotFound, nil
	}
	if err != nil {
		return a, "", err
	}
	if !mayAccessAgentKind(c, a.Kind, "w") {
		return agents.Agent{}, nativeMoveNotAllowed, nil
	}
	if a.Runtime == agents.RuntimeNative {
		return a, "", nil
	}
	blockers, err := nativeMoveBlockers(ctx, tenantID, a)
	if err != nil {
		return a, "", err
	}
	if len(blockers) > 0 {
		return a, blockers[0], nil
	}
	problem, err := m.modelProblem(ctx, tenantID, chosen.Provider, chosen.Model)
	return a, problem, err
}

// tryModels sends one small tool request to every model in pending at the
// same time and stores what went wrong with it ("" when it answered).
func (m NativeMove) tryModels(ctx context.Context, tenantID string, pending map[engine.AITaskModel]string) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, chosen := range slices.Collect(maps.Keys(pending)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := m.tryModel(ctx, tenantID, chosen)
			if err != nil {
				log.Printf("[agents] move to native tenant=%s: %s/%s did not answer: %v", tenantID, chosen.Provider, chosen.Model, err)
			}
			mu.Lock()
			defer mu.Unlock()
			pending[chosen] = nativeModelProblem(err)
		}()
	}
	wg.Wait()
}

// tryModel asks the model for a word with a tool attached, as a chat turn
// does: some models answer but refuse tools.
func (m NativeMove) tryModel(ctx context.Context, tenantID string, chosen engine.AITaskModel) error {
	ctx, cancel := context.WithTimeout(ctx, nativeMoveProbeTimeout)
	defer cancel()
	model, err := m.Models(ctx, tenantID, chosen.Provider, chosen.Model)
	if err != nil {
		return err
	}
	resp, err := model.Client.ChatWithTools(ctx, ai.ToolChatRequest{
		System:   "This is a connection test. Reply with the single word OK.",
		Messages: []ai.ToolChatMessage{{Role: ai.RoleUser, Text: "OK?"}},
		Tools: []ai.ToolSpec{{Name: "connection_test", Description: "Reports that the connection test ran.",
			Parameters: map[string]any{"type": "object", "properties": map[string]any{}}}},
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(resp.Content) == "" && len(resp.ToolCalls) == 0 {
		return errors.New("empty answer")
	}
	return nil
}

func nativeModelProblem(err error) string {
	if err == nil {
		return ""
	}
	switch ai.HTTPStatus(err) {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nativeMoveKeyRejected
	case http.StatusNotFound:
		return nativeMoveModelMissing
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return nativeMoveQuota
	}
	return nativeMoveModelFailed
}

// move saves the agent on the native runtime. The agent is read and checked
// again: the trial took a while and somebody may have edited it.
func (m NativeMove) move(c *gin.Context, in nativeMoveRequest, result nativeMoveResult) nativeMoveResult {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	fail := func(err error) nativeMoveResult {
		result.Error = nativeMoveSaveFailed
		var invalid *agents.ValidationError
		if errors.As(err, &invalid) {
			result.Message = invalid.Message
		}
		log.Printf("[agents] move to native tenant=%s agent=%s: %v", tenantID, in.ID, err)
		return result
	}
	a, err := agents.GetAgent(ctx, tenantID, in.ID)
	if err != nil {
		return fail(err)
	}
	if a.Runtime == agents.RuntimeNative {
		// Somebody else moved it meanwhile: their model stays.
		result.OK = true
		return result
	}
	blockers, err := nativeMoveBlockers(ctx, tenantID, a)
	if err != nil {
		return fail(err)
	}
	if len(blockers) > 0 {
		result.Error = blockers[0]
		return result
	}
	a.Runtime, a.Provider, a.Model = agents.RuntimeNative, in.Provider, in.Model
	saved, err := agents.SaveAgent(ctx, tenantID, middleware.GetUserID(c), a)
	if err != nil {
		return fail(err)
	}
	logAgentActivity(c, "ai.agent_updated", "ai_agent", saved.ID,
		fmt.Sprintf("%s runtime=%s model=%s/%s", saved.Key, saved.Runtime, saved.Provider, saved.Model))
	result.OK = true
	if err := moveBrowserGrant(ctx, tenantID, saved.ID, saved.Runtime); err != nil {
		log.Printf("[agents] move to native tenant=%s agent=%s: browser permission: %v", tenantID, saved.ID, err)
		result.Warning = nativeMoveGrantNotMoved
	}
	return result
}

// moveBrowserGrant takes the agent's browser permission along to runtime.
func moveBrowserGrant(ctx context.Context, tenantID, agentID, runtime string) error {
	defaults, err := browseragent.ParseSettings(os.Getenv("BROWSER_TASK_SETTINGS_JSON"))
	if err != nil {
		return fmt.Errorf("browser task settings: %w", err)
	}
	return browseragent.Policies{DB: db.DB, Defaults: defaults}.MoveGrant(ctx, tenantID, agentID, runtime)
}
