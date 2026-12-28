package agenttask

import (
	"context"
	"errors"

	"github.com/vietbui/chat-quality-agent/notifications"
	"gorm.io/gorm"
)

// RouteMailer sends task emails through the tenant's email notification
// route (Settings > Notifications): the one the task limits name, else the
// first that can send.
type RouteMailer struct {
	DB *gorm.DB
}

// ErrNoEmailRoute means the tenant has no email route that can send.
var ErrNoEmailRoute = errors.New("chưa có kênh email đang bật trong Cài đặt thông báo")

func (m RouteMailer) route(ctx context.Context, tenantID string) (string, error) {
	limits, _, err := LoadLimits(ctx, m.DB, tenantID)
	if err != nil {
		return "", err
	}
	if limits.EmailRouteID != "" {
		if _, err := notifications.EmailRouteSender(ctx, tenantID, limits.EmailRouteID); err != nil {
			return "", ErrNoEmailRoute
		}
		return limits.EmailRouteID, nil
	}
	routes, err := notifications.ListRoutes(ctx, tenantID)
	if err != nil {
		return "", err
	}
	for _, r := range routes {
		if _, err := notifications.EmailRouteSender(ctx, tenantID, r.ID); err == nil {
			return r.ID, nil
		}
	}
	return "", ErrNoEmailRoute
}

// Ready reports whether the tenant can send task emails.
func (m RouteMailer) Ready(ctx context.Context, tenantID string) error {
	_, err := m.route(ctx, tenantID)
	return err
}

// Sender is the address the tenant's task emails come from.
func (m RouteMailer) Sender(ctx context.Context, tenantID string) (string, error) {
	routeID, err := m.route(ctx, tenantID)
	if err != nil {
		return "", err
	}
	return notifications.EmailRouteSender(ctx, tenantID, routeID)
}

// Send sends an approved email with its files.
func (m RouteMailer) Send(ctx context.Context, tenantID string, mail Mail) error {
	routeID, err := m.route(ctx, tenantID)
	if err != nil {
		return err
	}
	files := make([]notifications.EmailAttachment, 0, len(mail.Files))
	for _, f := range mail.Files {
		files = append(files, notifications.EmailAttachment{Filename: f.Name, ContentType: f.ContentType, Data: f.Data})
	}
	return notifications.SendRouteEmailFiles(ctx, tenantID, routeID, mail.To, mail.Subject, mail.HTML, files)
}
