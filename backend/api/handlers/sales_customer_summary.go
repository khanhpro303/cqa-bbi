package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm/clause"
)

// AI customer summaries for sales: a few lines on what a customer buys, how
// often, what is due and what to suggest, written by a model (AI Engine
// prompt "Tóm tắt hồ sơ khách cho Sales agent") from the same data the
// sales agent's tools return. They are written ahead of time, never during
// a chat: by every product-recommendation refresh for the customers of open
// sales missions, and when a mission is created. customer_purchase_history
// returns the summary of the active run next to the raw numbers, so the
// pre-loaded profile and the agent's own calls carry it.

const (
	// customerSummaryMaxPerRun bounds the AI calls of one refresh.
	customerSummaryMaxPerRun = 300
	customerSummaryWorkers   = 3
	customerSummaryTimeout   = 60 * time.Second
)

func init() {
	recommend.AfterRefresh = refreshCustomerSummaries
	salesmissions.OnCreated = prepareMissionCustomer
}

// summarizeCustomer asks the model for a summary of input; replaced in
// tests. It returns the text and the model that wrote it.
var summarizeCustomer = func(ctx context.Context, tenantID, input string) (string, string, error) {
	provider, err := engine.ResolveTaskClient(tenantID, engine.PromptSalesCustomerSummary)
	if err != nil || provider.Client == nil {
		return "", "", fmt.Errorf("chưa có model AI cho tác vụ tóm tắt hồ sơ khách: %v", err)
	}
	modelCtx, cancel := context.WithTimeout(ctx, customerSummaryTimeout)
	defer cancel()
	resp, err := provider.Client.AnalyzeChat(modelCtx, engine.BuildTaskPrompt(tenantID, engine.PromptSalesCustomerSummary, nil), input)
	engine.RecordAITask(ctx, tenantID, engine.PromptSalesCustomerSummary, provider, resp, err)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(resp.Content), provider.Model, nil
}

// refreshCustomerSummaries writes the summaries of a refreshed run for the
// customers of open (real) sales missions, and drops those of older runs.
func refreshCustomerSummaries(ctx context.Context, tenantID, runID string) (int, []string) {
	codes, err := openMissionCustomerCodes(ctx, tenantID)
	if err != nil {
		return 0, []string{"Không đọc được khách đang có nhiệm vụ bán hàng để viết tóm tắt: " + err.Error()}
	}
	var warnings []string
	if len(codes) > customerSummaryMaxPerRun {
		warnings = append(warnings, fmt.Sprintf("Có %d khách đang có nhiệm vụ bán hàng: chỉ viết tóm tắt AI cho %d khách đầu.", len(codes), customerSummaryMaxPerRun))
		codes = codes[:customerSummaryMaxPerRun]
	}
	var (
		mu      sync.Mutex
		written int
		failed  int
		lastErr error
		wg      sync.WaitGroup
	)
	jobs := make(chan string)
	for range customerSummaryWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for code := range jobs {
				ok, err := writeCustomerSummary(ctx, tenantID, runID, code)
				mu.Lock()
				switch {
				case err != nil:
					failed++
					lastErr = err
				case ok:
					written++
				}
				mu.Unlock()
			}
		}()
	}
	for _, code := range codes {
		if ctx.Err() != nil {
			break
		}
		jobs <- code
	}
	close(jobs)
	wg.Wait()
	if failed > 0 {
		log.Printf("[sales-summary] tenant=%s run=%s: %d of %d summaries failed, last: %v", tenantID, runID, failed, len(codes), lastErr)
		warnings = append(warnings, fmt.Sprintf("Không viết được tóm tắt AI cho %d khách: %v", failed, lastErr))
	}
	// Summaries of other runs no longer match the numbers the tools return.
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND run_id <> ?", tenantID, runID).Delete(&models.CustomerAISummary{}).Error; err != nil {
		log.Printf("[sales-summary] tenant=%s: drop old summaries: %v", tenantID, err)
	}
	return written, warnings
}

// openMissionCustomerCodes lists the customer codes of the tenant's open,
// real sales missions.
func openMissionCustomerCodes(ctx context.Context, tenantID string) ([]string, error) {
	var codes []string
	err := db.DB.WithContext(ctx).Model(&models.SalesMission{}).
		Where("tenant_id = ? AND sandbox = ? AND status IN ?", tenantID, false,
			[]string{salesmissions.StatusActive, salesmissions.StatusAwaitingConfirm, salesmissions.StatusNeedsManager, salesmissions.StatusPaused}).
		Distinct().Order("customer_code").Pluck("customer_code", &codes).Error
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := codes[:0]
	for _, c := range codes {
		c = recommend.NormalizeCustomerCode(c)
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

var customerSummaryFlight singleflight.Group

// ensureCustomerSummary writes a customer's summary for the active run when
// it has none yet (a mission was just created).
func ensureCustomerSummary(ctx context.Context, tenantID, code string) {
	code = recommend.NormalizeCustomerCode(code)
	if code == "" {
		return
	}
	_, _, _ = customerSummaryFlight.Do(tenantID+"/"+code, func() (any, error) {
		run, err := recommend.LoadActiveRun(ctx, db.DB, tenantID)
		if err != nil || run.RunID == "" {
			return nil, err
		}
		var n int64
		db.DB.WithContext(ctx).Model(&models.CustomerAISummary{}).
			Where("tenant_id = ? AND customer_code = ? AND run_id = ?", tenantID, code, run.RunID).Count(&n)
		if n > 0 {
			return nil, nil
		}
		if _, err := writeCustomerSummary(ctx, tenantID, run.RunID, code); err != nil {
			log.Printf("[sales-summary] tenant=%s customer=%s: %v", tenantID, code, err)
		}
		return nil, nil
	})
}

// writeCustomerSummary writes one customer's summary for run. It reports
// false, without error, when the customer bought nothing in the window.
func writeCustomerSummary(ctx context.Context, tenantID, runID, code string) (bool, error) {
	input, ok, err := customerSummaryInput(ctx, tenantID, code)
	if err != nil || !ok {
		return false, err
	}
	text, model, err := summarizeCustomer(ctx, tenantID, input)
	if err != nil {
		return false, err
	}
	if text == "" {
		return false, errors.New("model trả về tóm tắt rỗng")
	}
	row := models.CustomerAISummary{TenantID: tenantID, CustomerCode: code, RunID: runID, Summary: text, Model: model, UpdatedAt: time.Now()}
	err = db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "customer_code"}},
		DoUpdates: clause.AssignmentColumns([]string{"run_id", "summary", "model", "updated_at"}),
	}).Create(&row).Error
	return err == nil, err
}

// customerSummaryInput is what the model reads: the customer-facing view of
// the purchase history (no amounts) and of every suggestion stream (no
// stock, which changes by the hour), as the sales agent's tools return
// them. ok is false when the customer bought nothing in the window.
func customerSummaryInput(ctx context.Context, tenantID, code string) (string, bool, error) {
	history, err := runPurchaseHistory(ctx, tenantID, []string{code}, historyDefaultMonths, false, nil)
	if err != nil {
		return "", false, err
	}
	if sum, ok := history["history"].(recommend.HistorySummary); !ok || sum.Orders == 0 {
		return "", false, nil
	}
	delete(history, "status")
	input := map[string]any{
		"hom_nay": time.Now().In(pkg.VNLocation).Format(time.DateOnly),
		"lich_su": dropSalesContextNoise(jsonValue(history)),
	}
	recs, err := runRecommendation(ctx, recommendInput{TenantID: tenantID, Codes: []string{code}, Goal: recommend.GoalAll, Limit: 5,
		UseSalesStats: true, HideStock: true})
	if err == nil {
		delete(recs, "status")
		delete(recs, "stock_note")
		input["goi_y"] = dropSalesContextNoise(jsonValue(recs))
	}
	data, err := json.Marshal(input)
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// jsonValue turns a value into plain JSON maps and lists.
func jsonValue(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	return out
}

// customerSummaries returns the summaries of codes written for the active
// run, oldest code first.
func customerSummaries(ctx context.Context, tenantID string, codes []string) []models.CustomerAISummary {
	norm := make([]string, 0, len(codes))
	for _, c := range codes {
		if c = recommend.NormalizeCustomerCode(c); c != "" {
			norm = append(norm, c)
		}
	}
	if len(norm) == 0 || db.DB == nil {
		return nil
	}
	var rows []models.CustomerAISummary
	db.DB.WithContext(ctx).Where("tenant_id = ? AND customer_code IN ? AND run_id = "+recommend.ActiveRunSQL, tenantID, norm, tenantID).
		Order("customer_code").Find(&rows)
	return rows
}

// summaryStamp changes whenever one of the codes' summaries is written, so
// the pre-loaded profile picks up a summary written after it was cached.
func summaryStamp(ctx context.Context, tenantID string, codes []string) string {
	var parts []string
	for _, r := range customerSummaries(ctx, tenantID, codes) {
		parts = append(parts, r.CustomerCode+"@"+r.UpdatedAt.UTC().Format(time.RFC3339Nano))
	}
	return strings.Join(parts, ",")
}

// prepareMissionCustomer gets a new mission's customer ready for the sales
// agent: the stock report is read now (a chat about to start finds it in
// the cache) and the AI summary is written if missing.
func prepareMissionCustomer(m models.SalesMission) {
	if db.DB == nil || m.TenantID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if cfg, err := config.Load(); err == nil {
		if client := cloudifyStockClient(m.TenantID, cfg); client != nil {
			cartStock.warm(m.TenantID, client)
		}
	}
	ensureCustomerSummary(ctx, m.TenantID, m.CustomerCode)
}

// addCustomerSummaries puts the codes' AI summaries into a purchase-history
// answer: ai_summary for one code, ai_summaries for several.
func addCustomerSummaries(ctx context.Context, tenantID string, codes []string, body map[string]any) {
	rows := customerSummaries(ctx, tenantID, codes)
	switch {
	case len(rows) == 1:
		body["ai_summary"] = rows[0].Summary
		body["ai_summary_written_at"] = rows[0].UpdatedAt.In(pkg.VNLocation).Format("2006-01-02 15:04")
	case len(rows) > 1:
		list := make([]map[string]string, 0, len(rows))
		for _, r := range rows {
			list = append(list, map[string]string{"customer_code": r.CustomerCode, "summary": r.Summary,
				"written_at": r.UpdatedAt.In(pkg.VNLocation).Format("2006-01-02 15:04")})
		}
		body["ai_summaries"] = list
	}
}
