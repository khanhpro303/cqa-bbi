package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var evaluateOrderDebtHold = customerdebt.EvaluateHold

var loadOrderDebtHoldEncryptionKey = func() (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	return cfg.EncryptionKey, nil
}

func GetCloudifyOrderDebtHold(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	settings, err := customerdebt.LoadHoldSettings(c.Request.Context(), db.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tải được cấu hình giữ đơn."})
		return
	}
	c.JSON(http.StatusOK, cloudifyOrderDebtHoldResponse{
		Settings: settings,
		Health:   loadCloudifyOrderDebtHoldHealth(c, tenantID),
	})
}

type cloudifyOrderDebtHoldResponse struct {
	Settings customerdebt.HoldSettings   `json:"settings"`
	Health   cloudifyOrderDebtHoldHealth `json:"health"`
}

type cloudifyOrderDebtHoldHealth struct {
	ReportConfigured         bool   `json:"report_configured"`
	ReportIssue              string `json:"report_issue,omitempty"`
	UnknownDueLast24Hours    int64  `json:"unknown_due_last_24h"`
	UnknownDueCountAvailable bool   `json:"unknown_due_count_available"`
}

func loadCloudifyOrderDebtHoldHealth(c *gin.Context, tenantID string) cloudifyOrderDebtHoldHealth {
	health := cloudifyOrderDebtHoldHealth{UnknownDueCountAvailable: true}
	if _, err := customerdebt.LoadJobConfig(c.Request.Context(), db.DB, tenantID); err == nil {
		health.ReportConfigured = true
	} else if errors.Is(err, gorm.ErrRecordNotFound) {
		health.ReportIssue = "not_configured"
	} else {
		health.ReportIssue = "invalid_config"
	}

	err := db.DB.WithContext(c.Request.Context()).Model(&models.OrderAction{}).
		Where("tenant_id = ? AND created_at >= ?", tenantID, time.Now().Add(-24*time.Hour)).
		Where("JSON_UNQUOTE(JSON_EXTRACT(debt_hold, '$.reason')) = ?", customerdebt.HoldReasonUnknownDue).
		Count(&health.UnknownDueLast24Hours).Error
	if err != nil {
		health.UnknownDueLast24Hours = 0
		health.UnknownDueCountAvailable = false
	}
	return health
}

func SaveCloudifyOrderDebtHold(c *gin.Context) {
	var settings customerdebt.HoldSettings
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&settings) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dữ liệu giữ đơn không hợp lệ."})
		return
	}
	if err := customerdebt.ValidateHoldSettings(settings); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := customerdebt.SaveHoldSettings(c.Request.Context(), db.DB, middleware.GetTenantID(c), settings); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không lưu được cấu hình giữ đơn."})
		return
	}
	tenantID := middleware.GetTenantID(c)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "cloudify_orders.debt_hold_saved", "tenant", tenantID, "", "", c.ClientIP())
	GetCloudifyOrderDebtHold(c)
}

type cloudifyOrderDebtHoldTestBody struct {
	CustomerCode string                     `json:"customer_code"`
	Settings     *customerdebt.HoldSettings `json:"settings,omitempty"`
}

func TestCloudifyOrderDebtHold(c *gin.Context) {
	var body cloudifyOrderDebtHoldTestBody
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&body) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Dữ liệu kiểm tra không hợp lệ."})
		return
	}
	body.CustomerCode = strings.TrimSpace(body.CustomerCode)
	if body.CustomerCode == "" || len([]rune(body.CustomerCode)) > 100 || strings.ContainsAny(body.CustomerCode, ",\r\n") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cần đúng một mã khách Cloudify."})
		return
	}
	settings := customerdebt.HoldSettings{}
	var err error
	if body.Settings == nil {
		settings, err = customerdebt.LoadHoldSettings(c.Request.Context(), db.DB, middleware.GetTenantID(c))
	} else {
		settings = *body.Settings
		err = customerdebt.ValidateHoldSettings(settings)
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	key, err := loadOrderDebtHoldEncryptionKey()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không đọc được cấu hình máy chủ."})
		return
	}
	hold, checkErr := evaluateOrderDebtHold(c.Request.Context(), db.DB, middleware.GetTenantID(c), key, body.CustomerCode, settings)
	if checkErr != nil {
		// The preview must expose fail-open/unknown health instead of making the
		// configuration screen look successful while ERP reads are unavailable.
		hold.Reason = customerdebt.HoldReasonERPError
	}
	c.JSON(http.StatusOK, hold)
}
