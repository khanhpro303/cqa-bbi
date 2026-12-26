package fileread

import (
	"cmp"
	"encoding/json"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// tally is a metric at work: over every row kept, or over a group.
type tally struct {
	cells, empty, skipped int
	samples               []string
	sum, low, high        *big.Rat
	first, last           *time.Time
	distinct              map[string]bool
	units                 map[string]bool
}

type group struct {
	key     []string // as shown
	sortKey []string
	rows    int
	tallies []tally
}

var dayParts = map[string]string{"day": "2006-01-02", "month": "2006-01", "year": "2006"}

func (t *table) groupOf(cells []string, n int) (*group, error) {
	key, sortKey := make([]string, len(t.keys)), make([]string, len(t.keys))
	for i, at := range t.keys {
		cell, by := cellAt(cells, at), t.calc.GroupBy[i].By
		if by == "" || cell == "" {
			key[i], sortKey[i] = clipped(cell), fold(cell)
			continue
		}
		c := t.columns[at]
		if day, ok := c.date(cell); ok {
			key[i] = day.Format(dayParts[by])
			sortKey[i] = key[i]
			continue
		}
		c.pass(cell, n)
		key[i], sortKey[i] = "(không phải ngày)", "~"
	}
	id := strings.Join(sortKey, "\x00")
	if g := t.groups[id]; g != nil {
		return g, nil
	}
	if len(t.groups) >= maxGroups {
		return nil, badCalc("quá %d nhóm: lọc bớt bằng where hoặc nhóm theo cột khác", maxGroups)
	}
	g := &group{key: key, sortKey: sortKey, tallies: make([]tally, len(t.measured))}
	t.groups[id] = g
	return g, nil
}

// measure adds a cell to metric i of each list of tallies.
func (t *table) measure(i, at int, cell string, n int, into [][]tally) error {
	op := t.calc.Metrics[i].Op
	var value *big.Rat
	var day *time.Time
	var unit string
	usable := true
	if at >= 0 && cell != "" && op != "count" && op != "count_distinct" {
		c := t.columns[at]
		if value, unit, usable = c.number(cell); !usable && (op == "min" || op == "max") {
			if d, ok := c.date(cell); ok {
				day, usable = &d, true
			}
		}
	}
	for _, tallies := range into {
		x := &tallies[i]
		switch {
		case at >= 0 && cell == "":
			x.empty++
			continue
		case !usable:
			x.skipped++
			x.samples = sampled(x.samples, cell, n)
			continue
		}
		x.cells++
		switch {
		case op == "count_distinct":
			if x.distinct == nil {
				x.distinct = map[string]bool{}
			}
			if key := fold(cell); !x.distinct[key] {
				if t.distinct++; t.distinct > maxDistinct {
					return badCalc("quá nhiều giá trị khác nhau để đếm: lọc bớt bằng where")
				}
				x.distinct[key] = true
			}
		case day != nil:
			x.addDay(day)
		case value != nil:
			x.addNumber(value, unit)
		}
	}
	return nil
}

func (x *tally) addDay(day *time.Time) {
	if x.first == nil || day.Before(*x.first) {
		x.first = day
	}
	if x.last == nil || day.After(*x.last) {
		x.last = day
	}
}

func (x *tally) addNumber(value *big.Rat, unit string) {
	if x.sum == nil {
		x.sum, x.low, x.high, x.units = new(big.Rat), value, value, map[string]bool{}
	}
	x.units[unit] = true
	x.sum.Add(x.sum, value)
	if value.Cmp(x.low) < 0 {
		x.low = value
	}
	if value.Cmp(x.high) > 0 {
		x.high = value
	}
}

// unit is what the numbers are in; mixed when they do not add up: two
// currencies, or percentages among other numbers. An amount without a unit
// goes with one currency.
func (x tally) unit() (unit string, mixed bool) {
	for u := range x.units {
		switch {
		case u == "":
		case unit != "":
			return "", true
		default:
			unit = u
		}
	}
	return unit, unit == "%" && x.units[""]
}

// figure is the number a metric gives, nil when it has none.
func (x tally) figure(op string) *big.Rat {
	switch {
	case x.sum == nil:
		return nil
	case op == "avg":
		return new(big.Rat).Quo(x.sum, new(big.Rat).SetInt64(int64(x.cells)))
	case op == "min":
		return x.low
	case op == "max":
		return x.high
	}
	return x.sum
}

// counted is what a counting metric gives; ofRows counts rows, not cells.
func (x tally) counted(op string, rows int, ofRows bool) (n int, counts bool) {
	switch {
	case op == "count_distinct":
		return len(x.distinct), true
	case op == "count" && ofRows:
		return rows, true
	case op == "count":
		return x.cells, true
	}
	return 0, false
}

func (x tally) day(op string) *time.Time {
	if op == "min" {
		return x.first
	}
	return x.last
}

func (x tally) value(op string, rows int, ofRows bool) string {
	if n, counts := x.counted(op, rows, ofRows); counts {
		return strconv.Itoa(n)
	}
	if v := x.figure(op); v != nil {
		return written(v)
	}
	if at := x.day(op); at != nil {
		if at.Equal(dayOf(*at)) {
			return at.Format("2006-01-02")
		}
		return at.Format("2006-01-02 15:04")
	}
	if op == "sum" {
		return "0"
	}
	return ""
}

// compare orders two groups by a metric; one without a figure is the least.
func (x tally) compare(y tally, op string, xRows, yRows int, ofRows bool) int {
	if n, counts := x.counted(op, xRows, ofRows); counts {
		m, _ := y.counted(op, yRows, ofRows)
		return cmp.Compare(n, m)
	}
	if a, b := x.figure(op), y.figure(op); a != nil && b != nil {
		return a.Cmp(b)
	} else if a != nil || b != nil {
		return whichHas(a != nil)
	}
	a, b := x.day(op), y.day(op)
	switch {
	case a != nil && b != nil:
		return a.Compare(*b)
	case a != nil || b != nil:
		return whichHas(a != nil)
	}
	return 0
}

func whichHas(first bool) int {
	if first {
		return 1
	}
	return -1
}

func (t *table) result(page Page) (*Calculated, error) {
	if !t.ready {
		return nil, badCalc("sheet này không có dòng nào, hoặc không có dòng tiêu đề đã chọn")
	}
	out := &Calculated{Sheets: page.Sheets, Sheet: page.Sheet, Header: t.header, Columns: map[string]string{},
		Rows: t.rows, Matched: t.matched, First: t.first, Last: t.last, Uncalculated: page.Uncalculated, Metrics: []Figure{}}
	for i, name := range t.names[:min(len(t.names), maxListed)] {
		if strings.TrimSpace(name) != "" {
			out.Columns[letter(i)] = clipped(name)
		}
	}
	for i, m := range t.calc.Metrics {
		x, at := t.total[i], t.measured[i]
		if x.sum != nil && x.first != nil {
			return nil, badCalc("cột %s lẫn số và ngày: lọc riêng bằng where", t.label(at))
		}
		unit, mixed := x.unit()
		if mixed {
			return nil, badCalc("cột %s lẫn nhiều đơn vị (tiền khác loại, hoặc phần trăm và số thường): lọc riêng từng loại bằng where", t.label(at))
		}
		out.Metrics = append(out.Metrics, Figure{Metric: m, Value: x.value(m.Op, t.matched, at < 0), Unit: unit,
			Cells: x.cells, Empty: x.empty, Skipped: x.skipped, Samples: x.samples})
	}
	for at, c := range t.columns {
		if c.unread > 0 {
			out.Unread = append(out.Unread, Unread{Column: t.label(at), Cells: c.unread, Samples: c.samples})
		}
	}
	slices.SortFunc(out.Unread, func(a, b Unread) int { return cmp.Compare(a.Column, b.Column) })
	if len(t.keys) > 0 {
		t.show(out)
	}
	return out, nil
}

// ordered are the groups in the order asked for.
func (t *table) ordered() []*group {
	order := t.calc.Order
	if order == "" {
		order = "desc"
		if len(t.calc.Metrics) == 0 || slices.ContainsFunc(t.calc.GroupBy, func(g Group) bool { return g.By != "" }) {
			order = "key"
		}
	}
	groups := make([]*group, 0, len(t.groups))
	for _, g := range t.groups {
		groups = append(groups, g)
	}
	slices.SortFunc(groups, func(a, b *group) int {
		by := 0
		switch {
		case order == "key":
		case len(t.measured) == 0:
			by = cmp.Compare(a.rows, b.rows)
		default:
			by = a.tallies[0].compare(b.tallies[0], t.calc.Metrics[0].Op, a.rows, b.rows, t.measured[0] < 0)
		}
		if order == "desc" {
			by = -by
		}
		return cmp.Or(by, slices.Compare(a.sortKey, b.sortKey))
	})
	return groups
}

// show puts the groups asked for in out, as many as fit.
func (t *table) show(out *Calculated) {
	groups := t.ordered()
	out.GroupsTotal = len(groups)
	limit := t.calc.Limit
	if limit <= 0 {
		limit = defaultGroups
	}
	size := jsonSize(out)
	skip := min(max(t.calc.Skip, 0), len(groups))
	for i, g := range groups[skip:] {
		row := GroupFigures{Key: g.key, Rows: g.rows, Values: []string{}}
		for k, m := range t.calc.Metrics {
			row.Values = append(row.Values, g.tallies[k].value(m.Op, g.rows, t.measured[k] < 0))
		}
		if size += jsonSize(row) + 1; i > 0 && (i >= limit || size > maxCalcJSON) {
			out.NextSkip = skip + i
			return
		}
		out.Groups = append(out.Groups, row)
	}
}

func jsonSize(v any) int {
	raw, _ := json.Marshal(v) // strings and numbers always encode
	return utf8.RuneCount(raw)
}
