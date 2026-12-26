package fileread

import (
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// column is what a pass learns of one column's numbers and dates.
type column struct {
	style style
	// The first cell that could be read two ways, where it made a difference.
	openNumber, openDate string
	// What other cells show of the column: its decimal sign, and the order of
	// day and month.
	decimals map[rune]bool
	orders   map[string]bool
	unread   int
	samples  []string
}

// test is a Condition ready for the rows.
type test struct {
	Condition
	at     int
	text   string
	texts  []string
	number *big.Rat
	day    *time.Time
}

// table takes the rows of one pass.
type table struct {
	calc    Calc
	styles  map[int]style // of the columns an earlier pass settled
	columns map[int]*column

	ready    bool
	header   int
	names    []string
	tests    []test
	keys     []int // of GroupBy
	measured []int // of Metrics; -1 counts rows

	rows, matched int
	first         []string
	last          [][]string
	total         []tally
	groups        map[string]*group
	distinct      int
	err           error
}

func newTable(c Calc, styles map[int]style) *table {
	return &table{calc: c, styles: styles, columns: map[int]*column{}, groups: map[string]*group{}}
}

// add takes row n; false ends the pass.
func (t *table) add(n int, cells []string) bool {
	if !t.ready {
		header := t.calc.Header
		if header != nil && *header > n {
			return true
		}
		if header != nil && *header > 0 && *header < n {
			t.err = badCalc("dòng %d trống nên không làm tiêu đề được", *header)
			return false
		}
		named := header == nil || *header == n
		if named {
			t.header, t.names = n, slices.Clone(cells)
		}
		if t.err = t.start(); t.err != nil || named {
			return t.err == nil
		}
	}
	if n < t.calc.From {
		return true
	}
	if t.calc.To > 0 && n > t.calc.To {
		return false
	}
	t.rows++
	for i := range t.tests {
		if !t.holds(&t.tests[i], cellAt(cells, t.tests[i].at), n) {
			return true
		}
	}
	t.err = t.keep(n, cells)
	return t.err == nil
}

// keep counts a row that meets every condition.
func (t *table) keep(n int, cells []string) error {
	t.matched++
	if row := numbered(n, cells[:min(len(cells), maxListed)], maxSampleText); t.first == nil {
		t.first = row
	} else if t.last = append(t.last, row); len(t.last) > 2 {
		t.last = t.last[1:]
	}
	into := [][]tally{t.total}
	if len(t.keys) > 0 {
		g, err := t.groupOf(cells, n)
		if err != nil {
			return err
		}
		g.rows++
		into = append(into, g.tallies)
	}
	for i, at := range t.measured {
		if err := t.measure(i, at, cellAt(cells, at), n, into); err != nil {
			return err
		}
	}
	return nil
}

func cellAt(cells []string, at int) string {
	if at < 0 || at >= len(cells) {
		return ""
	}
	return strings.TrimSpace(cells[at])
}

// start finds the columns, once the header is known.
func (t *table) start() error {
	t.ready = true
	for _, w := range t.calc.Where {
		at, err := t.column(w.Column)
		if err != nil {
			return err
		}
		x := test{Condition: w, at: at, text: fold(w.Value)}
		for _, v := range w.Values {
			x.texts = append(x.texts, fold(v))
		}
		// A condition's value is written one way: 1500000.5, 2026-03-05.
		plain := style{decimal: '.', dates: "dmy"}
		if value, _, v, _ := plain.number(w.Value); v == isSo {
			x.number = value
		}
		if day, v, _ := plain.date(w.Value); v == isSo {
			x.day = &day
		}
		if slices.Contains(compareOps, w.Op) && x.number == nil && x.day == nil {
			return badCalc("value %q của op %s phải là số viết thường (1500000.5) hoặc ngày năm-tháng-ngày", clipped(w.Value), w.Op)
		}
		t.tests = append(t.tests, x)
	}
	for _, g := range t.calc.GroupBy {
		at, err := t.column(g.Column)
		if err != nil {
			return err
		}
		t.keys = append(t.keys, at)
	}
	for _, m := range t.calc.Metrics {
		at := -1
		if m.Column != "" {
			var err error
			if at, err = t.column(m.Column); err != nil {
				return err
			}
		}
		t.measured = append(t.measured, at)
	}
	t.total = make([]tally, len(t.measured))
	return nil
}

func letter(at int) string {
	name, _ := excelize.ColumnNumberToName(at + 1)
	return name
}

// column finds a column by its header, else by its letter.
func (t *table) column(name string) (int, error) {
	at, err := t.find(name)
	if err != nil {
		return 0, err
	}
	if t.columns[at] == nil {
		s, known := t.styles[at]
		if !known {
			s.dates = t.calc.Dates
			if t.calc.Decimal != "" {
				s.decimal = rune(t.calc.Decimal[0])
			}
		}
		t.columns[at] = &column{style: s, decimals: map[rune]bool{}, orders: map[string]bool{}}
	}
	return at, nil
}

func (t *table) find(name string) (int, error) {
	var letters []string
	at := -1
	for i, have := range t.names {
		if want := fold(name); want != "" && fold(have) == want {
			at, letters = i, append(letters, letter(i))
		}
	}
	switch len(letters) {
	case 1:
		return at, nil
	case 0:
		// "A" is a letter of the sheet; "STT" is a header that is not there.
		n, err := excelize.ColumnNameToNumber(strings.TrimSpace(name))
		if err == nil && (len(t.names) == 0 || n <= len(t.names) || len(strings.TrimSpace(name)) == 1) {
			return n - 1, nil
		}
		return 0, badCalc("không có cột %q ở dòng tiêu đề %d; các cột: %s. Tiêu đề ở dòng khác thì truyền header_row, hoặc dùng chữ cái của cột", clipped(name), t.header, t.listed())
	}
	return 0, badCalc("có %d cột tên %q (%s): dùng chữ cái của cột", len(letters), clipped(name), strings.Join(letters, ", "))
}

func (t *table) listed() string {
	var out []string
	for i, name := range t.names {
		if strings.TrimSpace(name) != "" && len(out) < maxListed {
			out = append(out, letter(i)+" = "+clipped(name))
		}
	}
	return strings.Join(out, "; ")
}

func (t *table) label(at int) string {
	if at < len(t.names) && strings.TrimSpace(t.names[at]) != "" {
		return letter(at) + " (" + clipped(t.names[at]) + ")"
	}
	return letter(at)
}

// number reads a cell as an amount, and notes what it shows of the column.
func (c *column) number(cell string) (value *big.Rat, unit string, ok bool) {
	value, unit, v, proves := c.style.number(cell)
	if proves != 0 {
		c.decimals[proves] = true
	}
	if v == isOpen && c.openNumber == "" {
		c.openNumber = clipped(cell)
	}
	return value, unit, v == isSo
}

func (c *column) date(cell string) (time.Time, bool) {
	at, v, proves := c.style.date(cell)
	if proves != "" {
		c.orders[proves] = true
	}
	if v == isOpen && c.openDate == "" {
		c.openDate = clipped(cell)
	}
	return at, v == isSo
}

func (c *column) pass(cell string, n int) {
	c.unread++
	c.samples = sampled(c.samples, cell, n)
}

func sampled(samples []string, cell string, n int) []string {
	if len(samples) >= maxSamples {
		return samples
	}
	return append(samples, "dòng "+strconv.Itoa(n)+": "+clipped(cell))
}

// against compares a cell with the value of a condition. A cell that reads
// two ways is only open when the two compare differently.
func (c *column) against(x *test, cell string) (order int, ok bool) {
	if x.day != nil {
		compare := func(at time.Time) int {
			if x.day.Equal(dayOf(*x.day)) {
				at = dayOf(at) // a day holds all its hours
			}
			return at.Compare(*x.day)
		}
		if _, v, _ := c.style.date(cell); v == isOpen {
			a, _, _ := style{dates: "dmy"}.date(cell)
			b, _, _ := style{dates: "mdy"}.date(cell)
			if compare(a) == compare(b) {
				return compare(a), true
			}
		}
		at, ok := c.date(cell)
		return compare(at), ok
	}
	if _, _, v, _ := c.style.number(cell); v == isOpen {
		a, _, _, _ := style{decimal: '.'}.number(cell)
		b, _, _, _ := style{decimal: ','}.number(cell)
		if a.Cmp(x.number) == b.Cmp(x.number) {
			return a.Cmp(x.number), true
		}
	}
	value, _, ok := c.number(cell)
	if !ok {
		return 0, false
	}
	return value.Cmp(x.number), true
}

func dayOf(at time.Time) time.Time { return at.Truncate(24 * time.Hour) }

// holds reports whether a cell meets a condition.
func (t *table) holds(x *test, cell string, n int) bool {
	c := t.columns[x.at]
	switch x.Op {
	case "empty":
		return cell == ""
	case "not_empty":
		return cell != ""
	case "contains":
		return strings.Contains(fold(cell), x.text)
	case "not_contains":
		return !strings.Contains(fold(cell), x.text)
	case "in":
		return slices.Contains(x.texts, fold(cell))
	case "eq", "ne":
		same := fold(cell) == x.text
		if !same && cell != "" && (x.day != nil || x.number != nil) {
			order, ok := c.against(x, cell)
			same = ok && order == 0
		}
		return same == (x.Op == "eq")
	}
	if cell == "" {
		return false
	}
	order, ok := c.against(x, cell)
	if !ok {
		c.pass(cell, n)
		return false
	}
	switch x.Op {
	case "gt":
		return order > 0
	case "gte":
		return order >= 0
	case "lt":
		return order < 0
	default:
		return order <= 0
	}
}

// settle reads the style of the columns that left a cell open from their
// other cells: the styles for another pass, or nil when there is none to do.
func (t *table) settle() (map[int]style, error) {
	out := map[int]style{}
	for at, s := range t.styles {
		out[at] = s
	}
	again := false
	for at, c := range t.columns {
		s := c.style
		if c.openNumber != "" {
			if len(c.decimals) != 1 {
				return nil, badCalc(`cột %s có số hiểu được hai cách (%q là hàng nghìn hay số lẻ?). Gọi lại với decimal="," khi dấu phẩy là phần lẻ, decimal="." khi dấu chấm là phần lẻ. Không chắc thì hỏi người giao`, t.label(at), c.openNumber)
			}
			for sign := range c.decimals {
				s.decimal = sign
			}
		}
		if c.openDate != "" {
			if len(c.orders) != 1 {
				return nil, badCalc("cột %s có ngày hiểu được hai cách (%q). Gọi lại với dates=dmy khi ngày đứng trước tháng, dates=mdy khi tháng đứng trước. Không chắc thì hỏi người giao", t.label(at), c.openDate)
			}
			for order := range c.orders {
				s.dates = order
			}
		}
		if s != c.style {
			out[at], again = s, true
		}
	}
	if !again {
		return nil, nil
	}
	return out, nil
}
