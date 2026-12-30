package pancake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
)

const (
	// MaxImageBytes and MaxFileBytes are what upload_contents takes.
	MaxImageBytes = 500_000
	MaxFileBytes  = 15 << 20
)

// RefusedError is Pancake's own answer that it did not do what was asked.
type RefusedError struct {
	Status int
	// Codes are the codes of the answer, Facebook's among them.
	Codes []string
	// Reason is Pancake's sentence, cut short. It is for the log.
	Reason string
}

func (e *RefusedError) Error() string {
	return "pancake refused: " + strings.Join(append(e.Codes, e.Reason), " ")
}

// ErrUnreachable: the request never left.
var ErrUnreachable = errors.New("pancake cannot be reached")

// post sends one request that changes something. Errors: ErrUnreachable and
// *APIError of kind rate_limit, auth, permission or not_found and *RefusedError
// mean it was not done; after any other it may have been.
func (c *Client) post(ctx context.Context, path, contentType string, body []byte, out any) error {
	if strings.TrimSpace(c.PageToken) == "" || strings.TrimSpace(c.PageID) == "" {
		return &APIError{Kind: "auth"}
	}
	if err := c.wait(ctx); err != nil {
		return ErrUnreachable
	}
	endpoint := strings.TrimRight(c.BaseURL, "/") + "/v1/pages/" + url.PathEscape(c.PageID) + path + "?" + url.Values{"page_access_token": {c.PageToken}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrUnreachable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", contentType)
	client := http.Client{}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	// A followed redirect could post twice.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		// The error names the address, and the token with it.
		var dial *net.OpError
		if errors.As(err, &dial) && dial.Op == "dial" {
			return ErrUnreachable
		}
		return &APIError{Kind: "transport"}
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return &APIError{Kind: "rate_limit", Status: resp.StatusCode}
	case http.StatusUnauthorized:
		return &APIError{Kind: "auth", Status: resp.StatusCode}
	case http.StatusForbidden:
		return &APIError{Kind: "permission", Status: resp.StatusCode}
	case http.StatusNotFound:
		return &APIError{Kind: "not_found", Status: resp.StatusCode}
	}
	if err != nil || resp.StatusCode >= 500 || resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return &APIError{Kind: "transport", Status: resp.StatusCode}
	}
	if refused := refusal(resp.StatusCode, answer); refused != nil {
		return refused
	}
	if json.Unmarshal(answer, out) != nil {
		return &APIError{Kind: "invalid_response", Status: resp.StatusCode}
	}
	return nil
}

// refusal reads an answer that says no: Pancake says it with HTTP 200 too.
func refusal(status int, answer []byte) error {
	var said struct {
		Success     *bool           `json:"success"`
		Message     json.RawMessage `json:"message"`
		MessageCode json.RawMessage `json:"message_code"`
		ErrorCode   json.RawMessage `json:"error_code"`
		Code        json.RawMessage `json:"e_code"`
		Subcode     json.RawMessage `json:"e_subcode"`
	}
	decoded := json.Unmarshal(answer, &said) == nil
	if status < 400 && (!decoded || said.Success == nil || *said.Success) {
		return nil
	}
	refused := &RefusedError{Status: status}
	for _, raw := range []json.RawMessage{said.MessageCode, said.ErrorCode, said.Code, said.Subcode} {
		if code := strings.Trim(string(raw), `" `); code != "" && code != "null" && len(code) <= 40 {
			refused.Codes = append(refused.Codes, code)
		}
	}
	if reason := []rune(strings.Join(strings.Fields(string(said.Message)), " ")); len(reason) > 200 {
		refused.Reason = string(reason[:200])
	} else {
		refused.Reason = string(reason)
	}
	return refused
}

// givenID is an ID that may come as a text or as a number: an odd one must not
// turn a sent message into an unknown one.
type givenID string

func (id *givenID) UnmarshalJSON(raw []byte) error {
	if text := strings.Trim(string(raw), `"`); text != "null" && !strings.ContainsAny(text, `"{[`) {
		*id = givenID(text)
	}
	return nil
}

// SendInbox answers the customer of an inbox conversation as the Page, with a
// text or with uploaded files, and returns Pancake's ID of the message, "" when
// it gives none. fileName is the name a document arrives with, "Document"
// without one; it is "" for anything else.
func (c *Client) SendInbox(ctx context.Context, conversationID, text string, contentIDs []string, fileName string) (string, error) {
	in := map[string]any{"action": "reply_inbox"}
	if len(contentIDs) > 0 {
		in["content_ids"] = contentIDs
	} else {
		in["message"] = text
	}
	if fileName != "" {
		in["filename"] = fileName
	}
	body, err := json.Marshal(in)
	if err != nil {
		return "", ErrUnreachable
	}
	var out struct {
		Success bool    `json:"success"`
		ID      givenID `json:"id"`
	}
	err = c.post(ctx, "/conversations/"+url.PathEscape(conversationID)+"/messages", "application/json", body, &out)
	if err == nil && !out.Success {
		// Neither yes nor no.
		err = &APIError{Kind: "invalid_response"}
	}
	return string(out.ID), err
}

// Upload hands Pancake a file and returns the content ID to send it with.
func (c *Client) Upload(ctx context.Context, name string, data []byte) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": name}))
	kind := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if kind == "" {
		kind = "application/octet-stream"
	}
	header.Set("Content-Type", kind)
	part, err := form.CreatePart(header)
	if err == nil {
		_, err = part.Write(data)
	}
	if err = errors.Join(err, form.Close()); err != nil {
		return "", ErrUnreachable
	}
	var out struct {
		ID givenID `json:"id"`
	}
	if err := c.post(ctx, "/upload_contents", form.FormDataContentType(), body.Bytes(), &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", &APIError{Kind: "invalid_response"}
	}
	return string(out.ID), nil
}
