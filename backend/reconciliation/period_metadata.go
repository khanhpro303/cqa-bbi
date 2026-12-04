package reconciliation

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func compilePeriodRegexp(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return nil, nil
	}
	if len(pattern) <= 512 {
		// Require the operator-specified pattern to describe the entire cell.
		r, err := regexp.Compile(`^(?:` + pattern + `)$`)
		if err == nil && r.NumSubexp() == 2 && r.SubexpIndex("year") > 0 && r.SubexpIndex("month") > 0 {
			return r, nil
		}
	}
	return nil, errors.New("invalid reconciliation period regexp")
}

func readReportPeriod(text string, pattern *regexp.Regexp) (string, bool) {
	if pattern == nil {
		return text, periodPattern.MatchString(text)
	}
	matches := pattern.FindStringSubmatch(text)
	if matches == nil {
		return "", false
	}
	yearText := matches[pattern.SubexpIndex("year")]
	monthText := matches[pattern.SubexpIndex("month")]
	year, yearErr := strconv.Atoi(yearText)
	month, monthErr := strconv.Atoi(monthText)
	if yearErr != nil || monthErr != nil || len(yearText) != 4 || year < 1 || len(monthText) > 2 || month < 1 || month > 12 {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d", year, month), true
}
