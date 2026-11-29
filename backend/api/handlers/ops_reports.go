package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"gorm.io/gorm"
)

type opsReportListItem struct {
	ID         string               `json:"id"`
	JobID      string               `json:"job_id"`
	ReportDate string               `json:"report_date"`
	CreatedAt  time.Time            `json:"created_at"`
	Zalo       opsreport.ZaloTotals `json:"zalo"`
	Pages      int                  `json:"pages"`
	Messages   int                  `json:"messenger_customer_messages"`
}

// ListOpsReports lists the stored daily reports, newest first.
func ListOpsReports(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "60"))
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	q := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ?", tenantID)
	if jobID := strings.TrimSpace(c.Query("job_id")); jobID != "" {
		q = q.Where("job_id = ?", jobID)
	}
	var rows []models.OpsReport
	if err := q.Order("report_date DESC, created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "list_failed"})
		return
	}
	out := make([]opsReportListItem, 0, len(rows))
	for _, row := range rows {
		item := opsReportListItem{ID: row.ID, JobID: row.JobID, ReportDate: row.ReportDate, CreatedAt: row.CreatedAt}
		var r opsreport.Report
		if json.Unmarshal([]byte(row.Data), &r) == nil {
			item.Zalo = r.Zalo.Totals
			for _, p := range r.Messenger.Pages {
				if p.Conversations > 0 {
					item.Pages++
				}
				item.Messages += p.CustomerMessages
			}
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, out)
}

// GetOpsReport returns one stored report with the messages as sent.
func GetOpsReport(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var row models.OpsReport
	err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", c.Param("reportId"), tenantID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "report_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	var r opsreport.Report
	if err := json.Unmarshal([]byte(row.Data), &r); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "report_corrupt"})
		return
	}
	opts := opsreport.Options{}
	var job models.Job
	if row.JobID != "" && db.DB.Where("id = ? AND tenant_id = ?", row.JobID, tenantID).First(&job).Error == nil {
		opts = opsreport.ParseOptions(job.RulesConfig)
	} else {
		opts = opsreport.ParseOptions("")
	}
	c.JSON(http.StatusOK, gin.H{
		"id": row.ID, "job_id": row.JobID, "job_name": job.Name, "report_date": row.ReportDate, "created_at": row.CreatedAt,
		"report": r, "messages": opsreport.Messages(&r, opts, opsreport.ReportLink(tenantID, row.ID)),
	})
}

// GetOpsReportChart returns the Messenger chart PNG of a stored report.
func GetOpsReportChart(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var row models.OpsReport
	if err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", c.Param("reportId"), tenantID).First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "report_not_found"})
		return
	}
	var r opsreport.Report
	if err := json.Unmarshal([]byte(row.Data), &r); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "report_corrupt"})
		return
	}
	png, err := opsreport.MessengerChart(&r)
	if errors.Is(err, opsreport.ErrNoChartData) {
		c.Status(http.StatusNoContent)
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.Header("Cache-Control", "private, max-age=300")
	c.Data(http.StatusOK, "image/png", png)
}

// PreviewOpsReport builds and stores a report for the job without sending
// it (send=true sends it to the job's outputs, like "Chạy ngay" but for a
// chosen day). It waits for the report so the page can open it.
func PreviewOpsReport(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		Date string `json:"date"`
		Send bool   `json:"send"`
	}
	_ = c.ShouldBindJSON(&req)
	var job models.Job
	if err := db.DB.Where("id = ? AND tenant_id = ? AND job_type = ?", c.Param("jobId"), tenantID, opsreport.JobType).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "job_not_found"})
		return
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config_error"})
		return
	}
	run, stored, err := opsreport.NewRunner(cfg).Run(c.Request.Context(), job, req.Date, req.Send)
	if stored == nil {
		msg := "report_failed"
		if err != nil {
			msg = err.Error()
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}
	resp := gin.H{"report_id": stored.ID, "run_id": run.ID, "status": run.Status}
	if err != nil {
		resp["warning"] = err.Error()
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "job.ops_report", "job", job.ID,
		"Tạo báo cáo vận hành ngày "+stored.ReportDate, "", c.ClientIP())
	c.JSON(http.StatusOK, resp)
}
