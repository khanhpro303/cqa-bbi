package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	zaloAPIBaseV2 = "https://openapi.zalo.me/v2.0/oa"
	zaloAPIBaseV3 = "https://openapi.zalo.me/v3.0/oa"
	zaloOAuthURL  = "https://oauth.zaloapp.com/v4/oa/access_token"

	// zaloMaxTextRunes is the conservative per-message text cap. Zalo OA rejects
	// over-long text payloads with HTTP 200 + a non-zero error code (e.g. a long
	// stock breakdown across 30+ variants), so plain-text replies are split into
	// ordered chunks before sending. Kept under the documented /message/cs limit
	// with margin so a single under-cap GMF group message is never rejected.
	zaloMaxTextRunes = 1800
)

// ChunkText is the exported entry point to the package's rune-safe, newline-
// preferring splitter so other packages (e.g. notifications/telegram) can reuse
// the same well-tested chunking instead of byte-truncating long messages.
func ChunkText(text string, maxRunes int) []string {
	return chunkMessageText(text, maxRunes)
}

// chunkMessageText splits text into ordered pieces, each at most maxRunes long,
// preferring to break on newline boundaries so a stock breakdown stays readable.
// A single line longer than the cap is hard-split on rune boundaries so a chunk
// is never emitted that exceeds maxRunes and never cuts a multibyte rune.
func chunkMessageText(text string, maxRunes int) []string {
	if maxRunes <= 0 || utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}

	var chunks []string
	var b strings.Builder
	bRunes := 0
	flush := func() {
		if b.Len() > 0 {
			chunks = append(chunks, b.String())
			b.Reset()
			bRunes = 0
		}
	}

	for _, line := range strings.Split(text, "\n") {
		lineRunes := utf8.RuneCountInString(line)
		if lineRunes > maxRunes {
			flush()
			runes := []rune(line)
			for len(runes) > 0 {
				n := maxRunes
				if n > len(runes) {
					n = len(runes)
				}
				chunks = append(chunks, string(runes[:n]))
				runes = runes[n:]
			}
			continue
		}

		need := lineRunes
		if bRunes > 0 {
			need++ // rejoined '\n'
		}
		if bRunes+need > maxRunes {
			flush()
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
			bRunes++
		}
		b.WriteString(line)
		bRunes += lineRunes
	}
	flush()
	return chunks
}

// ZaloOACredentials holds the credentials needed for Zalo OA API.
type ZaloOACredentials struct {
	AppID        string `json:"app_id"`
	AppSecret    string `json:"app_secret"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	OAId         string `json:"oa_id"`
}

// ErrZaloReauthRequired marks a refresh token Zalo rejected (expired, revoked
// or already rotated). Only a fresh OAuth grant ("Kết nối lại") recovers it.
var ErrZaloReauthRequired = errors.New("refresh token Zalo không còn hợp lệ — vào Kênh → Kết nối lại để cấp quyền OAuth mới")

// ZaloTokenPair is one access/refresh token pair issued by Zalo OAuth.
type ZaloTokenPair struct {
	AccessToken  string
	RefreshToken string
}

// ZaloRefreshExchange trades a refresh token for a new pair at Zalo OAuth.
type ZaloRefreshExchange func(ctx context.Context, refreshToken string) (ZaloTokenPair, error)

// ZaloTokenStore owns the persisted tokens of one OA channel. Zalo refresh
// tokens are single-use, and many short-lived adapters (sync, webhook worker,
// CRM/ERP handlers) share one channel, so rotation must go through the store:
// it serializes rotation and, when another adapter already replaced
// staleAccessToken, returns the persisted pair instead of spending the
// (already consumed) refresh token again.
type ZaloTokenStore interface {
	Rotate(ctx context.Context, staleAccessToken string, exchange ZaloRefreshExchange) (ZaloTokenPair, error)
}

type ZaloOAAdapter struct {
	creds      ZaloOACredentials
	client     *http.Client
	mu         sync.Mutex
	tokenStore ZaloTokenStore
	onSent     func(ctx context.Context, msg SentMessage)
}

// SentMessage describes one message the OA delivered through the API, as
// reported to the observer set with SetSentObserver. Exactly one of UserID and
// GroupID is set. MessageID is Zalo's id for the message (empty when the API
// response did not include one).
type SentMessage struct {
	UserID      string
	GroupID     string
	MessageID   string
	Text        string
	ContentType string // "text" or "template"
	SentAt      time.Time
}

// SetSentObserver registers fn to be called after every successful send. The
// observer runs on the sending goroutine, so it must return quickly and must
// never fail the send; it receives the caller's context.
func (z *ZaloOAAdapter) SetSentObserver(fn func(ctx context.Context, msg SentMessage)) {
	z.onSent = fn
}

// notifySent reports a delivered payload to the observer, if any.
func (z *ZaloOAAdapter) notifySent(ctx context.Context, payload, result map[string]interface{}) {
	if z.onSent == nil {
		return
	}
	msg := sentMessageFromPayload(payload, result)
	if msg.UserID == "" && msg.GroupID == "" {
		return
	}
	z.onSent(ctx, msg)
}

// sentMessageFromPayload extracts recipient, text and Zalo message id from a
// send payload and its API response. Template payloads keep their JSON as text
// so the transcript still shows what was sent.
func sentMessageFromPayload(payload, result map[string]interface{}) SentMessage {
	msg := SentMessage{ContentType: "text", SentAt: time.Now()}
	if r, ok := payload["recipient"].(map[string]interface{}); ok {
		msg.UserID, _ = r["user_id"].(string)
		msg.GroupID, _ = r["group_id"].(string)
	}
	if m, ok := payload["message"].(map[string]interface{}); ok {
		if text, ok := m["text"].(string); ok {
			msg.Text = text
		} else if att, ok := m["attachment"]; ok {
			msg.ContentType = "template"
			if b, err := json.Marshal(att); err == nil {
				msg.Text = string(b)
			}
		}
	}
	if data, ok := result["data"].(map[string]interface{}); ok {
		switch id := data["message_id"].(type) {
		case string:
			msg.MessageID = id
		case float64:
			msg.MessageID = fmt.Sprintf("%.0f", id)
		}
	}
	return msg
}

func NewZaloOAAdapter(creds ZaloOACredentials) *ZaloOAAdapter {
	return &ZaloOAAdapter{
		creds:  creds,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// SetTokenStore routes token rotation through store so rotated tokens are
// persisted and shared with every other adapter of the same channel.
func (z *ZaloOAAdapter) SetTokenStore(store ZaloTokenStore) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.tokenStore = store
}

// refreshToken rotates the adapter's tokens after Zalo rejected the current
// access token, via the token store when one is attached.
func (z *ZaloOAAdapter) refreshToken(ctx context.Context) error {
	z.mu.Lock()
	defer z.mu.Unlock()

	var pair ZaloTokenPair
	var err error
	if z.tokenStore != nil {
		pair, err = z.tokenStore.Rotate(ctx, z.creds.AccessToken, z.exchangeRefreshToken)
	} else {
		pair, err = z.exchangeRefreshToken(ctx, z.creds.RefreshToken)
	}
	if err != nil {
		return err
	}

	z.creds.AccessToken = pair.AccessToken
	z.creds.RefreshToken = pair.RefreshToken
	return nil
}

// exchangeRefreshToken calls Zalo OAuth to swap refreshToken for a new pair.
// It holds no adapter state, so a token store may call it while locked.
func (z *ZaloOAAdapter) exchangeRefreshToken(ctx context.Context, refreshToken string) (ZaloTokenPair, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return ZaloTokenPair{}, fmt.Errorf("zalo token refresh: empty refresh token: %w", ErrZaloReauthRequired)
	}

	form := url.Values{
		"refresh_token": {refreshToken},
		"app_id":        {z.creds.AppID},
		"grant_type":    {"refresh_token"},
	}

	req, err := http.NewRequestWithContext(ctx, "POST", zaloOAuthURL, nil)
	if err != nil {
		return ZaloTokenPair{}, fmt.Errorf("create zalo token refresh request: %w", err)
	}
	req.URL.RawQuery = form.Encode()
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("secret_key", z.creds.AppSecret)

	resp, err := z.client.Do(req)
	if err != nil {
		return ZaloTokenPair{}, fmt.Errorf("zalo token refresh request failed: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Error        int    `json:"error"`
		Message      string `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return ZaloTokenPair{}, fmt.Errorf("zalo token refresh decode failed: %w", err)
	}
	if result.Error != 0 {
		return ZaloTokenPair{}, fmt.Errorf("zalo token refresh error %d: %s: %w", result.Error, result.Message, ErrZaloReauthRequired)
	}
	if result.AccessToken == "" || result.RefreshToken == "" {
		return ZaloTokenPair{}, fmt.Errorf("zalo token refresh returned an empty token pair")
	}

	return ZaloTokenPair{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken}, nil
}

// doRequest makes an authenticated Zalo API request with auto-retry on token expiry.
func (z *ZaloOAAdapter) doRequest(ctx context.Context, method, apiURL string, params map[string]interface{}) (map[string]interface{}, error) {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, apiURL, nil)
		if err != nil {
			return nil, fmt.Errorf("create zalo api request: %w", err)
		}

		// Zalo API: params go as JSON-encoded `data` query param
		if params != nil {
			q := req.URL.Query()
			paramsJSON, _ := json.Marshal(params)
			q.Set("data", string(paramsJSON))
			req.URL.RawQuery = q.Encode()
		}

		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		req.Header["access_token"] = []string{token}

		resp, err := z.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("zalo api request failed: %w", err)
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("zalo api read body failed: %w", err)
		}

		log.Printf("[zalo] API %s: status=%d len=%d", apiURL, resp.StatusCode, len(body))

		var result map[string]interface{}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("zalo api decode failed: %w", err)
		}

		// Check for token expired error (error=-216)
		if errCode, ok := result["error"].(float64); ok && errCode == -216 && attempt == 0 {
			z.mu.Lock()
			currentToken := z.creds.AccessToken
			z.mu.Unlock()

			if currentToken == token {
				if refreshErr := z.refreshToken(ctx); refreshErr != nil {
					return nil, fmt.Errorf("token refresh failed: %w", refreshErr)
				}
			}
			// The refresh can wait on another replica: ask the caller's
			// pre-send check again before the request goes out a second time.
			if err := recheckBeforeResend(ctx); err != nil {
				return nil, err
			}
			continue
		}

		if errCode, ok := result["error"].(float64); ok && errCode != 0 {
			msg, _ := result["message"].(string)
			return nil, &ZaloAPIError{Code: int(errCode), Message: msg}
		}

		return result, nil
	}
	return nil, fmt.Errorf("zalo api failed after retry")
}

// zaloQuotaErrorCode is Zalo's "Your OA reached limit call api" error.
const zaloQuotaErrorCode = -32

// ZaloAPIError is a Zalo OpenAPI application error: HTTP 200 with a non-zero
// "error" field.
type ZaloAPIError struct {
	Code    int
	Message string
}

func (e *ZaloAPIError) Error() string {
	return fmt.Sprintf("zalo api error %d: %s", e.Code, e.Message)
}

// zaloJSONAPIError preserves the JSON adapter's error text while exposing the
// explicit Zalo rejection to callers that distinguish it from transport errors.
type zaloJSONAPIError struct{ rejection *ZaloAPIError }

func (e *zaloJSONAPIError) Error() string {
	return fmt.Sprintf("zalo api json error %d: %s", e.rejection.Code, e.rejection.Message)
}

func (e *zaloJSONAPIError) Unwrap() error { return e.rejection }

// ZaloUploadError is Zalo refusing a file. It is no ZaloAPIError: what callers
// do on one is meant for a refused message.
type ZaloUploadError struct{ Rejection ZaloAPIError }

func (e *ZaloUploadError) Error() string { return e.Rejection.Error() }

// IsZaloQuotaError reports whether err is Zalo saying the OA used up its API
// call quota. Further calls fail the same way until the quota resets.
func IsZaloQuotaError(err error) bool {
	var apiErr *ZaloAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Code == zaloQuotaErrorCode || strings.Contains(strings.ToLower(apiErr.Message), "reached limit call api")
}

func (z *ZaloOAAdapter) FetchRecentConversations(ctx context.Context, since time.Time, limit int) ([]SyncedConversation, error) {
	var conversations []SyncedConversation
	offset := 0
	pageSize := 10 // Zalo max is 10

	for {
		if limit > 0 && len(conversations) >= limit {
			break
		}

		result, err := z.doRequest(ctx, "GET", zaloAPIBaseV2+"/listrecentchat", map[string]interface{}{
			"offset": offset,
			"count":  pageSize,
		})
		if err != nil {
			return conversations, err
		}

		// Zalo response can be {"data": [...]} or {"data": {"data": [...]}}
		data := extractZaloDataArray(result)
		log.Printf("[zalo] extractZaloDataArray returned %d items, result keys: %v, data type: %T", len(data), mapKeys(result), result["data"])
		if len(data) == 0 {
			break
		}

		var pageTimes []time.Time
		for _, item := range data {
			conv, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			// Zalo listrecentchat: src=0 means OA sent (from=OA, to=customer), src=1 means customer sent
			var userID, displayName string
			src, _ := conv["src"].(float64)
			if src == 0 {
				// OA sent last message → customer is "to"
				userID, _ = conv["to_id"].(string)
				displayName, _ = conv["to_display_name"].(string)
			} else {
				// Customer sent last message → customer is "from"
				userID, _ = conv["from_id"].(string)
				displayName, _ = conv["from_display_name"].(string)
			}
			// Never cache Zalo's unverified-user placeholder as a real name.
			displayName = pkg.SanitizeZaloDisplayName(displayName)

			// Parse timestamp (Zalo uses milliseconds)
			var lastMsgAt time.Time
			if ts, ok := conv["time"].(float64); ok {
				lastMsgAt = time.UnixMilli(int64(ts))
			}

			pageTimes = append(pageTimes, lastMsgAt)

			// A conversation whose last message is older than `since` has
			// nothing new to sync; reading its history again only spends the
			// OA's API quota. Conversations without a timestamp are kept.
			if !since.IsZero() && !lastMsgAt.IsZero() && lastMsgAt.Before(since) {
				continue
			}

			conversations = append(conversations, SyncedConversation{
				ExternalID:     userID, // Zalo uses user_id as conversation key
				ExternalUserID: userID,
				CustomerName:   displayName,
				LastMessageAt:  lastMsgAt,
				Metadata:       conv,
			})
		}

		if len(data) < pageSize {
			break
		}
		// listrecentchat is sorted newest first: once a page ends before
		// `since`, every later page is older still.
		if pageReachedSince(pageTimes, since) {
			break
		}
		offset += pageSize
	}

	return conversations, nil
}

func (z *ZaloOAAdapter) FetchMessages(ctx context.Context, conversationID string, since time.Time) ([]SyncedMessage, error) {
	var messages []SyncedMessage
	offset := 0
	pageSize := 10

	for {
		result, err := z.doRequest(ctx, "GET", zaloAPIBaseV2+"/conversation", map[string]interface{}{
			"user_id": conversationID,
			"offset":  offset,
			"count":   pageSize,
		})
		if err != nil {
			return messages, err
		}

		data := extractZaloDataArray(result)
		if len(data) == 0 {
			break
		}

		var pageTimes []time.Time
		for _, item := range data {
			msg, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			var sentAt time.Time
			if ts, ok := msg["time"].(float64); ok {
				sentAt = time.UnixMilli(int64(ts))
			}
			pageTimes = append(pageTimes, sentAt)

			// Messages of the last page may be older than `since`; they are
			// kept and DB dedup drops the ones already stored.

			msgID := fmt.Sprintf("%v", msg["message_id"])
			content, _ := msg["message"].(string)
			senderType := "customer"
			senderName := ""

			if src, ok := msg["src"].(float64); ok && src == 0 {
				senderType = "agent"
				senderName = "OA"
			}
			if from, ok := msg["from_display_name"].(string); ok && senderType == "customer" {
				// Never cache Zalo's unverified-user placeholder as a real name.
				senderName = pkg.SanitizeZaloDisplayName(from)
			}

			syncedMsg := SyncedMessage{
				ExternalID:  msgID,
				SenderType:  senderType,
				SenderName:  senderName,
				Content:     content,
				ContentType: "text",
				SentAt:      sentAt,
				RawData:     normalizeZaloOAReply(msg),
			}

			// Check for attachments (image, file, sticker, gif, etc.)
			if msgType, ok := msg["type"].(string); ok && msgType != "text" {
				syncedMsg.ContentType = msgType

				// Extract attachment URL from Zalo message
				aURL := ""
				aName := ""
				if u, ok := msg["url"].(string); ok && u != "" {
					aURL = u
				} else if u, ok := msg["thumb"].(string); ok && u != "" {
					aURL = u
				}
				// For file type: check links array
				if links, ok := msg["links"].([]interface{}); ok && len(links) > 0 {
					if link, ok := links[0].(map[string]interface{}); ok {
						if u, ok := link["url"].(string); ok {
							aURL = u
						}
						if n, ok := link["name"].(string); ok {
							aName = n
						}
					}
				}
				if aURL != "" {
					if aName == "" {
						aName = fmt.Sprintf("%s-%s", msgType, msgID)
					}
					syncedMsg.Attachments = append(syncedMsg.Attachments, Attachment{
						Type: msgType,
						URL:  aURL,
						Name: aName,
					})
				}
			}

			messages = append(messages, syncedMsg)
		}

		if len(data) < pageSize {
			break
		}
		// Each sync used to page through the whole conversation history,
		// which exhausted the OA's daily API quota ("reached limit call
		// api"). Stop once a newest-first page reaches messages older than
		// `since`: everything after it is already stored.
		if pageReachedSince(pageTimes, since) {
			break
		}
		offset += pageSize
	}

	return messages, nil
}

// normalizeZaloOAReply keeps the native OA history payload and adds the same
// small, channel-independent reply reference used by live webhook messages.
// Content is resolved from the conversation transcript when a bot needs it,
// so Zalo's untrusted preview never becomes canonical chat text.
func normalizeZaloOAReply(message map[string]interface{}) map[string]interface{} {
	delete(message, "zalo_reply")
	quoteID, _ := message["quote_msg_id"].(string)
	quoteID = strings.TrimSpace(quoteID)
	if quoteID == "" || len(quoteID) > 255 || strings.ContainsAny(quoteID, "<>\t\r\n ") {
		return message
	}
	message["zalo_reply"] = map[string]interface{}{"message_id": quoteID}
	return message
}

// pageReachedSince reports whether a page of Zalo results proves that later
// pages hold only items older than since. It requires the page to be ordered
// newest first (first timestamp >= last) so that an unexpected oldest-first
// order falls back to reading every page instead of skipping new messages.
// A zero since or a page without usable timestamps never stops paging.
func pageReachedSince(times []time.Time, since time.Time) bool {
	if since.IsZero() || len(times) == 0 {
		return false
	}
	first, last := times[0], times[len(times)-1]
	if first.IsZero() || last.IsZero() {
		return false
	}
	if first.Before(last) {
		return false
	}
	return last.Before(since)
}

// extractZaloDataArray handles both {"data": [...]} and {"data": {"data": [...]}}
func extractZaloDataArray(result map[string]interface{}) []interface{} {
	if arr, ok := result["data"].([]interface{}); ok {
		return arr
	}
	if nested, ok := result["data"].(map[string]interface{}); ok {
		if arr, ok := nested["data"].([]interface{}); ok {
			return arr
		}
	}
	return nil
}

func mapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func (z *ZaloOAAdapter) HealthCheck(ctx context.Context) error {
	_, err := z.doRequest(ctx, "GET", zaloAPIBaseV2+"/getoa", nil)
	return err
}

func (z *ZaloOAAdapter) SendMessage(ctx context.Context, conversationID string, content string) error {
	trimmedContent := strings.TrimSpace(content)

	// JSON template payloads (list templates, attachments) are sent verbatim and
	// are never chunked.
	if strings.HasPrefix(trimmedContent, "{") && strings.HasSuffix(trimmedContent, "}") {
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(trimmedContent), &payload); err == nil && payload != nil {
			if recipient, ok := payload["recipient"].(map[string]interface{}); ok {
				recipient["user_id"] = conversationID
			} else {
				payload["recipient"] = map[string]interface{}{"user_id": conversationID}
			}
			return z.sendCSPayload(ctx, payload)
		}
		// Not valid JSON after all — fall through and treat as plain text.
	}
	return z.SendTextMessage(ctx, conversationID, content)
}

// SendTextMessage sends content as plain text, even when it looks like a JSON
// template. Use it for text written by a model, which must never become a
// rich message (links, buttons) posted under the OA's name.
func (z *ZaloOAAdapter) SendTextMessage(ctx context.Context, conversationID string, content string) error {
	// Split over-long replies so Zalo doesn't silently reject them
	// (HTTP 200 + non-zero error code). Each chunk is an ordered, under-cap send.
	chunks := chunkMessageText(content, zaloMaxTextRunes)
	for i, chunk := range chunks {
		payload := map[string]interface{}{
			"recipient": map[string]interface{}{"user_id": conversationID},
			"message":   map[string]interface{}{"text": chunk},
		}
		if err := z.sendCSPayload(ctx, payload); err != nil {
			if i > 0 {
				return fmt.Errorf("zalo send message chunk %d/%d failed: %w: %w", i+1, len(chunks), ErrPartiallySent, err)
			}
			if len(chunks) > 1 {
				return fmt.Errorf("zalo send message chunk %d/%d failed: %w", i+1, len(chunks), err)
			}
			return err
		}
	}
	return nil
}

// sendCSPayload posts a prepared /message/cs payload and surfaces a non-zero
// Zalo application error (HTTP 200 with error != 0) as a real Go error.
//
// /v3.0/oa/message/cs expects the payload as a JSON request body. The legacy
// doRequest helper passes params via ?data=<JSON> query string (Zalo V2
// pattern), which Zalo accepts for trivial text replies but rejects with -233
// ("message type is invalid or not support") for template attachments. Use the
// JSON-body variant for V3.
func (z *ZaloOAAdapter) sendCSPayload(ctx context.Context, payload map[string]interface{}) error {
	result, err := z.doRequestJSON(ctx, "POST", zaloAPIBaseV3+"/message/cs", payload)
	if err != nil {
		return fmt.Errorf("zalo send message failed: %w", err)
	}
	errCode, ok := result["error"].(float64)
	if !ok {
		return errors.New("Zalo did not confirm direct message delivery")
	}
	if errCode != 0 {
		msg, _ := result["message"].(string)
		return fmt.Errorf("zalo send message api error %v: %s", errCode, msg)
	}
	z.notifySent(ctx, payload, result)
	return nil
}

type ZaloUserProfile struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar"`
}

func (z *ZaloOAAdapter) FetchUserProfile(ctx context.Context, userID string) (*ZaloUserProfile, error) {
	result, err := z.doRequest(ctx, "GET", zaloAPIBaseV3+"/user/detail", map[string]interface{}{
		"user_id": userID,
	})
	if err != nil {
		return nil, err
	}

	data, ok := result["data"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid profile data in response")
	}

	profile := &ZaloUserProfile{
		UserID: userID,
	}
	if name, ok := data["display_name"].(string); ok {
		// Never surface Zalo's unverified-user placeholder as a real name — it
		// gets cached into customer/sender records by callers (see worker verify
		// flow), so drop it here at the source.
		profile.DisplayName = pkg.SanitizeZaloDisplayName(name)
	}
	if avatar, ok := data["avatar"].(string); ok {
		profile.Avatar = avatar
	}

	return profile, nil
}

// doRequestJSON makes an authenticated Zalo API request with a JSON request body.
func (z *ZaloOAAdapter) doRequestJSON(ctx context.Context, method, apiURL string, body interface{}) (map[string]interface{}, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var bodyReader io.Reader
		if body != nil {
			bodyBytes, err := json.Marshal(body)
			if err != nil {
				return nil, fmt.Errorf("marshal json body: %w", err)
			}
			bodyReader = bytes.NewReader(bodyBytes)
		}

		req, err := http.NewRequestWithContext(ctx, method, apiURL, bodyReader)
		if err != nil {
			return nil, fmt.Errorf("create zalo api json request: %w", err)
		}

		req.Header.Set("Content-Type", "application/json")

		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		req.Header["access_token"] = []string{token}

		resp, err := z.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("zalo api json request failed: %w", err)
		}

		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("zalo api json read body failed: %w", err)
		}

		log.Printf("[zalo] JSON API %s: status=%d len=%d", apiURL, resp.StatusCode, len(respBody))

		var result map[string]interface{}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("zalo api json decode failed: %w", err)
		}

		// Check for token expired error (error=-216)
		if errCode, ok := result["error"].(float64); ok && errCode == -216 && attempt == 0 {
			z.mu.Lock()
			currentToken := z.creds.AccessToken
			z.mu.Unlock()

			if currentToken == token {
				if refreshErr := z.refreshToken(ctx); refreshErr != nil {
					return nil, fmt.Errorf("token refresh failed: %w", refreshErr)
				}
			}
			// The refresh can wait on another replica: ask the caller's
			// pre-send check again before the request goes out a second time.
			if err := recheckBeforeResend(ctx); err != nil {
				return nil, err
			}
			continue
		}

		if errCode, ok := result["error"].(float64); ok && errCode != 0 {
			msg, _ := result["message"].(string)
			// Log the full body: Zalo returns HTTP 200 even for rejections, so
			// without this the actual error code (e.g. over-length text) is
			// invisible and the failure looks like a successful send.
			log.Printf("[zalo] JSON API %s rejected: error=%v message=%q body=%s", apiURL, errCode, msg, string(respBody))
			return nil, &zaloJSONAPIError{rejection: &ZaloAPIError{Code: int(errCode), Message: msg}}
		}

		return result, nil
	}
	return nil, fmt.Errorf("zalo api json failed after retry")
}

type GMFAssetInfo struct {
	AssetID      string `json:"asset_id"`
	AssetType    string `json:"asset_type"` // e.g. GMF-10, GMF-50, GMF-100, GMF-1000
	TotalGroup   int    `json:"total_group"`
	UsedGroup    int    `json:"used_group"`
	ValidThrough int64  `json:"valid_through"` // milliseconds
}

const zaloGMFMaxMembersPerCreateRequest = 99

// GetGMFQuota retrieves the available GMF assets of the OA
func (z *ZaloOAAdapter) GetGMFQuota(ctx context.Context) ([]GMFAssetInfo, error) {
	productTypes := []string{"gmf10", "gmf50", "gmf100", "gmf1000"}
	quotaTypes := []string{"sub_quota", "purchase_quota", "reward_quota"}

	var mu sync.Mutex
	var assets []GMFAssetInfo
	var wg sync.WaitGroup

	var succeededCount int
	var lastErr error

	for _, pt := range productTypes {
		for _, qt := range quotaTypes {
			wg.Add(1)
			go func(prodType, quotaType string) {
				defer wg.Done()

				payload := map[string]interface{}{
					"quota_owner":  "OA",
					"product_type": prodType,
					"quota_type":   quotaType,
				}

				result, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/quota/group", payload)
				if err != nil {
					mu.Lock()
					lastErr = err
					mu.Unlock()
					return
				}

				localAssets, parseErr := parseGMFQuotaAssets(result)
				if parseErr != nil {
					mu.Lock()
					lastErr = parseErr
					mu.Unlock()
					return
				}

				mu.Lock()
				succeededCount++
				assets = append(assets, localAssets...)
				mu.Unlock()
			}(pt, qt)
		}
	}

	wg.Wait()

	if succeededCount == 0 && lastErr != nil {
		return nil, fmt.Errorf("failed to fetch GMF quota from Zalo API: %w", lastErr)
	}

	// Deduplicate assets by asset_id
	seen := make(map[string]bool)
	var uniqueAssets []GMFAssetInfo
	for _, asset := range assets {
		if asset.AssetID != "" && !seen[asset.AssetID] {
			seen[asset.AssetID] = true
			uniqueAssets = append(uniqueAssets, asset)
		}
	}

	return uniqueAssets, nil
}

func parseGMFQuotaAssets(result map[string]interface{}) ([]GMFAssetInfo, error) {
	data, ok := result["data"]
	if !ok {
		return nil, fmt.Errorf("invalid GMF quota response: missing data")
	}

	assetsRaw, ok := data.([]interface{})
	if !ok {
		if dataMap, isMap := data.(map[string]interface{}); isMap {
			assetsRaw, ok = dataMap["assets"].([]interface{})
		}
	}
	if !ok {
		return nil, fmt.Errorf("invalid GMF quota response: data is %T", data)
	}

	assets := make([]GMFAssetInfo, 0, len(assetsRaw))
	for _, raw := range assetsRaw {
		m, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		asset, ok := parseGMFQuotaAsset(m)
		if ok {
			assets = append(assets, asset)
		}
	}
	return assets, nil
}

func parseGMFQuotaAsset(m map[string]interface{}) (GMFAssetInfo, bool) {
	assetID, _ := m["asset_id"].(string)
	if assetID == "" {
		return GMFAssetInfo{}, false
	}

	productType, _ := m["product_type"].(string)
	quotaType, _ := m["quota_type"].(string)
	assetType, _ := m["asset_type"].(string)
	if assetType == "" {
		assetType = strings.ToUpper(productType)
		if assetType != "" && quotaType != "" {
			assetType = fmt.Sprintf("%s - %s", assetType, quotaType)
		}
	}

	status, _ := m["status"].(string)
	usedID, _ := m["used_id"].(string)
	usedGroup := 0
	if strings.EqualFold(status, "used") || usedID != "" {
		usedGroup = 1
	}

	asset := GMFAssetInfo{
		AssetID:      assetID,
		AssetType:    assetType,
		TotalGroup:   1,
		UsedGroup:    usedGroup,
		ValidThrough: parseGMFValidThrough(m["valid_through"]),
	}
	if total, ok := parseGMFInt(m["total_group"]); ok {
		asset.TotalGroup = total
	}
	if used, ok := parseGMFInt(m["used_group"]); ok {
		asset.UsedGroup = used
	}
	return asset, true
}

func parseGMFInt(value interface{}) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		return int(n), err == nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	default:
		return 0, false
	}
}

func parseGMFValidThrough(value interface{}) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return n
		}
	case string:
		raw := strings.TrimSpace(v)
		if raw == "" {
			return 0
		}
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
		for _, layout := range []string{"02/01/2006", "2006-01-02", time.RFC3339} {
			parsed, err := time.ParseInLocation(layout, raw, time.UTC)
			if err == nil {
				return parsed.UnixMilli()
			}
		}
	}
	return 0
}

// CreateGMFGroup calls the creategroupwithoa API
func (z *ZaloOAAdapter) CreateGMFGroup(ctx context.Context, name, description, assetID string, memberUserIDs []string) (string, string, error) {
	groupName := strings.TrimSpace(name)
	if groupName == "" {
		return "", "", fmt.Errorf("group_name is required")
	}

	assetID = strings.TrimSpace(assetID)
	if assetID == "" {
		return "", "", fmt.Errorf("asset_id is required")
	}

	members := normalizeGMFMemberUserIDs(memberUserIDs, zaloGMFMaxMembersPerCreateRequest)
	if len(members) == 0 {
		return "", "", fmt.Errorf("member_user_ids is required")
	}

	payload := map[string]interface{}{
		"group_name":      groupName,
		"asset_id":        assetID,
		"member_user_ids": members,
	}
	if groupDescription := strings.TrimSpace(description); groupDescription != "" {
		payload["group_description"] = groupDescription
	}

	result, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/creategroupwithoa", payload)
	if err != nil {
		return "", "", err
	}

	data, ok := result["data"].(map[string]interface{})
	if !ok {
		return "", "", fmt.Errorf("invalid create group response structure")
	}

	groupID, _ := data["group_id"].(string)
	groupLink, _ := data["group_link"].(string)

	if groupID == "" {
		return "", "", fmt.Errorf("zalo API did not return group_id")
	}

	return groupID, groupLink, nil
}

func normalizeGMFMemberUserIDs(memberUserIDs []string, limit int) []string {
	if limit <= 0 {
		return []string{}
	}

	seen := make(map[string]bool, len(memberUserIDs))
	members := make([]string, 0, len(memberUserIDs))
	for _, rawID := range memberUserIDs {
		userID := strings.TrimSpace(rawID)
		if userID == "" || seen[userID] {
			continue
		}
		seen[userID] = true
		members = append(members, userID)
		if len(members) >= limit {
			break
		}
	}
	return members
}

// DeleteGMFGroup disbands a group chat on Zalo OA
func (z *ZaloOAAdapter) DeleteGMFGroup(ctx context.Context, groupID string) error {
	payload := map[string]interface{}{
		"group_id": groupID,
	}

	_, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/delete", payload)
	return err
}

// InviteGMFGroupMembers invites users into a GMF group chat
func (z *ZaloOAAdapter) InviteGMFGroupMembers(ctx context.Context, groupID string, memberUserIDs []string) error {
	payload := map[string]interface{}{
		"group_id":        groupID,
		"member_user_ids": memberUserIDs,
	}

	_, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/invite", payload)
	return err
}

// RemoveGMFGroupMembers removes users from a GMF group chat
func (z *ZaloOAAdapter) RemoveGMFGroupMembers(ctx context.Context, groupID string, memberUserIDs []string) error {
	payload := map[string]interface{}{
		"group_id":        groupID,
		"member_user_ids": memberUserIDs,
	}

	_, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/removemembers", payload)
	return err
}

// SendGroupMessage sends a text or custom JSON message to a GMF group chat.
func (z *ZaloOAAdapter) SendGroupMessage(ctx context.Context, groupID string, content string) error {
	_, err := z.SendTrackedGroupMessage(ctx, groupID, content)
	return err
}

// SendTrackedGroupMessage returns the last message ID when long text spans multiple messages.
func (z *ZaloOAAdapter) SendTrackedGroupMessage(ctx context.Context, groupID, content string) (string, error) {
	trimmedContent := strings.TrimSpace(content)

	// JSON template payloads are sent verbatim and are never chunked.
	if strings.HasPrefix(trimmedContent, "{") && strings.HasSuffix(trimmedContent, "}") {
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(trimmedContent), &payload); err == nil && payload != nil {
			if recipient, ok := payload["recipient"].(map[string]interface{}); ok {
				recipient["group_id"] = groupID
			} else {
				payload["recipient"] = map[string]interface{}{"group_id": groupID}
			}
			return z.sendGroupPayload(ctx, groupID, payload)
		}
		// Not valid JSON after all — fall through and treat as plain text.
	}
	return z.SendTrackedGroupTextMessage(ctx, groupID, content)
}

// SendTrackedGroupTextMessage sends plain text and returns the last message ID.
func (z *ZaloOAAdapter) SendTrackedGroupTextMessage(ctx context.Context, groupID, content string) (string, error) {
	// Plain text: split over-long replies (e.g. a 30+ variant stock breakdown)
	// so Zalo doesn't reject them with HTTP 200 + a non-zero error code.
	chunks := chunkMessageText(content, zaloMaxTextRunes)
	var messageID string
	for i, chunk := range chunks {
		payload := map[string]interface{}{
			"recipient": map[string]interface{}{"group_id": groupID},
			"message":   map[string]interface{}{"text": chunk},
		}
		id, err := z.sendGroupPayload(ctx, groupID, payload)
		if err != nil {
			if i > 0 {
				return "", fmt.Errorf("zalo send group message chunk %d/%d failed: %w: %w", i+1, len(chunks), ErrPartiallySent, err)
			}
			if len(chunks) > 1 {
				return "", fmt.Errorf("zalo send group message chunk %d/%d failed: %w", i+1, len(chunks), err)
			}
			return "", err
		}
		messageID = id
	}
	return messageID, nil
}

// sendGroupPayload posts a prepared payload and surfaces non-zero Zalo application errors.
func (z *ZaloOAAdapter) sendGroupPayload(ctx context.Context, groupID string, payload map[string]interface{}) (string, error) {
	result, err := z.doRequestJSON(ctx, "POST", zaloAPIBaseV3+"/group/message", payload)
	if err != nil {
		return "", fmt.Errorf("zalo send group message failed: %w", err)
	}
	if errCode, ok := result["error"].(float64); ok && errCode != 0 {
		msg, _ := result["message"].(string)
		return "", fmt.Errorf("zalo send group message api error %v: %s", errCode, msg)
	}
	z.notifySent(ctx, payload, result)
	return trackedGroupMessageID(result, groupID), nil
}

func trackedGroupMessageID(result map[string]interface{}, groupID string) string {
	code, hasStatus := result["error"].(float64)
	data, _ := result["data"].(map[string]interface{})
	returnedGroup, _ := data["group_id"].(string)
	id, _ := data["message_id"].(string)
	if !hasStatus || code != 0 || groupID == "" ||
		returnedGroup != groupID || id != strings.TrimSpace(id) || len(id) > 255 {
		return ""
	}
	return id
}

// UploadGroupImage uploads an image to Zalo OA and returns its attachment_id.
// Zalo does not accept arbitrary external image URLs for sending — an image must
// be uploaded first, then referenced by attachment_id in the group message.
func (z *ZaloOAAdapter) UploadGroupImage(ctx context.Context, fileBytes []byte, fileName string) (string, error) {
	result, err := z.doRequestMultipart(ctx, zaloAPIBaseV2+"/upload/image", "file", fileName, fileBytes)
	if err != nil {
		return "", fmt.Errorf("zalo upload image failed: %w", err)
	}
	data, ok := result["data"].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("zalo upload image: missing data in response")
	}
	attachmentID, _ := data["attachment_id"].(string)
	if attachmentID == "" {
		return "", fmt.Errorf("zalo upload image: empty attachment_id")
	}
	return attachmentID, nil
}

// SendGroupImage sends a previously-uploaded image (by attachment_id) to a GMF
// group. Zalo's image attachment uses the template/media shape — a flat
// {attachment:{type:"image"}} payload is rejected (error -213/-214 "invalid
// attachment"), which is why campaign images silently failed to send while the
// text went through. The shape below mirrors what every Zalo OA SDK/wrapper
// uses for media attachments: an attachment of type "template" whose payload is
// template_type "media" with one image element referencing the attachment_id.
func (z *ZaloOAAdapter) SendGroupImage(ctx context.Context, groupID, attachmentID string) error {
	_, err := z.SendTrackedGroupImage(ctx, groupID, attachmentID)
	return err
}

// SendTrackedGroupImage returns the message ID for the uploaded image sent to the group.
func (z *ZaloOAAdapter) SendTrackedGroupImage(ctx context.Context, groupID, attachmentID string) (string, error) {
	payload := map[string]interface{}{
		"recipient": map[string]interface{}{"group_id": groupID},
		"message": map[string]interface{}{
			"attachment": map[string]interface{}{
				"type": "template",
				"payload": map[string]interface{}{
					"template_type": "media",
					"elements": []map[string]interface{}{
						{
							"media_type":    "image",
							"attachment_id": attachmentID,
						},
					},
				},
			},
		},
	}
	return z.sendGroupPayload(ctx, groupID, payload)
}

// doRequestMultipart POSTs a single file as multipart/form-data with the standard
// access_token header, mirroring doRequestQueryParams' -216 token-refresh retry.
func (z *ZaloOAAdapter) doRequestMultipart(ctx context.Context, apiURL, fieldName, fileName string, fileBytes []byte) (map[string]interface{}, error) {
	for attempt := 0; attempt < 2; attempt++ {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, err := w.CreateFormFile(fieldName, fileName)
		if err != nil {
			return nil, fmt.Errorf("create multipart file: %w", err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			return nil, fmt.Errorf("write multipart file: %w", err)
		}
		if err := w.Close(); err != nil {
			return nil, fmt.Errorf("close multipart writer: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, "POST", apiURL, &buf)
		if err != nil {
			return nil, fmt.Errorf("create zalo api request: %w", err)
		}
		req.Header.Set("Content-Type", w.FormDataContentType())

		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		req.Header["access_token"] = []string{token}

		resp, err := z.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("zalo api request failed: %w", err)
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("zalo api read body failed: %w", err)
		}

		log.Printf("[zalo] POST(multipart) %s: status=%d len=%d", apiURL, resp.StatusCode, len(body))

		var result map[string]interface{}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("zalo api decode failed: %w", err)
		}

		// Token expired (error=-216): refresh once and retry.
		if errCode, ok := result["error"].(float64); ok && errCode == -216 && attempt == 0 {
			z.mu.Lock()
			currentToken := z.creds.AccessToken
			z.mu.Unlock()
			if currentToken == token {
				if refreshErr := z.refreshToken(ctx); refreshErr != nil {
					return nil, fmt.Errorf("token refresh failed: %w", refreshErr)
				}
			}
			// The refresh can wait on another replica: ask the caller's
			// pre-send check again before the request goes out a second time.
			if err := recheckBeforeResend(ctx); err != nil {
				return nil, err
			}
			continue
		}

		if errCode, ok := result["error"].(float64); ok && errCode != 0 {
			msg, _ := result["message"].(string)
			return nil, &ZaloUploadError{ZaloAPIError{Code: int(errCode), Message: msg}}
		}

		return result, nil
	}
	return nil, fmt.Errorf("zalo api failed after retry")
}

type GMFGroupMember struct {
	OAID   string `json:"oa_id,omitempty"`
	UserID string `json:"user_id,omitempty"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

type GMFGroupMembersData struct {
	Offset      int              `json:"offset"`
	Count       int              `json:"count"`
	Total       int              `json:"total"`
	MemberCount int              `json:"member_count"`
	Members     []GMFGroupMember `json:"members"`
}

// doRequestQueryParams makes an authenticated GET request with standard query parameters.
func (z *ZaloOAAdapter) doRequestQueryParams(ctx context.Context, method, apiURL string, params map[string]string) (map[string]interface{}, error) {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, apiURL, nil)
		if err != nil {
			return nil, fmt.Errorf("create zalo api request: %w", err)
		}

		if params != nil {
			q := req.URL.Query()
			for k, v := range params {
				q.Set(k, v)
			}
			req.URL.RawQuery = q.Encode()
		}

		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		req.Header["access_token"] = []string{token}

		resp, err := z.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("zalo api request failed: %w", err)
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("zalo api read body failed: %w", err)
		}

		log.Printf("[zalo] GET API %s: status=%d len=%d", apiURL, resp.StatusCode, len(body))

		var result map[string]interface{}
		if err := json.Unmarshal(body, &result); err != nil {
			return nil, fmt.Errorf("zalo api decode failed: %w", err)
		}

		// Check for token expired error (error=-216)
		if errCode, ok := result["error"].(float64); ok && errCode == -216 && attempt == 0 {
			z.mu.Lock()
			currentToken := z.creds.AccessToken
			z.mu.Unlock()

			if currentToken == token {
				if refreshErr := z.refreshToken(ctx); refreshErr != nil {
					return nil, fmt.Errorf("token refresh failed: %w", refreshErr)
				}
			}
			// The refresh can wait on another replica: ask the caller's
			// pre-send check again before the request goes out a second time.
			if err := recheckBeforeResend(ctx); err != nil {
				return nil, err
			}
			continue
		}

		if errCode, ok := result["error"].(float64); ok && errCode != 0 {
			msg, _ := result["message"].(string)
			return nil, fmt.Errorf("zalo api error %v: %s", errCode, msg)
		}

		return result, nil
	}
	return nil, fmt.Errorf("zalo api failed after retry")
}

// GroupMessageFollows checks whether a member's message directly follows the
// given OA message in the most recent GMF conversation results.
func (z *ZaloOAAdapter) GroupMessageFollows(ctx context.Context, groupID, inboundID, outboundID string) (bool, error) {
	if groupID == "" || inboundID == "" || outboundID == "" || inboundID == outboundID {
		return false, nil
	}
	result, err := z.doRequestQueryParams(ctx, "GET", zaloAPIBaseV3+"/group/conversation", map[string]string{
		"group_id": groupID,
		"offset":   "0",
		"count":    "20",
	})
	if err != nil {
		return false, err
	}
	status, hasStatus := result["error"].(float64)
	messages, hasMessages := result["data"].([]interface{})
	if !hasStatus || status != 0 || !hasMessages {
		return false, fmt.Errorf("zalo group conversation: invalid response")
	}
	for i := 0; i+1 < len(messages); i++ {
		inbound, _ := messages[i].(map[string]interface{})
		if !matchesGroupMessage(inbound, groupID, inboundID, 1) {
			continue
		}
		outbound, _ := messages[i+1].(map[string]interface{})
		if !matchesGroupMessage(outbound, groupID, outboundID, 0) {
			return false, nil
		}
		inboundAt, _ := inbound["time"].(float64)
		outboundAt, _ := outbound["time"].(float64)
		return outboundAt > 0 && inboundAt >= outboundAt, nil
	}
	return false, nil
}

func matchesGroupMessage(message map[string]interface{}, groupID, messageID string, source float64) bool {
	gotSource, hasSource := message["src"].(float64)
	return hasSource && gotSource == source && message["group_id"] == groupID && message["message_id"] == messageID
}

// GetGMFGroupMembers fetches the list of members in a GMF group chat.
func (z *ZaloOAAdapter) GetGMFGroupMembers(ctx context.Context, groupID string, offset, count int) ([]GMFGroupMember, error) {
	params := map[string]string{
		"group_id": groupID,
		"offset":   strconv.Itoa(offset),
		"count":    strconv.Itoa(count),
	}

	result, err := z.doRequestQueryParams(ctx, "GET", "https://openapi.zalo.me/v3.0/oa/group/listmember", params)
	if err != nil {
		return nil, err
	}

	dataVal := result["data"]
	if dataVal == nil {
		return []GMFGroupMember{}, nil
	}

	dataBytes, err := json.Marshal(dataVal)
	if err != nil {
		return nil, fmt.Errorf("marshal data: %w", err)
	}

	var data GMFGroupMembersData
	if err := json.Unmarshal(dataBytes, &data); err == nil {
		return data.Members, nil
	}

	var membersArr []GMFGroupMember
	if err := json.Unmarshal(dataBytes, &membersArr); err == nil {
		return membersArr, nil
	}

	return []GMFGroupMember{}, nil
}

// GetGMFGroupPendingInvites fetches the list of pending invites in a GMF group chat.
func (z *ZaloOAAdapter) GetGMFGroupPendingInvites(ctx context.Context, groupID string, offset, count int) ([]GMFGroupMember, error) {
	params := map[string]string{
		"group_id": groupID,
		"offset":   strconv.Itoa(offset),
		"count":    strconv.Itoa(count),
	}

	result, err := z.doRequestQueryParams(ctx, "GET", "https://openapi.zalo.me/v3.0/oa/group/listpendinginvite", params)
	if err != nil {
		return nil, err
	}

	dataVal := result["data"]
	if dataVal == nil {
		return []GMFGroupMember{}, nil
	}

	dataBytes, err := json.Marshal(dataVal)
	if err != nil {
		return nil, fmt.Errorf("marshal data: %w", err)
	}

	var data GMFGroupMembersData
	if err := json.Unmarshal(dataBytes, &data); err == nil {
		return data.Members, nil
	}

	var membersArr []GMFGroupMember
	if err := json.Unmarshal(dataBytes, &membersArr); err == nil {
		return membersArr, nil
	}

	return []GMFGroupMember{}, nil
}

// AcceptGMFGroupPendingInvites accepts pending invites to a GMF group chat.
func (z *ZaloOAAdapter) AcceptGMFGroupPendingInvites(ctx context.Context, groupID string, memberUserIDs []string) error {
	payload := map[string]interface{}{
		"group_id":        groupID,
		"member_user_ids": memberUserIDs,
	}

	_, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/acceptpendinginvite", payload)
	return err
}

// RejectGMFGroupPendingInvites rejects pending invites to a GMF group chat.
func (z *ZaloOAAdapter) RejectGMFGroupPendingInvites(ctx context.Context, groupID string, memberUserIDs []string) error {
	payload := map[string]interface{}{
		"group_id":        groupID,
		"member_user_ids": memberUserIDs,
	}

	_, err := z.doRequestJSON(ctx, "POST", "https://openapi.zalo.me/v3.0/oa/group/rejectpendinginvite", payload)
	return err
}

// FetchGMFGroupAvatar reads the photo of one GMF group, "" when it has none.
// It goes through doRequest, whose refusals are a *ZaloAPIError, so a caller
// can tell "out of quota" from "Zalo did not answer".
func (z *ZaloOAAdapter) FetchGMFGroupAvatar(ctx context.Context, groupID string) (string, error) {
	result, err := z.doRequest(ctx, "GET", "https://openapi.zalo.me/v3.0/oa/group/getgroup?"+url.Values{"group_id": {groupID}}.Encode(), nil)
	if err != nil {
		return "", err
	}
	data, _ := result["data"].(map[string]interface{})
	info, ok := data["group_info"].(map[string]interface{})
	if !ok {
		info = data
	}
	for _, field := range []string{"avatar", "group_avatar"} {
		if avatar, _ := info[field].(string); avatar != "" {
			return avatar, nil
		}
	}
	return "", nil
}
