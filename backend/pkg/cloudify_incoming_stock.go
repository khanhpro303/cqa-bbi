package pkg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const cloudifyPurchaseProgressPath = "/rest_api/private/thth_don_mua_hang/search"
const maxPurchaseProgressResponse = 32 << 20

type cloudifyPurchaseProgressLine struct {
	SKU       string   `json:"MA_HANG"`
	Status    string   `json:"TRANG_THAI"`
	Ordered   float64  `json:"SL_DAT"`
	Received  *float64 `json:"SO_LUONG_NHAP"`
	Delivered *float64 `json:"DA_GIAO"`
	Remaining *float64 `json:"CON_LAI"`
}

// PlannedIncomingSKUs reports plan presence for the requested SKUs. Purchase
// report fields like supplier, document number, quantities and pricing stay here.
func (c *CloudifyClient) PlannedIncomingSKUs(ctx context.Context, skus []string, from, to time.Time) (map[string]bool, error) {
	requested := make(map[string]string, len(skus))
	for _, sku := range skus {
		requested[strings.ToUpper(strings.TrimSpace(sku))] = sku
	}
	planned := make(map[string]bool)
	if len(requested) == 0 {
		return planned, nil
	}
	body, err := json.Marshal(map[string]string{
		"TU_NGAY": from.Format(time.DateOnly), "DEN_NGAY": to.Format(time.DateOnly),
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for attempt := 0; attempt < 2; attempt++ {
		session, err := c.getSessionContext(ctx)
		if err != nil {
			return nil, errors.New("Cloudify purchase progress authentication failed")
		}
		rows, status, err := c.fetchPurchaseProgress(ctx, session, body)
		if attempt == 0 && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			c.InvalidateSession()
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			sku, ok := requested[strings.ToUpper(strings.TrimSpace(row.SKU))]
			if ok && row.hasIncomingPlan() {
				planned[sku] = true
			}
		}
		return planned, nil
	}
	return nil, errors.New("Cloudify purchase progress authorization failed")
}

func (c *CloudifyClient) fetchPurchaseProgress(ctx context.Context, session string, body []byte) ([]cloudifyPurchaseProgressLine, int, error) {
	target := strings.TrimRight(c.BaseURL, "/") + cloudifyPurchaseProgressPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("invalid Cloudify purchase progress request")
	}
	if c.DB != "" {
		query := req.URL.Query()
		query.Set("db", c.DB)
		req.URL.RawQuery = query.Encode()
	}
	req.Header.Set("Cookie", session)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.New("Cloudify purchase progress request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("Cloudify purchase progress returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPurchaseProgressResponse+1))
	if err != nil || len(raw) > maxPurchaseProgressResponse {
		return nil, resp.StatusCode, errors.New("cannot read Cloudify purchase progress response")
	}
	var envelope struct {
		Code    int                            `json:"code"`
		Success bool                           `json:"success"`
		Count   *int                           `json:"count"`
		Total   *int                           `json:"total"`
		Data    []cloudifyPurchaseProgressLine `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code != 200 || !envelope.Success ||
		envelope.Data == nil || envelope.Count == nil || *envelope.Count != len(envelope.Data) ||
		(envelope.Total != nil && *envelope.Total != len(envelope.Data)) {
		return nil, resp.StatusCode, errors.New("invalid or incomplete Cloudify purchase progress response")
	}
	return envelope.Data, resp.StatusCode, nil
}

func (row cloudifyPurchaseProgressLine) hasIncomingPlan() bool {
	status := strings.ToLower(strings.TrimSpace(row.Status))
	switch status {
	case "chưa thực hiện", "đang thực hiện", "thực hiện một phần":
	default:
		return false
	}
	if row.Ordered <= 0 || (row.Received != nil && *row.Received >= row.Ordered) {
		return false
	}
	if row.Remaining != nil {
		return *row.Remaining > 0
	}
	// An unstarted line in Cloudify's report has null receipt and balance fields.
	return status == "chưa thực hiện" && (row.Received == nil || *row.Received == 0) &&
		(row.Delivered == nil || *row.Delivered == 0)
}
