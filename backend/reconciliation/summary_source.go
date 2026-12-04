package reconciliation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxSummaryFields = 16
	maxSummaryLabel  = 80
	maxSummaryUnit   = 24
)

var summaryCellPattern = regexp.MustCompile(`^(?:'(?:[^'\r\n]|'')+'|[A-Za-z0-9_][A-Za-z0-9_. -]{0,79})!\$?[A-Z]{1,3}\$?[1-9][0-9]{0,6}$`)

// SummaryField defines one deployment-controlled numeric cell that may be
// included in a reconciliation summary. It must never be populated directly
// from model or end-user input.
type SummaryField struct {
	Label string `json:"label"`
	Range string `json:"range"`
	Unit  string `json:"unit"`
}

// SummaryValue contains a typed numeric value read from one allowlisted cell.
// json.Number keeps the decimal representation returned by Sheets intact.
type SummaryValue struct {
	Label string      `json:"label"`
	Value json.Number `json:"value"`
	Unit  string      `json:"unit,omitempty"`
}

// Summary contains only safe, deployment-labelled values for the requested
// period. It intentionally excludes Google file and folder identifiers.
type Summary struct {
	Period string         `json:"period"`
	Fields []SummaryValue `json:"fields"`
}

type spreadsheetSelection struct {
	file         driveFile
	folderID     string
	period       string
	customerCode string
	exportedAt   time.Time
}

// Summary reads a bounded set of deployment-allowlisted, single-cell numeric
// values from the same securely selected spreadsheet used by Fetch.
func (s Source) Summary(ctx context.Context, authorizedCode string, year, month int, fields []SummaryField) (Summary, error) {
	validatedFields, err := validateSummaryFields(fields)
	if err != nil {
		return Summary{}, err
	}
	config, selection, err := s.selectSpreadsheet(ctx, authorizedCode, year, month)
	if err != nil {
		return Summary{}, err
	}

	values := make([]SummaryValue, 0, len(validatedFields))
	for _, field := range validatedFields {
		value, present, err := config.readSingleNumber(ctx, selection.file.ID, field.Range)
		if err != nil {
			return Summary{}, err
		}
		if !present {
			continue
		}
		values = append(values, SummaryValue{Label: field.Label, Value: value, Unit: field.Unit})
	}
	if err := config.revalidateSpreadsheet(ctx, selection); err != nil {
		return Summary{}, err
	}
	return Summary{Period: selection.period, Fields: values}, nil
}

func validateSummaryFields(fields []SummaryField) ([]SummaryField, error) {
	if len(fields) == 0 || len(fields) > maxSummaryFields {
		return nil, errors.New("reconciliation summary fields are missing or exceed the safety limit")
	}
	validated := make([]SummaryField, 0, len(fields))
	seenLabels := make(map[string]bool, len(fields))
	seenRanges := make(map[string]bool, len(fields))
	for _, field := range fields {
		field.Label = strings.TrimSpace(field.Label)
		field.Range = strings.TrimSpace(field.Range)
		field.Unit = strings.TrimSpace(field.Unit)
		if !safeSummaryText(field.Label, maxSummaryLabel, false) {
			return nil, errors.New("reconciliation summary label is invalid")
		}
		if !safeSummaryText(field.Unit, maxSummaryUnit, true) {
			return nil, errors.New("reconciliation summary unit is invalid")
		}
		if len(field.Range) > 128 || !summaryCellPattern.MatchString(field.Range) {
			return nil, errors.New("reconciliation summary range must be one explicit Sheet!A1 cell")
		}
		labelKey := strings.ToLower(field.Label)
		if seenLabels[labelKey] || seenRanges[field.Range] {
			return nil, errors.New("reconciliation summary fields must be distinct")
		}
		seenLabels[labelKey] = true
		seenRanges[field.Range] = true
		validated = append(validated, field)
	}
	return validated, nil
}

func safeSummaryText(value string, limit int, allowEmpty bool) bool {
	if value == "" {
		return allowEmpty
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || r == '<' || r == '>' || r == '{' || r == '}' || r == '[' || r == ']' {
			return false
		}
	}
	return true
}

func (s Source) readSingleNumber(ctx context.Context, spreadsheetID, cell string) (json.Number, bool, error) {
	endpoint := s.SheetsBaseURL + "/v4/spreadsheets/" + url.PathEscape(spreadsheetID) + "/values/" + url.PathEscape(cell)
	params := url.Values{}
	params.Set("majorDimension", "ROWS")
	params.Set("valueRenderOption", "UNFORMATTED_VALUE")
	endpoint += "?" + params.Encode()

	var response sheetValueResponse
	if err := s.getJSON(ctx, endpoint, maxSheetResponseBytes, &response); err != nil {
		return "", false, errors.New("could not read reconciliation summary")
	}
	if len(response.Values) == 0 || (len(response.Values) == 1 && len(response.Values[0]) == 0) {
		return "", false, nil
	}
	if len(response.Values) != 1 || len(response.Values[0]) != 1 {
		return "", false, errors.New("reconciliation summary cell is not singular")
	}
	raw := bytes.TrimSpace(response.Values[0][0])
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", false, errors.New("reconciliation summary cell is malformed")
	}
	number, ok := value.(json.Number)
	if !ok || !validJSONNumber(number.String()) {
		return "", false, errors.New("reconciliation summary cell is not numeric")
	}
	return number, true, nil
}

func validJSONNumber(value string) bool {
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	var number json.Number
	if err := decoder.Decode(&number); err != nil {
		return false
	}
	var extra any
	return decoder.Decode(&extra) == io.EOF
}

func (s Source) selectSpreadsheet(ctx context.Context, authorizedCode string, year, month int) (Source, spreadsheetSelection, error) {
	config, err := s.validated()
	if err != nil {
		return Source{}, spreadsheetSelection{}, err
	}
	periodReader, err := compilePeriodRegexp(config.PeriodRegexp)
	if err != nil {
		return Source{}, spreadsheetSelection{}, err
	}

	customerCode := strings.ToUpper(strings.TrimSpace(authorizedCode))
	if !customerCodePattern.MatchString(customerCode) {
		return Source{}, spreadsheetSelection{}, errors.New("invalid trusted customer code")
	}
	if year < 1 || year > 9999 || month < 1 || month > 12 {
		return Source{}, spreadsheetSelection{}, errors.New("invalid reconciliation period")
	}

	folderCode := customerCode[:4]
	folder, err := config.findCustomerFolder(ctx, "Đối soát "+folderCode)
	if err != nil {
		return Source{}, spreadsheetSelection{}, err
	}
	prefix := fmt.Sprintf("DoiSoat_Thang%d_%s_XuatNgay_", month, folderCode)
	files, err := config.listFiles(ctx, folder.ID,
		fmt.Sprintf("name contains '%s' and mimeType = '%s'", escapeDriveLiteral(prefix), googleSheetMIME))
	if err != nil {
		return Source{}, spreadsheetSelection{}, err
	}

	wantedPeriod := fmt.Sprintf("%04d-%02d", year, month)
	matching := make([]candidate, 0, len(files))
	for _, file := range files {
		if file.Trashed || file.MIMEType != googleSheetMIME {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation folder contains an invalid matching file")
		}
		if file.Version == "" || len(file.Parents) != 1 || file.Parents[0] != folder.ID {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation file has invalid Drive metadata")
		}
		exportedAt, ok := parseFilename(file.Name, folderCode, month)
		if !ok {
			continue
		}
		boundCustomer, err := config.readSingleString(ctx, file.ID, config.CustomerCell)
		boundCustomer = strings.ToUpper(strings.TrimSpace(boundCustomer))
		if err != nil || !customerCodePattern.MatchString(boundCustomer) {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation file has invalid customer metadata")
		}
		if boundCustomer[:4] != folderCode {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation file customer metadata is unrelated to its folder")
		}
		if boundCustomer != customerCode {
			continue
		}
		periodText, err := config.readSingleString(ctx, file.ID, config.PeriodCell)
		period, ok := readReportPeriod(periodText, periodReader)
		if err != nil || !ok {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation file has invalid period metadata")
		}
		if period == wantedPeriod {
			matching = append(matching, candidate{file: file, exportedAt: exportedAt})
		}
	}
	if len(matching) == 0 {
		return Source{}, spreadsheetSelection{}, errors.New("no reconciliation file matches the requested period")
	}

	selected := matching[0]
	seenTimestamps := make(map[int64]bool, len(matching))
	for _, item := range matching {
		stamp := item.exportedAt.Unix()
		if seenTimestamps[stamp] {
			return Source{}, spreadsheetSelection{}, errors.New("reconciliation export timestamp is ambiguous")
		}
		seenTimestamps[stamp] = true
		if item.exportedAt.After(selected.exportedAt) {
			selected = item
		}
	}
	return config, spreadsheetSelection{
		file: selected.file, folderID: folder.ID, period: wantedPeriod,
		customerCode: customerCode, exportedAt: selected.exportedAt,
	}, nil
}

func (s Source) revalidateSpreadsheet(ctx context.Context, selection spreadsheetSelection) error {
	current, err := s.getFile(ctx, selection.file.ID)
	if err != nil {
		return err
	}
	if current.ID != selection.file.ID || current.Name != selection.file.Name ||
		current.MIMEType != googleSheetMIME || current.Trashed ||
		current.Version != selection.file.Version || len(current.Parents) != 1 || current.Parents[0] != selection.folderID {
		return errors.New("reconciliation file changed while it was being verified")
	}
	return nil
}
