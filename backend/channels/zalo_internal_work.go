package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxZaloInternalWorkTextRunes  = zaloMaxTextRunes
	MaxZaloInternalWorkPDFBytes   = 5_000_000
	MaxZaloInternalWorkImageBytes = 1_000_000
	maxZaloInternalWorkResponse   = 16 << 10
)

var (
	ErrInternalWorkMediaUnsupported = errors.New("zalo internal work media unsupported")
	ErrInternalWorkSendUnconfirmed  = errors.New("zalo internal work send unconfirmed")
	ErrInternalWorkUnavailable      = errors.New("zalo internal work delivery unavailable")
)

type internalWorkOAData struct {
	Token        string `json:"token"`
	AttachmentID string `json:"attachment_id"`
	MessageID    string `json:"message_id"`
	UserID       string `json:"user_id"`
	GroupID      string `json:"group_id"`
}

// SendInternalWorkMedia uploads a backend-authorized PDF or image and sends it
// to exactly one OA user or GMF group. Authorization is checked before upload
// and again before send (including a retry after an explicit expired token).
func (z *ZaloOAAdapter) SendInternalWorkMedia(ctx context.Context, recipientID string, isGroup bool, filename string, data []byte, authorize func(context.Context) error) (string, error) {
	if z == nil || z.client == nil || authorize == nil || !zaloReconciliationID.MatchString(recipientID) {
		return "", ErrInternalWorkUnavailable
	}
	mediaType, safeFilename, uploadEndpoint, err := validateInternalWorkMedia(filename, data)
	if err != nil {
		return "", err
	}

	multipartBody, contentType, err := internalWorkMultipart(safeFilename, mediaType, data)
	if err != nil {
		return "", ErrInternalWorkUnavailable
	}
	upload, err := z.postInternalWorkOA(ctx, uploadEndpoint, contentType, multipartBody, authorize, false)
	if err != nil {
		return "", err
	}

	var attachment map[string]any
	switch mediaType {
	case "application/pdf":
		if !validInternalWorkProviderID(upload.Token, 2048) {
			return "", ErrInternalWorkUnavailable
		}
		attachment = map[string]any{
			"type":    "file",
			"payload": map[string]string{"token": upload.Token},
		}
	case "image/png", "image/jpeg":
		if !validInternalWorkProviderID(upload.AttachmentID, 2048) {
			return "", ErrInternalWorkUnavailable
		}
		attachment = map[string]any{
			"type": "template",
			"payload": map[string]any{
				"template_type": "media",
				"elements": []map[string]string{{
					"media_type": "image", "attachment_id": upload.AttachmentID,
				}},
			},
		}
	default:
		return "", ErrInternalWorkMediaUnsupported
	}

	endpoint, recipientKey := zaloAPIBaseV3+"/message/cs", "user_id"
	if isGroup {
		endpoint, recipientKey = zaloAPIBaseV3+"/group/message", "group_id"
	}
	message := map[string]any{"attachment": attachment}
	if mediaType != "application/pdf" {
		message["text"] = safeFilename
	}
	payload, err := json.Marshal(map[string]any{
		"recipient": map[string]string{recipientKey: recipientID},
		"message":   message,
	})
	if err != nil {
		return "", ErrInternalWorkUnavailable
	}
	sent, err := z.postInternalWorkOA(ctx, endpoint, "application/json", payload, authorize, true)
	if err != nil {
		return "", err
	}
	return confirmedInternalWorkMessage(sent, recipientID, isGroup)
}

// SendInternalWorkInboxReply sends a direct reply without replaying an
// ambiguous POST. This method is used after the inbox has claimed the reply.
func (z *ZaloOAAdapter) SendInternalWorkInboxReply(ctx context.Context, userID, text string) error {
	return z.SendTrackedStaffText(ctx, userID, text, false)
}

// SendTrackedStaffText requires a matching single-message receipt. A network
// error or a missing receipt cannot be treated as a definitive rejection.
func (z *ZaloOAAdapter) SendTrackedStaffText(ctx context.Context, recipientID, text string, group bool) error {
	endpoint, recipientKey, validRecipient := "/message/cs", "user_id", personalReconciliationZaloID
	if group {
		endpoint, recipientKey, validRecipient = "/group/message", "group_id", zaloReconciliationID
	}
	if z == nil || z.client == nil || !validRecipient.MatchString(recipientID) ||
		strings.TrimSpace(text) == "" || !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') {
		return ErrInternalWorkUnavailable
	}
	text = strings.ReplaceAll(text, "[@", "(@")
	// Send one message within the provider cap, even for a long summary.
	if runes := []rune(text); len(runes) > zaloMaxTextRunes {
		text = string(runes[:zaloMaxTextRunes-1]) + "…"
	}
	payload, err := json.Marshal(map[string]any{
		"recipient": map[string]string{recipientKey: recipientID},
		"message":   map[string]string{"text": text},
	})
	if err != nil {
		return ErrInternalWorkUnavailable
	}
	sent, err := z.postInternalWorkOA(ctx, zaloAPIBaseV3+endpoint, "application/json", payload, func(context.Context) error {
		return nil
	}, true)
	if err != nil {
		return err
	}
	_, err = confirmedInternalWorkMessage(sent, recipientID, group)
	return err
}

// SendInternalWorkGroupText posts text to a whole GMF group, tagging nobody.
// authorize runs right before each request; an ambiguous POST is not replayed.
func (z *ZaloOAAdapter) SendInternalWorkGroupText(ctx context.Context, groupID, text string, authorize func(context.Context) error) (string, error) {
	text = strings.ReplaceAll(strings.TrimSpace(text), "[@", "(@")
	if z == nil || z.client == nil || authorize == nil || !zaloReconciliationID.MatchString(groupID) ||
		text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') || utf8.RuneCountInString(text) > MaxZaloInternalWorkTextRunes {
		return "", ErrInternalWorkUnavailable
	}
	return z.postInternalWorkGroupText(ctx, groupID, text, authorize)
}

func (z *ZaloOAAdapter) postInternalWorkGroupText(ctx context.Context, groupID, text string, authorize func(context.Context) error) (string, error) {
	payload, err := json.Marshal(map[string]any{
		"recipient": map[string]string{"group_id": groupID},
		"message":   map[string]string{"text": text},
	})
	if err != nil {
		return "", ErrInternalWorkUnavailable
	}
	sent, err := z.postInternalWorkOA(ctx, zaloAPIBaseV3+"/group/message", "application/json", payload, authorize, true)
	if err != nil {
		return "", err
	}
	return confirmedInternalWorkMessage(sent, groupID, true)
}

// SendInternalWorkMention sends one real GMF mention. The mentioned UID must
// be supplied by trusted backend configuration; mention-like text in the body
// is neutralized so it cannot tag additional group members.
func (z *ZaloOAAdapter) SendInternalWorkMention(ctx context.Context, groupID, userID, text string, authorize func(context.Context) error) (string, error) {
	if z == nil || z.client == nil || authorize == nil ||
		!zaloReconciliationID.MatchString(groupID) || !personalReconciliationZaloID.MatchString(userID) || userID == groupID ||
		!utf8.ValidString(text) || strings.ContainsRune(text, '\x00') {
		return "", ErrInternalWorkUnavailable
	}
	body := strings.TrimSpace(text)
	if body == "" {
		return "", ErrInternalWorkUnavailable
	}
	// Zalo GMF recognizes the literal [@user_id] syntax. Replacing its opening
	// sequence in user text leaves only the trusted prefix below actionable.
	body = strings.ReplaceAll(body, "[@", "(@")
	message := "[@" + userID + "] " + body
	if utf8.RuneCountInString(message) > zaloMaxTextRunes {
		return "", ErrInternalWorkUnavailable
	}
	return z.postInternalWorkGroupText(ctx, groupID, message, authorize)
}

func validateInternalWorkMedia(filename string, data []byte) (mediaType, safeFilename, endpoint string, err error) {
	if len(data) == 0 {
		return "", "", "", ErrInternalWorkMediaUnsupported
	}
	detected := http.DetectContentType(data)
	switch {
	case bytes.HasPrefix(data, []byte("%PDF-")) && detected == "application/pdf" && len(data) <= MaxZaloInternalWorkPDFBytes:
		mediaType, endpoint = "application/pdf", zaloAPIBaseV2+"/upload/file"
	case detected == "image/png" && len(data) <= MaxZaloInternalWorkImageBytes:
		mediaType, endpoint = detected, zaloAPIBaseV2+"/upload/image"
	case detected == "image/jpeg" && len(data) <= MaxZaloInternalWorkImageBytes:
		mediaType, endpoint = detected, zaloAPIBaseV2+"/upload/image"
	default:
		return "", "", "", ErrInternalWorkMediaUnsupported
	}
	safeFilename = sanitizeInternalWorkFilename(filename, mediaType)
	if safeFilename == "" {
		return "", "", "", ErrInternalWorkMediaUnsupported
	}
	return mediaType, safeFilename, endpoint, nil
}

func sanitizeInternalWorkFilename(filename, mediaType string) string {
	filename = filepath.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	base := strings.TrimSuffix(filename, filepath.Ext(filename))
	var clean strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == ' ' || r == '.' {
			clean.WriteRune(r)
		} else {
			clean.WriteByte('_')
		}
	}
	base = strings.Trim(clean.String(), " ._-")
	if base == "" {
		base = "internal-work"
	}
	if utf8.RuneCountInString(base) > 100 {
		base = string([]rune(base)[:100])
	}
	ext := map[string]string{"application/pdf": ".pdf", "image/png": ".png", "image/jpeg": ".jpg"}[mediaType]
	if ext == "" {
		return ""
	}
	return base + ext
}

func internalWorkMultipart(filename, mediaType string, data []byte) ([]byte, string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	disposition := fmt.Sprintf(`form-data; name="file"; filename="%s"`, strings.ReplaceAll(filename, `"`, "_"))
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {disposition},
		"Content-Type":        {mediaType},
	})
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), w.FormDataContentType(), nil
}

func (z *ZaloOAAdapter) postInternalWorkOA(ctx context.Context, endpoint, contentType string, payload []byte, authorize func(context.Context) error, send bool) (internalWorkOAData, error) {
	for attempt := 0; attempt < 2; attempt++ {
		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		if token == "" {
			return internalWorkOAData{}, ErrInternalWorkUnavailable
		}
		if err := authorize(ctx); err != nil {
			return internalWorkOAData{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return internalWorkOAData{}, ErrInternalWorkUnavailable
		}
		req.Header["access_token"] = []string{token}
		req.Header.Set("Content-Type", contentType)
		status, body, err := doInternalWorkRequestOnce(z.client, req)
		if err != nil || status != http.StatusOK {
			return internalWorkOAData{}, internalWorkRequestError(send)
		}
		var response struct {
			Error *int               `json:"error"`
			Data  internalWorkOAData `json:"data"`
		}
		if json.Unmarshal(body, &response) != nil || response.Error == nil {
			return internalWorkOAData{}, internalWorkRequestError(send)
		}
		switch {
		case *response.Error == 0:
			return response.Data, nil
		case *response.Error == -216 && attempt == 0:
			if z.refreshToken(ctx) != nil {
				return internalWorkOAData{}, ErrInternalWorkUnavailable
			}
		default:
			return internalWorkOAData{}, ErrInternalWorkUnavailable
		}
	}
	return internalWorkOAData{}, ErrInternalWorkUnavailable
}

// Internal-work requests never follow redirects. In particular, this keeps the
// OA access token and replayable POST body on the configured Zalo origin only.
func doInternalWorkRequestOnce(client *http.Client, req *http.Request) (int, []byte, error) {
	if client == nil || req == nil {
		return 0, nil, ErrInternalWorkUnavailable
	}
	clientWithoutRedirects := *client
	clientWithoutRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req.GetBody = nil
	resp, err := clientWithoutRedirects.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxZaloInternalWorkResponse+1))
	if err != nil || len(body) > maxZaloInternalWorkResponse {
		return resp.StatusCode, nil, ErrInternalWorkUnavailable
	}
	return resp.StatusCode, body, nil
}

func internalWorkRequestError(send bool) error {
	if send {
		return ErrInternalWorkSendUnconfirmed
	}
	return ErrInternalWorkUnavailable
}

func confirmedInternalWorkMessage(data internalWorkOAData, recipientID string, isGroup bool) (string, error) {
	confirmedRecipient := data.UserID
	if isGroup {
		confirmedRecipient = data.GroupID
	}
	if confirmedRecipient != recipientID || !validInternalWorkProviderID(data.MessageID, 255) {
		return "", ErrInternalWorkSendUnconfirmed
	}
	return data.MessageID, nil
}

func validInternalWorkProviderID(id string, maxLen int) bool {
	return id != "" && len(id) <= maxLen && strings.TrimSpace(id) == id && !strings.ContainsRune(id, '\x00')
}
