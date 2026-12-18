package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	cloudifyPaymentRevision            = regexp.MustCompile(`^[a-f0-9]{64}$`)
	errCloudifyPaymentProfilesConflict = errors.New("cấu hình VietQR đã thay đổi. Mở lại cấu hình để tải phiên bản mới nhất")
)

func applyCloudifyPaymentProfileSettings(body cloudifyOrderSettingsBody, values map[string]string) error {
	if body.PaymentProfiles == nil && body.ReceiptPaymentProfileID == nil && body.DropshipPaymentProfileID == nil && body.PaymentProfilesRevision == nil {
		return applyCloudifyPaymentSettings(body, values)
	}
	if body.PaymentProfiles == nil || body.ReceiptPaymentProfileID == nil || body.PaymentProfilesRevision == nil ||
		!cloudifyPaymentRevision.MatchString(*body.PaymentProfilesRevision) {
		return errors.New("cần gửi danh sách mã, mã dùng cho phiếu và phiên bản cấu hình VietQR mới nhất")
	}
	if body.PaymentBankBIN != nil || body.PaymentAccountNo != nil || body.PaymentAccountName != nil {
		return errors.New("chỉ gửi một định dạng cấu hình VietQR trong mỗi lần lưu")
	}
	dropshipID := ""
	if body.DropshipPaymentProfileID != nil {
		dropshipID = *body.DropshipPaymentProfileID
	}
	config, err := cloudifyorders.NewPaymentProfileConfig(body.PaymentProfiles, *body.ReceiptPaymentProfileID, dropshipID)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return err
	}
	values[cloudifyorders.KeyPaymentProfiles] = string(encoded)
	// Mirror the receipt destination for older app versions during a rollback.
	account := config.ReceiptAccount()
	values[cloudifyorders.KeyPaymentBankBIN] = account.BankBIN
	values[cloudifyorders.KeyPaymentAccountNo] = account.AccountNo
	values[cloudifyorders.KeyPaymentAccountName] = account.AccountName
	return nil
}

func saveCloudifyWatchSettings(ctx context.Context, tenantID string, values map[string]string, revision *string) error {
	database := db.DB.WithContext(ctx)
	if _, updatesPayment := values[cloudifyorders.KeyPaymentBankBIN]; !updatesPayment {
		return saveCloudifyWatchValues(database, tenantID, values)
	}
	return database.Transaction(func(tx *gorm.DB) error {
		// Both generations of payment writers take the same tenant-scoped lock.
		// A blank row leaves the legacy account effective until the first list save.
		now := time.Now()
		row := models.AppSetting{
			ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: cloudifyorders.KeyPaymentProfiles, CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		var current models.AppSetting
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND setting_key = ?", tenantID, cloudifyorders.KeyPaymentProfiles).
			First(&current).Error; err != nil {
			return err
		}
		if revision == nil {
			if current.ValuePlain != "" {
				return errCloudifyPaymentProfilesConflict
			}
		} else if current.ValuePlain != values[cloudifyorders.KeyPaymentProfiles] {
			settings, err := cloudifyorders.LoadSettings(tx, tenantID)
			if err != nil {
				return err
			}
			if settings.PaymentProfilesRevision != *revision {
				return errCloudifyPaymentProfilesConflict
			}
		}
		return saveCloudifyWatchValues(tx, tenantID, values)
	})
}

// PreviewCloudifyVietQR renders the bank details in the request without saving settings.
func PreviewCloudifyVietQR(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var input cloudifyorders.VietQRPreviewInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "dữ liệu xem trước không hợp lệ"})
		return
	}
	data, contentType, err := cloudifyorders.PreviewVietQR(c.Request.Context(), input)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, cloudifyorders.ErrVietQRPreviewUnavailable) {
			status = http.StatusBadGateway
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", "attachment")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Data(http.StatusOK, contentType, data)
}
