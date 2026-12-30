// Package kitesurf reaches Kitesurf, the browser for agents that Cloudflare
// runs in its Browser Run service.
package kitesurf

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

const (
	apiBase   = "wss://api.cloudflare.com/client/v4"
	checkTime = 20 * time.Second
)

// Why Cloudflare refused a browser, for a caller that tells the causes apart.
var (
	ErrKey   = errors.New("Cloudflare rejected the account ID or API token")
	ErrBusy  = errors.New("Cloudflare has no free browser yet")
	ErrLimit = errors.New("the Cloudflare account has no browser time left today")
)

var (
	accountID = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
	apiToken  = regexp.MustCompile(`^[\x21-\x7e]{1,500}$`)
	// Playwright writes this line when Cloudflare refuses its connection.
	refusedLine = regexp.MustCompile(`WebSocket error: \S+ (\d{3})\b`)
)

// Key is a Cloudflare account and an API token of it with the permission
// "Browser Run - Edit".
type Key struct {
	AccountID string `json:"account_id"`
	APIToken  string `json:"api_token"`
}

func (k Key) Set() bool { return k != Key{} }

func (k Key) Valid() bool {
	return accountID.MatchString(k.AccountID) && apiToken.MatchString(k.APIToken)
}

// Authorization is the header that opens a browser. It holds the API token.
func (k Key) Authorization() string { return "Bearer " + k.APIToken }

// Client knows where Browser Run is. One client serves every company.
type Client struct {
	Base string // for tests; empty means the public API
}

// Endpoint is the DevTools address of a new browser. Each connection to it
// opens one browser, and closing the connection ends that browser.
func (c Client) Endpoint(k Key) string {
	base := c.Base
	if base == "" {
		base = apiBase
	}
	return base + "/accounts/" + k.AccountID + "/browser-run/devtools/browser?browser=kitesurf"
}

// Check opens a browser and closes it at once. Cloudflare has no other request
// that proves the token may open one.
func (c Client) Check(ctx context.Context, k Key) error {
	if !k.Valid() {
		return ErrKey
	}
	ctx, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	conn, res, err := websocket.DefaultDialer.DialContext(ctx, c.Endpoint(k), http.Header{"Authorization": {k.Authorization()}})
	if err != nil {
		if res == nil {
			return fmt.Errorf("could not connect to Cloudflare: %w", err)
		}
		defer res.Body.Close()
		reason, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		if refused := refusal(res.StatusCode, string(reason)); refused != nil {
			return refused
		}
		return fmt.Errorf("Cloudflare answered HTTP %d", res.StatusCode)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetWriteDeadline(deadline)
	_ = conn.SetReadDeadline(deadline)
	if err := conn.WriteJSON(map[string]any{"id": 1, "method": "Browser.getVersion"}); err != nil {
		return fmt.Errorf("Kitesurf did not take a command: %w", err)
	}
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("Kitesurf did not answer: %w", err)
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(raw, &reply) != nil || reply.ID != 1 {
			continue // an event
		}
		if len(reply.Result) == 0 {
			return errors.New("Kitesurf refused a command")
		}
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), deadline)
		return nil
	}
}

func refusal(status int, reason string) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return ErrKey
	case http.StatusTooManyRequests:
		// The free plan has a daily limit. Trying again soon does not help.
		if strings.Contains(strings.ToLower(reason), "for today") {
			return ErrLimit
		}
		return ErrBusy
	}
	return nil
}

// Refusal reads why Cloudflare refused the runner's connection from the text of
// a failed browser tool. It returns nil when the text shows no known reason.
func Refusal(text string) error {
	found := refusedLine.FindStringSubmatchIndex(text)
	if found == nil {
		return nil
	}
	status, _ := strconv.Atoi(text[found[2]:found[3]])
	return refusal(status, text[found[3]:])
}
