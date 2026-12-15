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

const cloudifyWarehouseReceiptSearchPath = "/rest_api/private/nhapkho/search"
const maxWarehouseReceiptResponse = 32 << 20

type cloudifyWarehouseReceipt struct {
	PostingStatus string                         `json:"TRANG_THAI_GHI_SO"`
	ReceiptType   string                         `json:"LOAI_NHAP_KHO"`
	DocumentDate  string                         `json:"NGAY_CHUNG_TU"`
	Lines         []cloudifyWarehouseReceiptLine `json:"NHAP_KHO_CHI_TIET"`
}

type cloudifyWarehouseReceiptLine struct {
	SKU       string  `json:"MA_HANG"`
	Warehouse string  `json:"KHO"`
	Quantity  float64 `json:"SO_LUONG"`
}

// RecentReceivedSKUs returns the latest posted purchase-receipt date for each
// requested SKU received into the main warehouse during the requested period.
// Supplier, document, cost, and quantity fields remain internal.
func (c *CloudifyClient) RecentReceivedSKUs(ctx context.Context, skus []string, from, to time.Time) (map[string]string, error) {
	requested := make(map[string]string, len(skus))
	for _, sku := range skus {
		trimmed := strings.TrimSpace(sku)
		if trimmed != "" {
			requested[strings.ToUpper(trimmed)] = trimmed
		}
	}
	received := make(map[string]string)
	if len(requested) == 0 {
		return received, nil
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
			return nil, errors.New("Cloudify warehouse receipt authentication failed")
		}
		rows, status, err := c.fetchWarehouseReceipts(ctx, session, body)
		if attempt == 0 && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			c.InvalidateSession()
			continue
		}
		if err != nil {
			return nil, err
		}
		fromDate, toDate := from.Format(time.DateOnly), to.Format(time.DateOnly)
		for _, row := range rows {
			if !strings.EqualFold(strings.TrimSpace(row.PostingStatus), "da_ghi_so") ||
				!strings.EqualFold(strings.TrimSpace(row.ReceiptType), "MUA_HANG") {
				continue
			}
			date, err := time.Parse(time.DateOnly, strings.TrimSpace(row.DocumentDate))
			if err != nil {
				return nil, errors.New("invalid Cloudify warehouse receipt document date")
			}
			dateText := date.Format(time.DateOnly)
			if dateText < fromDate || dateText > toDate {
				continue
			}
			for _, line := range row.Lines {
				sku, ok := requested[strings.ToUpper(strings.TrimSpace(line.SKU))]
				if !ok || line.Quantity <= 0 || !isInventoryMainWarehouse(line.Warehouse) {
					continue
				}
				if received[sku] == "" || dateText > received[sku] {
					received[sku] = dateText
				}
			}
		}
		return received, nil
	}
	return nil, errors.New("Cloudify warehouse receipt authorization failed")
}

func (c *CloudifyClient) fetchWarehouseReceipts(ctx context.Context, session string, body []byte) ([]cloudifyWarehouseReceipt, int, error) {
	target := strings.TrimRight(c.BaseURL, "/") + cloudifyWarehouseReceiptSearchPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("invalid Cloudify warehouse receipt request")
	}
	if c.DB != "" {
		query := req.URL.Query()
		query.Set("db", c.DB)
		req.URL.RawQuery = query.Encode()
	}
	req.Header.Set("Cookie", session)
	req.Header.Set("Content-Type", "application/json")
	resp, err := cloudifyHTTPClient(0, true).Do(req)
	if err != nil {
		return nil, 0, errors.New("Cloudify warehouse receipt request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("Cloudify warehouse receipt returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxWarehouseReceiptResponse+1))
	if err != nil || len(raw) > maxWarehouseReceiptResponse {
		return nil, resp.StatusCode, errors.New("cannot read Cloudify warehouse receipt response")
	}
	var envelope struct {
		Code    int                         `json:"code"`
		Success *bool                       `json:"success"`
		Count   *int                        `json:"count"`
		Total   *int                        `json:"total"`
		Data    *[]cloudifyWarehouseReceipt `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code != http.StatusOK || envelope.Data == nil ||
		(envelope.Success != nil && !*envelope.Success) ||
		(envelope.Count != nil && *envelope.Count != len(*envelope.Data)) ||
		(envelope.Total != nil && *envelope.Total != len(*envelope.Data)) {
		return nil, resp.StatusCode, errors.New("invalid or incomplete Cloudify warehouse receipt response")
	}
	return *envelope.Data, resp.StatusCode, nil
}
