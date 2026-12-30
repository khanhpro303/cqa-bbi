package drivekb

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
	"net/url"
)

// writeScope lets a client change files. The sync never has it (driveScope).
const writeScope = "https://www.googleapis.com/auth/drive"

const noteMime = "text/markdown"

// errExists is how Google answers a new file whose ID is taken: an earlier
// attempt did create it.
var errExists = errors.New("a file with this ID exists")

// with is another client of the same Google, that signs in in its own way.
func (c *driveClient) with(scope string, refresh url.Values) *driveClient {
	return &driveClient{
		email: c.email, keyID: c.keyID, key: c.key, scope: scope, refresh: refresh,
		tokenURL: c.tokenURL, baseURL: c.baseURL, uploadURL: c.uploadURL, retryDelay: c.retryDelay,
	}
}

// send makes one change. It is never repeated here: whoever asked looks at the
// file first, because the change may have been made although no answer came.
func (c *driveClient) send(ctx context.Context, method, address string, query url.Values, contentType string, body []byte, out any) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	query.Set("supportsAllDrives", "true")
	req, err := http.NewRequestWithContext(ctx, method, address+"?"+query.Encode(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := driveHTTP.Do(req)
	if err != nil {
		return coded(ErrUnavailable, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
	case http.StatusConflict:
		return errExists
	default:
		_, err := c.refusal(resp)
		return err
	}
	if out == nil {
		return nil
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err == nil {
		err = json.Unmarshal(answer, out)
	}
	if err != nil {
		return coded(ErrUnavailable, fmt.Errorf("read Drive response: %w", err))
	}
	return nil
}

// replace puts content in place of what a file holds. Google keeps the version
// before it in the history of the file.
func (c *driveClient) replace(ctx context.Context, id string, content []byte) (f driveFile, err error) {
	err = c.send(ctx, http.MethodPatch, c.uploadURL+"/files/"+url.PathEscape(id),
		url.Values{"uploadType": {"media"}, "fields": {fileFields}}, noteMime, content, &f)
	return f, err
}

// newID asks Google for the ID of a file to create.
func (c *driveClient) newID(ctx context.Context) (string, error) {
	var out struct {
		IDs []string `json:"ids"`
	}
	if err := c.getJSON(ctx, "/files/generateIds", url.Values{"count": {"1"}, "fields": {"ids"}}, &out); err != nil {
		return "", err
	}
	if len(out.IDs) == 0 {
		return "", coded(ErrUnavailable, errors.New("no file ID"))
	}
	return out.IDs[0], nil
}

// create makes a note in a folder under an ID from newID.
func (c *driveClient) create(ctx context.Context, id, parent, name string, content []byte) (f driveFile, err error) {
	about, err := json.Marshal(map[string]any{"id": id, "name": name, "mimeType": noteMime, "parents": []string{parent}})
	if err != nil {
		return f, err
	}
	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	for _, part := range []struct {
		mime string
		data []byte
	}{{"application/json; charset=UTF-8", about}, {noteMime, content}} {
		w, err := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {part.mime}})
		if err != nil {
			return f, err
		}
		if _, err := w.Write(part.data); err != nil {
			return f, err
		}
	}
	if err := parts.Close(); err != nil {
		return f, err
	}
	err = c.send(ctx, http.MethodPost, c.uploadURL+"/files", url.Values{"uploadType": {"multipart"}, "fields": {fileFields}},
		"multipart/related; boundary="+parts.Boundary(), body.Bytes(), &f)
	return f, err
}

// delete removes a file that this app just made, for good.
func (c *driveClient) delete(ctx context.Context, id string) error {
	return c.send(ctx, http.MethodDelete, c.baseURL+"/files/"+url.PathEscape(id), url.Values{}, "", nil, nil)
}
