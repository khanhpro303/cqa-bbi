package mcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// Every connection only reads, whatever was asked when it was created.
	scopeRead     = "read"
	scopeReadJSON = `["read"]`

	codeLife   = 10 * time.Minute
	accessLife = time.Hour
	// An app that has not renewed its access for this long signs in again.
	idleLife = 30 * 24 * time.Hour
	// An access token pasted into a command line tool.
	staticLife = 90 * 24 * time.Hour
)

const lockedMessage = "Đã vượt quá số lần thử. Vui lòng đợi 15 phút."

// Brute force protection, per connection when signing in and per person when
// creating an access token: only one password can be right for either.
var (
	oauthLoginTracker   = make(map[string]*oauthLoginAttempt)
	oauthLoginTrackerMu sync.Mutex
)

type oauthLoginAttempt struct {
	count    int
	lockedAt time.Time
}

const oauthMaxAttempts = 5
const oauthLockDuration = 15 * time.Minute

func init() {
	// Cleanup expired brute force entries every 5 minutes
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[security] panic in OAuth tracker cleanup: %v", r)
			}
		}()
		for {
			time.Sleep(5 * time.Minute)
			oauthLoginTrackerMu.Lock()
			for k, v := range oauthLoginTracker {
				if !v.lockedAt.IsZero() && time.Since(v.lockedAt) >= oauthLockDuration {
					delete(oauthLoginTracker, k)
				}
			}
			oauthLoginTrackerMu.Unlock()
		}
	}()
}

func checkOAuthLockout(key string) bool {
	oauthLoginTrackerMu.Lock()
	defer oauthLoginTrackerMu.Unlock()
	a, ok := oauthLoginTracker[key]
	if !ok {
		return false
	}
	if !a.lockedAt.IsZero() && time.Since(a.lockedAt) < oauthLockDuration {
		return true
	}
	if !a.lockedAt.IsZero() && time.Since(a.lockedAt) >= oauthLockDuration {
		delete(oauthLoginTracker, key)
	}
	return false
}

func recordOAuthFailure(key string) {
	oauthLoginTrackerMu.Lock()
	defer oauthLoginTrackerMu.Unlock()
	a, ok := oauthLoginTracker[key]
	if !ok {
		a = &oauthLoginAttempt{}
		oauthLoginTracker[key] = a
	}
	a.count++
	if a.count >= oauthMaxAttempts {
		a.lockedAt = time.Now()
		log.Printf("[security] OAuth brute force lockout: key=%s", key)
	}
}

func clearOAuthFailure(key string) {
	oauthLoginTrackerMu.Lock()
	defer oauthLoginTrackerMu.Unlock()
	delete(oauthLoginTracker, key)
}

// SetupOAuthRoutes adds OAuth 2.0 routes for MCP client authentication.
func SetupOAuthRoutes(r *gin.Engine) {
	oauth := r.Group("/oauth")
	{
		oauth.GET("/authorize", handleAuthorize)
		oauth.POST("/authorize", handleAuthorizeLogin) // consent form submit
		oauth.POST("/token", handleToken)
		oauth.POST("/revoke", handleRevoke)
	}

	// Well-known metadata (RFC 8414 + RFC 9728). Clients also look under the
	// path of the MCP server.
	for _, path := range []string{"", "/mcp"} {
		r.GET("/.well-known/oauth-authorization-server"+path, handleOAuthMetadata)
		r.GET("/.well-known/oauth-protected-resource"+path, handleProtectedResourceMetadata)
	}
}

// OAuth consent page HTML template
var consentPageTmpl = template.Must(template.New("consent").Parse(`<!DOCTYPE html>
<html lang="vi">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Chat Quality Agent — Xác thực MCP</title>
<link rel="stylesheet" href="/assets/fonts/google-sans-v14.css">
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body { font-family: 'Google Sans', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif; background: #f5f5f5; display: flex; justify-content: center; align-items: center; min-height: 100vh; }
  .card { background: white; border-radius: 12px; padding: 40px; max-width: 420px; width: 100%; box-shadow: 0 2px 12px rgba(0,0,0,0.1); }
  h1 { font-size: 20px; margin-bottom: 8px; color: #1a1a1a; }
  .subtitle { font-size: 14px; color: #666; margin-bottom: 24px; }
  .client-info { background: #f0f4ff; border-radius: 8px; padding: 12px; margin-bottom: 20px; font-size: 13px; }
  .client-info strong { color: #3b5998; }
  label { display: block; font-size: 13px; font-weight: 500; margin-bottom: 4px; color: #333; }
  input, button { font-family: inherit; }
  input { width: 100%; padding: 10px 12px; border: 1px solid #ddd; border-radius: 6px; font-size: 14px; margin-bottom: 12px; }
  input:focus { outline: none; border-color: #3b5998; box-shadow: 0 0 0 2px rgba(59,89,152,0.1); }
  .btn { width: 100%; padding: 12px; background: #3b5998; color: white; border: none; border-radius: 6px; font-size: 15px; cursor: pointer; font-weight: 500; }
  .btn:hover { background: #344e86; }
  .btn:disabled { opacity: 0.6; cursor: not-allowed; }
  .error { background: #fef2f2; color: #dc2626; padding: 10px; border-radius: 6px; font-size: 13px; margin-bottom: 12px; }
  .cancel { text-align: center; margin-top: 12px; }
  .cancel a { color: #666; font-size: 13px; text-decoration: none; }
</style>
</head>
<body>
<div class="card">
  <h1>Chat Quality Agent</h1>
  <p class="subtitle">Xác thực để kết nối MCP</p>
  <div class="client-info">
    Kết nối <strong>{{.ClientName}}</strong> tại <strong>{{.Host}}</strong> xin <strong>chỉ đọc</strong> dữ liệu mà tài khoản của bạn xem được trong app.
  </div>
  {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  <form method="POST" action="/oauth/authorize">
    <input type="hidden" name="client_id" value="{{.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
    <input type="hidden" name="state" value="{{.State}}">
    <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
    <input type="hidden" name="code_challenge_method" value="S256">
    <label for="email">Email</label>
    <input type="email" id="email" name="email" required autocomplete="email" value="{{.Email}}">
    <label for="password">Mật khẩu</label>
    <input type="password" id="password" name="password" required autocomplete="current-password">
    <button type="submit" class="btn">Cho phép truy cập</button>
  </form>
  <div class="cancel"><a href="{{.CancelURL}}">Từ chối</a></div>
</div>
</body>
</html>`))

// consent is a valid request of an app to sign in.
type consent struct {
	client        models.OAuthClient
	ClientID      string
	ClientName    string
	Host          string
	RedirectURI   string
	CancelURL     string
	State         string
	CodeChallenge string
	Email         string
	Error         string
}

// readConsent checks the request, read from the query or the form. It answers
// itself when the request is not valid: nothing may be sent to an unknown address.
func readConsent(c *gin.Context, value func(string) string) (consent, bool) {
	page := consent{ClientID: value("client_id"), RedirectURI: value("redirect_uri"),
		State: value("state"), CodeChallenge: value("code_challenge")}
	if page.ClientID == "" || page.RedirectURI == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing_parameters"})
		return page, false
	}
	if err := db.DB.Where("client_id = ?", page.ClientID).First(&page.client).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client"})
		return page, false
	}
	target, err := url.Parse(page.RedirectURI)
	if err != nil || !isRedirectURIAllowed(page.RedirectURI, page.client.RedirectURIs) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_redirect_uri",
			"error_description": "Địa chỉ quay về này chưa được khai báo cho kết nối trong trang Kết nối MCP."})
		return page, false
	}
	if page.CodeChallenge == "" || value("code_challenge_method") != "S256" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "error_description": "PKCE with S256 is required"})
		return page, false
	}
	page.ClientID, page.ClientName, page.Host = page.client.ClientID, page.client.Name, target.Host
	page.CancelURL = page.backToApp(c, "error", "access_denied")
	return page, true
}

// backToApp is the app's address with the outcome added.
func (page consent) backToApp(c *gin.Context, key, value string) string {
	target, _ := url.Parse(page.RedirectURI) // parsed by readConsent
	query := target.Query()
	query.Set(key, value)
	query.Set("iss", getBaseURLFromRequest(c)) // RFC 9207
	if page.State != "" {
		query.Set("state", page.State)
	}
	target.RawQuery = query.Encode()
	return target.String()
}

func (page consent) render(c *gin.Context) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	if err := consentPageTmpl.Execute(c.Writer, page); err != nil {
		log.Printf("[mcp] consent page render error: %v", err)
	}
}

// handleAuthorize shows consent/login page (GET)
func handleAuthorize(c *gin.Context) {
	if page, ok := readConsent(c, c.Query); ok {
		page.render(c)
	}
}

// handleAuthorizeLogin processes the consent form (POST). Only the person who
// created the connection can sign in to it: anyone else would be handing their
// own data to that person.
func handleAuthorizeLogin(c *gin.Context) {
	page, ok := readConsent(c, c.PostForm)
	if !ok {
		return
	}
	page.Email = c.PostForm("email")
	if checkOAuthLockout(page.client.ID) {
		page.Error = lockedMessage
		page.render(c)
		return
	}

	recordOAuthFailure(page.client.ID)
	var user models.User
	if err := db.DB.First(&user, "id = ?", page.client.UserID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[mcp] user lookup failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error"})
		return
	}
	// An unknown person has no hash, which no password matches.
	passwordErr := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(c.PostForm("password")))
	refuse := func() {
		log.Printf("[security] OAuth login failed: email=%q ip=%s client=%s", page.Email, c.ClientIP(), page.ClientID)
		page.Error = "Email hoặc mật khẩu không đúng, hoặc kết nối này do tài khoản khác tạo."
		page.render(c)
	}
	if passwordErr != nil || !strings.EqualFold(strings.TrimSpace(page.Email), user.Email) {
		refuse()
		return
	}
	clearOAuthFailure(page.client.ID)

	code, now := generateRandomString(32), time.Now()
	dropExpired(&models.OAuthAuthorizationCode{}, page.ClientID, now)
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if err := holdPassword(tx, user); err != nil {
			return err
		}
		return tx.Create(&models.OAuthAuthorizationCode{
			ID:                  pkg.NewUUID(),
			Code:                code,
			ClientID:            page.ClientID,
			UserID:              user.ID,
			RedirectURI:         page.RedirectURI,
			Scopes:              scopeReadJSON,
			CodeChallenge:       page.CodeChallenge,
			CodeChallengeMethod: "S256",
			ExpiresAt:           now.Add(codeLife),
			CreatedAt:           now,
		}).Error
	})
	if errors.Is(err, errPasswordChanged) {
		refuse()
		return
	}
	if err != nil {
		log.Printf("[security] failed to create auth code: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error"})
		return
	}
	logConnection(c, user, page.client, "mcp.connected", "Đăng nhập kết nối MCP: "+page.client.Name)
	c.Redirect(http.StatusFound, page.backToApp(c, "code", code))
}

var errPasswordChanged = errors.New("password changed meanwhile")

// holdPassword keeps the person's password as it was checked until the
// transaction ends. One that changed meanwhile wins: db.RevokeMCPAccess ran
// before what is about to be saved.
func holdPassword(tx *gorm.DB, checked models.User) error {
	var now models.User
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("password_hash").Take(&now, "id = ?", checked.ID).Error; err != nil {
		return err
	}
	if now.PasswordHash != checked.PasswordHash {
		return errPasswordChanged
	}
	return nil
}

// dropExpired tidies up a connection's dead codes or tokens. It deletes by id
// and outside the transaction that adds one: locking the rows between them
// deadlocks with other sign-ins.
func dropExpired(row any, clientID string, before time.Time) {
	var ids []string
	err := db.DB.Model(row).Where("client_id = ? AND expires_at < ?", clientID, before).Pluck("id", &ids).Error
	if err == nil && len(ids) > 0 {
		err = db.DB.Where("id IN ?", ids).Delete(row).Error
	}
	if err != nil {
		log.Printf("[mcp] cleanup: %v", err)
	}
}

func isRedirectURIAllowed(uri, allowedJSON string) bool {
	if allowedJSON == "" || allowedJSON == "[]" {
		// No redirect URIs configured — reject (prevent open redirect)
		return false
	}
	var allowed []string
	if err := json.Unmarshal([]byte(allowedJSON), &allowed); err != nil {
		return false
	}
	return slices.Contains(allowed, uri)
}

// validRedirectURI: https, or this computer for a command line tool.
func validRedirectURI(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || len(uri) > 1024 || u.Hostname() == "" || u.User != nil || strings.Contains(uri, "#") {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname())
	}
	return false
}

// handleToken exchanges auth code for access token, or refreshes a token.
func handleToken(c *gin.Context) {
	grantType := c.PostForm("grant_type")

	switch grantType {
	case "authorization_code":
		handleAuthCodeExchange(c)
	case "refresh_token":
		handleRefreshTokenExchange(c)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported_grant_type"})
	}
}

func handleAuthCodeExchange(c *gin.Context) {
	clientID, redirectURI := c.PostForm("client_id"), c.PostForm("redirect_uri")
	var authCode models.OAuthAuthorizationCode
	if err := db.DB.Where("code = ?", c.PostForm("code")).First(&authCode).Error; err != nil {
		refuseGrant(c, err)
		return
	}
	if time.Now().After(authCode.ExpiresAt) || authCode.ClientID != clientID || (redirectURI != "" && redirectURI != authCode.RedirectURI) {
		refuseGrant(c, nil)
		return
	}
	if !verifyPKCE(c.PostForm("code_verifier"), authCode.CodeChallenge) {
		log.Printf("[security] PKCE verification failed: ip=%s client=%s", c.ClientIP(), clientID)
		refuseGrant(c, nil)
		return
	}
	if _, ok := verifyClientSecret(c, clientID); !ok {
		return
	}

	accessToken, refreshToken, now := generateRandomString(48), generateRandomString(48), time.Now()
	dropExpired(&models.OAuthToken{}, authCode.ClientID, now.Add(-idleLife))
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		// Whoever deletes the code gets the token: it works once.
		used := tx.Where("id = ?", authCode.ID).Delete(&models.OAuthAuthorizationCode{})
		if used.Error != nil {
			return used.Error
		}
		if used.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Create(&models.OAuthToken{
			ID:               pkg.NewUUID(),
			ClientID:         authCode.ClientID,
			UserID:           authCode.UserID,
			AccessTokenHash:  hashToken(accessToken),
			RefreshTokenHash: hashToken(refreshToken),
			Scopes:           scopeReadJSON,
			ExpiresAt:        now.Add(accessLife),
			CreatedAt:        now,
		}).Error
	})
	if err != nil {
		refuseGrant(c, err)
		return
	}
	answerTokens(c, accessToken, refreshToken)
}

func answerTokens(c *gin.Context, accessToken, refreshToken string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"access_token":  accessToken,
		"refresh_token": refreshToken,
		"token_type":    "Bearer",
		"expires_in":    int(accessLife.Seconds()),
		"scope":         scopeRead,
	})
}

// refuseGrant tells the app to sign in again, unless the database is at fault.
func refuseGrant(c *gin.Context, err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[mcp] token exchange failed: %v", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "temporarily_unavailable"})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_grant"})
}

// verifyClientSecret answers itself when the app is not who it says it is.
func verifyClientSecret(c *gin.Context, clientID string) (client models.OAuthClient, ok bool) {
	err := db.DB.Where("client_id = ?", clientID).First(&client).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		refuseGrant(c, err)
		return client, false
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(client.ClientSecretHash), []byte(c.PostForm("client_secret"))) != nil {
		log.Printf("[security] OAuth client refused: ip=%s client=%s", c.ClientIP(), clientID)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client"})
		return client, false
	}
	return client, true
}

func verifyPKCE(codeVerifier, codeChallenge string) bool {
	// S256: SHA256(code_verifier) == code_challenge
	h := sha256.Sum256([]byte(codeVerifier))
	return codeVerifier != "" && base64.RawURLEncoding.EncodeToString(h[:]) == codeChallenge
}

// handleRefreshTokenExchange renews the access token and keeps the refresh
// token: it only works with the client secret, and an app that loses the
// answer to a rotation would be signed out for good.
func handleRefreshTokenExchange(c *gin.Context) {
	refreshToken, clientID := c.PostForm("refresh_token"), c.PostForm("client_id")
	if refreshToken == "" {
		refuseGrant(c, nil)
		return
	}
	var entry models.OAuthToken
	if err := db.DB.Where("refresh_token_hash = ? AND client_id = ?", hashToken(refreshToken), clientID).First(&entry).Error; err != nil {
		refuseGrant(c, err)
		return
	}
	if time.Now().After(entry.ExpiresAt.Add(idleLife)) {
		refuseGrant(c, nil)
		return
	}
	client, ok := verifyClientSecret(c, clientID)
	if !ok {
		return
	}
	if client.UserID != entry.UserID { // a colleague's, from before connections were personal
		refuseGrant(c, nil)
		return
	}
	accessToken := generateRandomString(48)
	renewed := db.DB.Model(&models.OAuthToken{}).Where("id = ?", entry.ID).Updates(map[string]any{
		"access_token_hash": hashToken(accessToken), "expires_at": time.Now().Add(accessLife)})
	if renewed.Error != nil || renewed.RowsAffected == 0 { // none: revoked just now
		refuseGrant(c, renewed.Error)
		return
	}
	answerTokens(c, accessToken, refreshToken)
}

func handleRevoke(c *gin.Context) {
	token := c.PostForm("token")
	hash := hashToken(token)
	result := db.DB.Where("access_token_hash = ? OR refresh_token_hash = ?", hash, hash).Delete(&models.OAuthToken{})
	log.Printf("[security] token revoked: ip=%s affected=%d", c.ClientIP(), result.RowsAffected)
	c.JSON(http.StatusOK, gin.H{"message": "revoked"})
}

// OAuth metadata endpoints (RFC 8414 + RFC 9728)
func handleOAuthMetadata(c *gin.Context) {
	baseURL := getBaseURLFromRequest(c)
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                         baseURL,
		"authorization_endpoint":                         baseURL + "/oauth/authorize",
		"token_endpoint":                                 baseURL + "/oauth/token",
		"revocation_endpoint":                            baseURL + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_post"},
		"authorization_response_iss_parameter_supported": true,
		"scopes_supported":                               []string{scopeRead},
	})
}

func handleProtectedResourceMetadata(c *gin.Context) {
	baseURL := getBaseURLFromRequest(c)
	c.JSON(http.StatusOK, gin.H{
		"resource":                 baseURL + "/mcp",
		"authorization_servers":    []string{baseURL},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{scopeRead},
	})
}

func getBaseURLFromRequest(c *gin.Context) string {
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, c.Request.Host)
}

func generateRandomString(length int) string {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)[:length]
}

func hashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// CRUD for MCP OAuth Clients (called from API routes)

// A connection either signs in (Claude, ChatGPT) or carries an access token
// made with it (Codex, Claude Code), which is one without redirect URIs.
const (
	kindOAuth = "oauth"
	kindToken = "token"
)

func ListMCPClients(c *gin.Context) {
	userID := c.GetString("user_id")
	var clients []models.OAuthClient
	err := db.DB.Where("user_id = ?", userID).Order("created_at DESC").Find(&clients).Error
	var tokens []models.OAuthToken
	if err == nil {
		err = db.DB.Select("client_id", "expires_at").Where("user_id = ?", userID).Order("expires_at").Find(&tokens).Error
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "list_failed"})
		return
	}
	lastExpiry := make(map[string]time.Time, len(tokens))
	for _, token := range tokens {
		lastExpiry[token.ClientID] = token.ExpiresAt
	}

	type clientResponse struct {
		ID           string     `json:"id"`
		ClientID     string     `json:"client_id"`
		Name         string     `json:"name"`
		Kind         string     `json:"kind"`
		RedirectURIs []string   `json:"redirect_uris"`
		Connected    bool       `json:"connected"`
		ExpiresAt    *time.Time `json:"expires_at"`
		CreatedAt    time.Time  `json:"created_at"`
	}
	results := make([]clientResponse, len(clients))
	for i, cl := range clients {
		row := clientResponse{ID: cl.ID, ClientID: cl.ClientID, Name: cl.Name, Kind: kindOAuth, RedirectURIs: []string{}, CreatedAt: cl.CreatedAt}
		_ = json.Unmarshal([]byte(cl.RedirectURIs), &row.RedirectURIs)
		expiry, hasToken := lastExpiry[cl.ClientID]
		if len(row.RedirectURIs) == 0 {
			row.Kind = kindToken
			row.Connected = hasToken && time.Now().Before(expiry)
			if hasToken {
				row.ExpiresAt = &expiry
			}
		} else {
			row.Connected = hasToken && time.Now().Before(expiry.Add(idleLife))
		}
		results[i] = row
	}
	c.JSON(http.StatusOK, results)
}

func CreateMCPClient(c *gin.Context) {
	userID := c.GetString("user_id")
	var req struct {
		Name            string   `json:"name" binding:"required,max=255"`
		Kind            string   `json:"kind" binding:"omitempty,oneof=oauth token"`
		RedirectURIs    []string `json:"redirect_uris" binding:"max=10"`
		CurrentPassword string   `json:"current_password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	var user models.User
	if err := db.DB.First(&user, "id = ?", userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_found"})
		return
	}
	workspaces, err := openWorkspaces(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "client_creation_failed"})
		return
	}
	if len(workspaces) == 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
		return
	}

	redirectURIs := []string{}
	if req.Kind == kindToken {
		// The token works for months: a session left open is not enough.
		if !confirmPassword(c, user, req.CurrentPassword) {
			return
		}
	} else {
		if len(req.RedirectURIs) == 0 || slices.ContainsFunc(req.RedirectURIs, func(uri string) bool { return !validRedirectURI(uri) }) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_redirect_uri"})
			return
		}
		redirectURIs = req.RedirectURIs
	}

	clientSecret := "sk_" + generateRandomString(48)
	secretHash, err := bcrypt.GenerateFromPassword([]byte(clientSecret), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error"})
		return
	}
	redirectURIsJSON, _ := json.Marshal(redirectURIs)
	now := time.Now()
	client := models.OAuthClient{
		ID:               pkg.NewUUID(),
		ClientID:         "cqa_" + generateRandomString(24),
		ClientSecretHash: string(secretHash),
		Name:             req.Name,
		RedirectURIs:     string(redirectURIsJSON),
		Scopes:           scopeReadJSON,
		UserID:           userID,
		CreatedAt:        now,
	}
	answer := gin.H{"id": client.ID, "client_id": client.ClientID, "name": client.Name}
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&client).Error; err != nil {
			return err
		}
		if req.Kind != kindToken {
			answer["client_secret"] = clientSecret
			return nil
		}
		if err := holdPassword(tx, user); err != nil {
			return err
		}
		accessToken, expiresAt := "cqa_at_"+generateRandomString(48), now.Add(staticLife)
		answer["access_token"], answer["expires_at"] = accessToken, expiresAt
		return tx.Create(&models.OAuthToken{
			ID:              pkg.NewUUID(),
			ClientID:        client.ClientID,
			UserID:          userID,
			AccessTokenHash: hashToken(accessToken),
			Scopes:          scopeReadJSON,
			ExpiresAt:       expiresAt,
			CreatedAt:       now,
		}).Error
	})
	if errors.Is(err, errPasswordChanged) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wrong_current_password"})
		return
	}
	if err != nil {
		log.Printf("[mcp] failed to create connection: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "client_creation_failed"})
		return
	}
	logConnection(c, user, client, "mcp.created", "Tạo kết nối MCP: "+client.Name)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, answer)
}

// confirmPassword answers itself when the password is wrong.
func confirmPassword(c *gin.Context, user models.User, password string) bool {
	key := "create:" + user.ID
	if checkOAuthLockout(key) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "account_locked", "message": lockedMessage})
		return false
	}
	recordOAuthFailure(key)
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wrong_current_password"})
		return false
	}
	clearOAuthFailure(key)
	return true
}

func DeleteMCPClient(c *gin.Context) {
	userID := c.GetString("user_id")
	var client models.OAuthClient
	err := db.DB.Where("id = ? AND user_id = ?", c.Param("id"), userID).First(&client).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if err == nil {
		err = db.DB.Transaction(func(tx *gorm.DB) error {
			for _, row := range []any{&models.OAuthAuthorizationCode{}, &models.OAuthToken{}, &models.OAuthClient{}} {
				if err := tx.Where("client_id = ?", client.ClientID).Delete(row).Error; err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "delete_failed"})
		return
	}
	logConnection(c, models.User{ID: userID, Email: middleware.GetUserEmail(c)}, client, "mcp.revoked", "Thu hồi kết nối MCP: "+client.Name)
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// logConnection notes it in the activity log of each company the person's
// connections read.
func logConnection(c *gin.Context, user models.User, client models.OAuthClient, action, detail string) {
	workspaces, err := openWorkspaces(c.Request.Context(), user.ID)
	if err != nil {
		log.Printf("[mcp] activity log: %v", err)
	}
	for _, workspace := range workspaces {
		db.LogActivity(workspace.ID, user.ID, user.Email, action, "mcp_client", client.ID, detail, "", c.ClientIP())
	}
}
