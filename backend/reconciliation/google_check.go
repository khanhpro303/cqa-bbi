package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

func summaryFieldsFromEnv() ([]SummaryField, error) {
	raw := os.Getenv("ZALO_RECONCILIATION_SUMMARY_FIELDS")
	var fields []SummaryField
	if len(raw) > 8<<10 || json.Unmarshal([]byte(raw), &fields) != nil {
		return nil, errors.New("invalid reconciliation summary field configuration")
	}
	return validateSummaryFields(fields)
}

// GoogleCheck reports only the period and counts. Results omit customer
// identity, financial values, Google identifiers, and attachment data.
type GoogleCheck struct {
	Period     string
	FieldCount int
	PDFBytes   int
}

// CheckGoogleSource verifies the configured Google service account and source
// for an operator-selected fixture. It has no access to messaging channels.
func CheckGoogleSource(ctx context.Context, customerCode string, year, month int, checkPDF bool) (GoogleCheck, error) {
	fields, err := summaryFieldsFromEnv()
	if err != nil {
		return GoogleCheck{}, err
	}
	source, err := authenticatedSource()
	if err != nil {
		return GoogleCheck{}, err
	}
	summary, err := source.Summary(ctx, customerCode, year, month, fields)
	if err != nil {
		return GoogleCheck{}, fmt.Errorf("Drive/Sheets summary: %w", err)
	}
	if len(summary.Fields) != len(fields) {
		return GoogleCheck{}, errors.New("one or more configured summary cells are empty")
	}
	check := GoogleCheck{Period: summary.Period, FieldCount: len(summary.Fields)}
	if checkPDF {
		document, err := source.Fetch(ctx, customerCode, year, month)
		if err != nil {
			return GoogleCheck{}, fmt.Errorf("Drive PDF export: %w", err)
		}
		check.PDFBytes = len(document.PDF)
	}
	return check, nil
}
