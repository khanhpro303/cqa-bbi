package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/reconciliation"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
)

const customerDebtPreviewAudience = "customer-debt-reminder"

type customerDebtPreviewClaims struct {
	jwt.RegisteredClaims
	TenantID   string            `json:"tenant_id"`
	JobID      string            `json:"job_id"`
	Customer   string            `json:"customer"`
	ReportHash string            `json:"report_hash"`
	Recipients map[string]string `json:"recipients"`
}

type customerDebtRecipient struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func customerDebtDeliveryError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"error": code, "message": message})
}

func loadCustomerDebtStatement(c *gin.Context, job models.Job, server *config.Config, code string) (customerdebt.Report, customerdebt.Customer, customerdebt.Config, bool) {
	if !isCustomerDebtCode(code) {
		customerDebtDeliveryError(c, http.StatusBadRequest, "invalid_customer_code", "Cần mã Cloudify của đúng một khách hàng.")
		return customerdebt.Report{}, customerdebt.Customer{}, customerdebt.Config{}, false
	}
	cfg, err := parseCustomerDebtJobConfig(job.RulesConfig)
	if err != nil {
		customerDebtDeliveryError(c, http.StatusConflict, "debt_report_not_configured", "Hãy kiểm tra cấu hình nguồn trong tác vụ Báo cáo công nợ.")
		return customerdebt.Report{}, customerdebt.Customer{}, cfg, false
	}
	report, err := customerdebt.Fetch(c.Request.Context(), db.DB, job.TenantID, server.EncryptionKey, cfg, []string{code}, time.Now())
	if err != nil {
		customerDebtDeliveryError(c, http.StatusBadGateway, "debt_unavailable", "Cloudify chưa trả được dữ liệu công nợ chi tiết. Vui lòng thử lại sau.")
		return customerdebt.Report{}, customerdebt.Customer{}, cfg, false
	}
	customer, ok := report.Customer(code)
	if !ok {
		customerDebtDeliveryError(c, http.StatusNotFound, "no_debt_records", "Chưa có chứng từ của mã khách này trong phạm vi báo cáo.")
	}
	return report, customer, cfg, ok
}

func GetCustomerDebtDetails(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if !ok {
		return
	}
	server, err := config.Load()
	if err != nil {
		customerDebtDeliveryError(c, http.StatusServiceUnavailable, "debt_unavailable", "Máy chủ chưa sẵn sàng tải chứng từ công nợ.")
		return
	}
	report, customer, _, ok := loadCustomerDebtStatement(c, job, server, strings.TrimSpace(c.Query("customer_code")))
	if !ok {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"customer": customer, "from_date": report.StartDate,
		"as_of": report.AsOf, "currency": report.Currency})
}

func DownloadCustomerDebtExcel(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if !ok {
		return
	}
	server, err := config.Load()
	if err != nil {
		customerDebtDeliveryError(c, http.StatusServiceUnavailable, "debt_unavailable", "Máy chủ chưa sẵn sàng tạo Excel.")
		return
	}
	report, customer, _, ok := loadCustomerDebtStatement(c, job, server, strings.TrimSpace(c.Query("customer_code")))
	if !ok {
		return
	}
	filename, data, err := customerdebt.Workbook(report, customer)
	if err != nil {
		customerDebtDeliveryError(c, http.StatusInternalServerError, "workbook_failed", "Chưa tạo được file Excel.")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	c.Data(http.StatusOK, customerdebt.WorkbookContentType, data)
}

func PreviewCustomerDebtReminder(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if !ok {
		return
	}
	var req struct {
		CustomerCode string `json:"customer_code" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		customerDebtDeliveryError(c, http.StatusBadRequest, "invalid_customer_code", "Cần mã Cloudify của đúng một khách hàng.")
		return
	}
	userID := middleware.GetUserID(c)
	server, err := config.Load()
	if err != nil || userID == "" {
		customerDebtDeliveryError(c, http.StatusServiceUnavailable, "debt_unavailable", "Máy chủ chưa sẵn sàng tạo lời nhắc.")
		return
	}
	report, customer, cfg, ok := loadCustomerDebtStatement(c, job, server, strings.TrimSpace(req.CustomerCode))
	if !ok {
		return
	}
	if customer.Totals.DueAmount <= 0 && customer.Totals.DueSoonAmount <= 0 {
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{"customer": customer, "from_date": report.StartDate,
			"as_of": report.AsOf, "currency": report.Currency})
		return
	}
	message, filename, workbook, ok := customerDebtReminderContents(c, report, customer, cfg)
	if !ok {
		return
	}
	recipients, destinations, err := customerDebtRecipients(c.Request.Context(), job.TenantID, customer.Code)
	if err != nil {
		customerDebtDeliveryError(c, http.StatusBadGateway, "recipients_unavailable", "Chưa kiểm tra được các nhóm CRM nhận file.")
		return
	}
	claims := customerDebtPreviewClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "cqa", Subject: userID, Audience: jwt.ClaimStrings{customerDebtPreviewAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		},
		TenantID: job.TenantID, JobID: job.ID, Customer: customer.Code,
		ReportHash: customerDebtReportHash(report, message), Recipients: destinations,
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(server.EncryptionKey))
	if err != nil {
		customerDebtDeliveryError(c, http.StatusInternalServerError, "preview_failed", "Chưa tạo được bản xem trước.")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"message": message, "filename": filename, "file_size": len(workbook), "recipients": recipients,
		"customer": customer, "from_date": report.StartDate, "as_of": report.AsOf, "currency": report.Currency, "preview_token": token})
}

func SendCustomerDebtReminder(c *gin.Context) {
	job, ok := loadCustomerDebtJob(c)
	if !ok {
		return
	}
	var req struct {
		PreviewToken string `json:"preview_token" binding:"required,max=32768"`
		RecipientID  string `json:"recipient_id" binding:"required,max=64"`
	}
	if c.ShouldBindJSON(&req) != nil {
		customerDebtDeliveryError(c, http.StatusBadRequest, "preview_required", "Cần xem trước lời nhắc và chọn nhóm CRM nhận file.")
		return
	}
	server, err := config.Load()
	if err != nil {
		customerDebtDeliveryError(c, http.StatusServiceUnavailable, "debt_unavailable", "Máy chủ chưa sẵn sàng gửi lời nhắc.")
		return
	}
	claims, valid := verifyCustomerDebtPreview(req.PreviewToken, server.EncryptionKey, job, middleware.GetUserID(c))
	if !valid || claims.Recipients[req.RecipientID] == "" {
		customerDebtDeliveryError(c, http.StatusConflict, "preview_expired", "Bản xem trước đã hết hạn hoặc nhóm nhận đã thay đổi. Hãy xem lại trước khi gửi.")
		return
	}
	report, customer, cfg, ok := loadCustomerDebtStatement(c, job, server, claims.Customer)
	if !ok {
		return
	}
	message, filename, workbook, ok := customerDebtReminderContents(c, report, customer, cfg)
	if !ok {
		return
	}
	hash := customerDebtReportHash(report, message)
	if hash != claims.ReportHash {
		customerDebtDeliveryError(c, http.StatusConflict, "preview_changed", "Dữ liệu công nợ hoặc nội dung lời nhắc đã thay đổi. Hãy xem trước lại.")
		return
	}

	ctx := c.Request.Context()
	var group models.CRMGroup
	err = db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", job.TenantID, req.RecipientID).Take(&group).Error
	if err != nil {
		customerDebtDeliveryError(c, http.StatusConflict, "recipient_changed", "Nhóm nhận không còn hợp lệ. Hãy xem trước lại.")
		return
	}
	dest, valid := authorizeCustomerDebtRecipient(ctx, group, customer.Code)
	if !valid || claims.Recipients[req.RecipientID] != customerDebtDestinationHash(dest) {
		customerDebtDeliveryError(c, http.StatusConflict, "recipient_changed", "Thông tin hoặc quyền gửi của nhóm đã thay đổi. Hãy xem trước lại.")
		return
	}
	// The same reviewed amount, statement and destination use one delivery ID
	// across browser retries. The gateway keeps sent and uncertain receipts.
	deliveryID := customerDebtHash("debt-xlsx", job.TenantID, job.ID, hash, customerDebtDestinationHash(dest))
	result := sendPersonalZaloCustomerDebt(ctx, server, dest, deliveryID, filename, message, workbook)
	detail, _ := json.Marshal(gin.H{"customer_code": customer.Code, "crm_group_id": group.ID, "delivery_id": deliveryID, "status": result.Outcome})
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c),
		"job.debt_reminder_send", "job", job.ID, string(detail), result.Reason, c.ClientIP())
	switch result.Outcome {
	case reconciliationjob.OutcomeSent:
		c.JSON(http.StatusOK, gin.H{"status": "sent"})
	case reconciliationjob.OutcomeUnconfirmed:
		customerDebtDeliveryError(c, http.StatusConflict, "delivery_unconfirmed", result.Reason)
	default:
		customerDebtDeliveryError(c, http.StatusBadGateway, "delivery_failed", result.Reason)
	}
}

func customerDebtReminderContents(c *gin.Context, report customerdebt.Report, customer customerdebt.Customer, cfg customerdebt.Config) (string, string, []byte, bool) {
	if customer.Totals.DueAmount <= 0 && customer.Totals.DueSoonAmount <= 0 {
		customerDebtDeliveryError(c, http.StatusUnprocessableEntity, "no_amount_to_remind", "Khách chưa có khoản đến hạn hoặc sắp đến hạn.")
		return "", "", nil, false
	}
	message, err := customerdebt.Reminder(report, customer, cfg.TemplateFor(customer))
	message = strings.TrimSpace(message)
	if err != nil || message == "" || len([]rune(message)) > 2000 || strings.ContainsRune(message, 0) {
		customerDebtDeliveryError(c, http.StatusConflict, "invalid_reminder", "Kiểm tra lại mẫu lời nhắc. Nội dung gửi tối đa 2.000 ký tự.")
		return "", "", nil, false
	}
	filename, data, err := customerdebt.Workbook(report, customer)
	if err != nil || len(data) > 5_000_000 {
		customerDebtDeliveryError(c, http.StatusUnprocessableEntity, "workbook_failed", "Chưa tạo được file Excel để gửi. Zalo chỉ nhận file công nợ tối đa 5 MB.")
		return "", "", nil, false
	}
	return message, filename, data, true
}

func verifyCustomerDebtPreview(token, key string, job models.Job, subject string) (customerDebtPreviewClaims, bool) {
	var claims customerDebtPreviewClaims
	parsed, err := jwt.ParseWithClaims(token, &claims, func(_ *jwt.Token) (any, error) { return []byte(key), nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer("cqa"),
		jwt.WithAudience(customerDebtPreviewAudience), jwt.WithExpirationRequired(), jwt.WithSubject(subject))
	valid := err == nil && parsed.Valid && subject != "" && claims.Subject == subject &&
		claims.TenantID == job.TenantID && claims.JobID == job.ID && isCustomerDebtCode(claims.Customer) && claims.ReportHash != ""
	return claims, valid
}

func customerDebtReportHash(report customerdebt.Report, message string) string {
	data, _ := json.Marshal(report)
	return customerDebtHash(string(data), message)
}

func customerDebtDestinationHash(d reconciliation.ScheduledDestination) string {
	return customerDebtHash(d.Channel.ID, d.Channel.ExternalID, d.ThreadID)
}

func customerDebtHash(values ...string) string {
	data, _ := json.Marshal(values)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func customerDebtRecipients(ctx context.Context, tenantID, code string) ([]customerDebtRecipient, map[string]string, error) {
	tx := db.DB.WithContext(ctx)
	var groups []models.CRMGroup
	matching := tx.Model(&models.CRMGroupCustomerCode{}).Select("group_id").
		Where("tenant_id = ? AND customer_code = ?", tenantID, code)
	err := tx.Where("tenant_id = ? AND needs_management = ? AND (customer_code = ? OR id IN (?))", tenantID, true, code, matching).
		Order("name, id").Limit(50).Find(&groups).Error
	recipients := []customerDebtRecipient{}
	destinations := map[string]string{}
	if err != nil {
		return recipients, destinations, err
	}
	for _, group := range groups {
		if dest, valid := authorizeCustomerDebtRecipient(ctx, group, code); valid {
			recipients = append(recipients, customerDebtRecipient{ID: group.ID, Label: group.Name})
			destinations[group.ID] = customerDebtDestinationHash(dest)
		}
	}
	return recipients, destinations, nil
}

func authorizeCustomerDebtRecipient(ctx context.Context, group models.CRMGroup, code string) (reconciliation.ScheduledDestination, bool) {
	dest, err := reconciliation.AuthorizeScheduledCustomerDebtGroup(ctx, db.DB, group.TenantID, group.ChannelID, group.ID, code)
	return dest, err == nil
}
