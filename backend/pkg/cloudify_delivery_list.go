package pkg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Cloudify "Bảng kê giao hàng" (BKGH): the lists the warehouse makes when
// goods leave for delivery. A list (model giao.hang.bang.ke) has one line
// (giao.hang.bang.ke.chi.tiet) per export slip (phiếu xuất), and each slip
// comes from one sales order (LAP_TU_DON_DAT_HANG).
//
// The documented REST service (doc1.gitbook.io, "Bảng kê giao hàng (Mới)")
// is not registered on every Cloudify database, so the lists are read
// through Odoo's web JSON-RPC with the same login. Both sources come back in
// the REST document's shape: a list row with its lines under
// BANG_KE_GIAO_HANG_CHI_TIET.

const (
	deliveryListModel     = "giao.hang.bang.ke"
	deliveryListLineModel = "giao.hang.bang.ke.chi.tiet"
	exportSlipModel       = "stock.ex.nhap.xuat.kho"
	odooDateTime          = "2006-01-02 15:04:05"
	// MaxDeliveryListLines bounds one read (about a month of BBI lines).
	MaxDeliveryListLines = 2000
)

// DeliveryListFilter selects delivery list lines.
type DeliveryListFilter struct {
	// Since keeps lines added or changed at or after this time, plus every
	// line of a list created or updated at or after it. Zero means no time bound.
	Since time.Time
	// PartnerIDs keeps lines of these Cloudify customers (res.partner ids).
	PartnerIDs []int64
	// ListCode keeps the lines of one list (for example BKGH01212).
	ListCode string
	// ListID keeps the lines of one list by its record id.
	ListID int64
	// Limit caps the lines read; 0 or above MaxDeliveryListLines means the cap.
	Limit int
}

var errCloudifySessionExpired = errors.New("cloudify session expired")

// CallKW runs one Odoo ORM method through /web/dataset/call_kw with the
// cached session, signing in again once when the session has expired.
func (c *CloudifyClient) CallKW(ctx context.Context, model, method string, args []any, kwargs map[string]any) (json.RawMessage, error) {
	for attempt := 0; ; attempt++ {
		session, err := c.getSessionContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("get session: %w", err)
		}
		result, err := c.callKW(ctx, session, model, method, args, kwargs)
		if errors.Is(err, errCloudifySessionExpired) && attempt == 0 {
			c.InvalidateSession()
			continue
		}
		return result, err
	}
}

// CallKWOnce runs a single ORM request without replay on ambiguous responses.
// Callers performing writes must reconcile the result by reading the record.
func (c *CloudifyClient) CallKWOnce(ctx context.Context, model, method string, args []any, kwargs map[string]any) (json.RawMessage, error) {
	session, err := c.getSessionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: get session: %w", ErrCloudifyWriteNotSent, err)
	}
	result, err := c.callKW(ctx, session, model, method, args, kwargs)
	if errors.Is(err, errCloudifySessionExpired) {
		c.InvalidateSession()
	}
	return result, err
}

func (c *CloudifyClient) callKW(ctx context.Context, session, model, method string, args []any, kwargs map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = []any{}
	}
	if kwargs == nil {
		kwargs = map[string]any{}
	}
	payload, err := json.Marshal(cloudifyJSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "call",
		Params:  map[string]any{"model": model, "method": method, "args": args, "kwargs": kwargs},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCloudifyWriteNotSent, err)
	}
	url := strings.TrimRight(c.BaseURL, "/") + "/web/dataset/call_kw/" + model + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCloudifyWriteNotSent, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", session)
	client := &http.Client{
		Timeout:       60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCloudifyWriteNotSent, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cloudify %s.%s failed: %w", model, method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		(resp.StatusCode >= 300 && resp.StatusCode < 400) {
		return nil, errCloudifySessionExpired
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Cloudify %s.%s returned HTTP %d", model, method, resp.StatusCode)
	}
	const maxResponse = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("Cloudify %s.%s response exceeds size limit", model, method)
	}
	var reply cloudifyJSONRPCResponse
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("decode Cloudify %s.%s response: %w", model, method, err)
	}
	if reply.Error != nil {
		// Odoo reports an expired or missing session as code 100.
		if reply.Error.Code == 100 || strings.Contains(reply.Error.Data.Message, "Session expired") ||
			strings.Contains(reply.Error.Message, "Session Expired") {
			return nil, errCloudifySessionExpired
		}
		msg := reply.Error.Data.Message
		if msg == "" {
			msg = reply.Error.Message
		}
		return nil, fmt.Errorf("Cloudify %s.%s: %s", model, method, msg)
	}
	return reply.Result, nil
}

var deliveryListFields = []string{
	"name", "TRANG_THAI", "NGUOI_LAP_ID", "NGUOI_VAN_CHUYEN_ID", "THOI_GIAN_LAP",
	"NGAY_HOAN_THANH", "DIEN_GIAI", "LAP_TU_MOBILE", "write_date",
}

var deliveryListLineFields = []string{
	"BANG_KE_ID", "NHAP_XUAT_ID", "DOI_TUONG_ID", "TEN_KHACH_HANG", "DIEN_THOAI", "DIA_CHI_GIAO_HANG",
	"TRONG_LUONG", "HOA_HONG", "SO_TIEN_PHAI_THU", "SO_TIEN_THU_THUC_TE", "GHI_CHU", "TRANG_THAI",
	"TEN_VAN_CHUYEN", "sequence", "create_date", "write_date",
}

// SearchCreatedDeliveryListHeaders reads actual creation times directly from
// Cloudify. Unlike line-based delivery lookups it also finds empty lists.
func (c *CloudifyClient) SearchCreatedDeliveryListHeaders(ctx context.Context, since, until time.Time) ([]map[string]any, error) {
	const pageSize = 250
	sinceUTC, untilUTC := since.UTC().Format(odooDateTime), until.UTC().Format(odooDateTime)
	var headers []map[string]any
	var afterID int64
	for {
		domain := []any{
			[]any{"create_date", ">=", sinceUTC},
			[]any{"create_date", "<=", untilUTC},
			[]any{"id", ">", afterID},
		}
		raw, err := c.CallKW(ctx, deliveryListModel, "search_read", []any{domain}, map[string]any{
			"fields": []string{"name", "create_date"}, "order": "id asc", "limit": pageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("read created delivery list headers: %w", err)
		}
		var page []map[string]any
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decode created delivery list headers: %w", err)
		}
		for _, row := range page {
			id, _ := many2oneRef([]any{row["id"], ""})
			if id <= afterID {
				return nil, errors.New("delivery list header scan returned unordered IDs")
			}
			afterID = id
		}
		headers = append(headers, page...)
		if len(page) < pageSize {
			return headers, nil
		}
	}
}

// SearchDeliveryLists reads delivery list lines through JSON-RPC and returns
// them grouped by list, in the REST document's shape. Each line also carries
// SO_DON_HANG, the order its export slip was made from, when Cloudify has it.
func (c *CloudifyClient) SearchDeliveryLists(ctx context.Context, filter DeliveryListFilter) ([]map[string]any, error) {
	domain := []any{}
	if !filter.Since.IsZero() {
		since := filter.Since.UTC().Format(odooDateTime)
		domain = append(domain, "|", "|", "|",
			[]any{"create_date", ">=", since},
			[]any{"write_date", ">=", since},
			[]any{"BANG_KE_ID.THOI_GIAN_LAP", ">=", since},
			[]any{"BANG_KE_ID.write_date", ">=", since})
	}
	if len(filter.PartnerIDs) > 0 {
		domain = append(domain, []any{"DOI_TUONG_ID", "in", filter.PartnerIDs})
	}
	if code := strings.TrimSpace(filter.ListCode); code != "" {
		domain = append(domain, []any{"BANG_KE_ID.name", "=", code})
	}
	if filter.ListID > 0 {
		domain = append(domain, []any{"BANG_KE_ID", "=", filter.ListID})
	}
	limit := filter.Limit
	if limit <= 0 || limit > MaxDeliveryListLines {
		limit = MaxDeliveryListLines
	}
	raw, err := c.CallKW(ctx, deliveryListLineModel, "search_read", []any{domain}, map[string]any{
		"fields": deliveryListLineFields, "order": "id desc", "limit": limit,
	})
	if err != nil {
		return nil, err
	}
	var lines []map[string]any
	if err := json.Unmarshal(raw, &lines); err != nil {
		return nil, fmt.Errorf("decode delivery list lines: %w", err)
	}
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}

	listIDs := many2oneIDs(lines, "BANG_KE_ID")
	raw, err = c.CallKW(ctx, deliveryListModel, "read", []any{listIDs, deliveryListFields}, nil)
	if err != nil {
		return nil, err
	}
	var lists []map[string]any
	if err := json.Unmarshal(raw, &lists); err != nil {
		return nil, fmt.Errorf("decode delivery lists: %w", err)
	}
	orderBySlip := c.ExportSlipOrders(ctx, many2oneIDs(lines, "NHAP_XUAT_ID"))

	byList := map[int64][]map[string]any{}
	for _, line := range lines {
		listID, _ := many2oneRef(line["BANG_KE_ID"])
		slipID, _ := many2oneRef(line["NHAP_XUAT_ID"])
		out := map[string]any{}
		for key, value := range line {
			switch key {
			case "BANG_KE_ID":
			case "NHAP_XUAT_ID":
				out["SO_PHIEU_XUAT"] = value
			case "DOI_TUONG_ID":
				out["MA_KHACH_HANG"] = value
			default:
				out[key] = value
			}
		}
		if code := orderBySlip[slipID]; code != "" {
			out["SO_DON_HANG"] = code
		}
		byList[listID] = append(byList[listID], out)
	}
	out := make([]map[string]any, 0, len(lists))
	for _, list := range lists {
		id, _ := many2oneRef([]any{list["id"], ""})
		row := map[string]any{"id": list["id"]}
		for key, value := range list {
			switch key {
			case "id":
			case "NGUOI_LAP_ID":
				row["NGUOI_LAP"] = value
				_, row["TEN_NGUOI_LAP"] = many2oneRef(value)
			case "NGUOI_VAN_CHUYEN_ID":
				row["NGUOI_VAN_CHUYEN"] = value
				_, row["TEN_NGUOI_VAN_CHUYEN"] = many2oneRef(value)
			default:
				row[key] = value
			}
		}
		listLines := byList[id]
		sort.SliceStable(listLines, func(i, j int) bool {
			a, _ := listLines[i]["id"].(float64)
			b, _ := listLines[j]["id"].(float64)
			return a < b
		})
		// []any, as a decoded REST document has it.
		items := make([]any, len(listLines))
		for i, line := range listLines {
			items[i] = line
		}
		row["BANG_KE_GIAO_HANG_CHI_TIET"] = items
		out = append(out, row)
	}
	return out, nil
}

// ExportSlipOrders maps export slip ids (phiếu xuất) to the code of the
// sales order each was made from. It is best effort: an error leaves the map
// empty and the caller shows the slip code instead.
func (c *CloudifyClient) ExportSlipOrders(ctx context.Context, slipIDs []int64) map[int64]string {
	out := map[int64]string{}
	if len(slipIDs) == 0 {
		return out
	}
	raw, err := c.CallKW(ctx, exportSlipModel, "read", []any{slipIDs, []string{"LAP_TU_DON_DAT_HANG", "LAP_TU_DON_DAT_HANG_STR"}}, nil)
	if err != nil {
		return out
	}
	var slips []map[string]any
	if json.Unmarshal(raw, &slips) != nil {
		return out
	}
	for _, slip := range slips {
		id, _ := many2oneRef([]any{slip["id"], ""})
		code := ""
		if s, ok := slip["LAP_TU_DON_DAT_HANG_STR"].(string); ok {
			code = strings.TrimSpace(s)
		}
		if code == "" {
			_, code = many2oneRef(slip["LAP_TU_DON_DAT_HANG"])
		}
		if id > 0 && code != "" {
			out[id] = code
		}
	}
	return out
}

// many2oneRef reads Odoo's [id, "label"] (false when empty).
func many2oneRef(v any) (int64, string) {
	pair, ok := v.([]any)
	if !ok || len(pair) == 0 {
		return 0, ""
	}
	var id int64
	switch n := pair[0].(type) {
	case float64:
		id = int64(n)
	case int64:
		id = n
	case int:
		id = int64(n)
	case json.Number:
		id, _ = n.Int64()
	}
	label := ""
	if len(pair) > 1 {
		label, _ = pair[1].(string)
	}
	return id, strings.TrimSpace(label)
}

func many2oneIDs(rows []map[string]any, field string) []int64 {
	seen := map[int64]bool{}
	ids := []int64{}
	for _, row := range rows {
		if id, _ := many2oneRef(row[field]); id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
