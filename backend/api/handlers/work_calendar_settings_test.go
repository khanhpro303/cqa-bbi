package handlers

import (
	"net/http"
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestSaveWorkCalendarRejectsIncompleteOrInvalidCalendar(t *testing.T) {
	for _, calendar := range []any{
		cloudifyorders.WorkCalendar{},
		map[string]any{"weekly_days_off": []any{nil}, "holiday_sheet_url": ""},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidaySheetURL: "https://docs.google.com/spreadsheets/d/private/edit"},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0, 1, 2, 3, 4, 5, 6}},
	} {
		w, _ := agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", "tenant", "owner", calendar)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid calendar %+v: %d %s", calendar, w.Code, w.Body.String())
		}
	}
}

func TestWorkCalendarSettingsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "calendar-company"
	w, defaults := agentsTestRequest(t, GetWorkCalendar, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK || !slices.Equal(defaults["weekly_days_off"].([]any), []any{float64(0)}) {
		t.Fatalf("default calendar: %d %s", w.Code, w.Body.String())
	}
	calendar := cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0, 6}}
	w, _ = agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", tenant, "owner", calendar)
	if w.Code != http.StatusOK {
		t.Fatalf("save calendar: %d %s", w.Code, w.Body.String())
	}
	w, result := agentsTestRequest(t, GetWorkCalendar, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK || !slices.Equal(result["weekly_days_off"].([]any), []any{float64(0), float64(6)}) || result["holiday_sheet_url"] != "" {
		t.Fatalf("get saved calendar: %d %s", w.Code, w.Body.String())
	}
	settings, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || !slices.Equal(settings.WorkCalendar.WeeklyDaysOff, []int{0, 6}) ||
		settings.WorkCalendar.HolidaySheetURL != "" {
		t.Fatalf("calendar used by Cloudify = %#v, err = %v", settings.WorkCalendar, err)
	}
	w, other := agentsTestRequest(t, GetWorkCalendar, http.MethodGet, "", "other-calendar-company", "owner", nil)
	if w.Code != http.StatusOK || !slices.Equal(other["weekly_days_off"].([]any), []any{float64(0)}) ||
		other["holiday_sheet_url"] != "" {
		t.Fatalf("other company calendar: %d %s", w.Code, w.Body.String())
	}
	w, cleared := agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", tenant, "owner",
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{}})
	if w.Code != http.StatusOK || len(cleared["weekly_days_off"].([]any)) != 0 ||
		cleared["holiday_sheet_url"] != "" {
		t.Fatalf("clear calendar: %d %s", w.Code, w.Body.String())
	}
}
