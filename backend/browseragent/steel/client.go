// Package steel runs browsers in the Steel cloud (steel.dev).
package steel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const apiBase = "https://api.steel.dev"

// Why Steel refused a request, for a caller that tells the causes apart.
var (
	ErrKey      = errors.New("Steel rejected the API key")
	ErrCredit   = errors.New("Steel credits are exhausted")
	ErrBusy     = errors.New("Steel has no free browser yet")
	ErrProfile  = errors.New("Steel no longer has the saved sign-in")
	ErrNotFound = errors.New("Steel does not know this resource")
)

// Client calls the Steel API. The caller passes the company's API key to each
// method, so one client serves every company.
type Client struct {
	Base string // for tests; empty means the public API
	HTTP *http.Client
}

// Options describes a browser. ProfileID signs it in with a saved profile.
// SaveProfile writes the cookies back to the profile when the browser ends.
type Options struct {
	Timeout     time.Duration
	ProfileID   string
	SaveProfile bool
}

type Session struct {
	ID string `json:"id"`
	// Endpoint and ViewURL each hold a token that gives control of the browser.
	Endpoint  string `json:"websocketUrl"`
	ViewURL   string `json:"debugUrl"`
	ProfileID string `json:"profileId"`
	Status    string `json:"status"`
}

func (s Session) Live() bool { return s.Status == "live" }

// Profile states that CQA acts on.
const (
	ProfileReady     = "READY"
	ProfileUploading = "UPLOADING"
)

// Profile is a saved sign-in. Only its first save shows as UPLOADING. During a
// later one it stays READY, and UpdatedAt changes when Steel is done.
type Profile struct {
	Status    string `json:"status"`
	UpdatedAt string `json:"updatedAt"`
}

func (c Client) Create(ctx context.Context, key string, o Options) (Session, error) {
	body := map[string]any{
		"timeout": o.Timeout.Milliseconds(),
		// Steel records each browser by default. These pages hold company data.
		"recording": false,
	}
	if o.ProfileID != "" {
		body["profileId"] = o.ProfileID
	}
	if o.SaveProfile {
		body["persistProfile"] = true
	}
	var session Session
	err := c.call(ctx, key, http.MethodPost, "/v1/sessions", body, &session)
	if o.ProfileID != "" && errors.Is(err, ErrNotFound) {
		return Session{}, ErrProfile
	}
	if err != nil {
		return Session{}, err
	}
	// The runner checks the endpoint. The view opens in a person's browser.
	view, err := url.Parse(session.ViewURL)
	if session.ID == "" || session.Endpoint == "" || err != nil || view.Scheme != "https" || view.Host == "" {
		return session, errors.New("Steel returned an incomplete browser")
	}
	return session, nil
}

func (c Client) Get(ctx context.Context, key, id string) (Session, error) {
	var session Session
	err := c.call(ctx, key, http.MethodGet, "/v1/sessions/"+url.PathEscape(id), nil, &session)
	return session, err
}

// Release ends a browser. Steel then saves its profile. Releasing a browser
// that already ended succeeds.
func (c Client) Release(ctx context.Context, key, id string) error {
	err := c.call(ctx, key, http.MethodPost, "/v1/sessions/"+url.PathEscape(id)+"/release", nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (c Client) Navigate(ctx context.Context, key, id, page string) error {
	command := map[string]any{"commands": []map[string]string{{"command": "navigate", "url": page}}}
	return c.call(ctx, key, http.MethodPost, "/v1/sessions/"+url.PathEscape(id)+"/commands", command, nil)
}

func (c Client) Profile(ctx context.Context, key, id string) (Profile, error) {
	var profile Profile
	err := c.call(ctx, key, http.MethodGet, "/v1/profiles/"+url.PathEscape(id), nil, &profile)
	return profile, err
}

func (c Client) DeleteProfile(ctx context.Context, key, id string) error {
	err := c.call(ctx, key, http.MethodDelete, "/v1/profiles/"+url.PathEscape(id), nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// Check reports whether Steel accepts the key. It starts no browser.
func (c Client) Check(ctx context.Context, key string) error {
	return c.call(ctx, key, http.MethodGet, "/v1/sessions?limit=1", nil, nil)
}

func (c Client) call(ctx context.Context, key, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	base, client := c.Base, c.HTTP
	if base == "" {
		base = apiBase
	}
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("steel-api-key", key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not connect to Steel: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrKey
	case http.StatusPaymentRequired:
		return ErrCredit
	case http.StatusConflict, http.StatusTooManyRequests:
		return ErrBusy
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusUnprocessableEntity:
		reason, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		if bytes.Contains(reason, []byte("profile_")) {
			return ErrProfile
		}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("Steel answered HTTP %d", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out); err != nil {
		return errors.New("Steel returned an unreadable answer")
	}
	return nil
}
