package sepay

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type CashflowReport struct {
	Title, Scope, Unit           string
	PrimaryLabel, SecondaryLabel string
	Total, SecondaryTotal        string
	Rows                         []CashflowRow
	Omitted                      int
}

type CashflowRow struct {
	Label, Primary, Secondary string
}

var (
	cashflowBasis = map[string]string{
		"all_in": "tất cả giao dịch", "with_code": "có mã thanh toán", "via_va": "qua VA",
	}
	cashflowWeek    = regexp.MustCompile(`^\d{4}-W(0[1-9]|[1-4]\d|5[0-3])$`)
	cashflowDecimal = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,6})?$`)
)

// ParseCashflowReport accepts only scope metadata, totals, and timeline values.
// Account IDs, provider notes, and other free-form text never enter the image.
func ParseCashflowReport(resultText string, args json.RawMessage) (CashflowReport, error) {
	var filters struct {
		Basis       string `json:"basis"`
		Period      string `json:"period"`
		FromDate    string `json:"from_date"`
		ToDate      string `json:"to_date"`
		GroupBy     string `json:"group_by"`
		Gateway     string `json:"gateway"`
		BankAccount string `json:"bank_account_xid"`
		VA          string `json:"va_xid"`
	}
	if err := json.Unmarshal(args, &filters); err != nil || (filters.GroupBy != "" && filters.GroupBy != "none") {
		return CashflowReport{}, errors.New("unsupported SePay cashflow grouping")
	}
	var raw struct {
		Report struct {
			Basis           string          `json:"basis"`
			Period          string          `json:"period"`
			FromDate        string          `json:"from_date"`
			ToDate          string          `json:"to_date"`
			Currency        string          `json:"currency"`
			IncludesGateway *bool           `json:"includes_gateway"`
			TotalIn         json.RawMessage `json:"total_in"`
			TotalOut        json.RawMessage `json:"total_out"`
			Timeline        []struct {
				Period string          `json:"period"`
				In     json.RawMessage `json:"in"`
				Out    json.RawMessage `json:"out"`
			} `json:"timeline"`
		} `json:"report"`
	}
	if err := json.Unmarshal([]byte(resultText), &raw); err != nil {
		return CashflowReport{}, errors.New("invalid SePay cashflow response")
	}
	r := raw.Report
	from, fromErr := time.Parse(time.DateOnly, r.FromDate)
	to, toErr := time.Parse(time.DateOnly, r.ToDate)
	if fromErr != nil || toErr != nil || from.After(to) ||
		(filters.FromDate != "" && filters.FromDate != r.FromDate) || (filters.ToDate != "" && filters.ToDate != r.ToDate) {
		return CashflowReport{}, errors.New("invalid SePay cashflow dates")
	}
	wantBasis := filters.Basis
	if wantBasis == "" {
		wantBasis = "all_in"
	}
	basis, known := cashflowBasis[r.Basis]
	if !known || r.Basis != wantBasis || r.Period != filters.Period ||
		(r.Period != "day" && r.Period != "week" && r.Period != "month") {
		return CashflowReport{}, errors.New("invalid SePay cashflow basis or period")
	}
	unit := r.Currency
	if unit == "" {
		unit = "VND"
	}
	if unit != "VND" && unit != "USD" {
		return CashflowReport{}, errors.New("invalid SePay cashflow currency")
	}
	total, err := reportNumber(r.TotalIn, true)
	if err != nil {
		return CashflowReport{}, err
	}
	totalOut, err := reportNumber(r.TotalOut, false)
	if err != nil {
		return CashflowReport{}, err
	}

	rows := make([]CashflowRow, 0, min(len(r.Timeline), 12))
	seen := make(map[string]bool, len(r.Timeline))
	for _, bucket := range r.Timeline {
		if !reportPeriodInRange(bucket.Period, r.Period, from, to) || seen[bucket.Period] {
			return CashflowReport{}, errors.New("invalid SePay cashflow timeline")
		}
		seen[bucket.Period] = true
		in, err := reportNumber(bucket.In, true)
		if err != nil {
			return CashflowReport{}, err
		}
		out, err := reportNumber(bucket.Out, false)
		if err != nil {
			return CashflowReport{}, err
		}
		if len(rows) < 12 {
			rows = append(rows, CashflowRow{Label: bucket.Period, Primary: in, Secondary: out})
		}
	}
	omitted := max(0, len(r.Timeline)-len(rows))
	if len(rows) == 0 {
		rows = []CashflowRow{{Label: "Cả kỳ", Primary: total, Secondary: totalOut}}
	}

	account := "phạm vi được cấp quyền"
	switch {
	case filters.BankAccount != "" && filters.VA != "":
		account = "lọc tài khoản ngân hàng và VA"
	case filters.BankAccount != "":
		account = "lọc tài khoản ngân hàng"
	case filters.VA != "":
		account = "lọc tài khoản ảo (VA)"
	}
	var gateway string
	if r.IncludesGateway != nil && ((filters.Gateway == "exclude" && *r.IncludesGateway) || (filters.Gateway == "only" && !*r.IncludesGateway)) {
		return CashflowReport{}, errors.New("SePay cashflow gateway scope differs from the request")
	}
	switch filters.Gateway {
	case "only":
		gateway = "chỉ qua cổng"
	case "exclude":
		gateway = "loại phần cổng"
	case "", "include":
		if r.IncludesGateway != nil {
			if *r.IncludesGateway {
				gateway = "có phần cổng"
			} else {
				gateway = "không có phần cổng riêng"
			}
		}
	default:
		return CashflowReport{}, errors.New("invalid SePay cashflow gateway filter")
	}
	scope := []string{r.FromDate + " đến " + r.ToDate, basis, account}
	if gateway != "" {
		scope = append(scope, gateway)
	}
	return CashflowReport{
		Title: "Báo cáo dòng tiền SePay", Scope: strings.Join(scope, " · "), Unit: unit,
		PrimaryLabel: "Tiền vào", SecondaryLabel: "Tiền ra", Total: total, SecondaryTotal: totalOut,
		Rows: rows, Omitted: omitted,
	}, nil
}

func reportPeriodInRange(value, period string, from, to time.Time) bool {
	start, err := time.Parse(time.DateOnly, value)
	end := start
	if period == "month" {
		start, err = time.Parse("2006-01", value)
		end = start.AddDate(0, 1, -1)
	}
	if period == "week" {
		if cashflowWeek.MatchString(value) {
			year, _ := strconv.Atoi(value[:4])
			week, _ := strconv.Atoi(value[6:])
			jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
			start = jan4.AddDate(0, 0, (week-1)*7-(int(jan4.Weekday())+6)%7)
			actualYear, actualWeek := start.ISOWeek()
			if actualYear != year || actualWeek != week {
				return false
			}
			err = nil
		}
		end = start.AddDate(0, 0, 6)
	}
	return err == nil && !start.After(to) && !end.Before(from)
}

func reportNumber(raw json.RawMessage, required bool) (string, error) {
	if !required && (len(raw) == 0 || string(raw) == "null") {
		return "", nil
	}
	value := string(raw)
	if strings.HasPrefix(value, `"`) && json.Unmarshal(raw, &value) != nil {
		return "", errors.New("invalid SePay cashflow amount")
	}
	if !cashflowDecimal.MatchString(value) {
		return "", errors.New("invalid SePay cashflow amount")
	}
	return value, nil
}
