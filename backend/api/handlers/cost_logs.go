package handlers

import (
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// costLogRow is one call to a model and what it was for.
type costLogRow struct {
	models.AIUsageLog
	Purpose   aiCostPurpose `gorm:"-" json:"purpose"`
	AreaLabel string        `gorm:"-" json:"area_label"`
}

// ListCostLogs lists the calls to AI models, newest first. It takes the same
// filters as GetAICostAnalytics, so the page can list what is behind a number.
// Days are those of the company; without from or to that side is open.
func ListCostLogs(c *gin.Context) {
	filter, err := aiCostFilterOf(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "50"))
	page, perPage = max(page, 1), min(perPage, 100)
	if perPage < 1 {
		perPage = 50
	}

	database := db.DB.WithContext(c.Request.Context())
	loc := dashboardLocation(database, filter.tenantID)
	query := filter.rows(database)
	if from := c.Query("from"); from != "" {
		day, err := time.ParseInLocation(time.DateOnly, from, loc)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_date_range"})
			return
		}
		query = query.Where("created_at >= ?", day.UTC())
	}
	if to := c.Query("to"); to != "" {
		day, err := time.ParseInLocation(time.DateOnly, to, loc)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_date_range"})
			return
		}
		query = query.Where("created_at < ?", day.AddDate(0, 0, 1).UTC())
	}

	var total int64
	logs := []costLogRow{}
	err = query.Session(&gorm.Session{}).Count(&total).Error
	if err == nil {
		err = query.Session(&gorm.Session{}).Order("created_at DESC, id DESC"). // as the index has them
											Offset((page - 1) * perPage).Limit(perPage).Find(&logs).Error
	}
	if err != nil {
		log.Printf("[cost-logs] tenant=%s: %v", filter.tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cost_logs_query_failed"})
		return
	}
	for i := range logs {
		logs[i].Purpose = aiCostPurposeOf(aiCostPurposeKey(logs[i].Source, logs[i].AgentType, logs[i].Task))
		logs[i].AreaLabel = aiCostAreas[logs[i].Purpose.Area]
	}
	exchangeRate, err := appExchangeRate(database, filter.tenantID)
	if err != nil {
		log.Printf("[cost-logs] tenant=%s: exchange rate: %v", filter.tenantID, err)
	}

	c.JSON(http.StatusOK, gin.H{
		"data":          logs,
		"total":         total,
		"page":          page,
		"per_page":      perPage,
		"exchange_rate": exchangeRate,
	})
}
