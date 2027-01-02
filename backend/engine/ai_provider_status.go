package engine

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// AITaskEmbedding names the embedding calls of the memory and product search
// in the provider status and in alerts.
const AITaskEmbedding = "embedding"

const (
	// aiStatusOKEvery is the least time between two notes of an answering model.
	aiStatusOKEvery = time.Minute
	// aiStatusFresh is how long a failure that waits for a person tells how a
	// model is now: longer than a day, for jobs that run once a day.
	aiStatusFresh = 36 * time.Hour
	// aiStatusPassing is the same for a failure that may pass by itself.
	aiStatusPassing = time.Hour
)

// aiStatusLocal is what this process noted last, by tenant, provider and model.
var aiStatusLocal = struct {
	sync.Mutex
	okAt map[[3]string]time.Time // missing after a failure
}{okAt: map[[3]string]time.Time{}}

// watchAIProvider returns the observer of a tenant's client (ai.Watch): every
// call of it, from any page, bot or job, ends up in AIProviderStatus.
func watchAIProvider(tenantID, provider, model, task string) func(error) {
	return func(err error) {
		if tenantID == "" || db.DB == nil {
			return
		}
		key := [3]string{tenantID, provider, model}
		aiStatusLocal.Lock()
		if err != nil {
			delete(aiStatusLocal.okAt, key)
		} else if time.Since(aiStatusLocal.okAt[key]) < aiStatusOKEvery {
			aiStatusLocal.Unlock()
			return
		} else {
			aiStatusLocal.okAt[key] = time.Now()
		}
		aiStatusLocal.Unlock()
		go noteAIProviderCall(db.DB, time.Now(), tenantID, provider, model, task, err)
	}
}

// noteAIProviderCall saves on conn how the call that ended at now went, unless
// a later call was saved first.
func noteAIProviderCall(conn *gorm.DB, now time.Time, tenantID, provider, model, task string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := models.AIProviderStatus{TenantID: tenantID, Provider: provider, Model: clipRunes(model, 128)}
	change := map[string]any{"last_ok_at": now, "failures": 0, "kind": "", "code": "", "task": "", "failing_since": nil}
	later := "last_error_at"
	if err == nil {
		row.LastOKAt = &now
	} else {
		status := ai.HTTPStatus(err)
		kind := plainerr.Classify(err.Error(), status)
		if kind == plainerr.Unknown || (status >= 400 && status < 500 && !kind.NeedsPerson() &&
			status != http.StatusTooManyRequests && status != http.StatusRequestTimeout) {
			return // about this one request, not about the provider
		}
		row.Failures, row.Kind, row.Code, row.Task = 1, kind.Key(), clipRunes(plainerr.Code(err.Error(), status), 120), clipRunes(task, 64)
		row.FailingSince, row.LastErrorAt = &now, &now
		change = map[string]any{
			"failures": gorm.Expr("failures + 1"), "kind": row.Kind, "code": row.Code, "task": row.Task,
			"failing_since": gorm.Expr("COALESCE(failing_since, ?)", now), "last_error_at": now,
		}
		later = "last_ok_at"
	}
	for column, value := range change {
		change[column] = gorm.Expr("IF("+later+" > ?, "+column+", ?)", now, value)
	}
	if err := conn.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.Assignments(change)}).Create(&row).Error; err != nil {
		log.Printf("[ai-status] tenant=%s provider=%s model=%s: %v", tenantID, provider, model, err)
	}
}

// AIStatusFailing reports whether the model of s is failing now: its last call
// was refused for a reason a person must fix, or the last few calls all failed.
func AIStatusFailing(s models.AIProviderStatus) bool {
	if s.Failures == 0 || s.LastErrorAt == nil {
		return false
	}
	age := time.Since(*s.LastErrorAt)
	if plainerr.KindOf(s.Kind).NeedsPerson() {
		return age < aiStatusFresh
	}
	return age < aiStatusPassing && s.Failures >= aiFailureThreshold
}

// AIStatusAnswering reports whether the model of s answers, one or two passing
// failures aside. A model can be neither failing nor answering: it failed, but
// too long ago to tell how it is now.
func AIStatusAnswering(s models.AIProviderStatus) bool {
	return s.LastOKAt != nil && (s.Failures == 0 || (s.Failures < aiFailureThreshold && !plainerr.KindOf(s.Kind).NeedsPerson()))
}

// AIProviderStatuses are the models the tenant's AI has called lately.
func AIProviderStatuses(ctx context.Context, tenantID string) ([]models.AIProviderStatus, error) {
	var rows []models.AIProviderStatus
	err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("provider, model").Find(&rows).Error
	return rows, err
}

// ForgetAIProviderFailures clears what is known of a provider after its key
// was changed or has just been tried with success. With kinds, only failures
// of those kinds are cleared.
func ForgetAIProviderFailures(ctx context.Context, tenantID, provider string, kinds ...plainerr.Kind) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND provider = ? AND failures > 0", tenantID, provider)
	if len(kinds) > 0 {
		keys := make([]string, len(kinds))
		for i, kind := range kinds {
			keys[i] = kind.Key()
		}
		query = query.Where("kind IN ?", keys)
	}
	if err := query.Delete(&models.AIProviderStatus{}).Error; err != nil {
		log.Printf("[ai-status] tenant=%s provider=%s: %v", tenantID, provider, err)
	}
}

// ForgetAIModelFailures clears what is known of one model after it was
// replaced by another: whoever still calls it reports it again.
func ForgetAIModelFailures(ctx context.Context, tenantID string, old AITaskModel) {
	if old.Model == "" {
		return
	}
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND provider = ? AND model = ? AND failures > 0", tenantID, old.Provider, old.Model).
		Delete(&models.AIProviderStatus{}).Error; err != nil {
		log.Printf("[ai-status] tenant=%s provider=%s model=%s: %v", tenantID, old.Provider, old.Model, err)
	}
}

// AITaskLabel is how staff know an AI task, whichever registry names it.
func AITaskLabel(task string) string {
	switch task {
	case AITaskEmbedding:
		return "Tìm kiếm theo nghĩa (bộ nhớ khách, sản phẩm)"
	case AITaskAgentReply:
		return "Agent trả lời"
	}
	if label := aiFailureTaskLabel(task); label != task {
		return label
	}
	for _, option := range AITaskModelOptions() {
		if option.Key == task {
			return option.Label
		}
	}
	return task
}
