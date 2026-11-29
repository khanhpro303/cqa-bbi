package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const notificationRouteSettingPrefix = "notification-route:"

var (
	ErrRouteNotFound        = errors.New("notification route not found")
	ErrRouteProviderChange  = errors.New("notification route provider cannot be changed")
	ErrSMTPPasswordRequired = errors.New("re-enter the SMTP password when changing the server, port, or username")
	ErrRouteIncomplete      = errors.New("complete the notification route before enabling it")
)

// NotificationRoute is the safe, tenant-scoped notification transport configuration.
// Secret is accepted by the API separately and is never serialized here.
type NotificationRoute struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	HasSecret  bool   `json:"has_secret"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	SMTPHost   string `json:"smtp_host,omitempty"`
	SMTPPort   int    `json:"smtp_port,omitempty"`
	SMTPUser   string `json:"smtp_user,omitempty"`
	ChatID     string `json:"chat_id,omitempty"`
}

type notificationRouteStored struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	SMTPHost string `json:"smtp_host,omitempty"`
	SMTPPort int    `json:"smtp_port,omitempty"`
	SMTPUser string `json:"smtp_user,omitempty"`
	ChatID   string `json:"chat_id,omitempty"`
}

func routeSettingKey(routeID string) string {
	return notificationRouteSettingPrefix + routeID
}

func validRouteID(routeID string) bool {
	if len(routeID) != 36 {
		return false
	}
	for _, r := range routeID {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func storedFromRoute(route NotificationRoute) notificationRouteStored {
	return notificationRouteStored{
		ID: route.ID, Name: route.Name, Provider: route.Provider, Enabled: route.Enabled,
		From: route.From, To: route.To, SMTPHost: route.SMTPHost, SMTPPort: route.SMTPPort,
		SMTPUser: route.SMTPUser, ChatID: route.ChatID,
	}
}

func routeFromStored(stored notificationRouteStored, hasSecret bool) NotificationRoute {
	route := NotificationRoute{
		ID: stored.ID, Name: stored.Name, Provider: stored.Provider, Enabled: stored.Enabled,
		HasSecret: hasSecret, From: stored.From, To: stored.To, SMTPHost: stored.SMTPHost,
		SMTPPort: stored.SMTPPort, SMTPUser: stored.SMTPUser, ChatID: stored.ChatID,
	}
	route.Configured = routeConfigured(route)
	return route
}

func routeConfigured(route NotificationRoute) bool {
	switch route.Provider {
	case "resend":
		return route.HasSecret && route.From != "" && route.To != ""
	case "smtp":
		validPort := route.SMTPPort == 465 || route.SMTPPort == 587 || route.SMTPPort == 2525
		hasAuthentication := route.SMTPUser == "" || route.HasSecret
		return route.SMTPHost != "" && validPort && route.From != "" && route.To != "" && hasAuthentication
	case "telegram":
		return route.HasSecret && route.ChatID != ""
	default:
		return false
	}
}

func normalizeRoute(route NotificationRoute) (NotificationRoute, error) {
	route.ID = strings.TrimSpace(route.ID)
	route.Name = strings.TrimSpace(route.Name)
	route.Provider = strings.ToLower(strings.TrimSpace(route.Provider))
	route.From = strings.TrimSpace(route.From)
	route.To = strings.TrimSpace(route.To)
	route.SMTPHost = strings.TrimSpace(route.SMTPHost)
	route.SMTPUser = strings.TrimSpace(route.SMTPUser)
	route.ChatID = strings.TrimSpace(route.ChatID)
	if route.Name == "" || len([]rune(route.Name)) > 100 {
		return NotificationRoute{}, errors.New("notification route name must contain 1 to 100 characters")
	}
	if len(route.From) > 320 || len(route.To) > 2000 || len(route.SMTPHost) > 255 || len(route.SMTPUser) > 320 || len(route.ChatID) > 100 {
		return NotificationRoute{}, errors.New("notification route field is too long")
	}
	if route.From != "" {
		if _, err := mail.ParseAddress(route.From); err != nil {
			return NotificationRoute{}, errors.New("notification route sender is not a valid email address")
		}
	}
	if route.To != "" {
		if _, err := mail.ParseAddressList(route.To); err != nil {
			return NotificationRoute{}, errors.New("notification route recipients are not valid email addresses")
		}
	}
	switch route.Provider {
	case "smtp":
		if route.SMTPPort != 0 && route.SMTPPort != 465 && route.SMTPPort != 587 && route.SMTPPort != 2525 {
			return NotificationRoute{}, errors.New("smtp port must be 465, 587, or 2525")
		}
	case "resend", "telegram":
	default:
		return NotificationRoute{}, errors.New("unsupported notification route provider")
	}
	return route, nil
}

func decodeRoute(row models.AppSetting) (NotificationRoute, error) {
	var stored notificationRouteStored
	if err := json.Unmarshal([]byte(row.ValuePlain), &stored); err != nil {
		return NotificationRoute{}, fmt.Errorf("decode notification route: %w", err)
	}
	return routeFromStored(stored, len(row.ValueEncrypted) > 0), nil
}

// ListRoutes lists safe route metadata for one tenant without decrypting credentials.
func ListRoutes(ctx context.Context, tenantID string) ([]NotificationRoute, error) {
	var rows []models.AppSetting
	if err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND setting_key LIKE ?", tenantID, notificationRouteSettingPrefix+"%").
		Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	routes := make([]NotificationRoute, 0, len(rows))
	for _, row := range rows {
		route, err := decodeRoute(row)
		if err != nil {
			return nil, err
		}
		routes = append(routes, route)
	}
	return routes, nil
}

// LoadRoute loads and decrypts a tenant-owned route for notification delivery.
func LoadRoute(ctx context.Context, tenantID, routeID string) (NotificationRoute, string, error) {
	routeID = strings.TrimSpace(routeID)
	if tenantID == "" || !validRouteID(routeID) {
		return NotificationRoute{}, "", ErrRouteNotFound
	}
	var row models.AppSetting
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenantID, routeSettingKey(routeID)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return NotificationRoute{}, "", ErrRouteNotFound
	}
	if err != nil {
		return NotificationRoute{}, "", err
	}
	route, err := decodeRoute(row)
	if err != nil {
		return NotificationRoute{}, "", err
	}
	if len(row.ValueEncrypted) == 0 {
		return route, "", nil
	}
	cfg, err := config.Load()
	if err != nil {
		return NotificationRoute{}, "", fmt.Errorf("load notification encryption configuration: %w", err)
	}
	secret, err := pkg.Decrypt(row.ValueEncrypted, cfg.EncryptionKey)
	if err != nil {
		return NotificationRoute{}, "", fmt.Errorf("decrypt notification route credential: %w", err)
	}
	return route, string(secret), nil
}

// CreateRoute creates a tenant-owned route. Secret may be empty to save an incomplete draft.
func CreateRoute(ctx context.Context, tenantID string, route NotificationRoute, secret string) (NotificationRoute, error) {
	route.ID = pkg.NewUUID()
	return saveRoute(ctx, tenantID, route, secret, false)
}

// UpdateRoute updates safe metadata and optionally rotates a route credential.
// An empty secret retains the stored credential.
func UpdateRoute(ctx context.Context, tenantID, routeID string, route NotificationRoute, secret string) (NotificationRoute, error) {
	route.ID = strings.TrimSpace(routeID)
	if !validRouteID(route.ID) {
		return NotificationRoute{}, ErrRouteNotFound
	}
	return saveRoute(ctx, tenantID, route, secret, true)
}

func saveRoute(ctx context.Context, tenantID string, route NotificationRoute, secret string, updating bool) (NotificationRoute, error) {
	route, err := normalizeRoute(route)
	if err != nil {
		return NotificationRoute{}, err
	}
	if tenantID == "" || route.ID == "" {
		return NotificationRoute{}, ErrRouteNotFound
	}
	secret = strings.TrimSpace(secret)
	if len(secret) > 1024 {
		return NotificationRoute{}, errors.New("notification route credential is too long")
	}
	if route.Provider == "smtp" && route.SMTPUser == "" && secret != "" {
		return NotificationRoute{}, errors.New("smtp username is required when a password is supplied")
	}
	var encrypted []byte
	if secret != "" {
		cfg, err := config.Load()
		if err != nil {
			return NotificationRoute{}, fmt.Errorf("load notification encryption configuration: %w", err)
		}
		encrypted, err = pkg.Encrypt([]byte(secret), cfg.EncryptionKey)
		if err != nil {
			return NotificationRoute{}, fmt.Errorf("encrypt notification route credential: %w", err)
		}
	}
	plain, err := json.Marshal(storedFromRoute(route))
	if err != nil {
		return NotificationRoute{}, err
	}
	now := time.Now()
	hasSecret := encrypted != nil
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.AppSetting
		lookup := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key = ?", tenantID, routeSettingKey(route.ID)).First(&current)
		if updating {
			if errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
				return ErrRouteNotFound
			}
			if lookup.Error != nil {
				return lookup.Error
			}
			existing, err := decodeRoute(current)
			if err != nil {
				return err
			}
			if route.Provider != existing.Provider {
				return ErrRouteProviderChange
			}
			if requiresSMTPPassword(existing, route) && route.SMTPUser != "" && encrypted == nil {
				return ErrSMTPPasswordRequired
			}
			hasSecret = len(current.ValueEncrypted) > 0 || encrypted != nil
			updates := map[string]any{"value_plain": string(plain), "updated_at": now}
			if encrypted != nil {
				updates["value_encrypted"] = encrypted
			} else if route.Provider == "smtp" && route.SMTPUser == "" && existing.HasSecret {
				updates["value_encrypted"] = nil
				hasSecret = false
			}
			return tx.Model(&current).Updates(updates).Error
		}
		if lookup.Error == nil {
			return errors.New("notification route already exists")
		}
		if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
			return lookup.Error
		}
		row := models.AppSetting{
			ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: routeSettingKey(route.ID),
			ValuePlain: string(plain), ValueEncrypted: encrypted, CreatedAt: now, UpdatedAt: now,
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return NotificationRoute{}, err
	}
	return routeFromStored(storedFromRoute(route), hasSecret), nil
}

func requiresSMTPPassword(current, updated NotificationRoute) bool {
	return current.Provider == "smtp" && current.HasSecret &&
		(current.SMTPHost != updated.SMTPHost || current.SMTPPort != updated.SMTPPort || current.SMTPUser != updated.SMTPUser)
}

// SetRouteEnabled changes only the enabled state of the current tenant route.
func SetRouteEnabled(ctx context.Context, tenantID, routeID string, enabled bool) (NotificationRoute, error) {
	if tenantID == "" || !validRouteID(routeID) {
		return NotificationRoute{}, ErrRouteNotFound
	}
	var route NotificationRoute
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.AppSetting
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key = ?", tenantID, routeSettingKey(routeID)).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRouteNotFound
		}
		if err != nil {
			return err
		}
		route, err = decodeRoute(row)
		if err != nil {
			return err
		}
		if enabled && !route.Configured {
			return ErrRouteIncomplete
		}
		route.Enabled = enabled
		plain, err := json.Marshal(storedFromRoute(route))
		if err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{"value_plain": string(plain), "updated_at": time.Now()}).Error
	})
	return route, err
}
