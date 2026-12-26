package handlers

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/imagefit"
)

// viewTimeout ends one look at a page: copying out a full one takes a while.
const viewTimeout = 75 * time.Second

var (
	errViewBudget = &fileread.Refusal{Code: "budget", Message: "đã chạm chi phí tối đa của việc nên chưa xem được ảnh hay trang này"}
	errNoViewer   = &fileread.Refusal{Code: "no_viewer", Message: "AI đọc ảnh của công ty chưa dùng được: báo người giao nhờ quản trị xem mục Đọc ảnh khách gửi trong AI Engine"}
)

// AssistantViewer reads photos and pages for personal assistants with the
// workspace's image model (agenttask.Viewer).
type AssistantViewer struct{ Config *config.Config }

// View asks the image model while t's tree has budget left, and counts what
// the answer cost at once, as cappedModel does for the assistant's own model.
func (v AssistantViewer) View(ctx context.Context, t models.AgentTask, question string, draw func(maxBytes int) ([]byte, error)) (string, bool, error) {
	store := AgentTaskStore()
	root, err := store.Get(ctx, t.TenantID, t.RootID)
	if err != nil {
		return "", false, err
	}
	if root.BudgetUSD > 0 && root.SpentUSD >= root.BudgetUSD {
		return "", false, errViewBudget
	}
	resolved, err := engine.ResolveTenantAIProvider(t.TenantID, v.Config, engine.PromptImageReader)
	vision, can := resolved.Client.(ai.VisionProvider)
	if err != nil || !can {
		log.Printf("[agent-tasks] %s: no image model for %s: %v", t.ID, resolved.Provider, err)
		return "", false, errNoViewer
	}
	prompt := engine.BuildTaskPrompt(t.TenantID, engine.PromptAssistantFileReader, nil)
	text := "Câu hỏi: (không có, hãy chép lại nội dung)"
	if question = strings.TrimSpace(question); question != "" {
		text = "Câu hỏi: " + question
	}
	picture, err := draw(imagefit.Room(prompt, text))
	if err != nil {
		return "", false, err
	}
	call, cancel := context.WithTimeout(ctx, viewTimeout)
	defer cancel()
	resp, err := vision.AnalyzeImages(call, prompt, text, []ai.ImageInput{{MediaType: "image/jpeg", Data: picture}})
	engine.RecordAITask(assistantUsage(ctx, t), t.TenantID, engine.PromptAssistantFileReader, resolved, resp, err)
	if err != nil {
		return "", false, err
	}
	used := resp
	if used.Provider == "" {
		used.Provider = resolved.Provider
	}
	if used.Model == "" {
		used.Model = resolved.Model
	}
	counted, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := store.AddSpend(counted, t, used.BudgetCostUSD()); err != nil {
		log.Printf("[agent-tasks] %s: count what a look cost ($%.4f): %v", t.ID, used.BudgetCostUSD(), err)
	}
	return resp.Content, resp.Truncated, nil
}

// assistantUsage bills the AI calls under ctx to the person who gave t, and
// its assistant, as background work (see recordAgentTaskCost).
func assistantUsage(ctx context.Context, t models.AgentTask) context.Context {
	names := loadAgentTaskUserNames(ctx, []string{t.CreatedBy})
	agent, err := agents.GetAnyAgent(ctx, t.TenantID, t.AgentID)
	if err != nil {
		log.Printf("[agent-tasks] %s: name the assistant in the cost logs: %v", t.ID, err)
	}
	return engine.WithAIUsageScope(context.WithoutCancel(ctx), engine.AIUsageScope{Source: "job", SenderExternalID: t.CreatedBy, SenderName: names[t.CreatedBy], AgentKey: agent.Key})
}

var _ agenttask.Viewer = AssistantViewer{}
