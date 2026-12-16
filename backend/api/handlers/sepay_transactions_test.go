package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
)

type sepayJournalResponse struct {
	Transactions []sepayJournalTransaction `json:"transactions"`
	Totals       sepayJournalTotals        `json:"totals"`
	Page         int                       `json:"page"`
	PageSize     int                       `json:"page_size"`
}

func TestSePayTransactionJournalFiltersPaginationDeleteAndReplay(t *testing.T) {
	tenantID, _, _ := setupSePayMySQL(t)
	otherTenantID := pkg.NewUUID()
	t.Cleanup(func() {
		for _, id := range []string{tenantID, otherTenantID} {
			db.DB.Where("tenant_id = ?", id).Delete(&models.SePayTransactionDeletion{})
			db.DB.Where("tenant_id = ?", id).Delete(&models.ActivityLog{})
			db.DB.Where("tenant_id = ?", id).Delete(&models.SePayTransaction{})
			db.DB.Where("tenant_id = ?", id).Delete(&models.JobEventDelivery{})
		}
	})

	baseTime := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	rows := make([]models.SePayTransaction, 0, 22)
	for index := 0; index < 21; index++ {
		rows = append(rows, models.SePayTransaction{
			ID: pkg.NewUUID(), TenantID: tenantID, SePayID: int64(7000 + index), Gateway: "VCB",
			AccountNumber: "001122", SubAccount: "", TransactionDate: baseTime.Add(time.Duration(index) * time.Minute),
			TransferType: "in", TransferAmount: int64(1000 + index), Content: "fixture", Status: sepay.StatusProcessed, CreatedAt: baseTime,
		})
	}
	rows[4].Gateway = "MBBank"
	rows[4].SubAccount = "VA-SPECIAL"
	rows[4].TransferType = "out"
	rows[4].TransferAmount = 456000
	rows[4].Content = "Thanh toan don UNIQUE-REF"
	rows[4].ReferenceCode = "REF-DELETE"
	rows = append(rows, models.SePayTransaction{
		ID: pkg.NewUUID(), TenantID: otherTenantID, SePayID: rows[4].SePayID, Gateway: "MBBank", AccountNumber: "999999",
		SubAccount: "VA-SPECIAL", TransactionDate: rows[4].TransactionDate, TransferType: "out", TransferAmount: 900000,
		Content: rows[4].Content, ReferenceCode: rows[4].ReferenceCode, Status: sepay.StatusProcessed, CreatedAt: baseTime,
	})
	if err := db.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	group := router.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", c.GetHeader("X-Role"))
		c.Set("tenant_permissions", c.GetHeader("X-Permissions"))
		c.Set("user_id", "owner-fixture")
		c.Set("user_email", "owner@example.test")
	})
	group.GET("/ops-reports/sepay/transactions", middleware.RequirePermission("reports", "r"), ListSePayTransactions)
	group.GET("/settings/sepay/transactions", middleware.RequireRole("owner"), ListSePayTransactions)
	group.DELETE("/settings/sepay/transactions/:txId", middleware.RequireRole("owner"), DeleteSePayTransaction)
	request := func(method, path, role, permissions string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Role", role)
		req.Header.Set("X-Permissions", permissions)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	query := url.Values{
		"q": {"UNIQUE-REF"}, "type": {"out"}, "gateway": {"MBBank"}, "account_number": {"001122"},
		"sub_account": {"VA-SPECIAL"}, "from": {"2026-12-15"}, "to": {"2026-12-15"},
	}
	response := request(http.MethodGet, "/tenants/"+tenantID+"/ops-reports/sepay/transactions?"+query.Encode(), "member", `{"reports":"r"}`)
	if response.Code != http.StatusOK {
		t.Fatalf("journal status = %d: %s", response.Code, response.Body.String())
	}
	var journal sepayJournalResponse
	if err := json.Unmarshal(response.Body.Bytes(), &journal); err != nil {
		t.Fatal(err)
	}
	if len(journal.Transactions) != 1 || journal.Transactions[0].ID != rows[4].ID || journal.Transactions[0].SePayID != rows[4].SePayID {
		t.Fatalf("tenant-scoped filtered transactions = %#v", journal.Transactions)
	}
	if journal.Totals.TransactionCount != 1 || journal.Totals.MoneyOut != 456000 || journal.Totals.MoneyIn != 0 {
		t.Fatalf("filtered totals = %#v", journal.Totals)
	}
	for _, search := range []string{"MBBank", "VA-SPECIAL", strconv.FormatInt(rows[4].SePayID, 10)} {
		response = request(http.MethodGet, "/tenants/"+tenantID+"/ops-reports/sepay/transactions?q="+url.QueryEscape(search), "member", `{"reports":"r"}`)
		if response.Code != http.StatusOK {
			t.Fatalf("q=%q status = %d: %s", search, response.Code, response.Body.String())
		}
		if err := json.Unmarshal(response.Body.Bytes(), &journal); err != nil {
			t.Fatal(err)
		}
		if journal.Totals.TransactionCount != 1 || len(journal.Transactions) != 1 || journal.Transactions[0].ID != rows[4].ID {
			t.Fatalf("q=%q tenant-scoped result = %#v", search, journal)
		}
	}
	response = request(http.MethodGet, "/tenants/"+tenantID+"/ops-reports/sepay/transactions?sub_account=", "member", `{"reports":"r"}`)
	if err := json.Unmarshal(response.Body.Bytes(), &journal); err != nil {
		t.Fatal(err)
	}
	if journal.Totals.TransactionCount != 20 {
		t.Fatalf("explicit empty sub_account count = %d", journal.Totals.TransactionCount)
	}

	response = request(http.MethodGet, "/tenants/"+tenantID+"/settings/sepay/transactions?page=99", "owner", "")
	if response.Code != http.StatusOK {
		t.Fatalf("owner journal status = %d: %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &journal); err != nil {
		t.Fatal(err)
	}
	if journal.Page != 2 || journal.PageSize != 20 || len(journal.Transactions) != 1 || journal.Totals.TransactionCount != 21 {
		t.Fatalf("clamped page response = %#v", journal)
	}

	delivery := models.JobEventDelivery{
		ID: pkg.NewUUID(), TenantID: tenantID, JobID: pkg.NewUUID(), EventType: sepay.EventTransaction,
		EventKey: strconv.FormatInt(rows[4].SePayID, 10), Status: "sent", CreatedAt: baseTime, UpdatedAt: baseTime,
	}
	if err := db.DB.Create(&delivery).Error; err != nil {
		t.Fatal(err)
	}
	retry := rows[4]
	retry.ID = pkg.NewUUID()
	retry.Status = sepay.StatusReceived
	storedRetry, insertedRetry, err := sepay.Store(context.Background(), db.DB, retry)
	if err != nil || insertedRetry || storedRetry.ID != rows[4].ID {
		t.Fatalf("ordinary retry result stored=%#v inserted=%t err=%v", storedRetry, insertedRetry, err)
	}
	response = request(http.MethodDelete, "/tenants/"+tenantID+"/settings/sepay/transactions/"+rows[4].ID, "admin", "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("admin delete status = %d: %s", response.Code, response.Body.String())
	}
	response = request(http.MethodDelete, "/tenants/"+otherTenantID+"/settings/sepay/transactions/"+rows[4].ID, "owner", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant delete status = %d: %s", response.Code, response.Body.String())
	}
	response = request(http.MethodDelete, "/tenants/"+tenantID+"/settings/sepay/transactions/"+rows[4].ID, "owner", "")
	if response.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", response.Code, response.Body.String())
	}
	var transactionCount, deliveryCount, tombstoneCount int64
	db.DB.Model(&models.SePayTransaction{}).Where("id = ?", rows[4].ID).Count(&transactionCount)
	db.DB.Model(&models.JobEventDelivery{}).Where("id = ?", delivery.ID).Count(&deliveryCount)
	db.DB.Model(&models.SePayTransactionDeletion{}).Where("tenant_id = ? AND sepay_id = ?", tenantID, rows[4].SePayID).Count(&tombstoneCount)
	if transactionCount != 0 || deliveryCount != 1 || tombstoneCount != 1 {
		t.Fatalf("delete state transaction=%d delivery=%d tombstone=%d", transactionCount, deliveryCount, tombstoneCount)
	}

	replay := rows[4]
	replay.ID = pkg.NewUUID()
	replay.Status = sepay.StatusReceived
	stored, inserted, err := sepay.Store(context.Background(), db.DB, replay)
	if err != nil || inserted || stored.SePayID != replay.SePayID || stored.Status != sepay.StatusProcessed {
		t.Fatalf("replay result stored=%#v inserted=%t err=%v", stored, inserted, err)
	}
	db.DB.Model(&models.SePayTransaction{}).Where("tenant_id = ? AND sepay_id = ?", tenantID, replay.SePayID).Count(&transactionCount)
	if transactionCount != 0 {
		t.Fatalf("replayed deleted transaction count = %d", transactionCount)
	}
	var audit models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action = ? AND resource_id = ?", tenantID, "sepay.transaction_deleted", rows[4].ID).First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.Detail != "Permanently deleted SePay transaction record" {
		t.Fatalf("audit detail leaked unexpected data: %q", audit.Detail)
	}
}
