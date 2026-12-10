package handlers

import (
	"net/http"
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestSaveWorkCalendarRejectsIncompleteOrInvalidCalendar(t *testing.T) {
	leadHours := 8.5
	invalidLeadHours := -1.0
	for _, calendar := range []any{
		cloudifyorders.WorkCalendar{},
		map[string]any{"weekly_days_off": []any{nil}, "holiday_dates": []string{}},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{"31/02/2027"}},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{}, HolidaySheetURL: "https://docs.google.com/spreadsheets/d/private/edit"},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0, 1, 2, 3, 4, 5, 6}, HolidayDates: []string{}},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{}, DT: "12:00"},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{}, DT: "25:00", WS: "08:00", WE: "17:00", LTBBI: &leadHours},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{}, DT: "12:00", WS: "08:00", WE: "08:00", LTBBI: &leadHours},
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{0}, HolidayDates: []string{}, DT: "12:00", WS: "08:00", WE: "17:00", LTBBI: &invalidLeadHours},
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
	leadHours := 8.5
	calendar := cloudifyorders.WorkCalendar{
		WeeklyDaysOff: []int{0, 6}, HolidayDates: []string{"01/01/2027"},
		DT: "13:30", WS: "08:30", WE: "17:00", LTBBI: &leadHours,
	}
	w, _ = agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", tenant, "owner", calendar)
	if w.Code != http.StatusOK {
		t.Fatalf("save calendar: %d %s", w.Code, w.Body.String())
	}
	w, result := agentsTestRequest(t, GetWorkCalendar, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK || !slices.Equal(result["holiday_dates"].([]any), []any{"2027-01-01"}) {
		t.Fatalf("get saved calendar: %d %s", w.Code, w.Body.String())
	}
	if result["dt"] != calendar.DT || result["ws"] != calendar.WS || result["we"] != calendar.WE || result["lt_bbi"] != leadHours {
		t.Fatalf("get saved timing: %s", w.Body.String())
	}
	settings, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil || !slices.Equal(settings.WorkCalendar.WeeklyDaysOff, []int{0, 6}) ||
		!slices.Equal(settings.WorkCalendar.HolidayDates, []string{"2027-01-01"}) {
		t.Fatalf("calendar used by Cloudify = %#v, err = %v", settings.WorkCalendar, err)
	}
	w, other := agentsTestRequest(t, GetWorkCalendar, http.MethodGet, "", "other-calendar-company", "owner", nil)
	if w.Code != http.StatusOK || !slices.Equal(other["weekly_days_off"].([]any), []any{float64(0)}) ||
		len(other["holiday_dates"].([]any)) != 0 {
		t.Fatalf("other company calendar: %d %s", w.Code, w.Body.String())
	}
	const sheet = "https://docs.google.com/spreadsheets/d/e/configured-calendar/pub?output=csv"
	// Seed the persisted source without depending on live Google access.
	if err := upsertPlainSetting(tenant, cloudifyorders.KeyWorkCalendar, `{"weekly_days_off":[0,6],"holiday_dates":["2027-01-01"],"dt":"13:30","ws":"08:30","we":"17:00","lt_bbi":8.5,"holiday_sheet_url":"`+sheet+`"}`); err != nil {
		t.Fatal(err)
	}
	w, legacy := agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", tenant, "owner",
		map[string]any{"weekly_days_off": []int{0}, "holiday_dates": []string{"30/04/2027"}})
	if w.Code != http.StatusOK || legacy["holiday_sheet_url"] != sheet || !slices.Equal(legacy["holiday_dates"].([]any), []any{"2027-04-30"}) ||
		legacy["dt"] != calendar.DT || legacy["ws"] != calendar.WS || legacy["we"] != calendar.WE || legacy["lt_bbi"] != leadHours {
		t.Fatalf("legacy client update: %d %s", w.Code, w.Body.String())
	}
	w, cleared := agentsTestRequest(t, SaveWorkCalendar, http.MethodPut, "", tenant, "owner",
		cloudifyorders.WorkCalendar{WeeklyDaysOff: []int{}, HolidayDates: []string{}})
	if w.Code != http.StatusOK || len(cleared["weekly_days_off"].([]any)) != 0 ||
		len(cleared["holiday_dates"].([]any)) != 0 || cleared["holiday_sheet_url"] != "" || cleared["lt_bbi"] != nil {
		t.Fatalf("clear calendar: %d %s", w.Code, w.Body.String())
	}
}
