package cloudifyorders

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxHolidaySheetBody = 256 << 10

var (
	publishedSheetPath = regexp.MustCompile(`^/spreadsheets/d/(?:e/)?[A-Za-z0-9_-]{1,200}/pub(?:html)?$`)
	sheetTabID         = regexp.MustCompile(`^[0-9]{1,20}$`)
	positiveDateOffset = regexp.MustCompile(`\[today\+0*[1-9][0-9]*\]`)
	errHolidayLink     = errors.New("hãy dùng link Google Sheets được tạo bằng Xuất bản lên web")
	publishedHolidays  = holidaySheetCache{
		client:  &http.Client{Timeout: 5 * time.Second, CheckRedirect: allowHolidaySheetRedirect},
		entries: make(map[string]holidaySheetEntry),
	}
)

func normalizeHolidaySheetURL(raw string) (string, error) {
	link := strings.TrimSpace(raw)
	if link == "" {
		return "", nil
	}
	u, err := url.Parse(link)
	if err != nil || len(link) > 2048 || !isPublishedSheetURL(u) {
		return "", errHolidayLink
	}
	query := u.Query()
	gid := query.Get("gid")
	if gid == "" {
		fragment, _ := url.ParseQuery(u.Fragment)
		gid = fragment.Get("gid")
	}
	params := url.Values{"output": {"csv"}}
	if gid != "" {
		if !sheetTabID.MatchString(gid) {
			return "", errors.New("mã tab trong link Google Sheets không hợp lệ")
		}
		params.Set("gid", gid)
		params.Set("single", "true")
	}
	return (&url.URL{
		Scheme: "https", Host: "docs.google.com", Path: strings.TrimSuffix(u.Path, "html"), RawQuery: params.Encode(),
	}).String(), nil
}

func isPublishedSheetURL(u *url.URL) bool {
	return u.Scheme == "https" && u.Host == "docs.google.com" && u.User == nil && publishedSheetPath.MatchString(u.EscapedPath())
}

func allowHolidaySheetRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	// Google serves published CSV from a dedicated Sheets export host.
	isExport := u.Scheme == "https" && u.User == nil &&
		strings.HasSuffix(u.Host, "-sheets.googleusercontent.com") && strings.HasPrefix(u.Path, "/pub/")
	if len(via) >= 3 || (!isPublishedSheetURL(u) && !isExport) {
		return errors.New("link Google Sheets chuyển hướng ra ngoài nguồn CSV đã xuất bản")
	}
	return nil
}

type holidaySheetEntry struct {
	dates   []string
	err     error
	expires time.Time
}

type holidaySheetCache struct {
	client  *http.Client
	mu      sync.Mutex
	entries map[string]holidaySheetEntry
}

func (s *holidaySheetCache) load(ctx context.Context, link string) ([]string, error) {
	if link == "" {
		return nil, nil
	}
	s.mu.Lock()
	entry := s.entries[link]
	s.mu.Unlock()
	if time.Now().Before(entry.expires) {
		return entry.dates, entry.err
	}

	dates, err := fetchPublishedHolidays(ctx, s.client, link)
	if ctx.Err() == nil {
		ttl := 5 * time.Minute
		if err != nil {
			ttl = 15 * time.Second
		}
		s.mu.Lock()
		if len(s.entries) >= 128 {
			clear(s.entries)
		}
		s.entries[link] = holidaySheetEntry{dates: dates, err: err, expires: time.Now().Add(ttl)}
		s.mu.Unlock()
	}
	return dates, err
}

func fetchPublishedHolidays(ctx context.Context, client *http.Client, link string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil || !isPublishedSheetURL(req.URL) {
		return nil, errHolidayLink
	}
	req.Header.Set("Accept", "text/csv")
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("không đọc được CSV từ link Google Sheets đã xuất bản")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("không đọc được Google Sheets đã xuất bản (HTTP %d)", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxHolidaySheetBody+1))
	if err != nil || len(data) > maxHolidaySheetBody {
		return nil, errors.New("không đọc được danh sách ngày nghỉ hoặc CSV vượt quá 256 KiB")
	}
	return parseHolidayCSV(data)
}

func parseHolidayCSV(data []byte) ([]string, error) {
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\uFEFF"))))
	reader.FieldsPerRecord = -1
	column := -1
	var dates []string
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("dữ liệu CSV của Google Sheets không hợp lệ")
		}
		if column < 0 {
			column = slices.IndexFunc(record, func(value string) bool {
				switch strings.ToLower(strings.TrimSpace(value)) {
				case "ngày nghỉ", "ngay nghi", "date":
					return true
				}
				return false
			})
			continue
		}
		if column >= len(record) || strings.TrimSpace(record[column]) == "" {
			continue
		}
		value := strings.TrimSpace(record[column])
		date, valid := parseHolidayDate(value)
		if !valid {
			line, _ := reader.FieldPos(column)
			return nil, fmt.Errorf("ngày nghỉ tại dòng %d phải theo dạng DD/MM/YYYY hoặc YYYY-MM-DD", line)
		}
		dates = append(dates, date.Format(time.DateOnly))
	}
	if column < 0 {
		return nil, errors.New("Google Sheets cần có hàng tiêu đề với cột Ngày nghỉ hoặc date")
	}
	slices.Sort(dates)
	return slices.Compact(dates), nil
}

// ValidateHolidaySheet checks that Google serves the saved tab as a holiday CSV.
func (c WorkCalendar) ValidateHolidaySheet(ctx context.Context) error {
	_, err := publishedHolidays.load(ctx, c.HolidaySheetURL)
	return err
}

func (c WorkCalendar) resolveDates(ctx context.Context, tpl string, now, approvedAt time.Time) (string, error) {
	hasDeliveryDate := strings.Contains(tpl, deliveryDateToken)
	needsDeliveryCalendar := hasDeliveryDate && c.LTBBI != nil && !approvedAt.IsZero()
	if c.HolidaySheetURL != "" && (positiveDateOffset.MatchString(tpl) || needsDeliveryCalendar) {
		dates, err := publishedHolidays.load(ctx, c.HolidaySheetURL)
		if err != nil {
			return "", err
		}
		combined := append(slices.Clone(c.HolidayDates), dates...)
		slices.Sort(combined)
		c.HolidayDates = slices.Compact(combined)
	}
	if hasDeliveryDate {
		tpl = strings.ReplaceAll(tpl, deliveryDateToken, c.deliveryDate(approvedAt))
	}
	return c.renderDates(tpl, now), nil
}
