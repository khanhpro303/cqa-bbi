package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/notifications"
)

const notificationRouteBodyLimit = 32 << 10

type notificationRouteRequest struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
	From     string `json:"from"`
	To       string `json:"to"`
	SMTPHost string `json:"smtp_host"`
	SMTPPort int    `json:"smtp_port"`
	SMTPUser string `json:"smtp_user"`
	ChatID   string `json:"chat_id"`
	Secret   string `json:"secret"`
}

func (r notificationRouteRequest) route() notifications.NotificationRoute {
	return notifications.NotificationRoute{
		Name: r.Name, Provider: r.Provider, Enabled: r.Enabled, From: r.From, To: r.To,
		SMTPHost: r.SMTPHost, SMTPPort: r.SMTPPort, SMTPUser: r.SMTPUser, ChatID: r.ChatID,
	}
}

func bindNotificationRoute(c *gin.Context) (notificationRouteRequest, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, notificationRouteBodyLimit)
	var req notificationRouteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return notificationRouteRequest{}, false
	}
	return req, true
}

func writeNotificationRouteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, notifications.ErrRouteNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "notification_route_not_found"})
	case errors.Is(err, notifications.ErrRouteProviderChange):
		c.JSON(http.StatusBadRequest, gin.H{"error": "notification_route_provider_immutable"})
	case errors.Is(err, notifications.ErrSMTPPasswordRequired):
		c.JSON(http.StatusBadRequest, gin.H{"error": "notification_route_smtp_password_required"})
	case errors.Is(err, notifications.ErrRouteIncomplete):
		c.JSON(http.StatusBadRequest, gin.H{"error": "notification_route_incomplete"})
	case strings.Contains(err.Error(), "notification route name"),
		strings.Contains(err.Error(), "unsupported notification route provider"),
		strings.Contains(err.Error(), "notification route field"),
		strings.Contains(err.Error(), "notification route credential"),
		strings.Contains(err.Error(), "notification route sender"),
		strings.Contains(err.Error(), "notification route recipients"),
		strings.Contains(err.Error(), "smtp username"),
		strings.Contains(err.Error(), "smtp port"),
		strings.Contains(err.Error(), "smtp username"):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_notification_route", "details": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "notification_route_unavailable"})
	}
}

// ListNotificationRoutes returns tenant notification routes without credentials.
func ListNotificationRoutes(c *gin.Context) {
	routes, err := notifications.ListRoutes(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		writeNotificationRouteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"routes": routes})
}

// ListNotificationRouteOptions returns the minimal route selector payload.
func ListNotificationRouteOptions(c *gin.Context) {
	routes, err := notifications.ListRoutes(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		writeNotificationRouteError(c, err)
		return
	}
	type option struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Provider   string `json:"provider"`
		Enabled    bool   `json:"enabled"`
		Configured bool   `json:"configured"`
	}
	result := make([]option, 0, len(routes))
	for _, route := range routes {
		result = append(result, option{
			ID: route.ID, Name: route.Name, Provider: route.Provider,
			Enabled: route.Enabled, Configured: route.Configured,
		})
	}
	c.JSON(http.StatusOK, gin.H{"routes": result})
}

// CreateNotificationRoute creates a reusable tenant notification transport.
func CreateNotificationRoute(c *gin.Context) {
	req, ok := bindNotificationRoute(c)
	if !ok {
		return
	}
	route, err := notifications.CreateRoute(c.Request.Context(), middleware.GetTenantID(c), req.route(), req.Secret)
	if err != nil {
		writeNotificationRouteError(c, err)
		return
	}
	c.JSON(http.StatusCreated, route)
}

// UpdateNotificationRoute edits route metadata and rotates a secret when supplied.
func UpdateNotificationRoute(c *gin.Context) {
	req, ok := bindNotificationRoute(c)
	if !ok {
		return
	}
	route, err := notifications.UpdateRoute(c.Request.Context(), middleware.GetTenantID(c), c.Param("routeId"), req.route(), req.Secret)
	if err != nil {
		writeNotificationRouteError(c, err)
		return
	}
	c.JSON(http.StatusOK, route)
}

func SetNotificationRouteEnabled(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, notificationRouteBodyLimit)
	var req struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	route, err := notifications.SetRouteEnabled(c.Request.Context(), middleware.GetTenantID(c), c.Param("routeId"), *req.Enabled)
	if err != nil {
		writeNotificationRouteError(c, err)
		return
	}
	c.JSON(http.StatusOK, route)
}

// TestNotificationRoute verifies the saved route using its configured destination.
func TestNotificationRoute(c *gin.Context) {
	err := notifications.TestRoute(c.Request.Context(), middleware.GetTenantID(c), c.Param("routeId"))
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}
	if errors.Is(err, notifications.ErrRouteNotFound) {
		writeNotificationRouteError(c, err)
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "notification_route_test_failed", "details": err.Error()})
}
