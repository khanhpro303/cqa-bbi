package playwright

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

var ErrCapacity = errors.New("browser runner at capacity")
var ErrDisconnected = errors.New("browser transport disconnected")

type Health struct {
	Active         int      `json:"active"`
	Parked         int      `json:"parked"`
	Capacity       int      `json:"capacity"`
	ParkedCapacity int      `json:"parked_capacity"`
	Origins        []string `json:"origins"`
	// TaskOrigins reports that the runner opens each task's approved websites.
	TaskOrigins bool `json:"task_origins"`
	// RemoteBrowsers reports that the runner can work in a browser that runs
	// somewhere else. RemoteOnly means it has no Chromium of its own.
	RemoteBrowsers bool `json:"remote_browsers"`
	RemoteOnly     bool `json:"remote_only"`
	// RemoteAuth reports that the runner uses Remote.Authorization and KeepAlive.
	RemoteAuth bool `json:"remote_auth"`
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	if c.idle() {
		return c.embedded.health(), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var status Health
	res, err := c.request(ctx, http.MethodGet, "/health", nil)
	if err != nil {
		return status, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&status) != nil || status.Capacity <= 0 {
		return Health{}, errors.New("browser runner unhealthy")
	}
	return status, nil
}

func (c *Client) Release(ctx context.Context, tenant, task string, lease uint64) error {
	if !idPattern.MatchString(tenant) || !idPattern.MatchString(task) {
		return errors.New("invalid task")
	}
	if c.idle() {
		return nil
	}
	path := "/tasks/" + tenant + "/" + task + "/" + strconv.FormatUint(lease, 10)
	return c.control(ctx, http.MethodDelete, path)
}

func (s *Session) Park(ctx context.Context) error {
	return s.client.control(ctx, http.MethodPost, "/sessions/"+s.runnerID+"/park")
}

func (c *Client) control(ctx context.Context, method, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	res, err := c.request(ctx, method, path, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == 429 {
		return ErrCapacity
	}
	if res.StatusCode != 204 {
		return errors.New("browser session transition failed")
	}
	return nil
}
