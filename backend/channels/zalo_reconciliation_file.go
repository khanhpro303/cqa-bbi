package channels

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxZaloReconciliationPDFBytes   = 5_000_000
	MaxZaloReconciliationReplyRunes = 2_000
	personalReconciliationPath      = "/api/v1/reconciliation/delivery"
	personalReconciliationReplyType = "application/vnd.cqa.reconciliation-reply+text"
	maxReconciliationResponse       = 16 << 10
)

var (
	ErrZaloReconciliationUnavailable  = errors.New("zalo reconciliation delivery unavailable")
	ErrZaloReconciliationNotConfirmed = errors.New("zalo reconciliation delivery not confirmed")
	zaloReconciliationFilename        = regexp.MustCompile(`^DoiSoat_Thang([1-9]|1[0-2])_[A-Z0-9]{4}_XuatNgay_[0-9]{8}_[0-9]{4}\.pdf$`)
	zaloReconciliationID              = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	personalReconciliationZaloID      = regexp.MustCompile(`^[0-9]{1,64}$`)
	personalReconciliationInboundID   = regexp.MustCompile(`^[0-9]{1,128}$`)
	personalReconciliationGrantID     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func validZaloReconciliationPDF(filename string, pdf []byte) bool {
	return zaloReconciliationFilename.MatchString(filename) && len(pdf) <= MaxZaloReconciliationPDFBytes && bytes.HasPrefix(pdf, []byte("%PDF-"))
}

// SendReconciliationPDF uploads a private PDF and sends it to the single OA
// conversation selected by the backend. The callback must verify current
// authorization before upload and again immediately before sending the file.
func (z *ZaloOAAdapter) SendReconciliationPDF(ctx context.Context, recipientID string, isGroup bool, filename string, pdf []byte, authorize func(context.Context) error) (string, error) {
	if z == nil || z.client == nil || authorize == nil || !validZaloReconciliationPDF(filename, pdf) || !zaloReconciliationID.MatchString(recipientID) {
		return "", ErrZaloReconciliationUnavailable
	}
	var multipartBody bytes.Buffer
	w := multipart.NewWriter(&multipartBody)
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`},
		"Content-Type":        {"application/pdf"},
	})
	if err != nil {
		return "", ErrZaloReconciliationUnavailable
	}
	if _, err := part.Write(pdf); err != nil {
		return "", ErrZaloReconciliationUnavailable
	}
	if err := w.Close(); err != nil {
		return "", ErrZaloReconciliationUnavailable
	}
	upload, err := z.postOAReconciliation(ctx, zaloAPIBaseV2+"/upload/file", w.FormDataContentType(), multipartBody.Bytes(), authorize)
	if errors.Is(err, ErrZaloReconciliationNotConfirmed) {
		return "", ErrZaloReconciliationUnavailable
	}
	if err != nil {
		return "", err
	}
	if upload.Token == "" || len(upload.Token) > 2048 || strings.TrimSpace(upload.Token) != upload.Token {
		return "", ErrZaloReconciliationUnavailable
	}
	endpoint, recipientKey := zaloAPIBaseV3+"/message/cs", "user_id"
	if isGroup {
		endpoint, recipientKey = zaloAPIBaseV3+"/group/message", "group_id"
	}
	payload, err := json.Marshal(map[string]any{
		"recipient": map[string]string{recipientKey: recipientID},
		"message": map[string]any{"attachment": map[string]any{
			"type": "file", "payload": map[string]string{"token": upload.Token},
		}},
	})
	if err != nil {
		return "", ErrZaloReconciliationUnavailable
	}
	sent, err := z.postOAReconciliation(ctx, endpoint, "application/json", payload, authorize)
	if err != nil {
		return "", err
	}
	confirmedRecipient := sent.UserID
	if isGroup {
		confirmedRecipient = sent.GroupID
	}
	if confirmedRecipient != recipientID || !zaloReconciliationID.MatchString(sent.MessageID) {
		return "", ErrZaloReconciliationNotConfirmed
	}
	return sent.MessageID, nil
}

type reconciliationOAData struct {
	Token     string `json:"token"`
	MessageID string `json:"message_id"`
	UserID    string `json:"user_id"`
	GroupID   string `json:"group_id"`
}

func (z *ZaloOAAdapter) postOAReconciliation(ctx context.Context, endpoint, contentType string, payload []byte, authorize func(context.Context) error) (reconciliationOAData, error) {
	for attempt := 0; attempt < 2; attempt++ {
		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		if token == "" {
			return reconciliationOAData{}, ErrZaloReconciliationUnavailable
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return reconciliationOAData{}, ErrZaloReconciliationUnavailable
		}
		req.Header["access_token"] = []string{token}
		req.Header.Set("Content-Type", contentType)
		if err := authorize(ctx); err != nil {
			return reconciliationOAData{}, err
		}
		var response struct {
			Error *int                 `json:"error"`
			Data  reconciliationOAData `json:"data"`
		}
		if postReconciliationOnce(z.client, req, &response) != http.StatusOK || response.Error == nil {
			return reconciliationOAData{}, ErrZaloReconciliationNotConfirmed
		}
		switch {
		case *response.Error == 0:
			return response.Data, nil
		case *response.Error == -216 && attempt == 0:
			// Zalo explicitly rejected the request before sending. Use the
			// channel token store and reauthorize before trying the new token.
			if z.refreshToken(ctx) != nil {
				return reconciliationOAData{}, ErrZaloReconciliationUnavailable
			}
		default:
			return reconciliationOAData{}, ErrZaloReconciliationUnavailable
		}
	}
	return reconciliationOAData{}, ErrZaloReconciliationUnavailable
}

// PersonalZaloReconciliationTarget identifies the signed inbound message and
// its account and thread. The gateway matches these fields to its live turn.
type PersonalZaloReconciliationTarget struct {
	TenantID          string
	ChannelID         string
	AccountExternalID string
	ThreadID          string
	IsGroup           bool
	InboundMessageID  string
	SenderID          string
	GrantID           string
}

// SendPersonalZaloReconciliationPDF sends a backend-authorized file through
// the gateway without publishing any link or returning the file to Langflow.
func SendPersonalZaloReconciliationPDF(ctx context.Context, gatewayBaseURL, signingSecret string, target PersonalZaloReconciliationTarget, filename string, pdf []byte) (string, error) {
	return sendPersonalZaloReconciliationPDF(ctx, &http.Client{Timeout: 30 * time.Second}, gatewayBaseURL, signingSecret, target, filename, pdf)
}

// SendPersonalZaloReconciliationReply sends a backend-authorized answer to
// the exact inbound personal-Zalo conversation selected by the backend. It
// uses the same one-shot delivery reservation and final CRM authorization as
// reconciliation PDFs, without exposing the answer to the ordinary draft
// delivery path.
func SendPersonalZaloReconciliationReply(ctx context.Context, gatewayBaseURL, signingSecret string, target PersonalZaloReconciliationTarget, reply string) (string, error) {
	return sendPersonalZaloReconciliationReply(ctx, &http.Client{Timeout: 30 * time.Second}, gatewayBaseURL, signingSecret, target, reply)
}

func sendPersonalZaloReconciliationPDF(ctx context.Context, client *http.Client, gatewayBaseURL, signingSecret string, target PersonalZaloReconciliationTarget, filename string, pdf []byte) (string, error) {
	baseURL, threadType, ok := personalReconciliationRequest(gatewayBaseURL, signingSecret, target)
	if !ok || !validZaloReconciliationPDF(filename, pdf) {
		return "", ErrZaloReconciliationUnavailable
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	fields := []string{stamp, target.TenantID, target.ChannelID, target.AccountExternalID, threadType, target.ThreadID, target.SenderID, target.InboundMessageID, target.GrantID, filename}
	return postPersonalZaloReconciliation(ctx, client, baseURL, signingSecret, "application/pdf", "zalo-reconciliation-v1", fields, pdf)
}

func sendPersonalZaloReconciliationReply(ctx context.Context, client *http.Client, gatewayBaseURL, signingSecret string, target PersonalZaloReconciliationTarget, reply string) (string, error) {
	baseURL, threadType, ok := personalReconciliationRequest(gatewayBaseURL, signingSecret, target)
	if !ok || !utf8.ValidString(reply) || reply == "" || strings.TrimSpace(reply) != reply ||
		utf8.RuneCountInString(reply) > MaxZaloReconciliationReplyRunes || strings.ContainsRune(reply, '\x00') {
		return "", ErrZaloReconciliationUnavailable
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	fields := []string{stamp, target.TenantID, target.ChannelID, target.AccountExternalID, threadType, target.ThreadID, target.SenderID, target.InboundMessageID, target.GrantID, "reply"}
	return postPersonalZaloReconciliation(ctx, client, baseURL, signingSecret, personalReconciliationReplyType, "zalo-reconciliation-v2", fields, []byte(reply))
}

func personalReconciliationRequest(gatewayBaseURL, signingSecret string, target PersonalZaloReconciliationTarget) (*url.URL, string, bool) {
	baseURL, err := url.Parse(strings.TrimRight(gatewayBaseURL, "/"))
	if err != nil || baseURL.Hostname() == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") ||
		baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" || len(signingSecret) < 32 ||
		!zaloReconciliationID.MatchString(target.TenantID) ||
		!zaloReconciliationID.MatchString(target.ChannelID) || !personalReconciliationZaloID.MatchString(target.AccountExternalID) ||
		!personalReconciliationZaloID.MatchString(target.ThreadID) || target.ThreadID == target.AccountExternalID ||
		!personalReconciliationZaloID.MatchString(target.SenderID) || target.SenderID == target.AccountExternalID ||
		!personalReconciliationInboundID.MatchString(target.InboundMessageID) || !personalReconciliationGrantID.MatchString(target.GrantID) {
		return nil, "", false
	}
	if (target.IsGroup && target.SenderID == target.ThreadID) || (!target.IsGroup && target.SenderID != target.ThreadID) {
		return nil, "", false
	}
	threadType := "user"
	if target.IsGroup {
		threadType = "group"
	}
	return baseURL, threadType, true
}

func postPersonalZaloReconciliation(ctx context.Context, client *http.Client, baseURL *url.URL, signingSecret, contentType, domain string, fields []string, body []byte) (string, error) {
	mac := hmac.New(sha256.New, []byte(signingSecret))
	_, _ = mac.Write([]byte(domain + "\x00" + strings.Join(fields, "\x00") + "\x00"))
	_, _ = mac.Write(body)
	baseURL.Path += personalReconciliationPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL.String(), bytes.NewReader(body))
	if err != nil {
		return "", ErrZaloReconciliationUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+signingSecret)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Reconciliation-Metadata", strings.Join(fields, " "))
	req.Header.Set("X-Reconciliation-Signature", hex.EncodeToString(mac.Sum(nil)))
	var sent struct {
		MessageID string `json:"message_id"`
	}
	status := postReconciliationOnce(client, req, &sent)
	if status == http.StatusOK && zaloReconciliationID.MatchString(sent.MessageID) {
		return sent.MessageID, nil
	}
	if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden ||
		status == http.StatusConflict || status == http.StatusNotFound || status == http.StatusServiceUnavailable {
		return "", ErrZaloReconciliationUnavailable
	}
	return "", ErrZaloReconciliationNotConfirmed
}

// File requests never follow redirects or retry after an ambiguous response.
// Provider response bodies and transport errors must stay out of logs.
func postReconciliationOnce(client *http.Client, req *http.Request, out any) int {
	clientWithoutRedirects := *client
	clientWithoutRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req.GetBody = nil
	resp, err := clientWithoutRedirects.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReconciliationResponse+1))
	if err != nil || len(body) > maxReconciliationResponse || json.Unmarshal(body, out) != nil {
		return 0
	}
	return resp.StatusCode
}
