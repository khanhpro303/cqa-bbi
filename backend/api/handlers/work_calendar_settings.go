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
		WeeklyDaysOff   []*int   `json:"weekly_days_off" binding:"required,dive,required"`
		HolidayDates    []string `json:"holiday_dates" binding:"required"`
		HolidaySheetURL *string  `json:"holiday_sheet_url"`
		DT              *string  `json:"dt"`
		WS              *string  `json:"ws"`
		WE              *string  `json:"we"`
		LTBBI           *float64 `json:"lt_bbi"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "lịch làm việc không hợp lệ"})
		return
	}
	daysOff := make([]int, 0, len(body.WeeklyDaysOff))
	for _, day := range body.WeeklyDaysOff {
		daysOff = append(daysOff, *day)
	}
	calendar := cloudifyorders.WorkCalendar{WeeklyDaysOff: daysOff, HolidayDates: body.HolidayDates, LTBBI: body.LTBBI}
	if body.HolidaySheetURL != nil {
		calendar.HolidaySheetURL = *body.HolidaySheetURL
	}
	legacyTiming := body.DT == nil && body.WS == nil && body.WE == nil && body.LTBBI == nil
	if !legacyTiming {
		if body.DT == nil || body.WS == nil || body.WE == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "cần gửi đủ cấu hình giờ giao hàng"})
			return
		}
		calendar.DT, calendar.WS, calendar.WE = *body.DT, *body.WS, *body.WE
	}
	calendar, err := calendar.Normalize()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.HolidaySheetURL == nil || legacyTiming {
		// Older settings clients omit fields this editor now manages.
		current, err := cloudifyorders.LoadWorkCalendar(db.DB.WithContext(c.Request.Context()), tenantID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được lịch làm việc"})
			return
		}
		if body.HolidaySheetURL == nil {
			calendar.HolidaySheetURL = current.HolidaySheetURL
		}
		if legacyTiming {
			calendar.DT, calendar.WS, calendar.WE, calendar.LTBBI = current.DT, current.WS, current.WE, current.LTBBI
		}
	}
	if body.HolidaySheetURL != nil {
		if err := calendar.ValidateHolidaySheet(c.Request.Context()); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	encoded, err := json.Marshal(calendar)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được lịch làm việc"})
		return
	}
	if len(encoded) > 65535 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "danh sách ngày nghỉ quá dài"})
		return
	}
	if err := upsertPlainSetting(tenantID, cloudifyorders.KeyWorkCalendar, string(encoded)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được lịch làm việc"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "settings.work_calendar_saved", "tenant", tenantID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, calendar)
}
