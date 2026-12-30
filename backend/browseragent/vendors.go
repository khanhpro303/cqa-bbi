package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Vendors that rent out browsers. A policy names the one a company prefers.
const (
	VendorSteel    = "steel"
	VendorKitesurf = "kitesurf"
)

const (
	kitesurfKeySetting = "browser_kitesurf_key"
	// The session ID of a Kitesurf browser starts with this. Cloudflare gives
	// no ID: the runner's connection is the browser, and closing it ends it.
	kitesurfSession = "ks-"
)

// Keys are what a company saved for each browser vendor.
type Keys struct {
	Steel    string
	Kitesurf kitesurf.Key
}

func (k Keys) Any() bool { return k.Steel != "" || k.Kitesurf.Set() }

// Vendor is where a task without a saved sign-in opens its browser, or "" when
// the company has no vendor. A preferred vendor without a key does not count.
func (k Keys) Vendor(preferred string) string {
	switch {
	case k.Kitesurf.Set() && (preferred == VendorKitesurf || k.Steel == ""):
		return VendorKitesurf
	case k.Steel != "":
		return VendorSteel
	}
	return ""
}

func (b Browsers) Keys(ctx context.Context, tenant string) (Keys, error) {
	steelKey, err := b.Logins.Key(ctx, tenant)
	if err != nil {
		return Keys{}, err
	}
	raw, err := b.Logins.secret(ctx, tenant, kitesurfKeySetting)
	if err != nil {
		return Keys{}, err
	}
	keys := Keys{Steel: steelKey}
	if raw != "" && json.Unmarshal([]byte(raw), &keys.Kitesurf) != nil {
		return Keys{}, errors.New("invalid stored Kitesurf key")
	}
	return keys, nil
}

// SaveKitesurfKey stores a key that Cloudflare accepts. An empty key removes
// it. Open browsers stay: the runner's connection ends them without the key.
// Nothing may end one at the runner while its task waits for a person, because
// the approved task comes back with the lease that the runner then refuses.
func (b Browsers) SaveKitesurfKey(ctx context.Context, tenant string, key kitesurf.Key) error {
	value := ""
	if key.Set() {
		if err := b.Kitesurf.Check(ctx, key); err != nil {
			return err
		}
		raw, err := json.Marshal(key)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	return b.Logins.saveSecret(ctx, tenant, kitesurfKeySetting, value)
}

// place is where a task opens its browser, and the saved sign-in it uses there.
type place struct {
	keys   Keys
	vendor string // "" is the runner's own Chromium
	login  *models.BrowserLogin
}

func (p place) loginID() string {
	if p.login == nil {
		return ""
	}
	return p.login.ID
}

func (b Browsers) place(ctx context.Context, task models.BrowserTask) (place, error) {
	keys, err := b.Keys(ctx, task.TenantID)
	if err != nil {
		return place{}, err
	}
	if !keys.Any() {
		if b.Runner.RemoteOnly() {
			return place{}, vendorMissing
		}
		return place{}, nil
	}
	policy, err := b.Policies.Load(ctx, task.TenantID)
	if err != nil {
		return place{}, err
	}
	login, err := b.Logins.forTask(ctx, policy.Grants[task.AgentID], task)
	if err != nil {
		return place{}, err
	}
	if login == nil {
		return place{keys: keys, vendor: keys.Vendor(policy.Vendor)}, nil
	}
	// Only Steel keeps sign-ins. Without one the task would work signed out.
	if keys.Steel == "" {
		return place{}, steelMissing
	}
	return place{keys: keys, vendor: VendorSteel, login: login}, nil
}

func isKitesurf(sessionID string) bool { return strings.HasPrefix(sessionID, kitesurfSession) }

func newKitesurfSession() string { return kitesurfSession + uuid.NewString() }

// kitesurf describes a Kitesurf browser to the runner, which opens it with its
// first connection. Cloudflare ends a browser that gets no command for a minute,
// so the runner keeps it busy while a person decides.
func (b Browsers) kitesurf(key kitesurf.Key, sessionID string, until time.Time) playwright.Remote {
	return playwright.Remote{ID: sessionID, Endpoint: b.Kitesurf.Endpoint(key), ExpiresAt: until.UnixMilli(),
		Authorization: key.Authorization(), KeepAlive: true}
}

// connect makes the runner open its connection now. Cloudflare accepts or
// refuses the browser only then, and the task needs the reason of a refusal.
func connect(ctx context.Context, session *playwright.Session) error {
	if _, err := session.ListTools(ctx); err != nil {
		return fmt.Errorf("%w: %w", playwright.ErrDisconnected, err)
	}
	result, err := session.CallTool(ctx, "browser_snapshot", json.RawMessage(`{}`))
	if err != nil || !result.IsError {
		return err
	}
	switch refused := kitesurf.Refusal(result.Text); {
	case errors.Is(refused, kitesurf.ErrBusy):
		return playwright.ErrCapacity
	case refused != nil:
		return setupError(refused)
	}
	return errors.New("the Kitesurf browser did not open")
}
