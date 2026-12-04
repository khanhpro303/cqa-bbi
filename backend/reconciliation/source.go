package reconciliation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDriveBaseURL   = "https://www.googleapis.com"
	defaultSheetsBaseURL  = "https://sheets.googleapis.com"
	defaultMaxPDFBytes    = 5 << 20
	maxListPages          = 20
	maxListResponseBytes  = 1 << 20
	maxSheetResponseBytes = 16 << 10
	googleFolderMIME      = "application/vnd.google-apps.folder"
	googleSheetMIME       = "application/vnd.google-apps.spreadsheet"
)

var (
	customerCodePattern   = regexp.MustCompile(`^[A-Z0-9]{4,32}$`)
	customerFolderPattern = regexp.MustCompile(`^Đối soát [A-Z0-9]{4}$`)
	periodPattern         = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
	fileNamePattern       = regexp.MustCompile(`^DoiSoat_Thang([1-9]|1[0-2])_([A-Z0-9]{4})_XuatNgay_([0-9]{8})_([0-9]{4})$`)
)

// Source reads reconciliation spreadsheets through an already authenticated
// Google API HTTP client. PeriodCell and CustomerCell must each identify one
// fixed metadata cell in every reconciliation spreadsheet.
type Source struct {
	HTTPClient    *http.Client
	RootFolderID  string
	PeriodCell    string
	PeriodRegexp  string // Optional whole-cell pattern with year and month captures.
	CustomerCell  string
	DriveBaseURL  string
	SheetsBaseURL string
	MaxPDFBytes   int64
}

// Document contains only the verified attachment data needed by a channel
// sender. Google file IDs and arbitrary spreadsheet values are intentionally
// excluded.
type Document struct {
	Filename     string
	Period       string
	CustomerCode string
	ExportedAt   time.Time
	PDF          []byte
}

type driveFile struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	MIMEType string   `json:"mimeType"`
	Parents  []string `json:"parents"`
	Version  string   `json:"version"`
	Trashed  bool     `json:"trashed"`
}

type driveListResponse struct {
	NextPageToken    string      `json:"nextPageToken"`
	IncompleteSearch bool        `json:"incompleteSearch"`
	Files            []driveFile `json:"files"`
}

type sheetValueResponse struct {
	Values [][]json.RawMessage `json:"values"`
}

type candidate struct {
	file       driveFile
	exportedAt time.Time
}

// Fetch returns the newest spreadsheet whose fixed metadata cells bind it to
// the trusted customer and requested reconciliation period, exported as PDF.
func (s Source) Fetch(ctx context.Context, trustedCustomerCode string, year, month int) (Document, error) {
	config, selection, err := s.selectSpreadsheet(ctx, trustedCustomerCode, year, month)
	if err != nil {
		return Document{}, err
	}

	pdf, err := config.exportPDF(ctx, selection.file.ID)
	if err != nil {
		return Document{}, err
	}
	if err := config.revalidateSpreadsheet(ctx, selection); err != nil {
		return Document{}, err
	}
	return Document{
		Filename:     selection.file.Name + ".pdf",
		Period:       selection.period,
		CustomerCode: selection.customerCode,
		ExportedAt:   selection.exportedAt,
		PDF:          pdf,
	}, nil
}

func (s Source) findCustomerFolder(ctx context.Context, folderName string) (driveFile, error) {
	rootFolders, err := s.listFiles(ctx, s.RootFolderID,
		fmt.Sprintf("name contains '%s' and mimeType = '%s'", escapeDriveLiteral("Đối soát"), googleFolderMIME))
	if err != nil {
		return driveFile{}, err
	}

	matches := make([]driveFile, 0, 1)
	for _, folder := range rootFolders {
		if folder.Trashed || folder.MIMEType != googleFolderMIME {
			return driveFile{}, errors.New("reconciliation root contains invalid folder metadata")
		}
		if folder.Name == folderName {
			matches = append(matches, folder)
			continue
		}
		if customerFolderPattern.MatchString(folder.Name) ||
			(folder.Name != "Đối soát" && !strings.HasPrefix(folder.Name, "Đối soát ")) {
			continue
		}

		nested, err := s.listFiles(ctx, folder.ID,
			fmt.Sprintf("name = '%s' and mimeType = '%s'", escapeDriveLiteral(folderName), googleFolderMIME))
		if err != nil {
			return driveFile{}, err
		}
		for _, item := range nested {
			if item.Name != folderName || item.Trashed || item.MIMEType != googleFolderMIME {
				return driveFile{}, errors.New("reconciliation container contains invalid folder metadata")
			}
			matches = append(matches, item)
		}
	}
	if len(matches) != 1 {
		return driveFile{}, errors.New("reconciliation customer folder is missing or ambiguous")
	}
	return matches[0], nil
}

func (s Source) validated() (Source, error) {
	if s.HTTPClient == nil {
		return Source{}, errors.New("reconciliation HTTP client is required")
	}
	s.RootFolderID = strings.TrimSpace(s.RootFolderID)
	s.PeriodCell = strings.TrimSpace(s.PeriodCell)
	s.CustomerCell = strings.TrimSpace(s.CustomerCell)
	if s.RootFolderID == "" || s.PeriodCell == "" || s.CustomerCell == "" {
		return Source{}, errors.New("reconciliation source is not fully configured")
	}
	if len(s.PeriodCell) > 128 || len(s.CustomerCell) > 128 {
		return Source{}, errors.New("reconciliation metadata range is too long")
	}
	if s.PeriodCell == s.CustomerCell {
		return Source{}, errors.New("reconciliation metadata cells must be distinct")
	}
	if s.DriveBaseURL == "" {
		s.DriveBaseURL = defaultDriveBaseURL
	}
	if s.SheetsBaseURL == "" {
		s.SheetsBaseURL = defaultSheetsBaseURL
	}
	s.DriveBaseURL = strings.TrimRight(s.DriveBaseURL, "/")
	s.SheetsBaseURL = strings.TrimRight(s.SheetsBaseURL, "/")
	if s.MaxPDFBytes == 0 {
		s.MaxPDFBytes = defaultMaxPDFBytes
	}
	if s.MaxPDFBytes < 1 || s.MaxPDFBytes > defaultMaxPDFBytes {
		return Source{}, errors.New("reconciliation PDF size limit is invalid")
	}
	return s, nil
}

func (s Source) listFiles(ctx context.Context, parentID, condition string) ([]driveFile, error) {
	query := fmt.Sprintf("'%s' in parents and trashed = false and %s", escapeDriveLiteral(parentID), condition)
	var files []driveFile
	pageToken := ""
	seenTokens := map[string]bool{}
	for page := 0; page < maxListPages; page++ {
		endpoint, err := url.Parse(s.DriveBaseURL + "/drive/v3/files")
		if err != nil {
			return nil, errors.New("could not build Drive request")
		}
		params := endpoint.Query()
		params.Set("q", query)
		params.Set("fields", "nextPageToken,incompleteSearch,files(id,name,mimeType,parents,version,trashed)")
		params.Set("pageSize", "100")
		params.Set("spaces", "drive")
		params.Set("supportsAllDrives", "true")
		params.Set("includeItemsFromAllDrives", "true")
		if pageToken != "" {
			params.Set("pageToken", pageToken)
		}
		endpoint.RawQuery = params.Encode()

		var response driveListResponse
		if err := s.getJSON(ctx, endpoint.String(), maxListResponseBytes, &response); err != nil {
			return nil, errors.New("could not list reconciliation files")
		}
		if response.IncompleteSearch {
			return nil, errors.New("Drive returned an incomplete reconciliation search")
		}
		for _, file := range response.Files {
			if strings.TrimSpace(file.ID) == "" || strings.TrimSpace(file.Name) == "" {
				return nil, errors.New("Drive returned incomplete reconciliation metadata")
			}
			files = append(files, file)
		}
		if response.NextPageToken == "" {
			return files, nil
		}
		if seenTokens[response.NextPageToken] {
			return nil, errors.New("Drive pagination is invalid")
		}
		seenTokens[response.NextPageToken] = true
		pageToken = response.NextPageToken
	}
	return nil, errors.New("Drive pagination exceeded the safety limit")
}

func (s Source) getFile(ctx context.Context, fileID string) (driveFile, error) {
	endpoint := s.DriveBaseURL + "/drive/v3/files/" + url.PathEscape(fileID)
	params := url.Values{}
	params.Set("fields", "id,name,mimeType,parents,version,trashed")
	params.Set("supportsAllDrives", "true")
	endpoint += "?" + params.Encode()

	var file driveFile
	if err := s.getJSON(ctx, endpoint, maxSheetResponseBytes, &file); err != nil {
		return driveFile{}, errors.New("could not revalidate reconciliation file")
	}
	return file, nil
}

func (s Source) readSingleString(ctx context.Context, spreadsheetID, cell string) (string, error) {
	endpoint := s.SheetsBaseURL + "/v4/spreadsheets/" + url.PathEscape(spreadsheetID) + "/values/" + url.PathEscape(cell)
	params := url.Values{}
	params.Set("majorDimension", "ROWS")
	params.Set("valueRenderOption", "UNFORMATTED_VALUE")
	endpoint += "?" + params.Encode()
	var response sheetValueResponse
	if err := s.getJSON(ctx, endpoint, maxSheetResponseBytes, &response); err != nil {
		return "", errors.New("could not read reconciliation metadata")
	}
	if len(response.Values) != 1 || len(response.Values[0]) != 1 {
		return "", errors.New("reconciliation metadata cell is empty or not singular")
	}
	var value string
	if err := json.Unmarshal(response.Values[0][0], &value); err != nil {
		return "", errors.New("reconciliation metadata cell is not text")
	}
	return strings.TrimSpace(value), nil
}

func (s Source) getJSON(ctx context.Context, endpoint string, limit int64, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("could not build Google API request")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.HTTPClient.Do(req)
	if err != nil {
		return errors.New("Google API request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Google API returned HTTP %d", resp.StatusCode)
	}
	reader := io.LimitReader(resp.Body, limit+1)
	data, err := io.ReadAll(reader)
	if err != nil || int64(len(data)) > limit {
		return errors.New("Google API response is invalid")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(target); err != nil {
		return errors.New("Google API response is invalid")
	}
	return nil
}

func (s Source) exportPDF(ctx context.Context, spreadsheetID string) ([]byte, error) {
	endpoint := s.DriveBaseURL + "/drive/v3/files/" + url.PathEscape(spreadsheetID) + "/export?mimeType=" + url.QueryEscape("application/pdf")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("could not build reconciliation export request")
	}
	req.Header.Set("Accept", "application/pdf")
	resp, err := s.HTTPClient.Do(req)
	if err != nil {
		return nil, errors.New("could not export reconciliation PDF")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("reconciliation export returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > s.MaxPDFBytes {
		return nil, errors.New("reconciliation PDF exceeds the size limit")
	}
	pdf, err := io.ReadAll(io.LimitReader(resp.Body, s.MaxPDFBytes+1))
	if err != nil || int64(len(pdf)) > s.MaxPDFBytes {
		return nil, errors.New("reconciliation PDF exceeds the size limit")
	}
	if len(pdf) < 5 || !bytes.Equal(pdf[:5], []byte("%PDF-")) {
		return nil, errors.New("reconciliation export is not a PDF")
	}
	return pdf, nil
}

func parseFilename(name, folderCode string, requestedMonth int) (time.Time, bool) {
	parts := fileNamePattern.FindStringSubmatch(name)
	if len(parts) != 5 || parts[2] != folderCode {
		return time.Time{}, false
	}
	month, err := strconv.Atoi(parts[1])
	if err != nil || month != requestedMonth {
		return time.Time{}, false
	}
	stamp := parts[3] + parts[4]
	exportedAt, err := time.ParseInLocation("200601021504", stamp, time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60))
	return exportedAt, err == nil
}

func escapeDriveLiteral(value string) string {
	return strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(value)
}
