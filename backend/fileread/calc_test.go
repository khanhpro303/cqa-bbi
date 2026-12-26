package fileread

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

const salesCSV = `BÁO CÁO BÁN HÀNG;;;;
Ngày;Mã KH;Nhóm;Số lượng;Tiền
05/03/2026;KH01;Mũ;2;1.500.000
25/03/2026;kh01;Kính;1;350.000,5
02/04/2026;KH02;Mũ;10;7.250.000
03/04/2026;KH03;;x;
Tổng cộng;;;13;9.100.000,5
`

func row(n int) *int { return &n }

func calc(t *testing.T, name, data string, c Calc) *Calculated {
	t.Helper()
	got, err := Calculate(t.Context(), name, []byte(data), c)
	if err != nil {
		t.Fatalf("%+v: %v", c, err)
	}
	return got
}

func groupsOf(c *Calculated) (out []string) {
	for _, g := range c.Groups {
		out = append(out, strings.Join(g.Key, "/")+"="+strings.Join(g.Values, ","))
	}
	return out
}

func TestCalculateATable(t *testing.T) {
	header := 2
	base := Calc{Header: &header, To: 6}
	c := base
	c.Metrics = []Metric{{"sum", "tiền"}, {"count", ""}, {"count", "Nhóm"}, {"avg", "E"}, {"max", "Tiền"}, {"min", "Ngày"}, {"count_distinct", "Mã KH"}, {"sum", "Số lượng"}}
	got := calc(t, "a.csv", salesCSV, c)
	var values []string
	for _, f := range got.Metrics {
		values = append(values, f.Value)
	}
	if want := []string{"9100000.5", "4", "3", "3033333.5", "7250000", "2026-03-05", "3", "13"}; !slices.Equal(values, want) {
		t.Errorf("figures = %q, want %q", values, want)
	}
	if q := got.Metrics[7]; q.Skipped != 1 || !slices.Equal(q.Samples, []string{"dòng 6: x"}) || got.Metrics[0].Empty != 1 || got.Metrics[0].Cells != 3 {
		t.Errorf("what is left out = %+v", got.Metrics)
	}
	if got.Header != 2 || got.Rows != 4 || got.Matched != 4 || got.Columns["B"] != "Mã KH" || got.First[0] != "3" || got.Last[1][0] != "6" {
		t.Errorf("table = %+v", got)
	}

	// The total the sheet holds shows itself among the rows kept.
	c.To, c.Metrics = 0, []Metric{{"sum", "Tiền"}}
	if got = calc(t, "a.csv", salesCSV, c); got.Metrics[0].Value != "18200001" || got.Last[1][1] != "Tổng cộng" {
		t.Errorf("with the total row = %+v", got)
	}

	for name, x := range map[string]struct {
		where []Condition
		want  int
	}{
		"text in any case":   {[]Condition{{Column: "Mã KH", Op: "eq", Value: "KH01"}}, 2},
		"other text":         {[]Condition{{Column: "Mã KH", Op: "ne", Value: "kh01"}}, 2},
		"one of":             {[]Condition{{Column: "Mã KH", Op: "in", Values: []string{"KH02", "kh03"}}}, 2},
		"holds":              {[]Condition{{Column: "Mã KH", Op: "contains", Value: "h0"}}, 4},
		"holds not":          {[]Condition{{Column: "Nhóm", Op: "not_contains", Value: "mũ"}}, 2},
		"empty":              {[]Condition{{Column: "Nhóm", Op: "empty"}}, 1},
		"an amount":          {[]Condition{{Column: "Tiền", Op: "gte", Value: "1500000"}}, 2},
		"an equal amount":    {[]Condition{{Column: "Tiền", Op: "eq", Value: "350000.5"}}, 1},
		"a month":            {[]Condition{{Column: "Ngày", Op: "gte", Value: "2026-03-01"}, {Column: "Ngày", Op: "lt", Value: "2026-04-01"}}, 2},
		"both of two":        {[]Condition{{Column: "Nhóm", Op: "eq", Value: "Mũ"}, {Column: "Tiền", Op: "gt", Value: "1500000"}}, 1},
		"no number compares": {[]Condition{{Column: "Số lượng", Op: "lt", Value: "100"}}, 3},
	} {
		c = base
		c.Where = x.where
		if got = calc(t, "a.csv", salesCSV, c); got.Matched != x.want {
			t.Errorf("%s keeps %d rows, want %d", name, got.Matched, x.want)
		}
	}
	if len(got.Unread) > 1 {
		t.Errorf("unread = %+v", got.Unread)
	}

	c = base
	c.GroupBy, c.Metrics = []Group{{Column: "Nhóm"}}, []Metric{{"sum", "Tiền"}, {"count", ""}}
	if got := groupsOf(calc(t, "a.csv", salesCSV, c)); !slices.Equal(got, []string{"Mũ=8750000,2", "Kính=350000.5,1", "=0,1"}) {
		t.Errorf("by kind = %q", got)
	}
	c.Limit, c.Skip = 1, 1
	if got := calc(t, "a.csv", salesCSV, c); got.GroupsTotal != 3 || got.NextSkip != 2 || got.Groups[0].Key[0] != "Kính" {
		t.Errorf("the second group = %+v", got)
	}
	c = base
	c.GroupBy, c.Metrics = []Group{{Column: "Ngày", By: "month"}, {Column: "Mã KH"}}, []Metric{{"sum", "Tiền"}}
	if got := groupsOf(calc(t, "a.csv", salesCSV, c)); !slices.Equal(got, []string{"2026-03/KH01=1850000.5", "2026-04/KH02=7250000", "2026-04/KH03=0"}) {
		t.Errorf("by month = %q", got)
	}
}

// Nothing is guessed: what reads two ways is asked for.
func TestCalculateAsksWhatIsOpen(t *testing.T) {
	sum := []Metric{{"sum", "Tiền"}}
	for name, x := range map[string]struct {
		data string
		c    Calc
		want string // in the refusal
	}{
		"a thousand or a decimal": {"Tiền\n1.234\n2.500\n", Calc{Metrics: sum}, `"1.234" là hàng nghìn`},
		"both signs shown":        {"Tiền\n1.234\n1.500.000\n12.5\n", Calc{Metrics: sum}, "hai cách"},
		"March or April":          {"Ngày;Tiền\n03/04/2026;1\n", Calc{GroupBy: []Group{{Column: "Ngày", By: "month"}}}, "dates=dmy"},
		"two currencies":          {"Tiền\n100 $\n5000 đ\n", Calc{Metrics: sum}, "đơn vị"},
		"percent among numbers":   {"Tiền\n10%\n5\n", Calc{Metrics: sum}, "đơn vị"},
		"no such column":          {"Mã;Tiền\nA;1\n", Calc{Metrics: []Metric{{"sum", "Doanh thu"}}}, "A = Mã; B = Tiền"},
		"two of one name":         {"Tiền;Tiền\n1;2\n", Calc{Metrics: sum}, "A, B"},
		"no such metric":          {"Tiền\n1\n", Calc{Metrics: []Metric{{"median", "Tiền"}}}, "sum, count"},
		"no such condition":       {"Tiền\n1\n", Calc{Where: []Condition{{Column: "Tiền", Op: "like", Value: "1"}}}, "contains"},
		"a word as an amount":     {"Tiền\n1\n", Calc{Where: []Condition{{Column: "Tiền", Op: "gt", Value: "nhiều"}}}, "năm-tháng-ngày"},
		"an empty header":         {"Tiền;Mã\n;\n1;A\n", Calc{Header: row(2), Metrics: []Metric{{"count", ""}}}, "trống"},
		"no such row":             {"Tiền\n1\n", Calc{Header: row(9)}, "không có dòng"},
	} {
		_, err := Calculate(t.Context(), "a.csv", []byte(x.data), x.c)
		var refused *Refusal
		if !errors.As(err, &refused) || refused.Code != "calc" || !strings.Contains(refused.Message, x.want) {
			t.Errorf("%s: %v, want %q", name, err, x.want)
		}
	}
	if got := calc(t, "a.csv", "Tiền\n1.234\n2.500\n", Calc{Metrics: sum, Decimal: ","}); got.Metrics[0].Value != "3734" {
		t.Errorf("thousands = %+v", got.Metrics)
	}
	// Another cell of the column settles it, wherever it stands.
	if got := calc(t, "a.csv", "Tiền\n1.234\n1.500.000\n", Calc{Metrics: sum}); got.Metrics[0].Value != "1501234" {
		t.Errorf("settled by its column = %+v", got.Metrics)
	}
	// It is not asked when it makes no difference.
	if got := calc(t, "a.csv", "Tiền\n1.234\n", Calc{Where: []Condition{{Column: "Tiền", Op: "lt", Value: "5000"}}}); got.Matched != 1 {
		t.Errorf("less than 5000 either way = %+v", got)
	}
	if got := calc(t, "a.csv", "1;2\n3;4\n", Calc{Header: row(0), Metrics: []Metric{{"sum", "B"}}}); got.Metrics[0].Value != "6" || got.Rows != 2 {
		t.Errorf("a table without a header = %+v", got)
	}
	if _, err := Calculate(t.Context(), "a.pdf", nil, Calc{}); !errors.Is(err, ErrNoTable) {
		t.Errorf("a pdf: %v", err)
	}
}

// Sums are exact, over every row of a long workbook.
func TestCalculateALongWorkbook(t *testing.T) {
	x := excelize.NewFile()
	defer x.Close()
	w, err := x.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	date, _ := x.NewStyle(&excelize.Style{NumFmt: 14})
	_ = w.SetRow("A1", []any{"Ngày", "Mã", "Tiền"})
	const rows = 40_000
	for i := range rows {
		_ = w.SetRow(fmt.Sprintf("A%d", i+2), []any{
			excelize.Cell{StyleID: date, Value: time.Date(2026, time.Month(1+i%12), 1+i%28, 0, 0, 0, 0, time.UTC)}, fmt.Sprintf("KH%04d", i%3000), 0.1})
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	b, err := x.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	got := calc(t, "a.xlsx", b.String(), Calc{Metrics: []Metric{{"sum", "Tiền"}, {"count_distinct", "Mã"}}, GroupBy: []Group{{Column: "Ngày", By: "month"}}})
	if got.Metrics[0].Value != "4000" || got.Metrics[1].Value != "3000" || got.Matched != rows || got.GroupsTotal != 12 || got.Groups[0].Key[0] != "2026-01" {
		t.Errorf("%+v", got)
	}
	t.Logf("%d rows in %v", rows, time.Since(at))
	// All the groups do not fit one answer: the next one goes on.
	seen := 0
	for skip := 0; ; {
		got = calc(t, "a.xlsx", b.String(), Calc{Metrics: []Metric{{"sum", "Tiền"}}, GroupBy: []Group{{Column: "Mã"}}, Limit: 5000, Skip: skip})
		if size := jsonSize(got); size > maxPageJSON {
			t.Fatalf("an answer of %d characters", size)
		}
		seen += len(got.Groups)
		if skip = got.NextSkip; skip == 0 {
			break
		}
	}
	if seen != 3000 {
		t.Errorf("%d groups in all answers", seen)
	}
}
