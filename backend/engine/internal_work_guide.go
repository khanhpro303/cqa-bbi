package engine

import (
	"strings"
	"time"
)

var vietnameseWeekdays = [...]string{"Chủ nhật", "Thứ Hai", "Thứ Ba", "Thứ Tư", "Thứ Năm", "Thứ Sáu", "Thứ Bảy"}

// dongNghiepLocation is the tenant's time zone for Đồng nghiệp times.
func dongNghiepLocation(tenantID string) (*time.Location, string) {
	zone := "Asia/Ho_Chi_Minh"
	if tenantID != "" {
		zone = tenantTimezone(tenantID)
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60), "Asia/Ho_Chi_Minh"
	}
	return location, zone
}

// DongNghiepNow is now in the tenant's time zone, written the way the
// internal_work tools read and write times, with the weekday, so the agent
// can turn "3h chiều mai" or "thứ 6" into a time.
func DongNghiepNow(tenantID string, now time.Time) (string, string) {
	location, zone := dongNghiepLocation(tenantID)
	local := now.In(location)
	return vietnameseWeekdays[local.Weekday()] + " " + local.Format("2006-01-02 15:04"), zone
}

// AppendInternalWorkGuide adds the editable Đồng nghiệp guide (AI Engine ›
// Việc nội bộ) to a staff agent's prompt. sender is the verified staff
// member's name.
func AppendInternalWorkGuide(prompt, tenantID, sender string, now time.Time) string {
	current, zone := DongNghiepNow(tenantID, now)
	sender = strings.Join(strings.Fields(sender), " ")
	if sender == "" {
		sender = "nhân viên đã xác thực"
	}
	guide := BuildTaskPrompt(tenantID, PromptInternalWorkGuide, map[string]string{
		"now": current, "timezone": zone, "sender": sender,
	})
	if strings.TrimSpace(prompt) == "" {
		return guide
	}
	return strings.TrimSpace(prompt) + "\n\n" + guide
}
