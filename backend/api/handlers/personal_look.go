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
		resolved, err := engine.ResolveTenantAIProviderWithTenantKey(t.TenantID, cfg, engine.PromptAssistantFileReader)
		if errors.Is(err, engine.ErrLoadTenantAISettings) {
			return agenttask.Seen{}, errLookFailed
		}
		vision, sees := resolved.Client.(ai.VisionProvider)
		if err != nil || !sees {
			return agenttask.Seen{}, errLookNoModel
		}
		text := fmt.Sprintf("Trang %d.", p.Page)
		if question != "" {
			text += "\nCần tìm: " + question
		}
		looking, cancel := context.WithTimeout(ai.WithLongImageAnswer(ctx), lookTimeout)
		defer cancel()
		resp, err := vision.AnalyzeImages(looking, engine.BuildTaskPrompt(t.TenantID, engine.PromptAssistantFileReader, nil), text,
			[]ai.ImageInput{{MediaType: "image/jpeg", Data: p.JPEG}})
		names := loadAgentTaskUserNames(context.WithoutCancel(ctx), []string{t.CreatedBy})
		engine.RecordAITask(engine.WithAIUsageScope(ctx, engine.AIUsageScope{
			Source: "job", SenderExternalID: t.CreatedBy, SenderName: names[t.CreatedBy], AgentKey: c.AgentKey,
		}), t.TenantID, engine.PromptAssistantFileReader, resolved, resp, err)
		if err != nil {
			log.Printf("[agent-tasks] %s: look at page %d: %v", t.ID, p.Page, err)
			switch ai.HTTPStatus(err) {
			case http.StatusBadRequest, http.StatusNotFound, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
				return agenttask.Seen{}, errLookNoModel // as from a model that does not see
			}
			if engine.IsPermanentAIError(err) {
				return agenttask.Seen{}, errLookNoModel
			}
			return agenttask.Seen{}, errLookFailed
		}
		if resp.Provider == "" {
			resp.Provider = resolved.Provider
		}
		if resp.Model == "" {
			resp.Model = resolved.Model
		}
		if err := store.AddSpend(context.WithoutCancel(ctx), t, resp.BudgetCostUSD()); err != nil {
			log.Printf("[agent-tasks] %s: count what a look cost: %v", t.ID, err)
		}
		return agenttask.Seen{Text: strings.TrimSpace(resp.Content), Cut: resp.Truncated}, nil
	}
}
