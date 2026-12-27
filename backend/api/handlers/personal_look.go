package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// lookTimeout ends a look at one page, its retries included: a run has four
// minutes for all it does.
const lookTimeout = 75 * time.Second

// Why a page was not looked at, for the assistant to tell its owner.
var (
	errLookOverBudget = errors.New("đã chạm chi phí tối đa của việc nên chưa xem được trang này")
	errLookNoModel    = errors.New("model đọc ảnh chưa dùng được: nhờ quản trị chọn model nhìn được ảnh ở Agents AI › Model tác vụ › Trợ lý riêng: đọc ảnh và bản scan")
	errLookFailed     = errors.New("AI chưa đọc được trang này, thử lại sau")
)

// LookAtPicture is agenttask.Look with the workspace's model for it.
func LookAtPicture(cfg *config.Config) agenttask.Look {
	return func(ctx context.Context, t models.AgentTask, c agenttask.Caller, p fileread.Picture, question string) (agenttask.Seen, error) {
		store := AgentTaskStore()
		root, err := store.Get(ctx, t.TenantID, t.RootID)
		if err != nil {
			return agenttask.Seen{}, errLookFailed
		}
		if root.BudgetUSD > 0 && root.SpentUSD >= root.BudgetUSD {
			return agenttask.Seen{}, errLookOverBudget
		}
		names := loadAgentTaskUserNames(context.WithoutCancel(ctx), []string{t.CreatedBy})
		seen, cost, err := lookAtPage(ctx, cfg, t.TenantID, engine.AIUsageScope{
			Source: "job", SenderExternalID: t.CreatedBy, SenderName: names[t.CreatedBy], AgentKey: c.AgentKey,
		}, p, question)
		if err != nil {
			return seen, err
		}
		if err := store.AddSpend(context.WithoutCancel(ctx), t, cost); err != nil {
			log.Printf("[agent-tasks] %s: count what a look cost: %v", t.ID, err)
		}
		return seen, nil
	}
}

// lookAtPage has the workspace's model for it read p, and bills it to usage.
func lookAtPage(ctx context.Context, cfg *config.Config, tenantID string, usage engine.AIUsageScope, p fileread.Picture, question string) (agenttask.Seen, float64, error) {
	resolved, err := engine.ResolveTenantAIProviderWithTenantKey(tenantID, cfg, engine.PromptAssistantFileReader)
	if errors.Is(err, engine.ErrLoadTenantAISettings) {
		return agenttask.Seen{}, 0, errLookFailed
	}
	vision, sees := resolved.Client.(ai.VisionProvider)
	if err != nil || !sees {
		return agenttask.Seen{}, 0, errLookNoModel
	}
	text := fmt.Sprintf("Trang %d.", p.Page)
	if question != "" {
		text += "\nCần tìm: " + question
	}
	looking, cancel := context.WithTimeout(ai.WithLongImageAnswer(ctx), lookTimeout)
	defer cancel()
	resp, err := vision.AnalyzeImages(looking, engine.BuildTaskPrompt(tenantID, engine.PromptAssistantFileReader, nil), text,
		[]ai.ImageInput{{MediaType: "image/jpeg", Data: p.JPEG}})
	engine.RecordAITask(engine.WithAIUsageScope(ctx, usage), tenantID, engine.PromptAssistantFileReader, resolved, resp, err)
	if err != nil {
		log.Printf("[file-reader] tenant %s: look at page %d: %v", tenantID, p.Page, err)
		switch ai.HTTPStatus(err) {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
			return agenttask.Seen{}, 0, errLookNoModel // as from a model that does not see
		}
		if engine.IsPermanentAIError(err) {
			return agenttask.Seen{}, 0, errLookNoModel
		}
		return agenttask.Seen{}, 0, errLookFailed
	}
	if resp.Provider == "" {
		resp.Provider = resolved.Provider
	}
	if resp.Model == "" {
		resp.Model = resolved.Model
	}
	return agenttask.Seen{Text: strings.TrimSpace(resp.Content), Cut: resp.Truncated}, resp.BudgetCostUSD(), nil
}
