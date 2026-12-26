package appchat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

// ChartTypes are the charts an answer can show. The page draws each of them
// (frontend/src/components/app-chat); a test there reads this list.
var ChartTypes = []string{"column", "bar", "line", "area", "combo", "pie", "doughnut", "polar_area", "radar", "scatter", "bubble", "funnel", "waterfall", "heatmap"}

// Bounds of one chart: what can still be read in a chat panel, and what the
// row of an answer should carry.
const (
	// MaxCharts bounds the charts of one answer.
	MaxCharts = 4

	ChartMaxLabels       = 60
	ChartMaxSeries       = 8  // as many colors as can be told apart
	ChartMaxPointsSeries = 4  // points of any two series can meet: color and shape tell them apart
	ChartMaxRows         = 31 // rows of a heatmap, which are its series
	ChartMaxValues       = 600
	ChartMaxPoints       = 200
	ChartMaxBars         = 120 // bars beside each other

	// chartMaxNumber is past any amount, and below what an axis can count to.
	chartMaxNumber = 1e15

	chartTitleRunes = 120
	chartNoteRunes  = 240
	chartNameRunes  = 80
	chartUnitRunes  = 20
)

// Chart is a chart of an answer: data and what to call it, no looks. The page
// chooses colors, scales and number format.
type Chart struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	// Note says what the numbers cover: the period, the source.
	Note   string `json:"note,omitempty"`
	Unit   string `json:"unit,omitempty"`
	XTitle string `json:"x_title,omitempty"`
	YTitle string `json:"y_title,omitempty"`
	// Stack puts the series of a column, bar or area chart on each other:
	// "stacked", or "percent" of the whole.
	Stack  string        `json:"stack,omitempty"`
	Labels []string      `json:"labels,omitempty"`
	Series []ChartSeries `json:"series"`
}

// ChartSeries is one series: a value for each label (null where there is
// none), or the points of a scatter or bubble chart.
type ChartSeries struct {
	Name string `json:"name,omitempty"`
	// As is how a series of a combo chart is drawn: "column" or "line".
	As     string       `json:"as,omitempty"`
	Values []*float64   `json:"values,omitempty"`
	Points []ChartPoint `json:"points,omitempty"`
}

// ChartPoint is a point of a scatter or bubble chart.
type ChartPoint struct {
	X     *float64 `json:"x"`
	Y     *float64 `json:"y"`
	Size  *float64 `json:"size,omitempty"`
	Label string   `json:"label,omitempty"`
}

// ParseChart reads the arguments of draw_chart. The error names everything
// that is wrong, for the model to put right in one go.
func ParseChart(raw []byte) (Chart, error) {
	var c Chart
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return Chart{}, chartShapeError(err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Chart{}, errors.New("chỉ gửi một biểu đồ mỗi lần gọi")
	}
	var wrong []string
	fault := func(format string, args ...any) { wrong = append(wrong, fmt.Sprintf(format, args...)) }
	text := func(name string, value *string, limit int) {
		*value = strings.Join(strings.Fields(*value), " ")
		if utf8.RuneCountInString(*value) > limit {
			fault("%s dài quá %d ký tự", name, limit)
		}
	}
	text("title", &c.Title, chartTitleRunes)
	text("note", &c.Note, chartNoteRunes)
	text("unit", &c.Unit, chartUnitRunes)
	text("x_title", &c.XTitle, chartNameRunes)
	text("y_title", &c.YTitle, chartNameRunes)
	if c.Title == "" {
		fault("thiếu title")
	}
	if !slices.Contains(ChartTypes, c.Type) {
		fault("type phải là một trong: %s", strings.Join(ChartTypes, ", "))
		return Chart{}, errors.New(strings.Join(wrong, "; ")) // the rest depends on it
	}
	if c.Stack == "none" {
		c.Stack = ""
	}
	switch {
	case c.Stack == "":
	case c.Stack != "stacked" && c.Stack != "percent":
		fault("stack phải là none, stacked hoặc percent")
	case !slices.Contains([]string{"column", "bar", "area"}, c.Type):
		fault("stack chỉ dùng cho column, bar, area")
	}
	for i := range c.Series {
		series := &c.Series[i]
		text(fmt.Sprintf("series[%d].name", i), &series.Name, chartNameRunes)
		if series.Name == "" && len(c.Series) > 1 {
			fault("series[%d] thiếu name", i)
		}
		if c.Type == "combo" {
			if series.As != "column" && series.As != "line" {
				fault("series[%d].as phải là column hoặc line", i)
			}
		} else {
			series.As = ""
		}
	}
	most := ChartMaxSeries
	switch c.Type {
	case "pie", "doughnut", "polar_area", "funnel", "waterfall":
		most = 1
	case "scatter", "bubble":
		most = ChartMaxPointsSeries
	case "heatmap":
		most = ChartMaxRows
	}
	if n := len(c.Series); n == 0 || n > most {
		fault("%s cần từ 1 tới %d series, đang có %d", c.Type, most, n)
	}
	if c.Type == "scatter" || c.Type == "bubble" {
		c.checkPoints(fault)
	} else {
		for i := range c.Labels {
			text(fmt.Sprintf("labels[%d]", i), &c.Labels[i], chartNameRunes)
		}
		c.checkValues(fault)
	}
	if len(wrong) > 0 {
		if more := len(wrong) - 12; more > 0 {
			wrong = append(wrong[:12], fmt.Sprintf("và %d lỗi khác", more))
		}
		return Chart{}, errors.New(strings.Join(wrong, "; "))
	}
	return c, nil
}

func (c *Chart) checkPoints(fault func(string, ...any)) {
	c.Labels = nil
	total := 0
	for i := range c.Series {
		series := &c.Series[i]
		series.Values = nil
		total += len(series.Points)
		if len(series.Points) == 0 {
			fault("series[%d] thiếu points", i)
		}
		for j := range series.Points {
			p := &series.Points[j]
			p.Label = strings.Join(strings.Fields(p.Label), " ")
			switch {
			case p.X == nil || p.Y == nil:
				fault("series[%d].points[%d] cần cả x và y", i, j)
			case tooLarge(p.X) || tooLarge(p.Y) || tooLarge(p.Size):
				fault("series[%d].points[%d] có số quá lớn", i, j)
			case c.Type == "bubble" && (p.Size == nil || *p.Size < 0):
				fault("series[%d].points[%d] cần size từ 0 trở lên", i, j)
			case utf8.RuneCountInString(p.Label) > chartNameRunes:
				fault("series[%d].points[%d].label dài quá %d ký tự", i, j, chartNameRunes)
			}
			if c.Type == "scatter" {
				p.Size = nil
			}
		}
	}
	if total > ChartMaxPoints {
		fault("tối đa %d điểm, đang có %d", ChartMaxPoints, total)
	}
}

func (c *Chart) checkValues(fault func(string, ...any)) {
	n := len(c.Labels)
	if n == 0 || n > ChartMaxLabels {
		fault("labels cần từ 1 tới %d mục, đang có %d", ChartMaxLabels, n)
	}
	if i := slices.Index(c.Labels, ""); i >= 0 {
		fault("labels[%d] để trống", i)
	}
	if c.Type == "radar" && n < 3 {
		fault("radar cần ít nhất 3 labels")
	}
	parts := slices.Contains([]string{"pie", "doughnut", "polar_area", "funnel"}, c.Type)
	total, bars := 0, 0
	for i := range c.Series {
		series := &c.Series[i]
		series.Points = nil
		total += len(series.Values)
		if len(series.Values) != n {
			fault("series[%d] có %d values nhưng labels có %d mục", i, len(series.Values), n)
		}
		var known, positive, below, large bool
		for _, v := range series.Values {
			known = known || v != nil
			positive = positive || (v != nil && *v > 0)
			below = below || (v != nil && *v < 0)
			large = large || tooLarge(v)
		}
		if c.Type == "column" || c.Type == "bar" || series.As == "column" {
			bars += len(series.Values)
		}
		switch {
		case large:
			fault("series[%d] có số quá lớn", i)
		case len(series.Values) > 0 && !known:
			fault("series[%d] không có số nào", i)
		case below && (parts || c.Stack == "percent"):
			fault("series[%d] có số âm, không vẽ được phần của tổng thể", i)
		case below && c.Type == "area" && c.Stack != "":
			fault("series[%d] có số âm, không chồng miền được: dùng line hoặc column", i)
		case known && !positive && parts:
			fault("series[%d] toàn số 0, không vẽ được phần của tổng thể", i)
		}
	}
	if total > ChartMaxValues {
		fault("tối đa %d giá trị, đang có %d", ChartMaxValues, total)
	}
	if c.Stack == "" && bars > ChartMaxBars {
		fault("%d cột cạnh nhau thì không đọc được, tối đa %d: dùng line, stack, hoặc chia thành nhiều biểu đồ", bars, ChartMaxBars)
	}
}

func tooLarge(v *float64) bool { return v != nil && math.Abs(*v) > chartMaxNumber }

// chartShapeError says in words what is wrong with the JSON itself.
func chartShapeError(err error) error {
	var kind *json.UnmarshalTypeError
	switch {
	case errors.As(err, &kind) && kind.Type.Kind().String() == "float64":
		return fmt.Errorf("%s phải là số JSON (ví dụ 1250000), không phải %s", kind.Field, kind.Value)
	case errors.As(err, &kind):
		return fmt.Errorf("%s sai kiểu dữ liệu (%s)", kind.Field, kind.Value)
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("không có tham số %s", field)
	}
	return errors.New("tham số không đọc được")
}

// chartNotesRunes bounds the data of an answer's charts in the history. A
// chart is told of whole or by its name: from a part of its numbers the model
// would draw a wrong one.
const chartNotesRunes = 4_000

// chartNotes tell the model which charts an answer showed, with their data
// ("make it a bar chart" needs it).
func chartNotes(raw []byte) string {
	var charts []Chart
	if len(raw) == 0 || json.Unmarshal(raw, &charts) != nil {
		return ""
	}
	var notes []string
	left := chartNotesRunes
	for _, chart := range charts {
		data, err := json.Marshal(chart)
		if n := utf8.RuneCount(data); err == nil && n <= left {
			left -= n
			notes = append(notes, "[Ứng dụng đã hiện biểu đồ, vẽ bằng draw_chart: "+string(data)+"]")
			continue
		}
		title, _ := json.Marshal(chart.Title)
		notes = append(notes, fmt.Sprintf("[Ứng dụng đã hiện biểu đồ %s (%s), vẽ bằng draw_chart. Số liệu không giữ ở đây: tra lại trước khi vẽ lại.]", title, chart.Type))
	}
	return strings.Join(notes, "\n")
}
