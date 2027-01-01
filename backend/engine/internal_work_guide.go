package engine

import (
	"context"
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
	return appendWorkGuide(prompt, tenantID, PromptInternalWorkGuide, sender, now)
}

// AppendInternbotWorkGuide is AppendInternalWorkGuide for a staff member who
// writes 1:1 to an Internbot, where only looking up and updating is possible.
func AppendInternbotWorkGuide(prompt, tenantID, sender string, now time.Time) string {
	return appendWorkGuide(prompt, tenantID, PromptInternalWorkInternbot, sender, now)
}

func appendWorkGuide(prompt, tenantID, key, sender string, now time.Time) string {
	current, zone := DongNghiepNow(tenantID, now)
	sender = strings.Join(strings.Fields(sender), " ")
	if sender == "" {
		sender = "nhân viên đã xác thực"
	}
	guide := BuildTaskPrompt(tenantID, key, map[string]string{
		"now": current, "timezone": zone, "sender": sender,
	})
	if strings.TrimSpace(prompt) == "" {
		return guide
	}
	return strings.TrimSpace(prompt) + "\n\n" + guide
}

// AppendInternalWorkUnlinked tells a staff agent with the internal work tools
// why this turn has none of them: the sender's Zalo names no CQA account.
func AppendInternalWorkUnlinked(prompt, tenantID string) string {
	return strings.TrimSpace(strings.TrimSpace(prompt) + "\n\n" + TaskPromptText(tenantID, PromptInternalWorkUnlinked))
}

// StaffAccountUnlinked is a tool's answer to staff whose Zalo names no CQA
// account, where the tool acts in the name of one.
const StaffAccountUnlinked = "Zalo của nhân viên này chưa gắn với đúng một tài khoản CQA đang dùng nên chưa dùng được công cụ này. Chủ đơn vị hoặc quản trị viên gắn ở trang Người dùng, tab Whitelist nhân viên Zalo OA, cột Người dùng hệ thống."

// WorkDueProposalRules tells the agent that plans work what to do without a
// due time, while the company has AI propose them.
const WorkDueProposalRules = `Người giao không nói hạn thì không hỏi lại vì thiếu hạn: để trống due_at, truyền due_level và due_reason, hệ thống tính hạn đề xuất theo lịch làm việc. Không tự nghĩ ra ngày giờ. Các mức due_level:
` + internalWorkLevelRules + `
Người giao nói rõ không cần hạn cũng là khong_han. Hạn đề xuất phải được nói rõ là "hạn AI đề xuất" khi xin xác nhận; người giao sửa thì truyền due_at.`

const workDueGuide = `HẠN CỦA VIỆC SẮP GIAO (thay cho phần hạn và giờ nhắc trong mục Giao việc ở trên)
Thiếu hạn không phải là thiếu thông tin. ` + WorkDueProposalRules + `
Với hạn đề xuất, để trống remind_at thì hệ thống tự nhắc trước hạn 30 phút, trong giờ làm việc; người giao không cần nhắc thì remind_at là "none". summary có due_suggested_by_ai=true thì due là hạn đề xuất.`

// AppendProposedDueGuide follows the guide of an agent that assigns work on a
// channel (or in the app, without one) where AI proposes due times. Otherwise
// the prompt stays as it was.
func AppendProposedDueGuide(ctx context.Context, prompt, tenantID, channelID string) string {
	if !AutoDeadlineOn(ctx, tenantID, channelID) {
		return prompt
	}
	return strings.TrimSpace(prompt) + "\n\n" + workDueGuide
}
