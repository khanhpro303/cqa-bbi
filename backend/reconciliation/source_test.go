package reconciliation

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFetchSelectsNewestSpreadsheetAfterCellBindings(t *testing.T) {
	t.Parallel()

	var exportedID string
	source := testSource(func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "'root' in parents"):
			return jsonResponse(`{"files":[
				{"id":"other-customer","name":"Đối soát AB12","mimeType":"application/vnd.google-apps.folder","trashed":false},
				{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}
			]}`)
		case r.URL.Path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "'folder' in parents"):
			return jsonResponse(`{"files":[
				{"id":"old","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false},
				{"id":"new","name":"DoiSoat_Thang7_QA72_XuatNgay_20270102_0900","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"2","trashed":false}
			]}`)
		case strings.HasPrefix(r.URL.Path, "/v4/spreadsheets/") && strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case strings.HasPrefix(r.URL.Path, "/v4/spreadsheets/") && strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		case strings.HasPrefix(r.URL.Path, "/drive/v3/files/") && strings.HasSuffix(r.URL.Path, "/export"):
			exportedID = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/drive/v3/files/"), "/export")
			return bodyResponse("application/pdf", "%PDF-1.7 verified")
		case r.URL.Path == "/drive/v3/files/new":
			return jsonResponse(`{"id":"new","name":"DoiSoat_Thang7_QA72_XuatNgay_20270102_0900","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"2","trashed":false}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	document, err := source.Fetch(context.Background(), "qa72", 2026, 7)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if exportedID != "new" {
		t.Fatalf("exported file = %q, want new", exportedID)
	}
	if document.Filename != "DoiSoat_Thang7_QA72_XuatNgay_20270102_0900.pdf" ||
		document.Period != "2026-07" || document.CustomerCode != "QA72" {
		t.Fatalf("unexpected document metadata: %+v", document)
	}
	if string(document.PDF) != "%PDF-1.7 verified" {
		t.Fatalf("unexpected PDF: %q", document.PDF)
	}
	if document.ExportedAt.Year() != 2027 || document.ExportedAt.Month() != 1 || document.ExportedAt.Day() != 2 {
		t.Fatalf("unexpected export timestamp: %v", document.ExportedAt)
	}
}

func TestFetchFailsClosedOnCustomerCellMismatch(t *testing.T) {
	t.Parallel()

	exportCalled := false
	source := testSource(func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files":
			return jsonResponse(`{"files":[{"id":"sheet","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["ABCD"]]}`)
		case strings.HasSuffix(r.URL.Path, "/export"):
			exportCalled = true
			return bodyResponse("application/pdf", "%PDF-1.7")
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
	if err == nil || !strings.Contains(err.Error(), "unrelated to its folder") {
		t.Fatalf("Fetch() error = %v, want unrelated customer rejection", err)
	}
	if exportCalled {
		t.Fatal("PDF export must not run after a customer binding mismatch")
	}
}

func TestFetchFailsClosedOnDuplicateExportTimestamp(t *testing.T) {
	t.Parallel()

	source := testSource(func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files":
			return jsonResponse(`{"files":[
				{"id":"first","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false},
				{"id":"second","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false}
			]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
	if err == nil || !strings.Contains(err.Error(), "timestamp is ambiguous") {
		t.Fatalf("Fetch() error = %v, want ambiguous timestamp", err)
	}
}

func TestListFilesRejectsRepeatedPageToken(t *testing.T) {
	t.Parallel()

	source := testSource(func(*http.Request) *http.Response {
		return jsonResponse(`{"nextPageToken":"same","files":[]}`)
	})
	_, err := source.listFiles(context.Background(), "root", "mimeType = 'application/vnd.google-apps.folder'")
	if err == nil || !strings.Contains(err.Error(), "pagination is invalid") {
		t.Fatalf("listFiles() error = %v, want repeated token rejection", err)
	}
}

func TestFetchRejectsInvalidPDFAndOversizePDF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pdf     string
		maxSize int64
		want    string
	}{
		{name: "invalid magic", pdf: "plain text", maxSize: 100, want: "not a PDF"},
		{name: "over limit", pdf: "%PDF-123456", maxSize: 6, want: "size limit"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			source := oneFileSource(test.pdf)
			source.MaxPDFBytes = test.maxSize
			_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Fetch() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestFetchRequiresFixedMetadataCells(t *testing.T) {
	t.Parallel()

	source := Source{HTTPClient: http.DefaultClient, RootFolderID: "root", PeriodCell: "Metadata!B2"}
	_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
	if err == nil || !strings.Contains(err.Error(), "not fully configured") {
		t.Fatalf("Fetch() error = %v, want incomplete configuration", err)
	}
}

func TestFetchRejectsFileChangedDuringExport(t *testing.T) {
	t.Parallel()

	source := oneFileSourceVersions("%PDF-1.7", "1", "2")
	_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
	if err == nil || !strings.Contains(err.Error(), "changed while it was being verified") {
		t.Fatalf("Fetch() error = %v, want Drive version mismatch", err)
	}
}

func TestFetchFindsCustomerFolderInsideOneContainerLevel(t *testing.T) {
	t.Parallel()

	source := testSource(func(r *http.Request) *http.Response {
		query := r.URL.Query().Get("q")
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"container","name":"Đối soát tháng 7","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'container' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'folder' in parents"):
			return jsonResponse(`{"files":[{"id":"sheet","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case strings.HasSuffix(r.URL.Path, "/export"):
			return bodyResponse("application/pdf", "%PDF-1.7")
		case r.URL.Path == "/drive/v3/files/sheet":
			return jsonResponse(`{"id":"sheet","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	if _, err := source.Fetch(context.Background(), "QA72", 2026, 7); err != nil {
		t.Fatalf("Fetch() nested layout error = %v", err)
	}
}

func TestFetchRejectsDuplicateCustomerFolderAcrossLayouts(t *testing.T) {
	t.Parallel()

	source := testSource(func(r *http.Request) *http.Response {
		query := r.URL.Query().Get("q")
		switch {
		case strings.Contains(query, "'root' in parents"):
			return jsonResponse(`{"files":[
				{"id":"direct","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false},
				{"id":"container","name":"Đối soát tháng 7","mimeType":"application/vnd.google-apps.folder","trashed":false}
			]}`)
		case strings.Contains(query, "'container' in parents"):
			return jsonResponse(`{"files":[{"id":"nested","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	_, err := source.Fetch(context.Background(), "QA72", 2026, 7)
	if err == nil || !strings.Contains(err.Error(), "missing or ambiguous") {
		t.Fatalf("Fetch() error = %v, want duplicate folder rejection", err)
	}
}

func TestListFilesRejectsIncompleteSearch(t *testing.T) {
	t.Parallel()

	source := testSource(func(*http.Request) *http.Response {
		return jsonResponse(`{"incompleteSearch":true,"files":[]}`)
	})
	_, err := source.listFiles(context.Background(), "root", "mimeType = 'application/vnd.google-apps.folder'")
	if err == nil || !strings.Contains(err.Error(), "incomplete reconciliation search") {
		t.Fatalf("listFiles() error = %v, want incompleteSearch rejection", err)
	}
}

func TestFetchSkipsAnotherValidFullCodeWithSameFolderPrefix(t *testing.T) {
	t.Parallel()

	source := testSource(func(r *http.Request) *http.Response {
		query := r.URL.Query().Get("q")
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(query, "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files":
			return jsonResponse(`{"files":[
				{"id":"other","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"1","trashed":false},
				{"id":"selected","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1520","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"2","trashed":false}
			]}`)
		case strings.Contains(r.URL.Path, "/other/") && strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72B"]]}`)
		case strings.Contains(r.URL.Path, "/selected/") && strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72A"]]}`)
		case strings.Contains(r.URL.Path, "/selected/") && strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case r.URL.Path == "/drive/v3/files/selected/export":
			return bodyResponse("application/pdf", "%PDF-1.7")
		case r.URL.Path == "/drive/v3/files/selected":
			return jsonResponse(`{"id":"selected","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1520","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"2","trashed":false}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})

	document, err := source.Fetch(context.Background(), "QA72A", 2026, 7)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if document.CustomerCode != "QA72A" || !strings.Contains(document.Filename, "_1520.pdf") {
		t.Fatalf("unexpected selected document: %+v", document)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testSource(handler func(*http.Request) *http.Response) Source {
	return Source{
		HTTPClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			response := handler(request)
			response.Request = request
			return response, nil
		})},
		RootFolderID:  "root",
		PeriodCell:    "Metadata!B2",
		CustomerCell:  "Metadata!B3",
		DriveBaseURL:  "https://drive.test",
		SheetsBaseURL: "https://sheets.test",
	}
}

func oneFileSource(pdf string) Source {
	return oneFileSourceVersions(pdf, "1", "1")
}

func oneFileSourceVersions(pdf, listedVersion, currentVersion string) Source {
	return testSource(func(r *http.Request) *http.Response {
		switch {
		case r.URL.Path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "'root' in parents"):
			return jsonResponse(`{"files":[{"id":"folder","name":"Đối soát QA72","mimeType":"application/vnd.google-apps.folder","trashed":false}]}`)
		case r.URL.Path == "/drive/v3/files":
			return jsonResponse(`{"files":[{"id":"sheet","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"` + listedVersion + `","trashed":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B2"):
			return jsonResponse(`{"values":[["2026-07"]]}`)
		case strings.HasSuffix(r.URL.Path, "/values/Metadata!B3"):
			return jsonResponse(`{"values":[["QA72"]]}`)
		case strings.HasSuffix(r.URL.Path, "/export"):
			return bodyResponse("application/pdf", pdf)
		case r.URL.Path == "/drive/v3/files/sheet":
			return jsonResponse(`{"id":"sheet","name":"DoiSoat_Thang7_QA72_XuatNgay_20260914_1519","mimeType":"application/vnd.google-apps.spreadsheet","parents":["folder"],"version":"` + currentVersion + `","trashed":false}`)
		default:
			return statusResponse(http.StatusNotFound)
		}
	})
}

func jsonResponse(body string) *http.Response {
	return bodyResponse("application/json", body)
}

func bodyResponse(contentType, body string) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{contentType}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func statusResponse(status int) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("")),
	}
}
