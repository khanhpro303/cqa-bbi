package pkg

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Session cache — in-memory, scoped to the Cloudify database and login
// ---------------------------------------------------------------------------

var (
	cloudifySessionCache   = make(map[cloudifySessionKey]*cloudifySessionEntry)
	cloudifySessionCacheMu sync.Mutex
)

type cloudifySessionKey struct {
	baseURL    string
	database   string
	login      string
	scope      string
	credential [sha256.Size]byte
}

type cloudifySessionEntry struct {
	Cookie    string // raw "session_id=<value>" cookie header
	ExpiresAt time.Time
}

// ---------------------------------------------------------------------------
// CloudifyClient
// ---------------------------------------------------------------------------

// CloudifyClient performs authenticated calls to the Cloudify ERP REST API.
// Authentication uses JSON-RPC session cookies (Odoo-compatible).
// Session is cached for 30 minutes to avoid repeated logins.
type CloudifyClient struct {
	BaseURL  string // e.g., "https://bbiapi.cloudify.vn"
	DB       string // Cloudify database name, e.g., "demobienla"
	Login    string // e.g., "bien.la@cloudify.vn"
	Password string

	// SessionScope isolates sessions for callers performing financial writes.
	// When set, a credential change also forces fresh authentication.
	SessionScope string
}

func (c *CloudifyClient) cacheKey() cloudifySessionKey {
	key := cloudifySessionKey{baseURL: c.BaseURL, database: c.DB, login: c.Login, scope: c.SessionScope}
	if c.SessionScope != "" {
		key.credential = sha256.Sum256([]byte(c.Password))
	}
	return key
}

func (c *CloudifyClient) getDataBaseURL() string {
	baseURL := strings.TrimRight(c.BaseURL, "/")
	if strings.Contains(baseURL, "bbiapi.cloudify.vn") {
		return strings.Replace(baseURL, "bbiapi.cloudify.vn", "bbi.cloudify.vn", 1)
	}
	return baseURL
}

// getSession returns a valid session cookie string, re-authenticating if expired.
func (c *CloudifyClient) getSession() (string, error) {
	return c.getSessionContext(context.Background())
}

func (c *CloudifyClient) getSessionContext(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	key := c.cacheKey()

	cloudifySessionCacheMu.Lock()
	entry, ok := cloudifySessionCache[key]
	cloudifySessionCacheMu.Unlock()

	if ok && time.Now().Before(entry.ExpiresAt) {
		return entry.Cookie, nil
	}

	cookie, err := c.authenticateContext(ctx)
	if err != nil {
		return "", err
	}

	cloudifySessionCacheMu.Lock()
	cloudifySessionCache[key] = &cloudifySessionEntry{
		Cookie:    cookie,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}
	cloudifySessionCacheMu.Unlock()

	return cookie, nil
}

// InvalidateSession removes the cached session for this client (forces re-auth on next call).
func (c *CloudifyClient) InvalidateSession() {
	cloudifySessionCacheMu.Lock()
	delete(cloudifySessionCache, c.cacheKey())
	cloudifySessionCacheMu.Unlock()
}

// ---------------------------------------------------------------------------
// Authentication
// ---------------------------------------------------------------------------

type cloudifyJSONRPCRequest struct {
	JSONRPC string                 `json:"jsonrpc"`
	Method  string                 `json:"method"`
	Params  map[string]interface{} `json:"params"`
}

type cloudifyJSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

// authenticate performs JSON-RPC POST to /web/session/authenticate and returns
// the "session_id=<value>" cookie string.
func (c *CloudifyClient) authenticate() (string, error) {
	return c.authenticateContext(context.Background())
}

func (c *CloudifyClient) authenticateContext(ctx context.Context) (string, error) {
	authURL := strings.TrimRight(c.BaseURL, "/") + "/web/session/authenticate"

	payload := cloudifyJSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "call",
		Params: map[string]interface{}{
			"db":       c.DB,
			"login":    c.Login,
			"password": c.Password,
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal auth request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("create auth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := cloudifyHTTPClient(15*time.Second, false)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("auth HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	var rpcResp cloudifyJSONRPCResponse
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return "", fmt.Errorf("decode auth response: %w", err)
	}

	if rpcResp.Error != nil {
		msg := rpcResp.Error.Message
		if rpcResp.Error.Data.Message != "" {
			msg = rpcResp.Error.Data.Message
		}
		return "", fmt.Errorf("cloudify auth error: %s", msg)
	}

	// uid=false means wrong credentials in Odoo-based systems
	var result struct {
		UID       interface{} `json:"uid"`
		SessionID string      `json:"session_id"`
	}
	if err := json.Unmarshal(rpcResp.Result, &result); err != nil {
		return "", fmt.Errorf("decode auth result: %w", err)
	}

	if b, isBool := result.UID.(bool); isBool && !b {
		return "", fmt.Errorf("cloudify authentication failed: invalid credentials (uid=false)")
	}
	if result.UID == nil {
		return "", fmt.Errorf("cloudify authentication failed: null uid in response")
	}

	// Prefer Set-Cookie header (authoritative)
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "session_id" {
			return "session_id=" + cookie.Value, nil
		}
	}

	// Fallback: session_id from JSON body
	if result.SessionID != "" {
		return "session_id=" + result.SessionID, nil
	}

	return "", fmt.Errorf("no session_id found in Cloudify auth response")
}

// TestConnection authenticates and immediately returns — useful for validating credentials.
func (c *CloudifyClient) TestConnection() error {
	_, err := c.authenticate()
	return err
}

// ---------------------------------------------------------------------------
// REST API helpers
// ---------------------------------------------------------------------------

// restSearch performs GET /rest_api/private/<endpoint> with the session cookie.
// It retries once if the session has expired (401/403).
func (c *CloudifyClient) restSearch(endpoint string, params map[string]string) ([]map[string]interface{}, error) {
	return c.restSearchContext(context.Background(), endpoint, params)
}

func (c *CloudifyClient) restSearchContext(ctx context.Context, endpoint string, params map[string]string) ([]map[string]interface{}, error) {
	session, err := c.getSessionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}

	data, statusCode, err := c.doRESTGet(ctx, endpoint, params, session)
	if err != nil {
		return nil, err
	}

	// Session expired → invalidate cache and retry once
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		c.InvalidateSession()
		session, err = c.getSessionContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("re-authenticate after session expiry: %w", err)
		}
		data, _, err = c.doRESTGet(ctx, endpoint, params, session)
		if err != nil {
			return nil, err
		}
	}

	return data, nil
}

func (c *CloudifyClient) doRESTGet(ctx context.Context, endpoint string, params map[string]string, session string) ([]map[string]interface{}, int, error) {
	baseURL := c.getDataBaseURL()
	apiURL := fmt.Sprintf("%s/rest_api/private/%s", baseURL, endpoint)

	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}

	q := req.URL.Query()
	if c.DB != "" {
		q.Set("db", c.DB)
	}
	if session != "" {
		sessionID := strings.TrimPrefix(session, "session_id=")
		q.Set("session_id", sessionID)
	}
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Cookie", session)
	req.Header.Set("Content-Type", "application/json")

	httpClient := cloudifyHTTPClient(5*time.Minute, false)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("Cloudify API request to %s failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, resp.StatusCode, nil // caller handles retry
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 400 {
		preview := string(bodyBytes)
		if len(preview) > 300 {
			preview = preview[:300]
		}
		return nil, resp.StatusCode, fmt.Errorf("Cloudify returned HTTP %d: %s", resp.StatusCode, preview)
	}

	// Try parsing as JSON array directly
	var result []map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &result); err == nil {
		return result, resp.StatusCode, nil
	}

	// Try wrapped object: {"data": [...]} or {"result": [...]} or {"records": [...]}
	var wrapped struct {
		Data    []map[string]interface{} `json:"data"`
		Result  []map[string]interface{} `json:"result"`
		Records []map[string]interface{} `json:"records"`
	}
	if err := json.Unmarshal(bodyBytes, &wrapped); err == nil {
		if wrapped.Data != nil {
			return wrapped.Data, resp.StatusCode, nil
		}
		if wrapped.Result != nil {
			return wrapped.Result, resp.StatusCode, nil
		}
		if wrapped.Records != nil {
			return wrapped.Records, resp.StatusCode, nil
		}
	}

	preview := string(bodyBytes)
	if len(preview) > 200 {
		preview = preview[:200]
	}
	return nil, resp.StatusCode, fmt.Errorf("unexpected Cloudify response format: %s", preview)
}

// ---------------------------------------------------------------------------
// Public search methods
// ---------------------------------------------------------------------------

// SearchProducts queries /rest_api/private/product/search
func (c *CloudifyClient) SearchProducts(search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearch("product/search", map[string]string{
		"keyword": search,
		"limit":   fmt.Sprintf("%d", limit),
	})
}

// SearchInventory queries /rest_api/private/inventory_receipt/search
func (c *CloudifyClient) SearchInventory(search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearch("inventory_receipt/search", map[string]string{
		"keyword": search,
		"limit":   fmt.Sprintf("%d", limit),
	})
}

// SearchSaleDocuments queries /rest_api/private/sale_document/search
// partnerID optionally scopes results to a specific customer.
func (c *CloudifyClient) SearchSaleDocuments(partnerID, search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearch("sale_document/search", map[string]string{
		"partner_id": partnerID,
		"keyword":    search,
		"limit":      fmt.Sprintf("%d", limit),
	})
}

// SearchPartners queries /rest_api/private/partner/search
func (c *CloudifyClient) SearchPartners(search string, limit int) ([]map[string]interface{}, error) {
	return c.SearchPartnersContext(context.Background(), search, limit)
}

// SearchPartnersContext is SearchPartners under the caller's deadline.
func (c *CloudifyClient) SearchPartnersContext(ctx context.Context, search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearchContext(ctx, "partner/search", map[string]string{
		"keyword": search,
		"limit":   fmt.Sprintf("%d", limit),
	})
}

// SearchPartnerLedger queries /rest_api/private/partner_ledger/search
// partnerID optionally scopes debt data to a specific customer.
func (c *CloudifyClient) SearchPartnerLedger(partnerID, search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearch("partner_ledger/search", map[string]string{
		"partner_id": partnerID,
		"keyword":    search,
		"limit":      fmt.Sprintf("%d", limit),
	})
}

// SearchPurchaseDocuments queries /rest_api/private/purchase_document/search
func (c *CloudifyClient) SearchPurchaseDocuments(search string, limit int) ([]map[string]interface{}, error) {
	return c.restSearch("purchase_document/search", map[string]string{
		"keyword": search,
		"limit":   fmt.Sprintf("%d", limit),
	})
}

// SearchCustomEndpoint queries a custom endpoint under /rest_api/private/
func (c *CloudifyClient) SearchCustomEndpoint(endpoint string, params map[string]string) ([]map[string]interface{}, error) {
	return c.restSearchPost(endpoint, params)
}

func (c *CloudifyClient) restSearchPost(endpoint string, params map[string]string) ([]map[string]interface{}, error) {
	return c.SearchCustomEndpointContext(context.Background(), endpoint, params)
}

// SearchCustomEndpointContext runs a POST search with query parameters.
func (c *CloudifyClient) SearchCustomEndpointContext(ctx context.Context, endpoint string, params map[string]string) ([]map[string]interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session, err := c.getSession()
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}

	data, statusCode, err := c.doRESTPost(ctx, endpoint, params, session)
	if err != nil {
		return nil, err
	}

	// Session expired → invalidate cache and retry once
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		c.InvalidateSession()
		session, err = c.getSession()
		if err != nil {
			return nil, fmt.Errorf("re-authenticate after session expiry: %w", err)
		}
		data, statusCode, err = c.doRESTPost(ctx, endpoint, params, session)
		if err != nil {
			return nil, err
		}
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			return nil, fmt.Errorf("Cloudify refused authorization for %s after re-authentication", endpoint)
		}
	}

	return data, nil
}

func (c *CloudifyClient) doRESTPost(ctx context.Context, endpoint string, params map[string]string, session string) ([]map[string]interface{}, int, error) {
	baseURL := strings.TrimRight(c.BaseURL, "/")
	apiURL := fmt.Sprintf("%s/rest_api/private/%s", baseURL, endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}

	q := req.URL.Query()
	if c.DB != "" {
		q.Set("db", c.DB)
	}
	if session != "" {
		sessionID := strings.TrimPrefix(session, "session_id=")
		q.Set("session_id", sessionID)
	}
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	req.URL.RawQuery = q.Encode()

	req.Header.Set("Cookie", session)

	httpClient := cloudifyHTTPClient(10*time.Minute, false)
	resp, err := httpClient.Do(req)
	if err != nil {
		if requestErr, ok := err.(*url.Error); ok {
			err = requestErr.Err
		}
		return nil, 0, fmt.Errorf("Cloudify API request to %s failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, resp.StatusCode, nil
	}

	respBodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 400 {
		preview := string(respBodyBytes)
		if len(preview) > 300 {
			preview = preview[:300]
		}
		return nil, resp.StatusCode, fmt.Errorf("Cloudify returned HTTP %d: %s", resp.StatusCode, preview)
	}

	var result []map[string]interface{}
	if err := json.Unmarshal(respBodyBytes, &result); err == nil {
		return result, resp.StatusCode, nil
	}

	var wrapped struct {
		Data    []map[string]interface{} `json:"data"`
		Result  []map[string]interface{} `json:"result"`
		Records []map[string]interface{} `json:"records"`
	}
	if err := json.Unmarshal(respBodyBytes, &wrapped); err == nil {
		if wrapped.Data != nil {
			return wrapped.Data, resp.StatusCode, nil
		}
		if wrapped.Result != nil {
			return wrapped.Result, resp.StatusCode, nil
		}
		if wrapped.Records != nil {
			return wrapped.Records, resp.StatusCode, nil
		}
	}

	preview := string(respBodyBytes)
	if len(preview) > 200 {
		preview = preview[:200]
	}
	return nil, resp.StatusCode, fmt.Errorf("unexpected Cloudify response format: %s", preview)
}

// SearchCustomEndpointWithBody queries a custom endpoint under /rest_api/private/ with a JSON body
func (c *CloudifyClient) SearchCustomEndpointWithBody(endpoint string, body interface{}) ([]map[string]interface{}, error) {
	return c.restSearchPostWithBody(endpoint, body)
}

func (c *CloudifyClient) restSearchPostWithBody(endpoint string, body interface{}) ([]map[string]interface{}, error) {
	session, err := c.getSession()
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}

	data, statusCode, err := c.doRESTPostWithBody(endpoint, body, session)
	if err != nil {
		return nil, err
	}

	// Session expired → invalidate cache and retry once
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		c.InvalidateSession()
		session, err = c.getSession()
		if err != nil {
			return nil, fmt.Errorf("re-authenticate after session expiry: %w", err)
		}
		data, _, err = c.doRESTPostWithBody(endpoint, body, session)
		if err != nil {
			return nil, err
		}
	}

	return data, nil
}

func (c *CloudifyClient) searchCustomEndpointWithBodyContext(ctx context.Context, endpoint string, body interface{}) ([]map[string]interface{}, error) {
	return c.SearchCustomEndpointWithBodyContext(ctx, endpoint, body)
}

// SearchCustomEndpointWithBodyContext runs a JSON-body search with cancellation
// across authentication and the ERP request.
func (c *CloudifyClient) SearchCustomEndpointWithBodyContext(ctx context.Context, endpoint string, body interface{}) ([]map[string]interface{}, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session, err := c.getSessionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, statusCode, err := c.doRESTPostWithBodyContext(ctx, endpoint, body, session)
	if err != nil {
		return nil, err
	}
	if statusCode != http.StatusUnauthorized && statusCode != http.StatusForbidden {
		return data, nil
	}

	c.InvalidateSession()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session, err = c.getSessionContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("re-authenticate after session expiry: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, statusCode, err = c.doRESTPostWithBodyContext(ctx, endpoint, body, session)
	if err != nil {
		return nil, err
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
		return nil, fmt.Errorf("Cloudify refused authorization for %s after re-authentication", endpoint)
	}
	return data, nil
}

func (c *CloudifyClient) doRESTPostWithBody(endpoint string, body interface{}, session string) ([]map[string]interface{}, int, error) {
	return c.doRESTPostWithBodyContext(context.Background(), endpoint, body, session)
}

const CloudifyExportSlipEndpoint = "xuatkho/search"

func (c *CloudifyClient) doRESTPostWithBodyContext(ctx context.Context, endpoint string, body interface{}, session string) ([]map[string]interface{}, int, error) {
	baseURL := strings.TrimRight(c.BaseURL, "/")
	apiURL := fmt.Sprintf("%s/rest_api/private/%s", baseURL, endpoint)

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}

	q := req.URL.Query()
	if c.DB != "" {
		q.Set("db", c.DB)
	}
	if session != "" {
		sessionID := strings.TrimPrefix(session, "session_id=")
		q.Set("session_id", sessionID)
	}
	req.URL.RawQuery = q.Encode()

	req.Header.Set("Cookie", session)
	req.Header.Set("Content-Type", "application/json")

	httpClient := cloudifyHTTPClient(10*time.Minute, false)
	resp, err := httpClient.Do(req)
	if err != nil {
		if requestErr, ok := err.(*url.Error); ok {
			err = requestErr.Err
		}
		return nil, 0, fmt.Errorf("Cloudify API request to %s failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, resp.StatusCode, nil
	}

	var bodyReader io.Reader = resp.Body
	const maxExportSlipBody = 32 << 20
	if endpoint == CloudifyExportSlipEndpoint {
		bodyReader = io.LimitReader(bodyReader, maxExportSlipBody+1)
	}
	respBodyBytes, err := io.ReadAll(bodyReader)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}
	if endpoint == CloudifyExportSlipEndpoint && len(respBodyBytes) > maxExportSlipBody {
		return nil, resp.StatusCode, fmt.Errorf("Cloudify export slip response exceeded %d bytes", maxExportSlipBody)
	}

	if resp.StatusCode >= 400 {
		if endpoint == CloudifyExportSlipEndpoint {
			return nil, resp.StatusCode, fmt.Errorf("Cloudify export slip search returned HTTP %d", resp.StatusCode)
		}
		preview := string(respBodyBytes)
		if len(preview) > 300 {
			preview = preview[:300]
		}
		return nil, resp.StatusCode, fmt.Errorf("Cloudify returned HTTP %d: %s", resp.StatusCode, preview)
	}

	var result []map[string]interface{}
	if err := json.Unmarshal(respBodyBytes, &result); err == nil {
		return result, resp.StatusCode, nil
	}

	var wrapped struct {
		Code    json.RawMessage          `json:"code"`
		Data    []map[string]interface{} `json:"data"`
		Result  []map[string]interface{} `json:"result"`
		Records []map[string]interface{} `json:"records"`
	}
	if err := json.Unmarshal(respBodyBytes, &wrapped); err == nil {
		if endpoint == CloudifyExportSlipEndpoint && len(wrapped.Code) > 0 {
			code, err := strconv.Atoi(strings.Trim(string(wrapped.Code), `"`))
			if err != nil || code != http.StatusOK {
				return nil, resp.StatusCode, fmt.Errorf("Cloudify export slip search returned an ERP error")
			}
		}
		if wrapped.Data != nil {
			return wrapped.Data, resp.StatusCode, nil
		}
		if wrapped.Result != nil {
			return wrapped.Result, resp.StatusCode, nil
		}
		if wrapped.Records != nil {
			return wrapped.Records, resp.StatusCode, nil
		}
	}

	if endpoint == CloudifyExportSlipEndpoint {
		return nil, resp.StatusCode, fmt.Errorf("unexpected Cloudify export slip response format")
	}
	preview := string(respBodyBytes)
	if len(preview) > 200 {
		preview = preview[:200]
	}
	return nil, resp.StatusCode, fmt.Errorf("unexpected Cloudify response format: %s", preview)
}
