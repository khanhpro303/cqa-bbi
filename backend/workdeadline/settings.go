package workdeadline

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// SettingKey is the company's length of each level, as plain JSON.
const SettingKey = "internal_work_deadline_levels"

// Settings is how long each level gives. Zero values mean the defaults.
type Settings struct {
	UrgentHours   int    `json:"urgent_hours"`    // working hours
	SameDayCutoff string `json:"same_day_cutoff"` // later work is due the next working day
	NextDayTime   string `json:"next_day_time"`   // ... at this time
	NormalDays    int    `json:"normal_days"`     // working days
	LongDays      int    `json:"long_days"`       // working days
}

// DefaultSettings apply until the company saves its own.
func DefaultSettings() Settings {
	return Settings{UrgentHours: 2, SameDayCutoff: "15:00", NextDayTime: "12:00", NormalDays: 1, LongDays: 3}
}

func (s Settings) withDefaults() Settings {
	d := DefaultSettings()
	if s.UrgentHours <= 0 {
		s.UrgentHours = d.UrgentHours
	}
	if s.SameDayCutoff == "" {
		s.SameDayCutoff = d.SameDayCutoff
	}
	if s.NextDayTime == "" {
		s.NextDayTime = d.NextDayTime
	}
	if s.NormalDays <= 0 {
		s.NormalDays = d.NormalDays
	}
	if s.LongDays <= 0 {
		s.LongDays = d.LongDays
	}
	return s
}

// Normalize checks values saved from the settings page.
func (s Settings) Normalize() (Settings, error) {
	s.SameDayCutoff, s.NextDayTime = strings.TrimSpace(s.SameDayCutoff), strings.TrimSpace(s.NextDayTime)
	for _, value := range []string{s.SameDayCutoff, s.NextDayTime} {
		if at, err := time.Parse("15:04", value); err != nil || at.Format("15:04") != value {
			return Settings{}, errors.New("giờ phải theo dạng HH:mm")
		}
	}
	if s.UrgentHours < 1 || s.UrgentHours > 40 {
		return Settings{}, errors.New("việc khẩn cần từ 1 đến 40 giờ làm việc")
	}
	if s.NormalDays < 1 || s.NormalDays > 30 || s.LongDays < 1 || s.LongDays > 90 {
		return Settings{}, errors.New("số ngày làm việc không hợp lệ (việc thường 1-30, việc dài 1-90)")
	}
	if s.LongDays < s.NormalDays {
		return Settings{}, errors.New("việc dài không được ngắn hơn việc thường")
	}
	return s, nil
}

// LoadSettings reads the company's lengths, or the defaults.
func LoadSettings(ctx context.Context, conn *gorm.DB, tenantID string) (Settings, error) {
	var rows []models.AppSetting
	if err := conn.WithContext(ctx).Select("value_plain").Where("tenant_id = ? AND setting_key = ?", tenantID, SettingKey).
		Limit(1).Find(&rows).Error; err != nil {
		return DefaultSettings(), err
	}
	var saved Settings
	if len(rows) == 1 && json.Unmarshal([]byte(rows[0].ValuePlain), &saved) == nil {
		if normalized, err := saved.withDefaults().Normalize(); err == nil {
			return normalized, nil
		}
	}
	return DefaultSettings(), nil
}

// CalendarSource reads a company's work calendar (cloudifyorders.WorkCalendar,
// which cannot be imported here: it builds on the packages that use this one).
// sheet also reads the published holiday sheet, over the network.
var CalendarSource func(ctx context.Context, conn *gorm.DB, tenantID string, sheet bool) (Calendar, error)

// sheetWait bounds how long work waits for the holiday sheet.
const sheetWait = time.Second

// LoadCalendar returns the company's calendar including the holiday sheet, or
// the holidays typed in the app when the sheet does not answer quickly. Do not
// call it inside a transaction.
func LoadCalendar(ctx context.Context, conn *gorm.DB, tenantID string) Calendar {
	if CalendarSource != nil {
		sheetCtx, cancel := context.WithTimeout(ctx, sheetWait)
		cal, err := CalendarSource(sheetCtx, conn, tenantID, true)
		cancel()
		if err == nil {
			return cal
		}
		log.Printf("[work-deadline] holiday sheet of tenant %s: %v; using the holidays in the app", tenantID, err)
	}
	return LoadLocalCalendar(ctx, conn, tenantID)
}

// LoadLocalCalendar reads the calendar without the holiday sheet.
func LoadLocalCalendar(ctx context.Context, conn *gorm.DB, tenantID string) Calendar {
	if CalendarSource != nil {
		cal, err := CalendarSource(ctx, conn, tenantID, false)
		if err == nil {
			return cal
		}
		log.Printf("[work-deadline] calendar of tenant %s: %v; using the default", tenantID, err)
	}
	return DefaultCalendar{}
}

// DefaultCalendar is Monday to Saturday, 08:00 to 17:00.
type DefaultCalendar struct{}

// Default working hours, for a calendar without its own.
const (
	DefaultStart = 8 * 60
	DefaultEnd   = 17 * 60
)

func (DefaultCalendar) IsWorkday(day time.Time) bool { return day.Weekday() != time.Sunday }

func (c DefaultCalendar) AddWorkdays(day time.Time, n int) time.Time {
	for n > 0 {
		day = day.AddDate(0, 0, 1)
		if c.IsWorkday(day) {
			n--
		}
	}
	return day
}

func (DefaultCalendar) WorkHours() (int, int) { return DefaultStart, DefaultEnd }
