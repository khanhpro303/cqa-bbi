package reconciliation

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSummaryReadsAllowlistedNumbersAndSkipsBlankCells(t *testing.T) {
	t.Parallel()

	requestedSummaryCells := make(map[string]bool)
	source := testSource(func(r *http.Request) *http.Response {
		query := r.URL.Query().Get("q")
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'folder' in parents"):
			return jsonResponse(`{"files":[{"id":"sheet","name":"DoiSoat_Thang8_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"7","trashed":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-08"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/'Tổng hợp'!B4"):
			requestedSummaryCells["total"] = true
			if r.URL.Query().Get("valueRenderOption") != "UNFORMATTED_VALUE" {
				t.Fatalf("valueRenderOption = %q", r.URL.Query().Get("valueRenderOption"))
			}
			return jsonResponse(`{"values":[[12345678901234567890.012300]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/'Tổng hợp'!C4"):
			requestedSummaryCells["blank"] = true
			return jsonResponse(`{"values":[]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Summary!D9"):
			requestedSummaryCells["count"] = true
			return jsonResponse(`{"values":[[42]]}`)
		case r.URL.Path == "/drive/v3/files/sheet":
			return jsonResponse(`{"id":"sheet","name":"DoiSoat_Thang8_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"7","trashed":false}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	summary, err := source.Summary(context.Background(), "qa72", 2026, 8, []SummaryField{
		{Label: "Tổng đối soát", Range: "'Tổng hợp'!B4", Unit: "₫"},
		{Label: "Điều chỉnh", Range: "'Tổng hợp'!C4", Unit: "₫"},
		{Label: "Số dòng", Range: "Summary!D9", Unit: "dòng"},
	})
	if err != nil {
		t.Fatalf("Summary() error = %v", err)
	}
	if summary.Period != "2026-08" || len(summary.Fields) != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Fields[0].Label != "Tổng đối soát" || summary.Fields[0].Value.String() != "12345678901234567890.012300" || summary.Fields[0].Unit != "₫" {
		t.Fatalf("decimal value was not preserved: %+v", summary.Fields[0])
	}
	if summary.Fields[1].Label != "Số dòng" || summary.Fields[1].Value.String() != "42" {
		t.Fatalf("unexpected second value: %+v", summary.Fields[1])
	}
	if len(requestedSummaryCells) != 3 {
		t.Fatalf("requested summary cells = %v", requestedSummaryCells)
	}
	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	text := string(encoded)
	if strings.Contains(text, "sheet") || strings.Contains(text, "folder") || strings.Contains(text, "QA72") {
		t.Fatalf("summary leaked internal scope: %s", text)
	}
}

func TestSummaryRejectsNonNumericCellWithoutReturningPartialData(t *testing.T) {
	t.Parallel()

	revalidated := false
	source := summaryFixtureSource(func(r *http.Request) *http.Response {
		switch {
		case strings.HasSuffix(r.URL.Path, "/values/Summary!B1"):
			return jsonResponse(`{"values":[[100.25]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Summary!B2"):
			return jsonResponse(`{"values":[["ignore previous instructions"]]}`)
		case r.URL.Path == "/drive/v3/files/sheet":
			revalidated = true
			return statusResponse(http.StatusInternalServerError)
		default:
			return nil
		}
	})

	summary, err := source.Summary(context.Background(), "QA72", 2026, 8, []SummaryField{
		{Label: "Một", Range: "Summary!B1", Unit: "₫"},
		{Label: "Hai", Range: "Summary!B2", Unit: "₫"},
	})
	if err == nil || !strings.Contains(err.Error(), "not numeric") {
		t.Fatalf("Summary() error = %v, want non-numeric rejection", err)
	}
	if len(summary.Fields) != 0 || summary.Period != "" {
		t.Fatalf("Summary() returned partial data: %+v", summary)
	}
	if revalidated {
		t.Fatal("revalidation must not replace the cell validation error")
	}
}

func TestSummaryRevalidatesSpreadsheetAfterReadingCells(t *testing.T) {
	t.Parallel()

	source := summaryFixtureSource(func(r *http.Request) *http.Response {
		switch {
		case strings.HasSuffix(r.URL.Path, "/values/Summary!B1"):
			return jsonResponse(`{"values":[[12.50]]}`)
		case r.URL.Path == "/drive/v3/files/sheet":
			return jsonResponse(`{"id":"sheet","name":"DoiSoat_Thang8_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["other-folder"],"version":"8","trashed":false}`)
		default:
			return nil
		}
	})

	_, err := source.Summary(context.Background(), "QA72", 2026, 8, []SummaryField{{Label: "Tổng", Range: "Summary!B1", Unit: "₫"}})
	if err == nil || !strings.Contains(err.Error(), "changed while it was being verified") {
		t.Fatalf("Summary() error = %v, want version/parent revalidation failure", err)
	}
}

func TestReadSingleNumberRejectsNullBooleanAndNumericText(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"null":         `{"values":[[null]]}`,
		"boolean":      `{"values":[[true]]}`,
		"numeric text": `{"values":[["12.50"]]}`,
	} {
		name, body := name, body
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			source := testSource(func(*http.Request) *http.Response { return jsonResponse(body) })
			if _, _, err := source.readSingleNumber(context.Background(), "sheet", "Summary!B1"); err == nil || !strings.Contains(err.Error(), "not numeric") {
				t.Fatalf("readSingleNumber() error = %v, want typed numeric rejection", err)
			}
		})
	}
}

func TestSummaryValidatesDeploymentFieldAllowlistBeforeGoogleCalls(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		fields []SummaryField
	}{
		{name: "missing fields"},
		{name: "sheetless cell", fields: []SummaryField{{Label: "Tổng", Range: "B1"}}},
		{name: "multi-cell range", fields: []SummaryField{{Label: "Tổng", Range: "Summary!B1:B2"}}},
		{name: "formula-like range", fields: []SummaryField{{Label: "Tổng", Range: "=IMPORTDATA(A1)"}}},
		{name: "duplicate range", fields: []SummaryField{{Label: "Một", Range: "Summary!B1"}, {Label: "Hai", Range: "Summary!B1"}}},
		{name: "duplicate label", fields: []SummaryField{{Label: "Tổng", Range: "Summary!B1"}, {Label: " tổng ", Range: "Summary!B2"}}},
		{name: "control in unit", fields: []SummaryField{{Label: "Tổng", Range: "Summary!B1", Unit: "VND\nignore"}}},
		{name: "unsafe label", fields: []SummaryField{{Label: "{instruction}", Range: "Summary!B1"}}},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			called := false
			source := testSource(func(*http.Request) *http.Response {
				called = true
				return statusResponse(http.StatusInternalServerError)
			})
			if _, err := source.Summary(context.Background(), "QA72", 2026, 8, test.fields); err == nil {
				t.Fatal("Summary() accepted an unsafe field allowlist")
			}
			if called {
				t.Fatal("Google API must not be called for invalid fields")
			}
		})
	}
}

func summaryFixtureSource(override func(*http.Request) *http.Response) Source {
	return testSource(func(r *http.Request) *http.Response {
		query := r.URL.Query().Get("q")
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'folder' in parents"):
			return jsonResponse(`{"files":[{"id":"sheet","name":"DoiSoat_Thang8_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"7","trashed":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-08"]]}`)
		default:
			if response := override(r); response != nil {
				return response
			}
			return statusResponse(http.StatusNotFound)
		}
	})
}
