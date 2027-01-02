package agents

import (
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// NewAgentRuntime is what a new agent runs on until someone chooses otherwise.
// Provider and Model are empty on Langflow, whose flow has its own model.
type NewAgentRuntime struct {
	Runtime  string `json:"runtime"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// flows says that the company has a Langflow server for its flows.
	flows bool
}

// langflowRuntime is the start of an agent that takes the place of a Langflow
// bot: the flow keeps answering.
var langflowRuntime = NewAgentRuntime{Runtime: RuntimeLangflow}

// RuntimeForNewAgent picks where a new agent of the tenant starts: on the
// company's default AI model, called directly. Langflow stays the start where
// only it can answer: a flow is set and the default model has no key that
// works. An agent that exists keeps its own runtime; nothing here reads it.
func RuntimeForNewAgent(tenantID string) NewAgentRuntime {
	if !RuntimeAvailable(RuntimeNative) {
		return langflowRuntime
	}
	cfg, err := config.Load()
	if err != nil {
		return langflowRuntime
	}
	model, err := engine.TenantDefaultAIModel(tenantID)
	if err == nil {
		model, err = engine.NormalizeAITaskModel(model)
	}
	if err != nil {
		log.Printf("[agents] tenant %s: default AI model for a new agent: %v", tenantID, err)
		return langflowRuntime
	}
	flow := engine.ResolveTenantLangflowConfig(engine.LoadLangflowTenantSettings(tenantID), cfg)
	native := NewAgentRuntime{Runtime: RuntimeNative, Provider: model.Provider, Model: model.Model, flows: flow.APIURL != ""}
	resolved, err := engine.ResolveTenantOwnAIModel(tenantID, cfg, model.Provider, model.Model)
	if _, ok := resolved.Client.(ai.ToolCaller); err == nil && ok {
		return native
	}
	if flow.APIURL != "" && (flow.PublicFlowID != "" || flow.FlowID != "") {
		return langflowRuntime
	}
	// Neither can answer yet. The key is what the rest of the app needs too.
	return native
}

// The prompts of the first two agents when the company has written none: a
// native agent has no flow whose own prompt could stand in. They are only a
// start, edited like any agent's prompt.
const (
	firstCustomerPrompt = `Bạn là trợ lý chăm sóc khách hàng của công ty, trả lời khách qua Zalo.
- Xưng em, gọi khách là anh/chị. Lịch sự, ngắn gọn, đi thẳng vào câu hỏi.
- Chỉ nêu giá, tồn kho, đơn hàng, công nợ, chính sách khi công cụ hoặc tài liệu trả về đúng thông tin đó. Chưa có căn cứ thì không đoán: làm theo quy tắc chuyển nhân viên nếu có, không thì nói rõ là chưa có thông tin.
- Câu hỏi chưa rõ thì hỏi lại một ý ngắn trước khi tra.`
	firstStaffPrompt = `Bạn là trợ lý nội bộ, trả lời nhân viên công ty trong chat riêng.
- Trả lời thẳng vào việc được hỏi, ngắn gọn, nêu mã và số liệu chính.
- Chỉ nêu số liệu khi công cụ hoặc tài liệu trả về đúng thông tin đó. Thiếu dữ liệu hoặc thiếu quyền thì nói rõ, không đoán.
- Câu hỏi chưa rõ thì hỏi lại một ý ngắn trước khi tra.`
)

// startOn puts one of the first two agents on start. Without a prompt of the
// company, an agent whose audience has a flow the company saved (and a server
// to run it) stays on Langflow, where the flow's own prompt answers; else it gets the first prompt.
func (a *Agent) startOn(start NewAgentRuntime, savedFlow, firstPrompt string) {
	if start.Runtime == RuntimeNative && strings.TrimSpace(a.SystemPrompt) == "" {
		if start.flows && strings.TrimSpace(savedFlow) != "" {
			start = langflowRuntime
		} else {
			a.SystemPrompt = firstPrompt
		}
	}
	a.Runtime, a.Provider, a.Model = start.Runtime, start.Provider, start.Model
}
