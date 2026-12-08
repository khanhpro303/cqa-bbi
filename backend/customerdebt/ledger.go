package customerdebt

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
)

// ledgerSource is the part of the Cloudify client the report reads.
type ledgerSource interface {
	FetchCustomerDebtReport(ctx context.Context, request pkg.CloudifyCustomerDebtRequest) ([]json.RawMessage, error)
	CallKW(ctx context.Context, model, method string, args []any, kwargs map[string]any) (json.RawMessage, error)
}

// Cloudify's th_cong_no_phai_thu route on the live server answers with one
// balance row per customer account (NO_SO_DU_CUOI_KY), not the document-level
// shape of the "Mới" API document. Due dates then come from the posted sales
// documents (sale.document HAN_THANH_TOAN). The closing balance is applied to
// the newest documents first, so payments are taken as settling the oldest
// documents first. The result says the due split is an estimate.
const (
	saleDocumentModel     = "sale.document"
	saleDocumentPage      = 200
	maxSaleDocumentsRead  = 2000
	estimatedDocumentNote = "uoc_tinh"
)

var saleDocumentFields = []string{"SO_CHUNG_TU", "NGAY_CHUNG_TU", "HAN_THANH_TOAN", "TONG_TIEN_THANH_TOAN", "DON_DAT_HANG_STR"}

type balanceRow struct {
	Code    cloudifyText `json:"MA_KHACH_HANG"`
	Name    cloudifyText `json:"TEN_KHACH_HANG"`
	Account cloudifyText `json:"TAI_KHOAN_CONG_NO"`
	Debit   *json.Number `json:"NO_SO_DU_CUOI_KY"`
	Credit  *json.Number `json:"CO_SO_DU_CUOI_KY"`
}

type saleDocument struct {
	Number   cloudifyText    `json:"SO_CHUNG_TU"`
	Date     json.RawMessage `json:"NGAY_CHUNG_TU"`
	Due      json.RawMessage `json:"HAN_THANH_TOAN"`
	Total    *json.Number    `json:"TONG_TIEN_THANH_TOAN"`
	Order    cloudifyText    `json:"DON_DAT_HANG_STR"`
	Customer string          `json:"-"`
}

// isBalanceLedger reports whether Cloudify answered with per-customer
// balances (the summary report) instead of per-document balances.
func isBalanceLedger(rows []json.RawMessage) bool {
	for _, raw := range rows {
		var probe map[string]json.RawMessage
		if json.Unmarshal(raw, &probe) != nil {
			return false
		}
		_, document := probe["SO_DU"]
		_, closing := probe["NO_SO_DU_CUOI_KY"]
		return closing && !document
	}
	return false
}

func numberAmount(value *json.Number) (Amount, error) {
	if value == nil || *value == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(string(*value), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errAmountRange
	}
	cents := Amount(math.Round(f * 100))
	if cents < -maxAmount || cents > maxAmount {
		return 0, errAmountRange
	}
	return cents, nil
}

// summarizeBalances turns summary rows into the same report shape as the
// document-level API, reading due dates from the customers' sales documents.
func summarizeBalances(ctx context.Context, source ledgerSource, report Report, rows []json.RawMessage, scopedCodes []string, account string) (Report, error) {
	asOf, err := time.Parse(dateLayout, report.AsOf)
	if err != nil {
		return Report{}, err
	}
	type balance struct {
		code, name string
		net        Amount
	}
	byCode := map[string]*balance{}
	order := []string{}
	for _, raw := range rows {
		var row balanceRow
		if err := json.Unmarshal(raw, &row); err != nil || row.Debit == nil {
			return Report{}, errors.New("Cloudify không trả đủ số dư cuối kỳ. Kiểm tra API báo cáo công nợ.")
		}
		code := strings.TrimSpace(string(row.Code))
		if code == "" {
			return Report{}, errors.New("Cloudify trả số dư thiếu mã khách hàng.")
		}
		if scopedCodes != nil && !containsCode(scopedCodes, code) {
			return Report{}, errors.New("Cloudify trả dữ liệu ngoài phạm vi khách hàng đã yêu cầu.")
		}
		if account != "" && strings.TrimSpace(string(row.Account)) != "" && !strings.EqualFold(strings.TrimSpace(string(row.Account)), account) {
			continue
		}
		debit, err := numberAmount(row.Debit)
		if err != nil {
			return Report{}, err
		}
		credit, err := numberAmount(row.Credit)
		if err != nil {
			return Report{}, err
		}
		key := strings.ToLower(code)
		entry := byCode[key]
		if entry == nil {
			entry = &balance{code: code}
			byCode[key] = entry
			order = append(order, key)
		}
		if entry.name == "" {
			entry.name = strings.TrimSpace(string(row.Name))
		}
		entry.net += debit - credit
	}

	documents := map[string][]Document{}
	for _, key := range order {
		entry := byCode[key]
		switch {
		case entry.net > 0:
			sales, err := readSaleDocuments(ctx, source, entry.code, report.AsOf, entry.net)
			if err != nil {
				// The balance stays correct; only its due split is unknown.
				sales = nil
			}
			documents[key] = allocateNewestFirst(entry.net, sales)
			report.DueDatesEstimated = true
		case entry.net < 0:
			documents[key] = []Document{{DocumentNumber: estimatedDocumentNote, Balance: entry.net}}
		}
	}

	customers := map[string]*Customer{}
	for _, key := range order {
		entry := byCode[key]
		customer := &Customer{Code: entry.code, Name: entry.name}
		customers[key] = customer
		for _, document := range documents[key] {
			if err := report.addDocument(customer, document, asOf); err != nil {
				return Report{}, err
			}
		}
	}
	return report.finish(customers, scopedCodes), nil
}

// readSaleDocuments returns the customer's posted sales documents, newest
// first, until their totals cover the balance.
func readSaleDocuments(ctx context.Context, source ledgerSource, code, asOf string, need Amount) ([]saleDocument, error) {
	domain := []any{
		[]any{"DOI_TUONG_ID.MA", "=", code},
		[]any{"state", "=", "da_ghi_so"},
		[]any{"NGAY_CHUNG_TU", "<=", asOf},
	}
	var out []saleDocument
	var covered Amount
	for offset := 0; offset < maxSaleDocumentsRead && covered < need; offset += saleDocumentPage {
		raw, err := source.CallKW(ctx, saleDocumentModel, "search_read", []any{domain}, map[string]any{
			"fields": saleDocumentFields, "order": "NGAY_CHUNG_TU desc, id desc",
			"limit": saleDocumentPage, "offset": offset,
		})
		if err != nil {
			return out, err
		}
		var page []saleDocument
		if err := json.Unmarshal(raw, &page); err != nil {
			return out, err
		}
		for _, document := range page {
			total, err := numberAmount(document.Total)
			if err != nil || total <= 0 {
				continue
			}
			out = append(out, document)
			covered += total
			if covered >= need {
				break
			}
		}
		if len(page) < saleDocumentPage {
			break
		}
	}
	return out, nil
}

// allocateNewestFirst spreads a positive balance over the newest documents.
// Anything the documents cannot explain is kept as one line without due date.
func allocateNewestFirst(balance Amount, sales []saleDocument) []Document {
	var documents []Document
	remaining := balance
	for _, sale := range sales {
		if remaining <= 0 {
			break
		}
		total, err := numberAmount(sale.Total)
		if err != nil || total <= 0 {
			continue
		}
		open := min(total, remaining)
		remaining -= open
		debt := total
		documents = append(documents, Document{
			DocumentNumber: string(sale.Number), OrderNumber: string(sale.Order),
			DocumentDate: cloudifyDate(sale.Date), DueDate: cloudifyDate(sale.Due),
			Debt: &debt, Balance: open,
		})
	}
	if remaining > 0 {
		documents = append(documents, Document{DocumentNumber: estimatedDocumentNote, Balance: remaining})
	}
	return documents
}

// addDocument classifies one open line and adds it to the report and customer.
func (r *Report) addDocument(customer *Customer, document Document, asOf time.Time) error {
	if document.Balance == 0 {
		return nil
	}
	status, days := classify(asOf, document.DueDate, document.Balance)
	window := r.upcomingWindow()
	if err := r.Totals.add(document.Balance, status, days, window); err != nil {
		return err
	}
	if err := customer.Totals.add(document.Balance, status, days, window); err != nil {
		return err
	}
	if status == "overdue" && (customer.OldestDueDate == "" || document.DueDate < customer.OldestDueDate) {
		customer.OldestDueDate = document.DueDate
	}
	document.Status = status
	customer.Documents = append(customer.Documents, document)
	return nil
}

func (r Report) upcomingWindow() int {
	if r.UpcomingDays <= 0 {
		return DefaultUpcomingDays
	}
	return r.UpcomingDays
}

// finish sorts documents and customers and fills the per-customer due fields.
func (r Report) finish(customers map[string]*Customer, scopedCodes []string) Report {
	asOf, _ := time.Parse(dateLayout, r.AsOf)
	r.Customers = make([]Customer, 0, len(customers))
	for _, customer := range customers {
		if scopedCodes == nil && len(customer.Documents) == 0 {
			continue
		}
		slices.SortFunc(customer.Documents, compareDocuments)
		customer.fillDueFields(asOf)
		r.Customers = append(r.Customers, *customer)
	}
	slices.SortFunc(r.Customers, func(a, b Customer) int {
		return cmp.Or(
			cmp.Compare(b.Totals.OverdueAmount, a.Totals.OverdueAmount),
			cmp.Compare(b.Totals.DueAmount, a.Totals.DueAmount),
			cmp.Compare(b.Totals.TotalOutstanding, a.Totals.TotalOutstanding),
			cmp.Compare(a.Code, b.Code),
		)
	})
	return r
}

// DueAmount is the open balance that falls due on one date.
type DueAmount struct {
	DueDate   string `json:"due_date"`
	Amount    Amount `json:"amount"`
	DaysUntil int    `json:"days_until"`
	Documents int    `json:"documents"`
}

const maxUpcomingDues = 3

func (c *Customer) fillDueFields(asOf time.Time) {
	c.ClosingBalance = c.Totals.TotalOutstanding - c.Totals.CreditAmount
	byDate := map[string]*DueAmount{}
	for _, document := range c.Documents {
		switch document.Status {
		case "overdue":
			if days := daysBetween(document.DueDate, asOf); days > c.MaxOverdueDays {
				c.MaxOverdueDays = days
			}
		case "future":
			due := byDate[document.DueDate]
			if due == nil {
				due = &DueAmount{DueDate: document.DueDate, DaysUntil: -daysBetween(document.DueDate, asOf)}
				byDate[document.DueDate] = due
			}
			due.Amount += document.Balance
			due.Documents++
		}
	}
	c.UpcomingDues = c.UpcomingDues[:0]
	for _, due := range byDate {
		c.UpcomingDues = append(c.UpcomingDues, *due)
	}
	slices.SortFunc(c.UpcomingDues, func(a, b DueAmount) int { return cmp.Compare(a.DueDate, b.DueDate) })
	if len(c.UpcomingDues) > maxUpcomingDues {
		c.UpcomingDues = c.UpcomingDues[:maxUpcomingDues]
	}
	if len(c.UpcomingDues) > 0 {
		next := c.UpcomingDues[0]
		c.NextDueDate, c.NextDueAmount, c.DaysUntilNextDue = next.DueDate, next.Amount, next.DaysUntil
	} else {
		c.UpcomingDues = nil
	}
}

// daysBetween is asOf minus the date, in whole days.
func daysBetween(date string, asOf time.Time) int {
	day, err := time.Parse(dateLayout, date)
	if err != nil {
		return 0
	}
	return int((asOf.Unix() - day.Unix()) / (24 * 60 * 60))
}
