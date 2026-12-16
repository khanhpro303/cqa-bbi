package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const sepayTransactionPageSize = 20

type sepayJournalTransaction struct {
	ID              string    `json:"id"`
	SePayID         int64     `gorm:"column:sepay_id" json:"sepay_id"`
	Gateway         string    `json:"gateway"`
	AccountNumber   string    `json:"account_number"`
	SubAccount      string    `json:"sub_account"`
	TransactionDate time.Time `json:"transaction_date"`
	TransferType    string    `json:"transfer_type"`
	TransferAmount  int64     `json:"transfer_amount"`
	Code            string    `json:"code"`
	Content         string    `json:"content"`
	Description     string    `json:"description"`
	ReferenceCode   string    `json:"reference_code"`
}

type sepayJournalTotals struct {
	MoneyIn          int64 `json:"money_in"`
	MoneyOut         int64 `json:"money_out"`
	TransactionCount int64 `json:"transaction_count"`
}

func applySePayTransactionFilters(c *gin.Context, query *gorm.DB) (*gorm.DB, error) {
	if value := strings.TrimSpace(c.Query("q")); value != "" {
		like := "%" + value + "%"
		query = query.Where("content LIKE ? OR description LIKE ? OR reference_code LIKE ? OR code LIKE ? OR gateway LIKE ? OR account_number LIKE ? OR sub_account LIKE ? OR CAST(sepay_id AS CHAR) LIKE ?", like, like, like, like, like, like, like, like)
	}
	if value := strings.TrimSpace(c.Query("type")); value != "" {
		if value != "in" && value != "out" {
			return nil, strconv.ErrSyntax
		}
		query = query.Where("transfer_type = ?", value)
	}
	for param, column := range map[string]string{"gateway": "gateway", "account_number": "account_number", "sub_account": "sub_account"} {
		if value, present := c.GetQuery(param); present {
			query = query.Where(column+" = ?", strings.TrimSpace(value))
		}
	}
	location, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		return nil, err
	}
	if value := strings.TrimSpace(c.Query("from")); value != "" {
		from, err := time.ParseInLocation(time.DateOnly, value, location)
		if err != nil {
			return nil, err
		}
		query = query.Where("transaction_date >= ?", from.UTC())
	}
	if value := strings.TrimSpace(c.Query("to")); value != "" {
		to, err := time.ParseInLocation(time.DateOnly, value, location)
		if err != nil {
			return nil, err
		}
		query = query.Where("transaction_date < ?", to.AddDate(0, 0, 1).UTC())
	}
	return query, nil
}

// ListSePayTransactions returns a tenant-scoped, filterable bank journal.
func ListSePayTransactions(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	query := db.DB.WithContext(c.Request.Context()).Model(&models.SePayTransaction{}).
		Where("tenant_id = ?", middleware.GetTenantID(c))
	query, err = applySePayTransactionFilters(c, query)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bộ lọc giao dịch không hợp lệ."})
		return
	}

	var totals sepayJournalTotals
	if err := query.Select("COALESCE(SUM(CASE WHEN transfer_type = 'in' THEN transfer_amount ELSE 0 END), 0) AS money_in, COALESCE(SUM(CASE WHEN transfer_type = 'out' THEN transfer_amount ELSE 0 END), 0) AS money_out, COUNT(*) AS transaction_count").Scan(&totals).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tải được nhật ký thu chi."})
		return
	}
	lastPage := int((totals.TransactionCount + sepayTransactionPageSize - 1) / sepayTransactionPageSize)
	if lastPage < 1 {
		lastPage = 1
	}
	if page > lastPage {
		page = lastPage
	}
	var transactions []sepayJournalTransaction
	if err := query.Select("id, sepay_id, gateway, account_number, sub_account, transaction_date, transfer_type, transfer_amount, code, content, description, reference_code").
		Order("transaction_date DESC, sepay_id DESC").Offset((page - 1) * sepayTransactionPageSize).Limit(sepayTransactionPageSize).
		Scan(&transactions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không tải được nhật ký thu chi."})
		return
	}
	if transactions == nil {
		transactions = []sepayJournalTransaction{}
	}
	c.JSON(http.StatusOK, gin.H{"transactions": transactions, "totals": totals, "page": page, "page_size": sepayTransactionPageSize})
}

// DeleteSePayTransaction permanently removes one tenant transaction while
// retaining only its external identity to block later webhook replays.
func DeleteSePayTransaction(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	transactionID := strings.TrimSpace(c.Param("txId"))
	var deleted models.SePayTransaction
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", transactionID, tenantID).First(&deleted).Error; err != nil {
			return err
		}
		tombstone := models.SePayTransactionDeletion{
			ID: pkg.NewUUID(), TenantID: tenantID, SePayID: deleted.SePayID,
			TransactionID: deleted.ID, DeletedAt: time.Now().UTC(),
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&tombstone).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND tenant_id = ?", deleted.ID, tenantID).Delete(&models.SePayTransaction{}).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Không tìm thấy giao dịch."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Không thể xoá giao dịch."})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "sepay.transaction_deleted", "sepay_transaction", deleted.ID, "Permanently deleted SePay transaction record", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": deleted.ID})
}
