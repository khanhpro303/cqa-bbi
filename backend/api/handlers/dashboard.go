package handlers

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// dashboardDateRange interprets calendar dates in the tenant's timezone.
// The upper bound is exclusive so fractional seconds on the last day are included.
func dashboardDateRange(now time.Time, fromDate, toDate string, loc *time.Location) (time.Time, time.Time, error) {
	now = now.In(loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, 1)
	var err error
	if fromDate != "" {
		from, err = time.ParseInLocation("2006-01-02", fromDate, loc)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
	}
	if toDate != "" {
		to, err = time.ParseInLocation("2006-01-02", toDate, loc)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		to = to.AddDate(0, 0, 1)
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid date range")
	}
	return from.UTC(), to.UTC(), nil
}

func dashboardLocation(database *gorm.DB, tenantID string) *time.Location {
	loc := pkg.VNLocation
	var timezone models.AppSetting
	if database.Where("tenant_id = ? AND setting_key = ?", tenantID, "timezone").First(&timezone).Error == nil {
		if configured, err := time.LoadLocation(timezone.ValuePlain); err == nil {
			loc = configured
		}
	}
	return loc
}

const dashboardRecentActivityLimit = 25

func dashboardQCResults(database *gorm.DB, tenantID string, from, to time.Time) *gorm.DB {
	return database.Model(&models.JobResult{}).
		Where("tenant_id = ? AND result_type = ? AND created_at >= ? AND created_at < ?", tenantID, "qc_violation", from, to)
}

func dashboardRecentQCQuery(database *gorm.DB, tenantID string, from, to time.Time) *gorm.DB {
	return dashboardQCResults(database, tenantID, from, to).
		Order("created_at DESC").Limit(dashboardRecentActivityLimit)
}

func dashboardRecentClassificationQuery(database *gorm.DB, tenantID string, from, to time.Time) *gorm.DB {
	return database.Model(&models.JobResult{}).
		Select("job_results.*, conversations.customer_name").
		Joins("LEFT JOIN conversations ON conversations.id = job_results.conversation_id").
		Where("job_results.tenant_id = ? AND job_results.result_type = 'classification_tag' AND job_results.created_at >= ? AND job_results.created_at < ?", tenantID, from, to).
		Order("job_results.created_at DESC").Limit(dashboardRecentActivityLimit)
}

type dashboardDayCost struct {
	Date         string  `json:"date"`
	TotalCost    float64 `json:"total_cost"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CallCount    int64   `json:"call_count"`
}

type dashboardCostSummary struct {
	Period float64
	Today  float64
	Month  float64
	ByDay  []dashboardDayCost
}

func dashboardAICosts(database *gorm.DB, tenantID string, today, from, to time.Time) (dashboardCostSummary, error) {
	var costs dashboardCostSummary
	if err := database.Model(&models.AIUsageLog{}).
		Where("tenant_id = ? AND created_at >= ? AND created_at < ?", tenantID, from, to).
		Select("COALESCE(SUM(cost_usd), 0)").Scan(&costs.Period).Error; err != nil {
		return costs, err
	}

	// Bind tenant midnights as time values so the driver uses the same timezone
	// as it does when writing created_at. Calendar days can be 23 or 25 hours.
	const daysBack = 30
	var columns strings.Builder
	columns.WriteString("CASE")
	var args []any
	for offset := -daysBack; offset <= 0; offset++ {
		columns.WriteString(" WHEN created_at < ? THEN ?")
		args = append(args, today.AddDate(0, 0, offset+1), today.AddDate(0, 0, offset).Format(time.DateOnly))
	}
	columns.WriteString(" END AS date, SUM(cost_usd) AS total_cost, SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens, COUNT(*) AS call_count")
	if err := database.Model(&models.AIUsageLog{}).
		Where("tenant_id = ? AND created_at >= ? AND created_at < ?", tenantID, today.AddDate(0, 0, -daysBack), today.AddDate(0, 0, 1)).
		Select(columns.String(), args...).Group("date").Order("date DESC").Find(&costs.ByDay).Error; err != nil {
		return costs, err
	}

	// The daily window covers the whole current month. Use the same rows for
	// the headline totals and the table so new usage cannot make them disagree.
	todayDate := today.Format(time.DateOnly)
	monthStart := today.Format("2006-01") + "-01"
	for _, day := range costs.ByDay {
		if day.Date == todayDate {
			costs.Today = day.TotalCost
		}
		if day.Date >= monthStart {
			costs.Month += day.TotalCost
		}
	}
	// Match the precision of the cost_usd decimal column after summing floats.
	costs.Month = math.Round(costs.Month*1_000_000) / 1_000_000
	return costs, nil
}

func GetDashboard(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	loc := dashboardLocation(db.DB, tenantID)
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	from, to, err := dashboardDateRange(now, c.Query("from"), c.Query("to"), loc)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_date_range"})
		return
	}

	// The conversations and messages below are those with customers.
	internal, err := db.InternalConversations(db.DB.WithContext(c.Request.Context()), tenantID)
	if err != nil {
		log.Printf("dashboard: chats among colleagues: tenant=%s: %v", tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "dashboard_query_failed"})
		return
	}

	// Static stats (not time-dependent)
	var activeChannels, activeJobs int64
	db.DB.Model(&models.Channel{}).Where("tenant_id = ? AND is_active = true", tenantID).Count(&activeChannels)
	db.DB.Model(&models.Job{}).Where("tenant_id = ? AND is_active = true", tenantID).Count(&activeJobs)

	// Time-dependent stats
	var totalConversations, issuesToday int64
	db.WithCustomers(db.DB.Model(&models.Conversation{}).Where("tenant_id = ? AND last_message_at >= ? AND last_message_at < ?", tenantID, from, to), "id", internal).Count(&totalConversations)
	if err := dashboardQCResults(db.DB, tenantID, from, to).Count(&issuesToday).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "dashboard_query_failed"})
		return
	}

	// Conversations by channel type
	type ChannelCount struct {
		ChannelType string `json:"channel_type"`
		Count       int64  `json:"count"`
	}
	var channelCounts []ChannelCount
	db.WithCustomers(db.DB.Model(&models.Conversation{}), "conversations.id", internal).
		Joins("JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.tenant_id = ? AND conversations.last_message_at >= ? AND conversations.last_message_at < ?", tenantID, from, to).
		Select("channels.channel_type, COUNT(*) as count").
		Group("channels.channel_type").
		Scan(&channelCounts)

	// QC Alerts: only qc_violation (real quality issues)
	var qcAlerts []models.JobResult
	dashboardRecentQCQuery(db.DB, tenantID, from, to).Find(&qcAlerts)

	// Classification recent: only classification_tag
	type ClassificationItem struct {
		models.JobResult
		CustomerName string `json:"customer_name"`
	}
	var classRecent []ClassificationItem
	dashboardRecentClassificationQuery(db.DB, tenantID, from, to).Find(&classRecent)

	costs, err := dashboardAICosts(db.DB, tenantID, today, from, to)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "dashboard_query_failed"})
		return
	}

	// Messages by day (with chat count + reply count)
	type DayMessages struct {
		Date       string `json:"date"`
		Count      int64  `json:"count"`
		ChatCount  int64  `json:"chat_count"`  // distinct conversations with customer messages
		ReplyCount int64  `json:"reply_count"` // agent replies
	}
	var messagesByDay []DayMessages
	thirtyDaysAgo := today.Add(-30 * 24 * time.Hour)
	// A customer's group in which only colleagues wrote that day counts as a chat
	// too where it is synced: telling them apart takes each message's raw data,
	// which idx_msg_tenant_sent spares this query (5 times slower without it).
	db.WithCustomers(db.DB.Model(&models.Message{}), "conversation_id", internal).
		Where("tenant_id = ? AND sent_at >= ?", tenantID, thirtyDaysAgo).
		Select(`DATE(sent_at) as date,
			COUNT(*) as count,
			COUNT(DISTINCT CASE WHEN sender_type = 'customer' THEN conversation_id END) as chat_count,
			SUM(CASE WHEN sender_type = 'agent' THEN 1 ELSE 0 END) as reply_count`).
		Group("DATE(sent_at)").
		Order("date ASC").
		Scan(&messagesByDay)

	// Exchange rate from tenant settings
	exchangeRate := 26000.0
	var rateSetting models.AppSetting
	if db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "exchange_rate_vnd").First(&rateSetting).Error == nil && rateSetting.ValuePlain != "" {
		if r, err := strconv.ParseFloat(rateSetting.ValuePlain, 64); err == nil && r > 0 {
			exchangeRate = r
		}
	}

	// Banner carousel, shared across all viewers.
	banners, err := loadTenantBanners(db.DB, tenantID)
	if err != nil {
		log.Printf("dashboard: banners unavailable: tenant=%s: %v", tenantID, err)
	}

	c.JSON(http.StatusOK, gin.H{
		"total_conversations":      totalConversations,
		"active_channels":          activeChannels,
		"active_jobs":              activeJobs,
		"issues_today":             issuesToday,
		"conversations_by_channel": channelCounts,
		"qc_alerts":                qcAlerts,
		"classification_recent":    classRecent,
		"cost_period":              costs.Period,
		"cost_today":               costs.Today,
		"cost_this_month":          costs.Month,
		"cost_by_day":              costs.ByDay,
		"messages_by_day":          messagesByDay,
		"exchange_rate":            exchangeRate,
		"banners":                  banners[tenantID],
	})
}

// aiKeySaved reports whether the company chose an AI provider or saved a key for one.
// Saving the key of the default provider leaves ai_provider unset.
func aiKeySaved(tx *gorm.DB, tenantID string) bool {
	keys := []string{"ai_api_key"}
	for _, provider := range ai.Providers {
		keys = append(keys, ai.ProviderAPIKeySettingKey(provider))
	}
	var count int64
	tx.Model(&models.AppSetting{}).
		Where("tenant_id = ? AND ((setting_key = 'ai_provider' AND value_plain <> '') OR (setting_key IN ? AND (value_plain <> '' OR LENGTH(value_encrypted) > 0)))", tenantID, keys).
		Count(&count)
	return count > 0
}

func GetOnboardingStatus(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	// Step 1: Has channels?
	var channelCount int64
	db.DB.Model(&models.Channel{}).Where("tenant_id = ?", tenantID).Count(&channelCount)

	// Step 2: Has conversations (synced)?
	var convCount int64
	db.DB.Model(&models.Conversation{}).Where("tenant_id = ?", tenantID).Count(&convCount)

	// Step 3: AI configured?
	aiConfigured := aiKeySaved(db.DB, tenantID)

	// Step 4: Has jobs?
	var jobCount int64
	db.DB.Model(&models.Job{}).Where("tenant_id = ?", tenantID).Count(&jobCount)

	// Step 5: Has job runs?
	var runCount int64
	db.DB.Model(&models.JobRun{}).Where("tenant_id = ?", tenantID).Count(&runCount)

	// Check if dismissed
	var dismissSetting models.AppSetting
	dismissed := false
	if db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "onboarding_dismissed").First(&dismissSetting).Error == nil {
		dismissed = dismissSetting.ValuePlain == "true"
	}

	c.JSON(http.StatusOK, gin.H{
		"dismissed": dismissed,
		"steps": []gin.H{
			{"key": "channel", "title": "Kết nối kênh chat", "done": channelCount > 0, "link": "channels"},
			{"key": "sync", "title": "Đồng bộ tin nhắn", "done": convCount > 0, "link": "messages"},
			{"key": "ai", "title": "Cấu hình AI Provider", "done": aiConfigured, "link": "settings"},
			{"key": "job", "title": "Tạo công việc phân tích", "done": jobCount > 0, "link": "jobs/create"},
			{"key": "run", "title": "Chạy thử phân tích", "done": runCount > 0, "link": "jobs"},
		},
	})
}

func ListNotificationLogs(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "20"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	} else if perPage > 100 {
		perPage = 100
	}

	// Optional origin and delivery-status filters. Unknown values are ignored so
	// older or malformed clients keep receiving an unfiltered list.
	// scope is applied to a fresh builder for both the count and page queries so
	// GORM never carries statement state between them.
	source := c.Query("source")
	status := c.Query("status")
	scope := func(q *gorm.DB) *gorm.DB {
		q = q.Where("tenant_id = ?", tenantID)
		switch source {
		case "job", "campaign", "handover", "ai_failure", "internal_work", "order_debt_hold", "order_confirm_debt", "agent_memory_guard":
			q = q.Where("source = ?", source)
		}
		switch status {
		case "sent", "failed", "unconfirmed":
			q = q.Where("status = ?", status)
		}
		return q
	}

	var total int64
	if err := scope(db.DB.Model(&models.NotificationLog{})).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "log_load_failed"})
		return
	}

	var logs []models.NotificationLog
	if err := scope(db.DB.Model(&models.NotificationLog{})).Order("sent_at DESC, id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "log_load_failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data":     logs,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

// DeleteNotificationLogs bulk-deletes notification logs for the tenant within an
// optional date range. Query params (YYYY-MM-DD): "from" (created_at >= from
// 00:00:00) and "to" (created_at <= to 23:59:59). With neither param, all tenant
// logs are deleted. Owner/admin only (gated at the router). Returns rows deleted.
func DeleteNotificationLogs(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	from := c.Query("from")
	to := c.Query("to")

	query := db.DB.Where("tenant_id = ?", tenantID)
	if from != "" {
		query = query.Where("created_at >= ?", from+" 00:00:00")
	}
	if to != "" {
		query = query.Where("created_at <= ?", to+" 23:59:59")
	}

	result := query.Delete(&models.NotificationLog{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_logs"})
		return
	}

	detail := fmt.Sprintf("Cleared %d notification logs (from=%q, to=%q)", result.RowsAffected, from, to)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "notification_logs.clear", "notification_logs", "", detail, "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"deleted": result.RowsAffected})
}
