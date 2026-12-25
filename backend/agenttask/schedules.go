package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A schedule only says when an assistant is given which work. The work itself
// is a task like any other: the task engine does not know a schedule gave it.

// How a schedule repeats.
const (
	RepeatOnce    = "once"
	RepeatDaily   = "daily" // kept as weekly, on every day
	RepeatWeekly  = "weekly"
	RepeatMonthly = "monthly"
)

// ScheduleRule is when a schedule runs, in the company's time zone. It runs
// once a day at most.
type ScheduleRule struct {
	Repeat string `json:"repeat"`
	// Date (YYYY-MM-DD) is the day of a single time.
	Date string `json:"date,omitempty"`
	// Weekdays, for weekly: 1 = Monday ... 6 = Saturday, 0 = Sunday.
	Weekdays []int `json:"weekdays,omitempty"`
	// MonthDay, for monthly: 1..28, or 0 for the last day of the month.
	MonthDay int `json:"month_day"`
	// Time is HH:MM.
	Time string `json:"time"`
}

// Check normalizes a rule a person set, or says what is wrong with it.
func (r ScheduleRule) Check() (ScheduleRule, error) {
	wrong := func(field, message string) (ScheduleRule, error) {
		return r, &agents.ValidationError{Field: field, Message: message}
	}
	r.Time, r.Date = strings.TrimSpace(r.Time), strings.TrimSpace(r.Date)
	at, err := time.Parse("15:04", r.Time)
	if err != nil {
		return wrong("time", "giờ phải có dạng HH:MM, ví dụ 08:00")
	}
	out := ScheduleRule{Repeat: r.Repeat, Time: at.Format("15:04")}
	switch r.Repeat {
	case RepeatOnce:
		if _, err := time.Parse(time.DateOnly, r.Date); err != nil {
			return wrong("date", "ngày phải có dạng YYYY-MM-DD")
		}
		out.Date = r.Date
	case RepeatDaily:
		out.Repeat, out.Weekdays = RepeatWeekly, []int{0, 1, 2, 3, 4, 5, 6}
	case RepeatWeekly:
		out.Weekdays = slices.Clone(r.Weekdays)
		slices.Sort(out.Weekdays)
		out.Weekdays = slices.Compact(out.Weekdays)
		if n := len(out.Weekdays); n == 0 || out.Weekdays[0] < 0 || out.Weekdays[n-1] > 6 {
			return wrong("weekdays", "chọn ít nhất một thứ trong tuần")
		}
	case RepeatMonthly:
		if r.MonthDay < 0 || r.MonthDay > 28 {
			return wrong("month_day", "ngày trong tháng phải từ 1 đến 28, hoặc là ngày cuối tháng")
		}
		out.MonthDay = r.MonthDay
	default:
		return wrong("repeat", "chọn chạy một lần, hằng ngày, hằng tuần hay hằng tháng")
	}
	return out, nil
}

// Next is the first time after a moment, which carries the time zone; nil when
// there is none any more.
func (r ScheduleRule) Next(after time.Time) *time.Time {
	if r.Repeat == RepeatOnce {
		at, err := time.ParseInLocation("2006-01-02 15:04", r.Date+" "+r.Time, after.Location())
		if err != nil || !at.After(after) {
			return nil
		}
		return &at
	}
	runs := reconciliationjob.Schedule{Repeat: r.Repeat, Weekdays: r.Weekdays, EveryWeeks: 1, MonthDay: r.MonthDay, Time: r.Time}.NextRuns(after, 1)
	if len(runs) == 0 {
		return nil
	}
	return &runs[0]
}

// ScheduleOver reports whether sch was for a single time that is behind it.
func ScheduleOver(sch models.AssistantSchedule, now time.Time) bool {
	rule := ReadScheduleRule(sch)
	return sch.NextRunAt == nil && rule.Repeat == RepeatOnce && rule.Next(now.In(tenantZone(sch.TenantID))) == nil
}

// ReadScheduleRule reads the rule a schedule keeps.
func ReadScheduleRule(sch models.AssistantSchedule) ScheduleRule {
	var rule ScheduleRule
	_ = json.Unmarshal(sch.Rule, &rule)
	return rule
}

// ScheduleZone is the time zone schedules of a company run in.
func ScheduleZone(tenantID string) *time.Location { return tenantZone(tenantID) }

// ErrTooManySchedules: the person already has as many as allowed.
var ErrTooManySchedules = errors.New("bạn đã có đủ số lịch cho trợ lý riêng: xóa bớt một lịch hoặc sửa một lịch đang có")

// ErrScheduleChanged: the person's change was made on an older copy.
var ErrScheduleChanged = errors.New("lịch này vừa được sửa ở nơi khác: mở lại để xem bản mới rồi sửa tiếp")

// maxScheduleRunes leaves a task room for what the page adds to its text.
const maxScheduleRunes = 4000

// SetSchedule makes sch of its owner (a new ID), or changes the one with that
// ID to what sch says, and turns it on or off. A person keeps at most limit: a
// new one takes the place of one that is over. sch.UpdatedAt, when set, is the
// copy the change was made on.
func (s Store) SetSchedule(ctx context.Context, sch models.AssistantSchedule, rule ScheduleRule, on, create bool, limit int, now time.Time) (models.AssistantSchedule, error) {
	sch.Title, sch.Goal, sch.Expected = strings.TrimSpace(sch.Title), strings.TrimSpace(sch.Goal), strings.TrimSpace(sch.Expected)
	switch {
	case sch.UserID == "":
		return sch, ErrNotFound
	case sch.Goal == "":
		return sch, &agents.ValidationError{Field: "goal", Message: "chưa ghi việc cần làm"}
	case utf8.RuneCountInString(sch.Goal) > maxScheduleRunes || utf8.RuneCountInString(sch.Expected) > maxScheduleRunes:
		return sch, &agents.ValidationError{Field: "goal", Message: fmt.Sprintf("việc cần làm và kết quả mong đợi mỗi phần tối đa %d ký tự", maxScheduleRunes)}
	}
	rule, err := rule.Check()
	if err != nil {
		return sch, err
	}
	sch.Title = titleOf(sch.Title, sch.Goal)
	here := now.In(tenantZone(sch.TenantID))
	sch.NextRunAt = nil
	if on {
		sch.NextRunAt = rule.Next(here)
	}
	past := &agents.ValidationError{Field: "date", Message: "ngày giờ này đã qua (bây giờ là " + here.Format("15:04 02/01/2006") + ")"}
	if sch.Rule, err = json.Marshal(rule); err != nil {
		return sch, err
	}
	read := sch.UpdatedAt
	sch.Note, sch.UpdatedAt = "", now.Truncate(time.Millisecond) // as the column keeps it
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The lock makes the count hold, and an assistant deleted meanwhile
		// takes its schedules along (agents.deleteAgent).
		var own []string
		if err := tx.Model(&models.AIAgent{}).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND owner_user_id = ?", sch.TenantID, sch.UserID).Order("id").Pluck("id", &own).Error; err != nil {
			return err
		}
		if !slices.Contains(own, sch.AgentID) {
			return agents.ErrNotFound
		}
		var had []models.AssistantSchedule
		if err := tx.Where("tenant_id = ? AND user_id = ?", sch.TenantID, sch.UserID).Order("created_at, id").Find(&had).Error; err != nil {
			return err
		}
		i := slices.IndexFunc(had, func(h models.AssistantSchedule) bool { return h.ID == sch.ID })
		switch {
		case create && i >= 0:
			sch = had[i] // the same message made it before
			return nil
		case create && on && sch.NextRunAt == nil:
			return past
		case create:
			if len(had) >= limit {
				over := slices.IndexFunc(had, func(h models.AssistantSchedule) bool { return ScheduleOver(h, now) })
				if over < 0 || len(had) > limit {
					return ErrTooManySchedules
				}
				if err := tx.Delete(&had[over]).Error; err != nil {
					return err
				}
			}
			sch.CreatedAt = now
			return tx.Create(&sch).Error
		case i < 0:
			return ErrNotFound
		case !read.IsZero() && !read.Equal(had[i].UpdatedAt):
			return ErrScheduleChanged
		}
		sch.CreatedAt, sch.LastRunAt, sch.LastTaskID = had[i].CreatedAt, had[i].LastRunAt, had[i].LastTaskID
		if on && had[i].NextRunAt != nil && reflect.DeepEqual(ReadScheduleRule(had[i]), rule) {
			sch.NextRunAt = had[i].NextRunAt // a time that is due and waits is not lost
		}
		if on && sch.NextRunAt == nil {
			return past
		}
		return tx.Select("agent_id", "title", "goal", "expected", "budget_usd", "rule", "chat_id", "next_run_at", "note", "updated_at").Updates(&sch).Error
	})
	return sch, err
}

// SchedulesOf lists a person's schedules, oldest first.
func (s Store) SchedulesOf(ctx context.Context, tenantID, userID string) ([]models.AssistantSchedule, error) {
	var out []models.AssistantSchedule
	if userID == "" {
		return out, nil
	}
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Order("created_at, id").Find(&out).Error
	return out, err
}

// DeleteSchedule removes a schedule of a person. The work it gave stays.
func (s Store) DeleteSchedule(ctx context.Context, tenantID, userID, id string) error {
	res := s.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ? AND id = ?", tenantID, userID, id).Delete(&models.AssistantSchedule{})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// DueSchedules lists the schedules whose time has come, earliest first, from
// the one after last (nil: the first). A company that switched its agents off
// has none.
func (s Store) DueSchedules(ctx context.Context, now time.Time, last *models.AssistantSchedule, limit int) ([]models.AssistantSchedule, error) {
	q := s.DB.WithContext(ctx).Where("next_run_at <= ? AND tenant_id IN (?)", now, agentswitch.Tenants(s.DB))
	if last != nil {
		q = q.Where("next_run_at > ? OR (next_run_at = ? AND id > ?)", last.NextRunAt, last.NextRunAt, last.ID)
	}
	var due []models.AssistantSchedule
	err := q.Order("next_run_at, id").Limit(limit).Find(&due).Error
	return due, err
}

// atWork are the states of a task that has, or is about to have, a worker.
var atWork = []string{Queued, Running, SendingAction}

// ScheduledAtWork counts the works schedules gave that are being done now;
// one that only waits for a person is not, nor one of a company that switched
// its agents off, which nobody works on.
func (s Store) ScheduledAtWork(ctx context.Context) (int, error) {
	var n int64
	err := s.DB.WithContext(ctx).Table("assistant_schedules AS s").Joins("JOIN agent_tasks t ON t.tenant_id = s.tenant_id AND t.root_id = s.last_task_id").
		Where("t.status IN ? AND t.tenant_id IN (?)", atWork, agentswitch.Tenants(s.DB)).Distinct("s.last_task_id").Count(&n).Error
	return int(n), err
}

// ScheduleBlocked says what keeps sch from being given work now: its owner's
// other work, of which they may have open limit; "" when nothing does.
func (s Store) ScheduleBlocked(ctx context.Context, sch models.AssistantSchedule, limit int) (string, error) {
	open, err := s.OpenOf(ctx, sch.TenantID, sch.UserID)
	if err != nil {
		return "", err
	}
	others, err := s.SchedulesOf(ctx, sch.TenantID, sch.UserID)
	if err != nil {
		return "", err
	}
	roots, working := map[string]bool{}, map[string]bool{}
	for _, t := range open {
		roots[t.RootID] = true
		if slices.Contains(atWork, t.Status) {
			working[t.RootID] = true
		}
	}
	switch {
	case working[sch.LastTaskID]:
		return "việc của lần trước chưa xong", nil
	case roots[sch.LastTaskID]:
		return "việc của lần trước còn chờ bạn trả lời", nil
	case len(roots) >= limit:
		return "bạn đang có đủ số việc mở cùng lúc", nil
	case slices.ContainsFunc(others, func(o models.AssistantSchedule) bool { return working[o.LastTaskID] }):
		// One at a time leaves the person room to give work themselves.
		return "đang làm việc của một lịch khác", nil
	}
	return "", nil
}

var scheduleNamespace = uuid.MustParse("5f0c1a52-8f0e-4b8e-a5e9-0d6a4c1f7b33")

// ScheduledTaskID names the task of the time sch is due at: given twice, it is
// the same task.
func ScheduledTaskID(sch models.AssistantSchedule) string {
	return uuid.NewSHA1(scheduleNamespace, []byte(sch.ID+"\x00"+sch.NextRunAt.UTC().Format(time.RFC3339))).String()
}

// ScheduleGave records the work a due time gave.
func (s Store) ScheduleGave(ctx context.Context, sch models.AssistantSchedule, taskID string, now time.Time) error {
	return s.DB.WithContext(ctx).Model(&models.AssistantSchedule{}).Where("id = ?", sch.ID).
		UpdateColumns(map[string]any{"last_run_at": now, "last_task_id": taskID}).Error
}

// PassSchedule goes on from the time sch is due at to the next one. note says
// why it did not run. A person who changed the schedule meanwhile has set its
// next time themselves.
func (s Store) PassSchedule(ctx context.Context, sch models.AssistantSchedule, note string, now time.Time) error {
	next := ReadScheduleRule(sch).Next(now.In(tenantZone(sch.TenantID)))
	return s.dueSchedule(ctx, sch).UpdateColumns(map[string]any{"next_run_at": next, "note": note}).Error
}

// HoldSchedule notes what a due time waits for.
func (s Store) HoldSchedule(ctx context.Context, sch models.AssistantSchedule, note string) error {
	if sch.Note == note {
		return nil
	}
	return s.dueSchedule(ctx, sch).UpdateColumn("note", note).Error
}

func (s Store) dueSchedule(ctx context.Context, sch models.AssistantSchedule) *gorm.DB {
	return s.DB.WithContext(ctx).Model(&models.AssistantSchedule{}).Where("id = ? AND next_run_at = ?", sch.ID, sch.NextRunAt)
}
