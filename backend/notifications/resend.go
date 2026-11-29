package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	resendEmailURL    = "https://api.resend.com/emails"
	resendSendTimeout = 10 * time.Second
	resendBatchSize   = 50
)

var resendHTTPClient = &http.Client{
	Timeout: resendSendTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type resendConfig struct {
	apiKey string
	from   string
}

type resendNotifier struct {
	config resendConfig
	to     []string
	client *http.Client
}

func (n *resendNotifier) Send(ctx context.Context, subject, body string) error {
	if err := n.HealthCheck(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, resendSendTimeout)
	defer cancel()
	accepted := 0
	for batch := range slices.Chunk(n.to, resendBatchSize) {
		if err := n.sendBatch(ctx, batch, subject, body); err != nil {
			if accepted > 0 {
				return fmt.Errorf("Resend accepted %d of %d recipients before an error: %w", accepted, len(n.to), err)
			}
			return err
		}
		accepted += len(batch)
	}
	return nil
}

func (n *resendNotifier) sendBatch(ctx context.Context, recipients []string, subject, body string) error {
	payload, err := json.Marshal(struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		HTML    string   `json:"html"`
	}{From: n.config.from, To: recipients, Subject: subject, HTML: body})
	if err != nil {
		return fmt.Errorf("encode Resend email: %w", err)
	}
	resp, err := n.postEmail(ctx, payload)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		seconds, err := strconv.Atoi(resp.Header.Get("Retry-After"))
		if err == nil && seconds >= 0 && seconds <= 2 {
			resp.Body.Close()
			timer := time.NewTimer(time.Duration(seconds) * time.Second)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
			resp, err = n.postEmail(ctx, payload)
			if err != nil {
				return err
			}
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		hint := ""
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			hint = ": check the sending API key and verified sender domain"
		case http.StatusTooManyRequests:
			hint = ": rate limit exceeded"
		}
		return fmt.Errorf("Resend rejected the email (HTTP %d)%s", resp.StatusCode, hint)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || strings.TrimSpace(result.ID) == "" {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Resend response did not include an email ID")
	}
	return nil
}

func (n *resendNotifier) postEmail(ctx context.Context, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, resendEmailURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create Resend email request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+n.config.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("send Resend email: %w", err)
	}
	return resp, nil
}

// HealthCheck validates local settings, which also works with sending-only API keys.
func (n *resendNotifier) HealthCheck(_ context.Context) error {
	if n.config.apiKey == "" || n.config.from == "" {
		return errors.New("Resend requires an API key and sender address")
	}
	if _, err := mail.ParseAddress(n.config.from); err != nil {
		return errors.New("invalid Resend sender address")
	}
	if len(n.to) == 0 {
		return errors.New("Resend requires at least one email recipient")
	}
	for i, recipient := range n.to {
		if _, err := mail.ParseAddress(recipient); err != nil {
			return fmt.Errorf("invalid email recipient at position %d", i+1)
		}
	}
	return nil
}
