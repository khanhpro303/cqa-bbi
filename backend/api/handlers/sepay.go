package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/sepay"
	"gorm.io/gorm"
)

const sepayWebhookPathPrefix = "/api/v1/webhooks/sepay/"

// SePayWebhookHandler receives SePay's transaction webhook.
//
// POST /api/v1/webhooks/sepay/:tenantId
//
// The call must carry the tenant's HMAC signature (X-SePay-Signature,
// X-SePay-Timestamp) or API key (Authorization: Apikey …). The transaction
// is stored once by SePay's id, then the reply {"success": true} goes back;
// the group notices are sent after the reply. A call CQA could not store
// gets a 5xx, so SePay retries it when "Tự động gửi lại khi server trả lỗi"
// is on.
func SePayWebhookHandler(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := strings.TrimSpace(c.Param("tenantId"))
		if len(tenantID) != 36 {
			c.JSON(http.StatusNotFound, gin.H{"success": false})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, sepay.MaxBodyBytes+1))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false})
			return
		}
		if len(raw) > sepay.MaxBodyBytes {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false})
			return
		}
		ctx := c.Request.Context()
		now := time.Now()
		auth, err := sepay.LoadAuth(ctx, db.DB, tenantID, cfg.EncryptionKey)
		if err != nil {
			log.Printf("[sepay] tenant %s: cannot read webhook settings", tenantID)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false})
			return
		}
		if err := sepay.Verify(auth, sepay.Headers{
			Signature:     c.GetHeader("X-SePay-Signature"),
			Timestamp:     c.GetHeader("X-SePay-Timestamp"),
			Authorization: c.GetHeader("Authorization"),
		}, raw, now); err != nil {
			if sepayTenantExists(ctx, tenantID) {
				sepay.RecordRejected(ctx, db.DB, tenantID, err, now)
			}
			log.Printf("[sepay] tenant %s: webhook rejected: %v", tenantID, err)
			c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "unauthorized"})
			return
		}
		payload, err := sepay.ParsePayload(sepayJSONBody(c.ContentType(), raw))
		if err != nil {
			sepay.RecordRejected(ctx, db.DB, tenantID, err, now)
			log.Printf("[sepay] tenant %s: bad payload", tenantID)
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "bad payload"})
			return
		}
		tx, inserted, err := sepay.Store(ctx, db.DB, payload.Transaction(tenantID, raw, now))
		if err != nil {
			log.Printf("[sepay] tenant %s: store transaction %d failed (%T)", tenantID, tx.SePayID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false})
			return
		}
		// Logs carry ids and amounts only: no memo, name or full account number.
		log.Printf("[sepay] tenant %s: transaction %d %s %d on %s (new=%t)",
			tenantID, tx.SePayID, tx.TransferType, tx.TransferAmount, sepay.MaskAccount(tx.AccountNumber), inserted)
		c.JSON(http.StatusOK, gin.H{"success": true})

		sepay.ClearRejected(context.WithoutCancel(ctx), db.DB, tenantID)
		if tx.Status != sepay.StatusReceived {
			return
		}
		go func(tx models.SePayTransaction) {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[security] panic in SePay notice for tenant %s: %v", tx.TenantID, r)
				}
			}()
			bg, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			sepay.PublishReceived(bg, tx.TenantID)
			if err := sepay.NewProcessor(db.DB).Process(bg, tx); err != nil {
				log.Printf("[sepay] tenant %s: notify transaction %d: %v (will retry)", tx.TenantID, tx.SePayID, err)
			}
		}(tx)
	}
}

// sepayJSONBody accepts SePay's form-encoded variants by turning them into JSON.
func sepayJSONBody(contentType string, raw []byte) []byte {
	if contentType != "application/x-www-form-urlencoded" && contentType != "multipart/form-data" {
		return raw
	}
	values, err := url.ParseQuery(string(raw))
	if err != nil {
		return raw
	}
	m := map[string]string{}
	for k, v := range values {
		if len(v) > 0 {
			m[k] = v[0]
		}
	}
	b, _ := json.Marshal(m)
	return b
}

func sepayTenantExists(ctx context.Context, tenantID string) bool {
	var n int64
	db.DB.WithContext(ctx).Model(&models.Tenant{}).Where("id = ?", tenantID).Count(&n)
	return n > 0
}

// sepayAccountSeen is one bank account (or VA) SePay has sent transactions for.
type sepayAccountSeen struct {
	Gateway       string    `json:"gateway"`
	AccountNumber string    `json:"account_number"`
	SubAccount    string    `json:"sub_account,omitempty"`
	Count         int64     `json:"count"`
	LastAt        time.Time `json:"last_at"`
}

func querySePayAccountsSeen(ctx context.Context, tenantID string, limit, offset int) ([]sepayAccountSeen, error) {
	var rows []sepayAccountSeen
	query := db.DB.WithContext(ctx).Model(&models.SePayTransaction{}).
		Select("gateway, account_number, sub_account, COUNT(*) AS count, MAX(transaction_date) AS last_at").
		Where("tenant_id = ?", tenantID).
		Group("gateway, account_number, sub_account").
		Order("last_at DESC, gateway ASC, account_number ASC, sub_account ASC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	if offset > 0 {
		query = query.Offset(offset)
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []sepayAccountSeen{}
	}
	return rows, nil
}

func sepayAccountsSeen(ctx context.Context, tenantID string) []sepayAccountSeen {
	rows, _ := querySePayAccountsSeen(ctx, tenantID, 100, 0)
	if rows == nil {
		return []sepayAccountSeen{}
	}
	return rows
}

func sepayAccountsPage(ctx context.Context, tenantID string, page int) ([]sepayAccountSeen, int64, int, error) {
	grouped := db.DB.WithContext(ctx).Model(&models.SePayTransaction{}).
		Select("1").
		Where("tenant_id = ?", tenantID).
		Group("gateway, account_number, sub_account")
	var total int64
	if err := db.DB.WithContext(ctx).Table("(?) AS sepay_account_groups", grouped).Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}

	const pageSize = 10
	lastPage := int((total + pageSize - 1) / pageSize)
	if lastPage < 1 {
		lastPage = 1
	}
	if page > lastPage {
		page = lastPage
	}
	rows, err := querySePayAccountsSeen(ctx, tenantID, pageSize, (page-1)*pageSize)
	return rows, total, page, err
}

func sepayLastReceived(ctx context.Context, tenantID string) *time.Time {
	var row models.SePayTransaction
	if err := db.DB.WithContext(ctx).Select("created_at").Where("tenant_id = ?", tenantID).
		Order("created_at DESC").Limit(1).Find(&row).Error; err != nil || row.CreatedAt.IsZero() {
		return nil
	}
	return &row.CreatedAt
}

// GetSePaySettings shows the webhook address and connection state.
// GET /tenants/:tenantId/settings/sepay
func GetSePaySettings(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		ctx := c.Request.Context()
		status, err := sepay.LoadStatus(ctx, db.DB, tenantID, cfg.EncryptionKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được cài đặt SePay."})
			return
		}
		var jobs int64
		db.DB.WithContext(ctx).Model(&models.Job{}).
			Where("tenant_id = ? AND job_type = ? AND is_active = ?", tenantID, sepay.JobType, true).Count(&jobs)
		webhookURL := ""
		if base := strings.TrimRight(notifications.AppBaseURL(tenantID), "/"); base != "" && !strings.Contains(base, "localhost") {
			webhookURL = base + sepayWebhookPathPrefix + tenantID
		}
		response := gin.H{
			"webhook_path":     sepayWebhookPathPrefix + tenantID,
			"webhook_url":      webhookURL,
			"status":           status,
			"last_received_at": sepayLastReceived(ctx, tenantID),
			"active_jobs":      jobs,
		}
		pageText := strings.TrimSpace(c.Query("page"))
		if pageText == "" {
			response["accounts"] = sepayAccountsSeen(ctx, tenantID)
		} else {
			page, err := strconv.Atoi(pageText)
			if err != nil || page < 1 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_page"})
				return
			}
			accounts, total, actualPage, err := sepayAccountsPage(ctx, tenantID, page)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được danh sách tài khoản SePay."})
				return
			}
			response["accounts"] = accounts
			response["accounts_total"] = total
			response["accounts_page"] = actualPage
		}
		c.JSON(http.StatusOK, response)
	}
}

// SaveSePaySettings stores the authentication type and a secret the person
// copied from my.sepay.vn (or keeps the stored one when secret is empty).
// PUT /tenants/:tenantId/settings/sepay
func SaveSePaySettings(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		var body struct {
			AuthType string `json:"auth_type"`
			Secret   string `json:"secret"`
		}
		if c.ShouldBindJSON(&body) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Dữ liệu không hợp lệ."})
			return
		}
		ctx := c.Request.Context()
		if strings.TrimSpace(body.Secret) == "" {
			current, err := sepay.LoadAuth(ctx, db.DB, tenantID, cfg.EncryptionKey)
			if err == nil && current.Type != body.AuthType && current.Secret != "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Đổi kiểu xác thực thì cần nhập khoá mới cho kiểu đó."})
				return
			}
		}
		if err := sepay.SaveAuth(ctx, db.DB, tenantID, cfg.EncryptionKey, body.AuthType, body.Secret); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		sepay.ClearRejected(ctx, db.DB, tenantID)
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "sepay.webhook_auth_saved", "tenant", tenantID,
			"Lưu xác thực webhook SePay: "+body.AuthType, "", c.ClientIP())
		status, _ := sepay.LoadStatus(ctx, db.DB, tenantID, cfg.EncryptionKey)
		c.JSON(http.StatusOK, gin.H{"status": status})
	}
}

// GenerateSePaySecret creates a new random secret, stores it and returns it
// once, to paste into the SePay webhook form.
// POST /tenants/:tenantId/settings/sepay/secret
func GenerateSePaySecret(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		var body struct {
			AuthType string `json:"auth_type"`
		}
		_ = c.ShouldBindJSON(&body)
		if body.AuthType == "" {
			body.AuthType = sepay.AuthHMAC
		}
		secret, err := sepay.GenerateSecret()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tạo được khoá."})
			return
		}
		ctx := c.Request.Context()
		if err := sepay.SaveAuth(ctx, db.DB, tenantID, cfg.EncryptionKey, body.AuthType, secret); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		sepay.ClearRejected(ctx, db.DB, tenantID)
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "sepay.webhook_secret_generated", "tenant", tenantID,
			"Tạo khoá webhook SePay mới ("+body.AuthType+")", "", c.ClientIP())
		status, _ := sepay.LoadStatus(ctx, db.DB, tenantID, cfg.EncryptionKey)
		c.JSON(http.StatusOK, gin.H{"secret": secret, "status": status})
	}
}

// ListSePayAccounts lists the accounts SePay has sent, for the job form.
// GET /tenants/:tenantId/jobs/sepay/setup
func GetSePayJobSetup(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		ctx := c.Request.Context()
		status, _ := sepay.LoadStatus(ctx, db.DB, tenantID, cfg.EncryptionKey)
		c.JSON(http.StatusOK, gin.H{
			"connected":        status.HasSecret,
			"last_received_at": sepayLastReceived(ctx, tenantID),
			"accounts":         sepayAccountsSeen(ctx, tenantID),
		})
	}
}

type sepayTransactionRow struct {
	ID              string     `json:"id"`
	SePayID         int64      `json:"sepay_id"`
	Gateway         string     `json:"gateway"`
	AccountNumber   string     `json:"account_number"`
	AccountLabel    string     `json:"account_label"`
	TransactionDate time.Time  `json:"transaction_date"`
	TransferType    string     `json:"transfer_type"`
	TransferAmount  int64      `json:"transfer_amount"`
	Code            string     `json:"code"`
	Content         string     `json:"content"`
	ReferenceCode   string     `json:"reference_code"`
	Matched         bool       `json:"matched"`
	Delivery        *gin.H     `json:"delivery"`
	ReceivedAt      time.Time  `json:"received_at"`
	ProcessedAt     *time.Time `json:"processed_at"`
}

// GetSePayJobOverview lists recent transactions with what this job did.
// GET /tenants/:tenantId/jobs/:jobId/sepay
func GetSePayJobOverview(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		ctx := c.Request.Context()
		job, ok := loadSePayJob(c)
		if !ok {
			return
		}
		limit := 50
		if n, err := strconv.Atoi(c.Query("limit")); err == nil && n > 0 && n <= 200 {
			limit = n
		}
		var txs []models.SePayTransaction
		db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("transaction_date DESC, sepay_id DESC").Limit(limit).Find(&txs)
		keys := make([]string, 0, len(txs))
		for _, tx := range txs {
			keys = append(keys, strconv.FormatInt(tx.SePayID, 10))
		}
		deliveries := map[string]models.JobEventDelivery{}
		if len(keys) > 0 {
			var rows []models.JobEventDelivery
			db.DB.WithContext(ctx).Where("job_id = ? AND event_type = ? AND event_key IN ?", job.ID, sepay.EventTransaction, keys).Find(&rows)
			for _, r := range rows {
				deliveries[r.EventKey] = r
			}
		}
		cfgJob := sepay.ParseConfig(job.RulesConfig)
		labels := map[string]string{}
		for _, a := range cfgJob.Accounts {
			labels[a.Number] = a.Label
		}
		out := make([]sepayTransactionRow, 0, len(txs))
		for _, tx := range txs {
			row := sepayTransactionRow{
				ID: tx.ID, SePayID: tx.SePayID, Gateway: tx.Gateway, AccountNumber: tx.AccountNumber,
				AccountLabel: labels[tx.AccountNumber], TransactionDate: tx.TransactionDate,
				TransferType: tx.TransferType, TransferAmount: tx.TransferAmount, Code: tx.Code,
				Content: tx.Content, ReferenceCode: tx.ReferenceCode, Matched: cfgJob.Accepts(tx),
				ReceivedAt: tx.CreatedAt, ProcessedAt: tx.ProcessedAt,
			}
			if d, ok := deliveries[strconv.FormatInt(tx.SePayID, 10)]; ok {
				row.Delivery = &gin.H{"id": d.ID, "status": d.Status, "error": d.Error, "attempts": d.Attempts, "sent_at": d.SentAt, "created_at": d.CreatedAt}
			}
			out = append(out, row)
		}
		status, _ := sepay.LoadStatus(ctx, db.DB, tenantID, cfg.EncryptionKey)
		c.JSON(http.StatusOK, gin.H{
			"transactions":     out,
			"connected":        status.HasSecret,
			"last_error":       status.LastError,
			"last_received_at": sepayLastReceived(ctx, tenantID),
		})
	}
}

func loadSePayJob(c *gin.Context) (models.Job, bool) {
	var job models.Job
	if err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", c.Param("jobId"), middleware.GetTenantID(c)).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "job_not_found"})
		return job, false
	}
	if job.JobType != sepay.JobType {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Tác vụ này không phải loại báo tiền chuyển khoản."})
		return job, false
	}
	return job, true
}

func sepayOutcomeJSON(o jobevents.Outcome) gin.H {
	return gin.H{"status": o.Status, "sent": o.Sent, "outputs": o.Outputs, "errors": o.Errors}
}

// TestSePayJob sends a made-up transaction to the job's outputs.
// POST /tenants/:tenantId/jobs/:jobId/sepay/test
func TestSePayJob(c *gin.Context) {
	job, ok := loadSePayJob(c)
	if !ok {
		return
	}
	tx := sepay.SampleTransaction(job.TenantID, sepay.ParseConfig(job.RulesConfig), time.Now())
	outcome := jobevents.NewDispatcher(db.DB).SendTest(c.Request.Context(), job, sepay.Event(tx))
	code := http.StatusOK
	if outcome.Status == jobevents.StatusFailed {
		code = http.StatusBadRequest
	}
	c.JSON(code, sepayOutcomeJSON(outcome))
}

// ResendSePayDelivery retries a notice that failed for at least one output.
// POST /tenants/:tenantId/jobs/:jobId/sepay/deliveries/:deliveryId/resend
func ResendSePayDelivery(c *gin.Context) {
	job, ok := loadSePayJob(c)
	if !ok {
		return
	}
	outcome, err := jobevents.NewDispatcher(db.DB).Resend(c.Request.Context(), job.TenantID, job.ID, c.Param("deliveryId"))
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy thông báo này."})
		return
	case errors.Is(err, jobevents.ErrDeliveryUnconfirmed):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	case err != nil:
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "sepay.notice_resent", "job", job.ID,
		"Gửi lại thông báo tiền chuyển khoản", "", c.ClientIP())
	c.JSON(http.StatusOK, sepayOutcomeJSON(outcome))
}

// SendSePayNoticeNow notifies this job about a transaction it has not
// handled yet (e.g. one that arrived before the job was created or while its
// filters excluded it). Each transaction still reaches the job only once.
// POST /tenants/:tenantId/jobs/:jobId/sepay/transactions/:txId/notify
func SendSePayNoticeNow(c *gin.Context) {
	job, ok := loadSePayJob(c)
	if !ok {
		return
	}
	var tx models.SePayTransaction
	if err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", c.Param("txId"), job.TenantID).First(&tx).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy giao dịch."})
		return
	}
	outcome, err := jobevents.NewDispatcher(db.DB).FireJob(c.Request.Context(), job, sepay.Event(tx))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "sepay.notice_sent_manually", "job", job.ID,
		"Gửi thông báo cho giao dịch SePay "+strconv.FormatInt(tx.SePayID, 10), "", c.ClientIP())
	c.JSON(http.StatusOK, sepayOutcomeJSON(outcome))
}

// SetSePayJobActive pauses or resumes a transfer-notice job.
// POST /tenants/:tenantId/jobs/:jobId/sepay/active
func SetSePayJobActive(c *gin.Context) {
	job, ok := loadSePayJob(c)
	if !ok {
		return
	}
	var req struct {
		Active *bool `json:"active" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if err := db.DB.Model(&models.Job{}).Where("id = ? AND tenant_id = ?", job.ID, job.TenantID).
		Updates(map[string]any{"is_active": *req.Active, "updated_at": time.Now()}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không lưu được."})
		return
	}
	action := "Tạm dừng"
	if *req.Active {
		action = "Bật lại"
	}
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "job.update", "job", job.ID,
		action+" báo tiền chuyển khoản '"+job.Name+"'", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"is_active": *req.Active})
}
