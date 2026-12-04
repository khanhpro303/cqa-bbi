// Package kiotviet provides the read-only KiotViet Retail API operations used
// by managed customer chats. It deliberately exposes no write operation.
package kiotviet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tokenEndpoint = "https://id.kiotviet.vn/connect/token"
	apiEndpoint   = "https://public.kiotapi.com"
	responseLimit = 2 << 20
	pageSize      = 50
	maxCacheSize  = 32
)

var (
	ErrCredentials  = errors.New("kiotviet credentials are invalid")
	ErrUnavailable  = errors.New("kiotviet is unavailable")
	ErrInvalidInput = errors.New("kiotviet request is invalid")
	ErrNotFound     = errors.New("kiotviet record was not found")
	ErrScope        = errors.New("kiotviet record is outside the managed customer scope")
)

type Credentials struct {
	Retailer     string
	RetailerID   int64
	ClientID     string
	ClientSecret string
}

type ReconcileInput struct {
	InvoiceCode string
	FromDate    string
	ToDate      string
}

type Invoice struct {
	Code         string   `json:"code"`
	PurchaseDate string   `json:"purchase_date"`
	Status       string   `json:"status,omitempty"`
	StatusValue  string   `json:"status_value,omitempty"`
	Total        *float64 `json:"total,omitempty"`
	TotalPayment *float64 `json:"total_payment,omitempty"`
}

type Summary struct {
	CustomerID int64     `json:"customer_id"`
	FromDate   string    `json:"from_date,omitempty"`
	ToDate     string    `json:"to_date,omitempty"`
	Invoices   []Invoice `json:"invoices"`
	Truncated  bool      `json:"truncated"`
}

type cachedToken struct {
	value     string
	expiresAt time.Time
	usedAt    time.Time
}

type Client struct {
	httpClient *http.Client
	now        func() time.Time

	mu     sync.Mutex
	tokens map[[32]byte]cachedToken
}

func NewClient() *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout:       12 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:    time.Now,
		tokens: make(map[[32]byte]cachedToken),
	}
}

func (c *Client) Verify(ctx context.Context, credentials Credentials) (int64, error) {
	credentials, err := validCredentials(credentials)
	if err != nil {
		return 0, err
	}
	// Check Connection must detect a revoked secret immediately. A previously
	// cached access token may remain valid after the secret changes server-side.
	token, err := c.accessToken(ctx, credentials, true)
	if err != nil {
		return 0, err
	}
	var result struct {
		Data []struct {
			RetailerID int64 `json:"retailerId"`
		} `json:"data"`
	}
	if err := c.getWithToken(ctx, credentials, token, "/branches", url.Values{"pageSize": {"1"}}, &result); err != nil {
		return 0, err
	}
	if len(result.Data) == 0 || result.Data[0].RetailerID <= 0 {
		return 0, ErrCredentials
	}
	if credentials.RetailerID > 0 && result.Data[0].RetailerID != credentials.RetailerID {
		return 0, ErrScope
	}
	return result.Data[0].RetailerID, nil
}

func (c *Client) LookupCustomer(ctx context.Context, credentials Credentials, code string) (int64, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 100 || hasControl(code) {
		return 0, ErrInvalidInput
	}
	var customer struct {
		ID         int64  `json:"id"`
		RetailerID int64  `json:"retailerId"`
		Code       string `json:"code"`
	}
	if err := c.get(ctx, credentials, "/customers/code/"+url.PathEscape(code), nil, &customer); err != nil {
		return 0, err
	}
	if credentials.RetailerID > 0 && customer.RetailerID != credentials.RetailerID {
		return 0, ErrScope
	}
	if customer.ID <= 0 || !strings.EqualFold(safeField(customer.Code, 100), code) {
		return 0, ErrNotFound
	}
	return customer.ID, nil
}

func (c *Client) Reconcile(ctx context.Context, credentials Credentials, customerID int64, input ReconcileInput) (Summary, error) {
	if customerID <= 0 {
		return Summary{}, ErrInvalidInput
	}
	invoiceCode := strings.TrimSpace(input.InvoiceCode)
	if invoiceCode != "" {
		if input.FromDate != "" || input.ToDate != "" || len(invoiceCode) > 100 || hasControl(invoiceCode) {
			return Summary{}, ErrInvalidInput
		}
		invoice, err := c.invoiceByCode(ctx, credentials, customerID, invoiceCode)
		if err != nil {
			return Summary{}, err
		}
		return Summary{CustomerID: customerID, Invoices: []Invoice{invoice}}, nil
	}

	from, to, err := c.dateRange(input.FromDate, input.ToDate)
	if err != nil {
		return Summary{}, err
	}
	query := url.Values{
		"customerIds":      {strconv.FormatInt(customerID, 10)},
		"fromPurchaseDate": {from + "T00:00:00"},
		"toPurchaseDate":   {to + "T23:59:59.9999999"},
		"includePayment":   {"true"},
		"pageSize":         {strconv.Itoa(pageSize)},
		"currentItem":      {"0"},
	}
	var result struct {
		Total *int              `json:"total"`
		Data  []invoiceResponse `json:"data"`
	}
	if err := c.get(ctx, credentials, "/invoices", query, &result); err != nil {
		return Summary{}, err
	}
	summary := Summary{
		CustomerID: customerID, FromDate: from, ToDate: to,
		Invoices: make([]Invoice, 0, min(len(result.Data), pageSize)),
	}
	for _, raw := range result.Data {
		if raw.CustomerID != customerID {
			return Summary{}, ErrScope
		}
		if credentials.RetailerID > 0 && raw.RetailerID > 0 && raw.RetailerID != credentials.RetailerID {
			return Summary{}, ErrScope
		}
		if len(summary.Invoices) < pageSize {
			summary.Invoices = append(summary.Invoices, raw.invoice())
		}
	}
	summary.Truncated = len(result.Data) > pageSize || (result.Total != nil && *result.Total > len(result.Data)) ||
		(result.Total == nil && len(result.Data) >= pageSize)
	return summary, nil
}

type invoiceResponse struct {
	CustomerID   int64           `json:"customerId"`
	RetailerID   int64           `json:"retailerId"`
	Code         string          `json:"code"`
	PurchaseDate string          `json:"purchaseDate"`
	Status       json.RawMessage `json:"status"`
	StatusValue  json.RawMessage `json:"statusValue"`
	Total        *float64        `json:"total"`
	TotalPayment *float64        `json:"totalPayment"`
}

func (r invoiceResponse) invoice() Invoice {
	return Invoice{
		Code: safeField(r.Code, 100), PurchaseDate: safeField(r.PurchaseDate, 64),
		Status: safeScalar(r.Status), StatusValue: safeScalar(r.StatusValue),
		Total: r.Total, TotalPayment: r.TotalPayment,
	}
}

func (c *Client) invoiceByCode(ctx context.Context, credentials Credentials, customerID int64, code string) (Invoice, error) {
	var result invoiceResponse
	if err := c.get(ctx, credentials, "/invoices/code/"+url.PathEscape(code), nil, &result); err != nil {
		return Invoice{}, err
	}
	if result.CustomerID != customerID {
		return Invoice{}, ErrScope
	}
	if credentials.RetailerID > 0 && result.RetailerID > 0 && result.RetailerID != credentials.RetailerID {
		return Invoice{}, ErrScope
	}
	if !strings.EqualFold(safeField(result.Code, 100), code) {
		return Invoice{}, ErrNotFound
	}
	return result.invoice(), nil
}

func (c *Client) dateRange(fromValue, toValue string) (string, string, error) {
	const layout = "2006-01-02"
	location := time.FixedZone("Asia/Ho_Chi_Minh", 7*60*60)
	today := c.now().In(location)
	from := time.Date(today.Year(), today.Month(), today.Day()-6, 0, 0, 0, 0, location)
	to := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
	var err error
	if strings.TrimSpace(fromValue) != "" {
		from, err = time.ParseInLocation(layout, strings.TrimSpace(fromValue), location)
		if err != nil {
			return "", "", ErrInvalidInput
		}
	}
	if strings.TrimSpace(toValue) != "" {
		to, err = time.ParseInLocation(layout, strings.TrimSpace(toValue), location)
		if err != nil {
			return "", "", ErrInvalidInput
		}
	}
	if to.Before(from) || to.Sub(from) > 30*24*time.Hour {
		return "", "", ErrInvalidInput
	}
	return from.Format(layout), to.Format(layout), nil
}

func (c *Client) get(ctx context.Context, credentials Credentials, path string, query url.Values, target any) error {
	credentials, err := validCredentials(credentials)
	if err != nil {
		return err
	}
	token, err := c.accessToken(ctx, credentials, false)
	if err != nil {
		return err
	}
	return c.getWithToken(ctx, credentials, token, path, query, target)
}

func (c *Client) getWithToken(ctx context.Context, credentials Credentials, token, path string, query url.Values, target any) error {
	endpoint := apiEndpoint + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ErrInvalidInput
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Retailer", credentials.Retailer)
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	if err := responseError(response.StatusCode); err != nil {
		if errors.Is(err, ErrCredentials) {
			c.discardToken(credentials, token)
		}
		return err
	}
	return decodeBounded(response.Body, target)
}

func (c *Client) accessToken(ctx context.Context, credentials Credentials, fresh bool) (string, error) {
	credentials, err := validCredentials(credentials)
	if err != nil {
		return "", err
	}
	key := credentialKey(credentials)
	now := c.now()
	c.mu.Lock()
	entry, ok := c.tokens[key]
	if !fresh && ok && now.Before(entry.expiresAt) {
		entry.usedAt = now
		c.tokens[key] = entry
		c.mu.Unlock()
		return entry.value, nil
	}
	c.mu.Unlock()

	form := url.Values{
		"scopes":        {"PublicApi.Access"},
		"grant_type":    {"client_credentials"},
		"client_id":     {credentials.ClientID},
		"client_secret": {credentials.ClientSecret},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", ErrInvalidInput
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return "", ErrCredentials
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", ErrUnavailable
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := decodeBounded(response.Body, &token); err != nil || strings.TrimSpace(token.AccessToken) == "" || token.ExpiresIn <= 0 {
		return "", ErrUnavailable
	}
	token.AccessToken = strings.TrimSpace(token.AccessToken)
	expiresAt := now.Add(time.Duration(token.ExpiresIn) * time.Second)
	if token.ExpiresIn > 120 {
		expiresAt = expiresAt.Add(-time.Minute)
	}
	c.mu.Lock()
	if len(c.tokens) >= maxCacheSize {
		var oldestKey [32]byte
		var oldestTime time.Time
		for candidate, cached := range c.tokens {
			if oldestTime.IsZero() || cached.usedAt.Before(oldestTime) {
				oldestKey, oldestTime = candidate, cached.usedAt
			}
		}
		delete(c.tokens, oldestKey)
	}
	c.tokens[key] = cachedToken{value: token.AccessToken, expiresAt: expiresAt, usedAt: now}
	c.mu.Unlock()
	return token.AccessToken, nil
}

func (c *Client) discardToken(credentials Credentials, token string) {
	key := credentialKey(credentials)
	c.mu.Lock()
	if entry, ok := c.tokens[key]; ok && entry.value == token {
		delete(c.tokens, key)
	}
	c.mu.Unlock()
}

func validCredentials(credentials Credentials) (Credentials, error) {
	credentials.Retailer = strings.TrimSpace(credentials.Retailer)
	credentials.ClientID = strings.TrimSpace(credentials.ClientID)
	credentials.ClientSecret = strings.TrimSpace(credentials.ClientSecret)
	if credentials.Retailer == "" || credentials.ClientID == "" || credentials.ClientSecret == "" ||
		credentials.RetailerID < 0 ||
		len(credentials.Retailer) > 255 || len(credentials.ClientID) > 255 || len(credentials.ClientSecret) > 2048 ||
		hasControl(credentials.Retailer) || hasControl(credentials.ClientID) || hasControl(credentials.ClientSecret) {
		return Credentials{}, ErrCredentials
	}
	return credentials, nil
}

func credentialKey(credentials Credentials) [32]byte {
	return sha256.Sum256([]byte(credentials.Retailer + "\x00" + credentials.ClientID + "\x00" + credentials.ClientSecret))
}

func responseError(status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ErrCredentials
	case status == http.StatusNotFound:
		return ErrNotFound
	case status < 200 || status >= 300:
		return ErrUnavailable
	default:
		return nil
	}
}

func decodeBounded(reader io.Reader, target any) error {
	data, err := io.ReadAll(io.LimitReader(reader, responseLimit+1))
	if err != nil || len(data) > responseLimit {
		return ErrUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(target); err != nil {
		return ErrUnavailable
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return ErrUnavailable
	}
	return nil
}

func safeScalar(raw json.RawMessage) string {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return safeField(text, 80)
	}
	var number json.Number
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&number) == nil {
		return number.String()
	}
	return ""
}

func safeField(value string, limit int) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > limit || hasControl(value) {
		return ""
	}
	return value
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
