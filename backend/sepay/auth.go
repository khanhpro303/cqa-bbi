// Package sepay receives SePay bank-transaction webhooks
// (https://developer.sepay.vn/vi/sepay-webhooks/tich-hop-webhook) and turns
// each transaction into an event for "Tác vụ AI" jobs of type
// "Báo tiền chuyển khoản (SePay)", which post a notice into staff groups.
//
// The webhook is a notice feed, not a payment verifier: CQA does not mark
// orders paid. So the SePay webhook must be created with "Dùng để xác thực
// thanh toán" OFF, and the endpoint replies {"success": true} as soon as the
// transaction is safely stored.
package sepay

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Tenant settings.
const (
	KeyAuthType  = "sepay_webhook_auth_type" // hmac | apikey
	KeySecret    = "sepay_webhook_secret"    // encrypted HMAC secret or API key
	KeyLastError = "sepay_webhook_last_error"

	AuthHMAC   = "hmac"
	AuthAPIKey = "apikey"
)

// MaxClockSkew is how old (or how far in the future) a signed request may be.
const MaxClockSkew = 5 * time.Minute

// Errors of Verify. None of them carries secret material.
var (
	ErrNotConfigured  = errors.New("chưa cài khoá bảo mật SePay trong CQA")
	ErrMissingAuth    = errors.New("SePay không gửi kèm chữ ký / API key")
	ErrBadSignature   = errors.New("chữ ký không khớp khoá bảo mật")
	ErrExpired        = errors.New("chữ ký đã quá hạn 5 phút (lệch giờ hoặc gửi lại yêu cầu cũ)")
	ErrBadAPIKey      = errors.New("API key không khớp")
	ErrUnknownAuth    = errors.New("kiểu xác thực không hỗ trợ")
	errSecretTooShort = errors.New("khoá bảo mật cần ít nhất 16 ký tự")
)

// Auth is the tenant's webhook authentication.
type Auth struct {
	Type   string
	Secret string
}

// WebhookStatus is the webhook authentication status shown in settings.
type WebhookStatus struct {
	AuthType   string     `json:"auth_type"`
	HasSecret  bool       `json:"has_secret"`
	SecretHint string     `json:"secret_hint"` // last 4 characters
	LastError  *LastError `json:"last_error,omitempty"`
}

// LastError is the latest rejected webhook call, for troubleshooting.
type LastError struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
}

// LoadAuth reads and decrypts the tenant's webhook authentication.
func LoadAuth(ctx context.Context, database *gorm.DB, tenantID, encryptionKey string) (Auth, error) {
	var rows []models.AppSetting
	if err := database.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, []string{KeyAuthType, KeySecret}).Find(&rows).Error; err != nil {
		return Auth{}, err
	}
	auth := Auth{Type: AuthHMAC}
	for _, row := range rows {
		switch row.SettingKey {
		case KeyAuthType:
			if t := strings.TrimSpace(row.ValuePlain); t == AuthAPIKey || t == AuthHMAC {
				auth.Type = t
			}
		case KeySecret:
			if len(row.ValueEncrypted) == 0 {
				continue
			}
			plain, err := pkg.Decrypt(row.ValueEncrypted, encryptionKey)
			if err != nil {
				return Auth{}, err
			}
			auth.Secret = string(plain)
		}
	}
	return auth, nil
}

// LoadStatus returns the connection state without the secret.
func LoadStatus(ctx context.Context, database *gorm.DB, tenantID, encryptionKey string) (WebhookStatus, error) {
	auth, err := LoadAuth(ctx, database, tenantID, encryptionKey)
	if err != nil {
		return WebhookStatus{}, err
	}
	st := WebhookStatus{AuthType: auth.Type, HasSecret: auth.Secret != ""}
	if r := []rune(auth.Secret); len(r) >= 4 {
		st.SecretHint = string(r[len(r)-4:])
	}
	var row models.AppSetting
	if database.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenantID, KeyLastError).Limit(1).Find(&row).Error == nil && row.ValuePlain != "" {
		var last LastError
		if json.Unmarshal([]byte(row.ValuePlain), &last) == nil && !last.At.IsZero() {
			st.LastError = &last
		}
	}
	return st, nil
}

// SaveAuth stores the authentication type and, when secret is not empty, a
// new secret (encrypted). An empty secret keeps the stored one.
func SaveAuth(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, authType, secret string) error {
	if authType != AuthHMAC && authType != AuthAPIKey {
		return ErrUnknownAuth
	}
	secret = strings.TrimSpace(secret)
	now := time.Now()
	rows := []models.AppSetting{{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: KeyAuthType, ValuePlain: authType, CreatedAt: now, UpdatedAt: now}}
	if secret != "" {
		if len([]rune(secret)) < 16 {
			return errSecretTooShort
		}
		enc, err := pkg.Encrypt([]byte(secret), encryptionKey)
		if err != nil {
			return err
		}
		rows = append(rows, models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: KeySecret, ValueEncrypted: enc, CreatedAt: now, UpdatedAt: now})
	}
	return database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "value_encrypted", "updated_at"}),
	}).Create(&rows).Error
}

// GenerateSecret returns a new random secret for the SePay form.
func GenerateSecret() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// Headers holds the request headers Verify reads.
type Headers struct {
	Signature     string // X-SePay-Signature: sha256=<hex>
	Timestamp     string // X-SePay-Timestamp: unix seconds
	Authorization string // Authorization: Apikey <key>
}

// Verify checks a webhook call against the tenant's authentication. It
// fails closed: no stored secret rejects every call.
func Verify(auth Auth, h Headers, rawBody []byte, now time.Time) error {
	if auth.Secret == "" {
		return ErrNotConfigured
	}
	switch auth.Type {
	case AuthHMAC:
		sig := strings.TrimSpace(h.Signature)
		ts := strings.TrimSpace(h.Timestamp)
		if sig == "" || ts == "" {
			return ErrMissingAuth
		}
		unix, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			return ErrBadSignature
		}
		if d := now.Sub(time.Unix(unix, 0)); d > MaxClockSkew || d < -MaxClockSkew {
			return ErrExpired
		}
		mac := hmac.New(sha256.New, []byte(auth.Secret))
		mac.Write([]byte(ts))
		mac.Write([]byte{'.'})
		mac.Write(rawBody)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) != 1 {
			return ErrBadSignature
		}
		return nil
	case AuthAPIKey:
		got := strings.TrimSpace(h.Authorization)
		const prefix = "apikey "
		if len(got) <= len(prefix) || !strings.EqualFold(got[:len(prefix)], prefix) {
			return ErrMissingAuth
		}
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got[len(prefix):])), []byte(auth.Secret)) != 1 {
			return ErrBadAPIKey
		}
		return nil
	default:
		return ErrUnknownAuth
	}
}

var lastErrorWrites = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// RecordRejected remembers the latest rejected call (at most once a minute
// per tenant, so a flood of bad calls does not hammer the database).
func RecordRejected(ctx context.Context, database *gorm.DB, tenantID string, reason error, now time.Time) {
	lastErrorWrites.Lock()
	if prev, ok := lastErrorWrites.at[tenantID]; ok && now.Sub(prev) < time.Minute {
		lastErrorWrites.Unlock()
		return
	}
	lastErrorWrites.at[tenantID] = now
	lastErrorWrites.Unlock()
	value, _ := json.Marshal(LastError{At: now.UTC(), Reason: reason.Error()})
	row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: KeyLastError, ValuePlain: string(value), CreatedAt: now, UpdatedAt: now}
	database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&row)
}

// ClearRejected forgets the latest rejected call (after a call succeeds or
// the key changes).
func ClearRejected(ctx context.Context, database *gorm.DB, tenantID string) {
	database.WithContext(ctx).Where("tenant_id = ? AND setting_key = ? AND value_plain <> ''", tenantID, KeyLastError).
		Model(&models.AppSetting{}).Updates(map[string]any{"value_plain": "", "updated_at": time.Now()})
}
