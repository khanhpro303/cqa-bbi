package fileread

import (
	"bytes"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// readWorkbook pages one sheet of a workbook.
func readWorkbook(data []byte, p *pager) error {
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return ErrLocked // an encrypted workbook is an OLE file, not a zip
	}
	// Parts are kept in memory, which this child bounds, never on disk.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 1 << 30, UnzipXMLSizeLimit: 1 << 30})
	if err != nil {
		return ErrBroken
	}
	names := f.GetSheetList()
	if len(names) == 0 {
		return ErrBroken
	}
	sheet := names[0]
	if p.q.Sheet == "" {
		// The first one people see.
		if i := slices.IndexFunc(names, func(name string) bool { shown, err := f.GetSheetVisible(name); return err == nil && shown }); i > 0 {
			sheet = names[i]
		}
	} else {
		i := slices.Index(names, p.q.Sheet)
		if i < 0 {
			i = slices.IndexFunc(names, func(name string) bool { return fold(name) == fold(p.q.Sheet) })
		}
		if i < 0 {
			return errSheet
		}
		sheet = names[i]
	}
	if more := len(names) - maxSheets; more > 0 {
		names = append(slices.Clone(names[:maxSheets]), "… còn "+strconv.Itoa(more)+" sheet")
	}
	p.page.Sheets, p.page.Sheet = names, sheet
	// Such a program asks for the results to be worked out on opening.
	calc, err := f.GetCalcProps()
	pending := err == nil && calc.FullCalcOnLoad != nil && *calc.FullCalcOnLoad
	f.Pkg.Range(func(part, content any) bool {
		if xml, ok := content.([]byte); ok && strings.HasPrefix(part.(string), "xl/worksheets/") {
			p.page.Uncalculated = pending && bytes.Contains(xml, []byte("</f>")) || uncalculated(xml)
		}
		return !p.page.Uncalculated
	})
	props, err := f.GetWorkbookProps()
	if err != nil {
		return ErrBroken
	}
	date1904 := props.Date1904 != nil && *props.Date1904
	// The same rows twice: as Excel shows them, and as it stores them.
	shown, err := f.Rows(sheet)
	if err != nil {
		return ErrBroken
	}
	stored, err := f.Rows(sheet)
	if err != nil {
		return ErrBroken
	}
	for n := 1; shown.Next() && stored.Next(); n++ {
		cells, err := shown.Columns()
		if err != nil {
			return ErrBroken
		}
		raw, err := stored.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return ErrBroken
		}
		row := make([]string, max(len(cells), len(raw)))
		for i := range row {
			var a, b string
			if i < len(cells) {
				a = cells[i]
			}
			if i < len(raw) {
				b = raw[i]
			}
			row[i] = cellValue(a, b, date1904)
		}
		if !p.add(n, row, true) {
			return nil
		}
	}
	return nil
}

// uncalculated reports whether a sheet holds a formula without its result. An
// empty text is a result: the cell is of type str and has an empty value.
func uncalculated(xml []byte) bool {
	for end := []byte("</f>"); ; {
		i := bytes.Index(xml, end)
		if i < 0 {
			return false
		}
		cell := xml[max(bytes.LastIndex(xml[:i], []byte("<c ")), 0):i]
		xml = xml[i+len(end):]
		m := noResult.FindSubmatch(xml[:min(len(xml), 32)])
		if m != nil && (len(m[1]) == 0 || !bytes.Contains(cell, []byte(`t="str"`))) {
			return true
		}
	}
}

var noResult = regexp.MustCompile(`^\s*(<v>\s*</v>|<v\s*/>)?\s*</c>`)

// errSheet names no sheet: a run log keeps what a tool refuses with.
var errSheet = &Refusal{"sheet", "không có sheet này: gọi lại không có sheet để xem tên các sheet"}

var (
	shownDate = regexp.MustCompile(`^(\d{1,4})[/.-](\d{1,2})[/.-](\d{1,4})(?:\s+\d{1,2}:\d{2}.*)?$`)
	shortDate = regexp.MustCompile(`^(\d{1,2})[/-](\d{1,4})$`)
	exponent  = regexp.MustCompile(`^-?\d(\.\d+)?E[+-]\d+$`)
)

// cellValue is a cell with nothing left to guess: a date as year-month-day,
// where its format may put the day or the month first, and a number as it is
// stored, where its format would round it or write 1500 as "1,500". What the
// format says in another way (a time, a code with leading zeros, a word)
// stays as shown.
func cellValue(shown, stored string, date1904 bool) string {
	number, err := strconv.ParseFloat(stored, 64)
	if err != nil || shown == stored {
		return shown
	}
	text := strings.TrimSpace(shown)
	parts := shownDate.FindStringSubmatch(text)
	if parts == nil {
		parts = shortDate.FindStringSubmatch(text)
	}
	if parts != nil {
		if at, err := excelize.ExcelDateToTime(number, date1904); err == nil && sameDate(parts[1:], at) {
			if at = at.Round(time.Second); at.Hour() == 0 && at.Minute() == 0 {
				return at.Format("2006-01-02")
			}
			return at.Format("2006-01-02 15:04")
		}
	}
	switch {
	case strings.HasSuffix(text, "%") && shows(strings.TrimSuffix(text, "%"), number*100):
		return plain(number*100) + "%"
	case exponent.MatchString(text), shows(text, number):
		return plain(number)
	}
	return shown
}

// plain is a number in full. A spreadsheet keeps 15 digits: 0.1+0.2 is 0.3.
func plain(number float64) string {
	v, err := strconv.ParseFloat(strconv.FormatFloat(number, 'g', 15, 64), 64)
	if err != nil {
		v = number
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// shows reports whether text writes number: with separators, a currency, or
// fewer decimals; or hides it, as a format that leaves a zero out does.
func shows(text string, number float64) bool {
	var b strings.Builder
	letters := false
	for _, r := range text {
		switch {
		case r >= '0' && r <= '9' || r == '.':
			b.WriteRune(r)
		case unicode.IsLetter(r):
			letters = true
		}
	}
	digits := b.String()
	if digits == "" {
		return !letters
	}
	if len(digits) > 1 && digits[0] == '0' && digits[1] != '.' {
		return false // a code: 0901234567
	}
	v, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return false
	}
	_, decimals, _ := strings.Cut(digits, ".")
	return math.Abs(v-math.Abs(number)) <= 0.51*math.Pow10(-len(decimals))
}

// sameDate reports whether the numbers a cell shows are at's day, month and
// year, in any order. Small numbers are no dates: their year would be 1900.
func sameDate(parts []string, at time.Time) bool {
	left := []int{at.Day(), int(at.Month()), at.Year()}
	for _, part := range parts {
		v, _ := strconv.Atoi(part)
		i := slices.IndexFunc(left, func(have int) bool { return v == have || have > 1900 && len(part) == 2 && v == have%100 })
		if i < 0 {
			return false
		}
		left[i] = -1
	}
	return at.Year() > 1930
}
