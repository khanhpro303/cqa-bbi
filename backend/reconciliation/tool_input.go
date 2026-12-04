package reconciliation

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const SummaryToolName = "lookup_reconciliation_summary"

var ErrToolInput = errors.New("invalid reconciliation tool input")

// ToolInput describes the model's interpretation of the question. It does not
// select a recipient, identify a Drive document, or confer authorization.
type ToolInput struct {
	Year  int
	Month int
	Code  string
}

func ParseToolInput(raw map[string]json.RawMessage) (ToolInput, error) {
	var period, code string
	for key, value := range raw {
		switch key {
		case "period":
			if json.Unmarshal(value, &period) != nil {
				return ToolInput{}, ErrToolInput
			}
		case "customer_code":
			if json.Unmarshal(value, &code) != nil || len(code) > 32 {
				return ToolInput{}, ErrToolInput
			}
		default:
			return ToolInput{}, ErrToolInput
		}
	}
	date, err := time.Parse("2006-01", period)
	if err != nil || date.Year() < 1 {
		return ToolInput{}, ErrToolInput
	}
	code = strings.ToUpper(strings.TrimSpace(code))
	if code != "" && !customerCodePattern.MatchString(code) {
		return ToolInput{}, ErrToolInput
	}
	return ToolInput{Year: date.Year(), Month: int(date.Month()), Code: code}, nil
}
