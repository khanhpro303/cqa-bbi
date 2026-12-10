package cloudifyorders

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPublishedHolidayLinkAndRedirects(t *testing.T) {
	for _, link := range []string{
		"https://docs.google.com/spreadsheets/d/e/2PACX-demo/pubhtml?gid=101&widget=true",
		"https://docs.google.com/spreadsheets/d/e/2PACX-demo/pub?output=csv#gid=101",
	} {
		want := "https://docs.google.com/spreadsheets/d/e/2PACX-demo/pub?gid=101&output=csv&single=true"
		if got, err := normalizeHolidaySheetURL(link); err != nil || got != want {
			t.Fatalf("publish URL = %q, err = %v, want %q", got, err, want)
		}
	}
	for _, link := range []string{
		"http://docs.google.com/spreadsheets/d/e/x/pub",
		"https://docs.google.com/spreadsheets/d/e/x/pub?gid=wrong",
		"https://docs.google.com@127.0.0.1/spreadsheets/d/e/x/pub",
		"https://docs.google.com.evil.invalid/spreadsheets/d/e/x/pub",
		"https://docs.google.com/spreadsheets/d/private/edit?gid=0",
	} {
		if _, err := normalizeHolidaySheetURL(link); err == nil {
			t.Errorf("accepted invalid publish URL %q", link)
		}
	}
	for _, example := range []struct {
		link    string
		allowed bool
	}{
		{"https://doc-00-aa-sheets.googleusercontent.com/pub/token?output=csv", true},
		{"https://docs.google.com/spreadsheets/d/e/2PACX-demo/pub?output=csv", true},
		{"https://accounts.google.com/signin", false},
		{"https://doc-00-aa-sheets.googleusercontent.com.evil.invalid/pub/token", false},
	} {
		req, err := http.NewRequest(http.MethodGet, example.link, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := allowHolidaySheetRedirect(req, []*http.Request{req}); (err == nil) != example.allowed {
			t.Errorf("redirect to %q: %v", example.link, err)
		}
	}
}

type holidayTestTransport func(*http.Request) (*http.Response, error)

func (f holidayTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPublishedHolidaySheetFetchesAndCachesCSV(t *testing.T) {
	const link = "https://docs.google.com/spreadsheets/d/e/test-cached-feed/pub?gid=4&output=csv&single=true"
	calls := 0
	source := holidaySheetCache{
		client: &http.Client{Transport: holidayTestTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.String() != link || req.Method != http.MethodGet || req.Header.Get("Accept") != "text/csv" {
				t.Fatalf("wrong Google CSV request: %+v", req)
			}
			csv := "\uFEFFTên,Ngày nghỉ\r\nBù,14/12/2026\r\nLặp,2026-12-14\r\n,13/12/2026\r\nTrống,\r\nNăm mới,1/1/2027\r\n"
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(csv))}, nil
		})},
		entries: map[string]holidaySheetEntry{},
	}
	for range 2 {
		got, err := source.load(t.Context(), link)
		if err != nil || !slices.Equal(got, []string{"2026-12-13", "2026-12-14", "2027-01-01"}) {
			t.Fatalf("published holidays = %v, err = %v", got, err)
		}
	}
	if calls != 1 {
		t.Fatalf("published sheet fetched %d times, want one cache miss", calls)
	}
	for _, invalid := range []string{"<html>Sign in</html>", "Date\n31/02/2027\n", "Ghi chú\n2027-01-01\n"} {
		if _, err := parseHolidayCSV([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid data %q", invalid)
		}
	}
	if got, err := parseHolidayCSV([]byte("Date\n")); err != nil || len(got) != 0 {
		t.Errorf("header-only calendar = %v, err = %v", got, err)
	}
}

func TestParseHolidayCSVWithInstructions(t *testing.T) {
	csv := `"HƯỚNG DẪN
1. Khai báo ngày nghỉ tại bảng bên phải.
2. Thứ Bảy nghỉ nếu có khai báo.",,,,,,,,,,,,,
Tháng,Từ ngày,Đến ngày,Số ngày T2-T6 trong tháng,Nghỉ lễ/Nghỉ riêng (T2-T6),Số ngày Thứ 7 đi làm,NGÀY CƠM,NGÀY CÔNG CHUẨN,,Ngày nghỉ,Tên ngày nghỉ / Lý do,Thứ trong tuần,Rơi vào T2-T6,Ghi chú
1,01/01/2027,31/01/2027,21,0,3,24,24,,02/01/2027,Nghỉ công ty,Thứ 7,Không,
2,01/02/2027,28/02/2027,20,0,2,22,22,,,,,,
,,,,,,,,,2027-01-02,Nghỉ trùng,,,
,,,,,,,,,01/01/2027,Nghỉ lễ,,,
`
	got, err := parseHolidayCSV([]byte(csv))
	if err != nil || !slices.Equal(got, []string{"2027-01-01", "2027-01-02"}) {
		t.Fatalf("published holidays = %v, err = %v", got, err)
	}
}

func seedPublishedHolidays(t *testing.T, link string, dates []string, loadErr error) {
	t.Helper()
	publishedHolidays.mu.Lock()
	publishedHolidays.entries[link] = holidaySheetEntry{dates: dates, err: loadErr, expires: time.Now().Add(time.Minute)}
	publishedHolidays.mu.Unlock()
	t.Cleanup(func() {
		publishedHolidays.mu.Lock()
		delete(publishedHolidays.entries, link)
		publishedHolidays.mu.Unlock()
	})
}

func TestNoticeUsesPublishedHolidaysAndReportsReadFailure(t *testing.T) {
	const link = "https://docs.google.com/spreadsheets/d/e/test-resolve-holiday/pub?output=csv"
	seedPublishedHolidays(t, link, []string{"2026-12-13", "2026-12-14", "2026-12-15"}, nil)
	settings := ParseSettings(map[string]string{
		KeyWorkCalendar:     `{"weekly_days_off":[0],"holiday_dates":["15/12/2026","16/12/2026"],"dt":"13:00","ws":"08:00","we":"17:00","lt_bbi":18,"holiday_sheet_url":"` + link + `"}`,
		KeyTplOrderApproved: "SOẠN HÀNG {ma_don} [today+2]",
	})
	approvedAt := time.Date(2026, 12, 11, 6, 0, 1, 0, time.UTC)
	now := approvedAt.Add(48 * time.Hour)
	event := models.CloudifyOrderEvent{Kind: KindOrderApproved, OrderCode: "DHWS060343", CreatedAt: approvedAt.Add(-time.Second), ApprovalConfirmedAt: &approvedAt}
	if template := settings.Templates[event.Kind]; template != "SOẠN HÀNG {ma_don} {ngay_giao_du_kien}" {
		t.Fatalf("old approval template was not converted: %q", template)
	}
	if got, err := settings.renderNotice(t.Context(), event, now); err != nil || got != "SOẠN HÀNG DHWS060343 18/12/2026" {
		t.Fatalf("rendered notice = %q, err = %v", got, err)
	}
	const failedLink = "https://docs.google.com/spreadsheets/d/e/test-failed-holiday/pub?output=csv"
	unavailable := errors.New("holiday sheet temporarily unavailable")
	seedPublishedHolidays(t, failedLink, nil, unavailable)
	settings.WorkCalendar.HolidaySheetURL = failedLink
	if got, err := settings.renderNotice(t.Context(), event, now); !errors.Is(err, unavailable) || got != "" {
		t.Fatalf("failed feed yielded notice %q, err = %v", got, err)
	}
	settings.Templates[event.Kind] = "SOẠN HÀNG {ma_don} {ngay_gui}"
	if got, err := settings.renderNotice(t.Context(), event, now); err != nil || got != "SOẠN HÀNG DHWS060343 13/12/2026" {
		t.Fatalf("send-day notice = %q, err = %v", got, err)
	}
}
