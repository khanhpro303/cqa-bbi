package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
)

func GetWorkCalendar(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	calendar, err := cloudifyorders.LoadWorkCalendar(db.DB.WithContext(c.Request.Context()), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được lịch làm việc"})
		return
	}
	c.JSON(http.StatusOK, calendar)
}

func SaveWorkCalendar(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var body struct {
		WeeklyDaysOff   []*int  `json:"weekly_days_off" binding:"required,dive,required"`
		HolidaySheetURL *string `json:"holiday_sheet_url"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&body); err != nil || body.HolidaySheetURL == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "lịch làm việc không hợp lệ"})
		return
	}
	daysOff := make([]int, 0, len(body.WeeklyDaysOff))
	for _, day := range body.WeeklyDaysOff {
		daysOff = append(daysOff, *day)
	}
	calendar, err := (cloudifyorders.WorkCalendar{WeeklyDaysOff: daysOff, HolidaySheetURL: *body.HolidaySheetURL}).Normalize()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := calendar.ValidateHolidaySheet(c.Request.Context()); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	encoded, err := json.Marshal(calendar)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được lịch làm việc"})
		return
	}
	if err := upsertPlainSetting(tenantID, cloudifyorders.KeyWorkCalendar, string(encoded)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được lịch làm việc"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "settings.work_calendar_saved", "tenant", tenantID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, calendar)
}
