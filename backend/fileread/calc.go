package fileread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/sandbox"
)

const (
	// calcWork names a calculation in the sandbox; it goes over the whole
	// table, twice at most, so it may take longer than the page of a Read.
	calcWork = "calculate-table"
	calcTime = 13 * time.Second

	maxCalcParts  = 20 // conditions, groups or metrics of one calculation
	maxCalcValues = 200
	maxGroups     = 50_000
	maxDistinct   = 1_000_000
	defaultGroups = 50
	maxSamples    = 3
	maxSampleText = 60
	maxListed     = 60
	maxCalcJSON   = 26_000
)

// Calc is what to work out of a table. A column is its header, or its letter.
type Calc struct {
	Sheet string `json:"sheet,omitempty"`
	// Header is the row that names the columns; nil for the first that holds
	// something, 0 for a table without one.
	Header *int `json:"header_row,omitempty"`
	// From and To bound the rows that count; 0 leaves an end open.
	From    int         `json:"from_row,omitempty"`
	To      int         `json:"to_row,omitempty"`
	Where   []Condition `json:"where,omitempty"`
	GroupBy []Group     `json:"group_by,omitempty"`
	Metrics []Metric    `json:"metrics,omitempty"`
	// Decimal ("," or ".") and Dates ("dmy" or "mdy") settle what the cells
	// leave open.
	Decimal string `json:"decimal,omitempty"`
	Dates   string `json:"dates,omitempty"`
	// Order of the groups: "desc" or "asc" by the first metric, or "key".
	Order string `json:"order,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Skip is how many groups come before the first one shown.
	Skip int `json:"skip,omitempty"`
}

// Condition keeps the rows whose cell in Column is Op to Value (or, for "in",
// one of Values).
type Condition struct {
	Column string   `json:"column"`
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

// Group parts the rows by the cell in Column; By takes a date's day, month or
// year.
type Group struct {
	Column string `json:"column"`
	By     string `json:"by,omitempty"`
}

// Metric is one figure: of Column, or of the rows for a count without one.
type Metric struct {
	Op     string `json:"op"`
	Column string `json:"column,omitempty"`
}

// Calculated is the answer to a Calc.
type Calculated struct {
	Sheets  []string          `json:"sheets,omitempty"`
	Sheet   string            `json:"sheet,omitempty"`
	Header  int               `json:"header_row"`
	Columns map[string]string `json:"columns"`
	// Rows below the header (and within From and To), and those of them that
	// the conditions keep.
	Rows    int `json:"rows"`
	Matched int `json:"matched"`
	// First and Last are the ends of what was kept: a total that the table
	// itself holds shows there.
	First   []string   `json:"first_row,omitempty"`
	Last    [][]string `json:"last_rows,omitempty"`
	Metrics []Figure   `json:"metrics"`
	// Groups of this answer, and how many there are.
	Groups      []GroupFigures `json:"groups,omitempty"`
	GroupsTotal int            `json:"groups_total,omitempty"`
	NextSkip    int            `json:"next_skip,omitempty"`
	// Unread are cells a condition or a group could not read as its kind.
	Unread []Unread `json:"unread,omitempty"`
	// Uncalculated is as in Page.
	Uncalculated bool `json:"formulas_without_results,omitempty"`
}

// Figure is a metric over every row kept.
type Figure struct {
	Metric
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
	// Cells it is made of; the empty ones and those that are no number are
	// left out of it.
	Cells   int      `json:"cells"`
	Empty   int      `json:"empty,omitempty"`
	Skipped int      `json:"not_numbers,omitempty"`
	Samples []string `json:"samples,omitempty"`
}

// GroupFigures are the metrics of one group, in their order.
type GroupFigures struct {
	Key    []string `json:"key"`
	Rows   int      `json:"rows"`
	Values []string `json:"values"`
}

// Unread counts the cells of a column that were passed over.
type Unread struct {
	Column  string   `json:"column"`
	Cells   int      `json:"cells"`
	Samples []string `json:"samples"`
}

type calcRequest struct {
	Name string `json:"name"`
	Calc Calc   `json:"calc"`
}

type calcAnswer struct {
	Result  *Calculated `json:"result,omitempty"`
	Refused *Refusal    `json:"refused,omitempty"`
}

// ErrNoTable: only a table is calculated.
var ErrNoTable = &Refusal{"no_table", "chỉ tính được trên file xlsx và csv"}

// ErrCalc: a calculation lacks something. Its message says what, and may
// quote the table.
var ErrCalc = &Refusal{Code: "calc"}

func badCalc(format string, args ...any) *Refusal {
	return &Refusal{ErrCalc.Code, fmt.Sprintf(format, args...)}
}

func init() { sandbox.Register(calcWork, serveCalc) }

func serveCalc(head, data []byte) (any, error) {
	var req calcRequest
	if err := json.Unmarshal(head, &req); err != nil {
		return nil, err
	}
	result, err := calculate(req.Name, data, req.Calc, time.Now().Add(calcTime))
	var refused *Refusal
	switch {
	case errors.As(err, &refused):
		return calcAnswer{Refused: refused}, nil
	case err != nil:
		return calcAnswer{Refused: ErrBroken}, nil
	}
	return calcAnswer{Result: result}, nil
}

// Calculate works out c over every row of the table name. What cannot be
// worked out exactly answers with a *Refusal that says what is missing.
func Calculate(ctx context.Context, name string, data []byte, c Calc) (*Calculated, error) {
	var out calcAnswer
	err := inSlot(ctx, func() error {
		return sandbox.Run(ctx, calcWork, sandbox.Bounds{Timeout: readTimeout, Answer: maxAnswerBytes}, calcRequest{name, c}, data, &out)
	})
	switch {
	case errors.Is(err, sandbox.ErrEnded):
		return nil, ErrHeavy
	case err != nil:
		return nil, err
	case out.Refused != nil:
		return nil, out.Refused
	case out.Result == nil:
		return nil, errors.New("fileread: the child gave no result")
	}
	return out.Result, nil
}

// calculate runs in the child.
func calculate(name string, data []byte, c Calc, deadline time.Time) (*Calculated, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	var styles map[int]style
	for {
		t := newTable(c, styles)
		p := &pager{q: Query{Sheet: c.Sheet}, deadline: deadline, each: t.add}
		var err error
		switch Extension(name) {
		case ".xlsx":
			err = readWorkbook(data, p)
		case ".csv":
			err = readCSV(data, p)
		default:
			err = ErrNoTable
		}
		switch {
		case t.err != nil:
			return nil, t.err
		case err != nil:
			return nil, err
		case p.page.Partial:
			return nil, ErrHeavy // part of a table has no total
		}
		settled, err := t.settle()
		if err != nil {
			return nil, err
		}
		if settled == nil {
			return t.result(p.page)
		}
		styles = settled // once more, now that the columns' style is known
	}
}

// What a Condition and a Metric may ask.
var (
	compareOps   = []string{"gt", "gte", "lt", "lte"}
	ConditionOps = append([]string{"eq", "ne", "in", "contains", "not_contains", "empty", "not_empty"}, compareOps...)
	MetricOps    = []string{"sum", "count", "avg", "min", "max", "count_distinct"}
)

func (c Calc) check() error {
	if len(c.Where) > maxCalcParts || len(c.GroupBy) > maxCalcParts || len(c.Metrics) > maxCalcParts {
		return badCalc("tối đa %d điều kiện, nhóm hoặc phép tính mỗi lần", maxCalcParts)
	}
	if !slices.Contains([]string{"", ",", "."}, c.Decimal) {
		return badCalc(`decimal là "," hoặc "."`)
	}
	if !slices.Contains([]string{"", "dmy", "mdy"}, c.Dates) {
		return badCalc("dates là dmy hoặc mdy")
	}
	if !slices.Contains([]string{"", "desc", "asc", "key"}, c.Order) {
		return badCalc("order là desc, asc hoặc key")
	}
	for _, w := range c.Where {
		if err := w.check(); err != nil {
			return err
		}
	}
	for _, g := range c.GroupBy {
		if !slices.Contains([]string{"", "day", "month", "year"}, g.By) {
			return badCalc("by là day, month hoặc year")
		}
	}
	for _, m := range c.Metrics {
		if !slices.Contains(MetricOps, m.Op) {
			return badCalc("op %q của metrics không có: dùng %s", clipped(m.Op), strings.Join(MetricOps, ", "))
		}
		if m.Column == "" && m.Op != "count" {
			return badCalc("%s cần column", m.Op)
		}
	}
	return nil
}

func (w Condition) check() error {
	switch {
	case !slices.Contains(ConditionOps, w.Op):
		return badCalc("op %q của where không có: dùng %s", clipped(w.Op), strings.Join(ConditionOps, ", "))
	case len(w.Values) > maxCalcValues:
		return badCalc("tối đa %d giá trị trong values", maxCalcValues)
	case w.Op == "in" && len(w.Values) == 0:
		return badCalc("op in cần values")
	case !slices.Contains([]string{"in", "empty", "not_empty"}, w.Op) && strings.TrimSpace(w.Value) == "":
		return badCalc("op %s cần value; tìm ô trống thì dùng empty", w.Op)
	}
	return nil
}

func clipped(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxSampleText {
		return string([]rune(s)[:maxSampleText]) + "…"
	}
	return s
}
