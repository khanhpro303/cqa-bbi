package engine

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ResolveTaskClient resolves the model of an AI task (Agents AI › Model tác
// vụ, else the tenant default) and fails when no API key is configured.
func ResolveTaskClient(tenantID, task string) (TenantAIProvider, error) {
	cfg, err := config.Load()
	if err != nil {
		return TenantAIProvider{}, err
	}
	resolved, err := ResolveTenantAIProvider(tenantID, cfg, task)
	if err != nil {
		return resolved, err
	}
	if resolved.Client == nil {
		return resolved, fmt.Errorf("API key not configured for provider %s", resolved.Provider)
	}
	return resolved, nil
}

// productCodeMatchCandidateCap bounds the parent codes listed in the prompt.
const productCodeMatchCandidateCap = 1500

// MatchProductCodeWithLLM asks the erp_product_code_match task for the
// cached parent code (ma_cha) closest to keyword, when a SQL LIKE found
// nothing. The prompt lists a representative ten_dong_bo_web + ten per
// ma_cha so the model can bridge name-level variations ("Storm 3" ↔ "Storm
// III", "mu bao hiem" ↔ "mũ bảo hiểm") as well as code-format variants. The
// answer is accepted only when it is one of the listed codes; "" means no
// match.
//
// scopes narrow the candidate parents (e.g. ExcludeDKCopies for catalog
// lookups, where "_DK" copy parents would take slots from real lines).
func MatchProductCodeWithLLM(ctx context.Context, tenantID, keyword string, scopes ...func(*gorm.DB) *gorm.DB) (string, error) {
	type maChaCandidate struct {
		MaCha        string `gorm:"column:ma_cha"`
		TenDongBoWeb string `gorm:"column:ten_dong_bo_web"`
		Ten          string `gorm:"column:ten"`
	}
	var candidates []maChaCandidate
	err := db.DB.WithContext(ctx).Scopes(scopes...).
		Table((&models.CachedProduct{}).TableName()).
		Select("ma_cha, MAX(ten_dong_bo_web) AS ten_dong_bo_web, MAX(ten) AS ten").
		Where("tenant_id = ? AND ma_cha != ''", tenantID).
		Group("ma_cha").
		Scan(&candidates).Error
	if err != nil || len(candidates) == 0 {
		return "", fmt.Errorf("no ma_cha candidates found: %w", err)
	}
	if len(candidates) > productCodeMatchCandidateCap {
		log.Printf("[fuzzy] tenant=%s has %d ma_cha, truncating to %d for LLM prompt",
			tenantID, len(candidates), productCodeMatchCandidateCap)
		candidates = candidates[:productCodeMatchCandidateCap]
	}

	resolved, err := ResolveTaskClient(tenantID, PromptProductCodeMatch)
	if err != nil {
		return "", fmt.Errorf("AI client not available: %w", err)
	}

	lines := make([]string, 0, len(candidates))
	for _, c := range candidates {
		webName := strings.TrimSpace(c.TenDongBoWeb)
		ten := strings.TrimSpace(c.Ten)
		label := webName
		if label == "" {
			label = ten
		}
		if label == "" {
			lines = append(lines, c.MaCha)
			continue
		}
		if webName != "" && ten != "" && !strings.EqualFold(webName, ten) {
			label = webName + " — " + ten
		}
		lines = append(lines, fmt.Sprintf("%s | %s", c.MaCha, label))
	}

	systemPrompt := BuildTaskPrompt(tenantID, PromptProductCodeMatch, map[string]string{
		"keyword":    strconv.Quote(keyword),
		"candidates": strings.Join(lines, "\n"),
	})

	llmCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := resolved.Client.AnalyzeChat(llmCtx, systemPrompt, keyword)
	RecordAITask(ctx, tenantID, PromptProductCodeMatch, resolved, resp, err)
	if err != nil {
		return "", err
	}

	matched := strings.Trim(strings.TrimSpace(resp.Content), "`'\"")
	if matched == "" || strings.EqualFold(matched, "NONE") {
		return "", nil
	}
	for _, c := range candidates {
		if strings.EqualFold(c.MaCha, matched) {
			return c.MaCha, nil
		}
	}
	return "", nil
}
