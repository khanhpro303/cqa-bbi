package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A run of an agent on a task given on the app presents this credential,
// tied to its signed grant, instead of an ERP agent token: the tenant's
// token stays in the server, and the grant names the task.
const agentTaskERPTokenPrefix = "agent-task-erp:"

func agentTaskERPCredential(permissionToken string) string {
	digest := sha256.Sum256([]byte(permissionToken))
	return agentTaskERPTokenPrefix + hex.EncodeToString(digest[:])
}

// agentTaskToolbox serves the task tools (set by SetAgentTasks).
var agentTaskToolbox = agenttask.Toolbox{}

// authorizeAgentTaskERP checks a task credential: the grant is signed for
// this tenant, names a running task of the grant's agent, and opens only
// tools that work in a task. It returns the tier and the ERP token the
// server uses for the ERP reads of the run ("" when ERP is off).
func authorizeAgentTaskERP(ctx context.Context, tenantID, wrapped, permissionToken string) (string, string) {
	if permissionToken == "" || subtle.ConstantTimeCompare([]byte(wrapped), []byte(agentTaskERPCredential(permissionToken))) != 1 || db.DB == nil {
		return "", ""
	}
	cfg, err := config.Load()
	if err != nil {
		return "", ""
	}
	scope, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || scope.TenantID != tenantID || scope.AgentTaskID == "" || scope.AgentType != agents.TierPrivate ||
		scope.AgentKey == "" || scope.ChannelID != "" || scope.ZaloGroupID != "" || scope.ZaloUserID != "" || scope.DryRun ||
		slices.ContainsFunc(scope.AgentTools, func(name string) bool { return !agents.ToolServesTasks(name) }) {
		return "", ""
	}
	store := agenttask.Store{DB: db.DB}
	task, err := store.Get(ctx, tenantID, scope.AgentTaskID)
	if err != nil || task.Status != agenttask.Running {
		return "", ""
	}
	agent, err := agents.GetAnyAgent(ctx, tenantID, task.AgentID)
	if err != nil || agent.Key != scope.AgentKey {
		return "", ""
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, append(slices.Clone(erpActivationKeys), "ai_agent_erp_token_private", "ai_agent_erp_token")...)
	if err != nil {
		return agents.TierPrivate, ""
	}
	return agents.TierPrivate, personalZaloERPAgentToken(settings, agents.TierPrivate)
}

func agentTaskMCPTool(spec agenttask.ToolSpec) erpMCPTool {
	return worded(spec.Words, erpMCPTool{Name: spec.Name, InputSchema: spec.Schema, resource: "agent_task"})
}

// visibleAgentTaskMCPTools are the task tools of a task run.
func visibleAgentTaskMCPTools(turn mcpTurn) []erpMCPTool {
	if turn.invalid || turn.permissions == nil || turn.permissions.AgentTaskID == "" {
		return nil
	}
	var out []erpMCPTool
	for _, spec := range agenttask.Specs() {
		if turn.permissions.ToolAllowed(spec.Name) {
			tool := agentTaskMCPTool(spec)
			if spec.Name == agents.ToolEmailCustomer {
				tool = tool.and("\n" + engine.TaskPromptInstructions(turn.permissions.TenantID, engine.PromptCustomerEmailTool))
			}
			out = append(out, tool)
		}
	}
	return out
}

func handleAgentTaskMCPTool(ctx context.Context, tenantID string, permission *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	if permission == nil || permission.AgentTaskID == "" || permission.TenantID != tenantID || db.DB == nil {
		return erpMCPResult([]byte(`{"error":"forbidden_token","message":"Công cụ này chỉ dùng khi làm việc được giao."}`), true)
	}
	// Looking for a file to attach proposes nothing (customer_email_drive.go).
	if name == agents.ToolEmailCustomer && string(args["action"]) == `"drive"` {
		return handleCustomerEmailTaskDrive(ctx, tenantID, permission, args)
	}
	box := agentTaskToolbox
	if box.Store.DB == nil {
		box.Store = AgentTaskStore()
	}
	res := box.Call(ctx, agenttask.Caller{TenantID: tenantID, TaskID: permission.AgentTaskID, AgentKey: permission.AgentKey}, name, args)
	return erpMCPResult([]byte(res.Text), res.IsError)
}

// errTaskNoChat: a task run and the in-app chat have no Zalo chat, so nothing
// is sent for them.
var errTaskNoChat = errors.New("agent task: there is no chat to ask in")

// taskQuestion holds what an ERP read of a task run would have asked in the
// chat (which customer, the line or one SKU, which days). The agent reads it
// as the tool's answer and calls again with what was missing.
type taskQuestion struct{ asked string }

type taskQuestionKey struct{}

// withTaskQuestion collects the questions of the reads made under ctx for a
// task run or the in-app chat; for any other turn it returns ctx as it is,
// and nil.
func withTaskQuestion(ctx context.Context, p *engine.GroupPermissionContext) (context.Context, *taskQuestion) {
	if p == nil || !p.NoChat() {
		return ctx, nil
	}
	q := &taskQuestion{}
	return context.WithValue(ctx, taskQuestionKey{}, q), q
}

func noteTaskQuestion(ctx context.Context, text string) {
	if q, ok := ctx.Value(taskQuestionKey{}).(*taskQuestion); ok {
		q.asked = text
	}
}

func (q *taskQuestion) text() string {
	if q == nil {
		return ""
	}
	return q.asked
}

// taskQuestionNext says how the agent answers a tool's question itself.
func taskQuestionNext(p *engine.GroupPermissionContext, tool string) string {
	switch tool {
	case "inventory_by_sku":
		next := "Dòng này có nhiều biến thể. Gọi lại với sku, hoặc với search là tên dòng, exact_web_name=true kèm color, size hoặc brand."
		if p.ToolAllowed("inventory_by_line") {
			next += " Cần tồn cả dòng: gọi inventory_by_line với line_name là tên dòng chính xác."
		}
		return next
	case agents.ToolLookupOrder:
		return engine.OrderLookupTaskCalls
	}
	return "Gọi lại công cụ với đủ thông tin."
}

func taskQuestionResult(p *engine.GroupPermissionContext, tool, question string) gin.H {
	body, _ := json.Marshal(gin.H{
		"error": "more_detail_needed", "question": question,
		"message": engine.NoChatWording(p, "Việc được giao không có cuộc chat nên câu hỏi này chưa gửi cho ai. "+taskQuestionNext(p, tool)+
			" Thiếu thông tin mà không tự tra được thì hỏi người giao việc."),
	})
	return erpMCPResult(body, true)
}
