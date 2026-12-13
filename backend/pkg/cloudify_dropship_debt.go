package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const receivableDetailPath = "/rest_api/private/ct_cong_no_phai_thu/search"

type CloudifyReceivableDetailRequest struct {
	Branch                   string `json:"CHI_NHANH"`
	StartDate                string `json:"TU_NGAY"`
	EndDate                  string `json:"DEN_NGAY"`
	IncludeDependentBranches bool   `json:"BAO_GOM_SO_LIEU_CHI_NHANH_PHU_THUOC"`
	CustomerCodes            string `json:"DS_KHACH_HANG"`
	ViewByAccounting         bool   `json:"XEM_THEO_KE_TOAN"`
	CombineSimilarEntries    bool   `json:"CONG_GOP_CAC_BUT_TOAN_GIONG_NHAU"`
	Account                  string `json:"SO_TAI_KHOAN"`
	Currency                 string `json:"LOAI_TIEN"`
}

// FetchReceivableDetail reads the documented detail report without mutating ERP state.
func (c *CloudifyClient) FetchReceivableDetail(ctx context.Context, request CloudifyReceivableDetailRequest) ([]json.RawMessage, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	target, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + receivableDetailPath)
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
	for attempt := 0; attempt < 2; attempt++ {
		result, status, fetchErr := fetchCloudifyCustomerDebt(ctx, http.MethodGet, target, session, body)
		if (status != http.StatusUnauthorized && status != http.StatusForbidden) || attempt != 0 {
			return result, fetchErr
		}
		c.InvalidateSession()
		session, err = c.getSessionContext(ctx)
		if err != nil {
			return nil, cloudifyDebtSessionError(ctx)
		}
	}
	return nil, errors.New("Cloudify authorization failed")
}
