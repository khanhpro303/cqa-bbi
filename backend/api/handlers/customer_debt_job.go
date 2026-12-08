package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const CustomerDebtJobType = "customer_debt_report"

var (
	errCustomerDebtJobExists  = errors.New("tenant already has a customer debt report job")
	errCustomerDebtJobRunning = errors.New("customer debt report job is running")
	errCustomerDebtJobStopped = errors.New("customer debt report job is inactive")
)

func requireCustomerDebtCRM(c *gin.Context) bool {
	if middleware.HasTenantPermission(c, "crm", "r") {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied", "details": "Cần quyền xem CRM để sử dụng tác vụ công nợ khách hàng."})
	return false
}

func parseCustomerDebtJobConfig(raw string) (customerdebt.Config, error) {
	var cfg customerdebt.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, errors.New("Cấu hình báo cáo công nợ không hợp lệ.")
	}
	return cfg, cfg.Validate()
}

func normalizeCustomerDebtSchedule(scheduleType, expression string) (string, string, error) {
	switch scheduleType {
	case "manual":
		return scheduleType, "", nil
	case "cron":
		expression = strings.TrimSpace(expression)
		if _, err := cron.ParseStandard(expression); err == nil && len(strings.Fields(expression)) == 5 {
			return scheduleType, expression, nil
		}
		return "", "", errors.New("Lịch công nợ cần đúng 5 trường cron, ví dụ 0 8 * * 1-5.")
	default:
		return "", "", errors.New("Chọn lịch định kỳ hoặc chạy thủ công cho báo cáo công nợ.")
	}
}

func customerDebtJobUpdates(job models.Job, changes map[string]any) (map[string]any, error) {
	updates := make(map[string]any)
	for _, key := range []string{"name", "description"} {
		if value, ok := changes[key]; ok {
			updates[key] = value
		}
	}
	if value, ok := changes["rules_config"]; ok {
		raw, isString := value.(string)
		if !isString {
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			raw = string(encoded)
		}
		cfg, err := parseCustomerDebtJobConfig(raw)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		updates["rules_config"] = string(encoded)
	}

	scheduleType, expression := job.ScheduleType, job.ScheduleCron
	rawType, typeChanged := changes["schedule_type"]
	rawCron, cronChanged := changes["schedule_cron"]
	if typeChanged {
		scheduleType, _ = rawType.(string)
	}
	if cronChanged {
		expression, _ = rawCron.(string)
	}
	if typeChanged || cronChanged {
		var err error
		scheduleType, expression, err = normalizeCustomerDebtSchedule(scheduleType, expression)
		if err != nil {
			return nil, err
		}
		updates["schedule_type"], updates["schedule_cron"] = scheduleType, expression
	}
	return updates, nil
}

func createCustomerDebtJob(ctx context.Context, database *gorm.DB, job *models.Job) error {
	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The tenant row is stable even before its first job exists. Lock it
		// so concurrent requests cannot create competing agent configurations.
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&tenant, "id = ?", job.TenantID).Error; err != nil {
			return err
		}
		var existing models.Job
		err := tx.Select("id").Take(&existing, "tenant_id = ? AND job_type = ?", job.TenantID, CustomerDebtJobType).Error
		if err == nil {
			return errCustomerDebtJobExists
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(job).Error
	})
}

func deleteCustomerDebtJob(ctx context.Context, database *gorm.DB, job models.Job) error {
	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.Job
		if err := customerDebtJobQuery(tx, job.TenantID, job.ID).
			Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current).Error; err != nil {
			return err
		}
		if err := tx.Where("job_id = ? AND tenant_id = ?", job.ID, job.TenantID).Delete(&models.JobRun{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ?", job.TenantID).Delete(&current).Error
	})
}

func loadCustomerDebtConfig(ctx context.Context, tenantID string) (customerdebt.Config, error) {
	var job models.Job
	err := db.DB.WithContext(ctx).Select("rules_config").Where("tenant_id = ? AND job_type = ?", tenantID, CustomerDebtJobType).Take(&job).Error
	if err != nil {
		return customerdebt.Config{}, err
	}
	return parseCustomerDebtJobConfig(job.RulesConfig)
}

// loadCustomerDebtJob resolves a dashboard job within the current tenant.
func loadCustomerDebtJob(c *gin.Context) (models.Job, bool) {
	var job models.Job
	err := customerDebtJobQuery(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c), c.Param("jobId")).Take(&job).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "job_not_found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "customer_debt_job_unavailable"})
		}
		return job, false
	}
	return job, true
}

func customerDebtJobQuery(database *gorm.DB, tenantID, jobID string) *gorm.DB {
	return database.Where("tenant_id = ? AND id = ? AND job_type = ?", tenantID, jobID, CustomerDebtJobType)
}

type customerDebtRunStatus struct {
	ID           string     `json:"id" gorm:"column:id"`
	Status       string     `json:"status"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	ErrorMessage string     `json:"error_message,omitempty"`
}

func GetCustomerDebtReport(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if !ok {
		return
	}
	cfg, err := parseCustomerDebtJobConfig(job.RulesConfig)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "customer_debt_config_invalid", "details": err.Error()})
		return
	}

	runs := db.DB.WithContext(c.Request.Context()).Model(&models.JobRun{}).Where("job_id = ? AND tenant_id = ?", job.ID, job.TenantID)
	var latest customerDebtRunStatus
	err = runs.Session(&gorm.Session{}).Select("id", "status", "started_at", "finished_at", "error_message").
		Order("started_at DESC").Take(&latest).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "customer_debt_report_unavailable"})
		return
	}
	response := gin.H{
		"report": nil, "snapshot_at": nil, "latest_run": nil, "config": cfg,
	}
	if latest.ID != "" {
		response["latest_run"] = latest
	}
	var snapshot models.JobRun
	err = runs.Session(&gorm.Session{}).Where("status = ? AND JSON_LENGTH(summary) > 0", "success").
		Select("summary", "finished_at").Order("started_at DESC").Take(&snapshot).Error
	if err == nil {
		var report customerdebt.Report
		if err := json.Unmarshal([]byte(snapshot.Summary), &report); err != nil || report.AsOf == "" {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "customer_debt_report_invalid"})
			return
		}
		response["report"] = report
		response["snapshot_at"] = snapshot.FinishedAt
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "customer_debt_report_unavailable"})
		return
	}

	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, response)
}

type customerDebtExecution struct {
	job models.Job
	run models.JobRun
	cfg customerdebt.Config
}

func reserveCustomerDebtRun(ctx context.Context, database *gorm.DB, job models.Job) (customerDebtExecution, error) {
	var execution customerDebtExecution
	err := database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Both scheduled and manual refreshes reserve under the same job lock.
		if err := customerDebtJobQuery(tx, job.TenantID, job.ID).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&execution.job).Error; err != nil {
			return err
		}
		if !execution.job.IsActive {
			return errCustomerDebtJobStopped
		}
		var err error
		execution.cfg, err = parseCustomerDebtJobConfig(execution.job.RulesConfig)
		if err != nil {
			return err
		}
		var existing models.JobRun
		err = tx.Select("id").Take(&existing, "tenant_id = ? AND job_id = ? AND status = ?", job.TenantID, job.ID, "running").Error
		if err == nil {
			return errCustomerDebtJobRunning
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now := time.Now()
		execution.run = models.JobRun{
			ID: pkg.NewUUID(), JobID: job.ID, TenantID: job.TenantID, StartedAt: now,
			Status: "running", Summary: "{}", CreatedAt: now,
		}
		return tx.Create(&execution.run).Error
	})
	return execution, err
}

func (execution customerDebtExecution) runReport(ctx context.Context, database *gorm.DB, encryptionKey string) (*models.JobRun, error) {
	report, err := customerdebt.Fetch(ctx, database, execution.job.TenantID, encryptionKey, execution.cfg, nil, execution.run.StartedAt)
	return execution.finish(ctx, database, report, err)
}

func (execution customerDebtExecution) finish(ctx context.Context, database *gorm.DB, report customerdebt.Report, reportErr error) (*models.JobRun, error) {
	run := execution.run
	finished := time.Now()
	run.FinishedAt = &finished
	if reportErr == nil {
		// The dashboard stores aggregated balances only. A download always
		// rebuilds the exact customer's documents from Cloudify.
		for i := range report.Customers {
			report.Customers[i].Documents = nil
		}
		var encoded []byte
		encoded, reportErr = json.Marshal(report)
		if reportErr == nil {
			run.Status, run.Summary = "success", string(encoded)
		}
	}
	if reportErr != nil {
		run.Status = "error"
		run.ErrorMessage = "Cloudify chưa trả được báo cáo công nợ. Vui lòng kiểm tra kết nối và cấu hình rồi chạy lại."
	}

	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := database.WithContext(persistCtx).Transaction(func(tx *gorm.DB) error {
		var current models.Job
		if err := customerDebtJobQuery(tx, run.TenantID, run.JobID).Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current).Error; err != nil {
			return err
		}
		result := tx.Model(&models.JobRun{}).Where("id = ? AND job_id = ? AND tenant_id = ? AND status = ?", run.ID, run.JobID, run.TenantID, "running").
			Updates(map[string]any{"status": run.Status, "finished_at": finished, "summary": run.Summary, "error_message": run.ErrorMessage})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			// Cancellation and deletion can win the race after the fetch.
			return context.Canceled
		}
		if run.Status == "success" {
			// Keep the preceding snapshot until its replacement commits. Historical
			// runs retain status and timing without duplicating debtor balances.
			if err := tx.Model(&models.JobRun{}).
				Where("job_id = ? AND tenant_id = ? AND id <> ? AND status = ? AND JSON_LENGTH(summary) > 0",
					run.JobID, run.TenantID, run.ID, "success").
				Update("summary", "{}").Error; err != nil {
				return err
			}
		}
		return tx.Model(&current).Updates(map[string]any{"last_run_at": finished, "last_run_status": run.Status}).Error
	})
	return &run, errors.Join(reportErr, err)
}

// NewCustomerDebtJobRunner uses the normal Job scheduler registry.
func NewCustomerDebtJobRunner(encryptionKey string) func(context.Context, models.Job) (*models.JobRun, error) {
	return func(ctx context.Context, job models.Job) (*models.JobRun, error) {
		execution, err := reserveCustomerDebtRun(ctx, db.DB, job)
		if errors.Is(err, errCustomerDebtJobRunning) || errors.Is(err, errCustomerDebtJobStopped) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return execution.runReport(ctx, db.DB, encryptionKey)
	}
}

func RunCustomerDebtReport(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if ok {
		startCustomerDebtReport(c, job)
	}
}

func startCustomerDebtReport(c *gin.Context, job models.Job) {
	if !requireCustomerDebtCRM(c) {
		return
	}
	appConfig, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config_error"})
		return
	}
	execution, err := reserveCustomerDebtRun(c.Request.Context(), db.DB, job)
	switch {
	case errors.Is(err, errCustomerDebtJobRunning):
		c.JSON(http.StatusConflict, gin.H{"error": "customer_debt_job_running"})
		return
	case errors.Is(err, errCustomerDebtJobStopped):
		c.JSON(http.StatusConflict, gin.H{"error": "customer_debt_job_inactive"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "customer_debt_job_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	go func() {
		defer cancel()
		defer func() {
			if recovered := recover(); recovered != nil {
				_, _ = execution.finish(ctx, db.DB, customerdebt.Report{}, errors.New("customer debt job interrupted"))
				log.Printf("[customer-debt] job %s interrupted", job.ID)
			}
		}()
		if _, err := execution.runReport(ctx, db.DB, appConfig.EncryptionKey); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("[customer-debt] report refresh failed for job %s", job.ID)
		}
	}()

	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "job.customer_debt_run", "job", job.ID,
		"Làm mới báo cáo công nợ Cloudify", "", c.ClientIP())
	c.JSON(http.StatusAccepted, gin.H{"status": "running", "run_id": execution.run.ID})
}
