package pkg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const customerDebtReportPath = "/rest_api/private/th_cong_no_phai_thu/search"
const maxCustomerDebtResponse = 64 << 20

// CloudifyUnknownDebtCustomerCodesError identifies the exact codes Cloudify
// rejected in a receivables summary request.
type CloudifyUnknownDebtCustomerCodesError struct {
	Codes []string
}

func (*CloudifyUnknownDebtCustomerCodesError) Error() string {
	return "Cloudify report returned HTTP 400"
}

// CloudifyCustomerDebtRequest contains the documented fields for the
// document-level receivables report. Omit CustomerCodes only for a portfolio read.
type CloudifyCustomerDebtRequest struct {
	Branch                   string `json:"CHI_NHANH"`
	StartDate                string `json:"TU_NGAY"`
	EndDate                  string `json:"DEN_NGAY"`
	IncludeDependentBranches bool   `json:"BAO_GOM_SO_LIEU_CHI_NHANH_PHU_THUOC"`
	CustomerCodes            string `json:"DS_KHACH_HANG,omitempty"`
	Account                  string `json:"SO_TAI_KHOAN,omitempty"`
	Currency                 string `json:"LOAI_TIEN"`
}

// FetchCustomerDebtReport reads Cloudify's document-level report. The response
// count must match the data before it can be used as a complete ledger.
func (c *CloudifyClient) FetchCustomerDebtReport(ctx context.Context, request CloudifyCustomerDebtRequest) ([]json.RawMessage, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	target, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + customerDebtReportPath)
	if err != nil || target.Host == "" || (target.Scheme != "https" && target.Scheme != "http") {
		return nil, errors.New("invalid Cloudify URL")
	}
	query := target.Query()
	if c.DB != "" {
		query.Set("db", c.DB)
	}
	target.RawQuery = query.Encode()

	session, err := c.getSessionContext(ctx)
	if err != nil {
		return nil, cloudifyDebtSessionError(ctx)
	}
	method := http.MethodGet
	for attempt := 0; attempt < 2; attempt++ {
		result, status, err := fetchCloudifyCustomerDebt(ctx, method, target, session, body)
		if method == http.MethodGet && (status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented) {
			// The existing gateway uses POST + query on the same read-only route.
			// Use that form only when Cloudify expressly rejects GET.
			method = http.MethodPost
			target.RawQuery = customerDebtPOSTQuery(query, request).Encode()
			result, status, err = fetchCloudifyCustomerDebt(ctx, method, target, session, nil)
		}
		if (status != http.StatusUnauthorized && status != http.StatusForbidden) || attempt != 0 {
			return result, err
		}
		c.InvalidateSession()
		session, err = c.getSessionContext(ctx)
		if err != nil {
			return nil, cloudifyDebtSessionError(ctx)
		}
		if method == http.MethodPost {
			body = nil
		}
	}
	return nil, errors.New("Cloudify authorization failed")
}

func cloudifyDebtSessionError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New("Cloudify authentication failed")
}

func customerDebtPOSTQuery(query url.Values, request CloudifyCustomerDebtRequest) url.Values {
	query.Set("CHI_NHANH", request.Branch)
	query.Set("TU_NGAY", request.StartDate)
	query.Set("DEN_NGAY", request.EndDate)
	query.Set("BAO_GOM_SO_LIEU_CHI_NHANH_PHU_THUOC", strconv.FormatBool(request.IncludeDependentBranches))
	query.Set("LOAI_TIEN", request.Currency)
	if request.CustomerCodes != "" {
		query.Set("DS_KHACH_HANG", request.CustomerCodes)
	}
	if request.Account != "" {
		query.Set("SO_TAI_KHOAN", request.Account)
	}
	return query
}

func fetchCloudifyCustomerDebt(ctx context.Context, method string, target *url.URL, session string, body []byte) ([]json.RawMessage, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("cannot construct Cloudify report request")
	}
	if method == http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Cookie", session)
	client := cloudifyHTTPClient(0, true)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, errors.New("Cloudify report request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadRequest && strings.HasSuffix(target.Path, customerDebtReportPath) {
			if rejected := cloudifyUnknownDebtCustomerCodes(resp.Body); rejected != nil {
				return nil, resp.StatusCode, rejected
			}
		}
		return nil, resp.StatusCode, fmt.Errorf("Cloudify report returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomerDebtResponse+1))
	if err != nil {
		return nil, resp.StatusCode, errors.New("cannot read Cloudify report response")
	}
	if len(data) > maxCustomerDebtResponse {
		return nil, resp.StatusCode, errors.New("Cloudify report exceeded the response size limit")
	}

	var envelope struct {
		Code    int               `json:"code"`
		Success bool              `json:"success"`
		Count   *int              `json:"count"`
		Data    []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Code != 200 ||
		!envelope.Success || envelope.Count == nil || envelope.Data == nil {
		return nil, resp.StatusCode, errors.New("Cloudify report returned an invalid or unsupported response")
	}
	if *envelope.Count != len(envelope.Data) {
		return nil, resp.StatusCode, errors.New("Cloudify report returned an incomplete dataset")
	}
	return envelope.Data, resp.StatusCode, nil
}

func cloudifyUnknownDebtCustomerCodes(body io.Reader) *CloudifyUnknownDebtCustomerCodesError {
	const maxErrorResponse = 32 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxErrorResponse+1))
	if err != nil || len(data) > maxErrorResponse {
		return nil
	}
	var response struct {
		Code        int    `json:"code"`
		Description string `json:"description"`
	}
	if json.Unmarshal(data, &response) != nil || response.Code != http.StatusBadRequest {
		return nil
	}
	codes, ok := strings.CutPrefix(strings.TrimSpace(response.Description), "Mã khách hàng không tồn tại:")
	if !ok {
		return nil
	}
	rejected := strings.Split(codes, ",")
	for i, code := range rejected {
		rejected[i] = strings.TrimSpace(code)
		if rejected[i] == "" {
			return nil
		}
	}
	return &CloudifyUnknownDebtCustomerCodesError{Codes: rejected}
}
