package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const sepayOAuthStateTTL = 10 * time.Minute

var sepayOAuthStatePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

type sepayMCPAdmin struct {
	key   string
	store *sepay.ConnectionStore
}

type sepayOAuthChallenge struct {
	Verifier    string `json:"verifier"`
	RedirectURI string `json:"redirect_uri"`
	Revision    string `json:"revision"`
}

func RegisterSePayMCPAdminRoutes(tenant *gin.RouterGroup, cfg *config.Config) {
	admin := sepayMCPAdmin{key: cfg.EncryptionKey, store: sepay.NewConnectionStore(cfg.EncryptionKey)}
	routes := tenant.Group("/ai-agents/sepay", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}, middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "r"))
	routes.GET("", admin.get)
	write := middleware.RequirePermission(models.PermAIEngines, "w")
	routes.POST("/authorize", write, middleware.RateLimit(6), admin.authorize)
	routes.POST("/callback", write, middleware.RateLimit(6), admin.callback)
	routes.DELETE("", write, middleware.RateLimit(6), admin.disconnect)
}

func (a sepayMCPAdmin) get(c *gin.Context) {
	status, err := a.store.Status(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	c.JSON(http.StatusOK, status)
}

func (a sepayMCPAdmin) authorize(c *gin.Context) {
	var request struct {
		RedirectURI string `json:"redirect_uri"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if c.ShouldBindJSON(&request) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	if !validSePayMCPRedirect(request.RedirectURI, c.Request.Host, tenantID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sepay_invalid_redirect"})
		return
	}
	state, stateErr := pkg.GenerateRandomString(24)
	verifier, verifierErr := pkg.GenerateRandomString(48)
	if db.RedisClient == nil || stateErr != nil || verifierErr != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	ctx := c.Request.Context()
	revision, err := a.store.Revision(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	challenge, err := json.Marshal(sepayOAuthChallenge{Verifier: verifier, RedirectURI: request.RedirectURI, Revision: revision})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	encrypted, err := pkg.EncryptToBase64(challenge, a.key)
	if err != nil || db.RedisClient.Set(ctx, sepayOAuthStateKey(tenantID, userID, state), encrypted, sepayOAuthStateTTL).Err() != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"authorization_url": sepay.AuthorizationURL(request.RedirectURI, state, verifier)})
}

func (a sepayMCPAdmin) callback(c *gin.Context) {
	var request struct {
		Code  string `json:"code"`
		State string `json:"state"`
		Iss   string `json:"iss"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if c.ShouldBindJSON(&request) != nil || request.Code == "" || len(request.Code) > 2048 ||
		!sepayOAuthStatePattern.MatchString(request.State) || request.Iss != sepay.OAuthIssuer {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if db.RedisClient == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	ctx := c.Request.Context()
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	encrypted, err := db.RedisClient.GetDel(ctx, sepayOAuthStateKey(tenantID, userID, request.State)).Result()
	if errors.Is(err, redis.Nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sepay_state_expired"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	var challenge sepayOAuthChallenge
	raw, err := pkg.DecryptFromBase64(encrypted, a.key)
	if err != nil || json.Unmarshal(raw, &challenge) != nil || challenge.Verifier == "" ||
		!validSePayMCPRedirect(challenge.RedirectURI, c.Request.Host, tenantID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sepay_state_expired"})
		return
	}
	status, err := a.store.Connect(ctx, tenantID, challenge.Revision, request.Code, challenge.Verifier, challenge.RedirectURI)
	if errors.Is(err, sepay.ErrConnectionChanged) {
		c.JSON(http.StatusConflict, gin.H{"error": "sepay_configuration_changed"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "sepay_authorization_failed"})
		return
	}
	logSePayMCPActivity(c, "sepay.mcp_connected")
	c.JSON(http.StatusOK, status)
}

func (a sepayMCPAdmin) disconnect(c *gin.Context) {
	if err := a.store.Disconnect(c.Request.Context(), middleware.GetTenantID(c)); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sepay_unavailable"})
		return
	}
	logSePayMCPActivity(c, "sepay.mcp_disconnected")
	c.Status(http.StatusNoContent)
}

func logSePayMCPActivity(c *gin.Context, action string) {
	tenantID := middleware.GetTenantID(c)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c),
		action, "sepay_mcp_connection", tenantID, "", "", c.ClientIP())
}

func validSePayMCPRedirect(rawURL, requestHost, tenantID string) bool {
	target, err := url.Parse(rawURL)
	return err == nil && requestHost != "" && tenantID != "" && target.Scheme == "https" &&
		strings.EqualFold(target.Host, requestHost) && target.User == nil &&
		target.EscapedPath() == "/"+url.PathEscape(tenantID)+"/ai-agents" && !strings.ContainsAny(rawURL, "?#")
}

func sepayOAuthStateKey(tenantID, userID, state string) string {
	return "sepay:mcp:oauth:" + tenantID + ":" + userID + ":" + state
}
