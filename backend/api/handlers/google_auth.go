package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	googleAuthorizeURL = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL     = "https://oauth2.googleapis.com/token"
	googleCallbackPath = "/api/v1/auth/google/callback"
	googleFlowCookie   = "cqa_google_flow"
	googleFlowTTL      = 10 * time.Minute
	// The state starts with what the flow is for, so that a callback whose
	// cookie is gone still returns to the page it came from.
	googleSignInState = "signin_"
	googleLinkState   = "link_"
	googleDriveState  = "drive_" // knowledge_drive_training.go
)

var (
	errGoogleUnavailable    = errors.New("Google is unavailable")
	errGoogleRejected       = errors.New("Google sign-in was rejected")
	errGoogleAlreadyLinked  = errors.New("one side already has another Google link")
	errGoogleSessionExpired = errors.New("the password changed after the link was started")
)

// GoogleAuthHandler signs existing users in with a Google account they linked
// from their profile. Google never creates a user, matches one by email or
// grants access to a company.
type GoogleAuthHandler struct {
	clientID     string
	clientSecret string
	flowKey      string
	tokenURL     string
	httpClient   *http.Client
	now          func() time.Time
	// connectAuthor keeps the account that makes new notes on Google Drive.
	connectAuthor func(ctx context.Context, tenantID string, who drivekb.NewAuthor) error
}

// googleFlow is one trip to Google. It travels in a sealed cookie, which binds
// it to the browser that started it and leaves nothing to store or clean up.
type googleFlow struct {
	State       string `json:"state"`
	Nonce       string `json:"nonce"`
	Verifier    string `json:"verifier"`
	RedirectURI string `json:"redirect_uri"`
	ExpiresAt   int64  `json:"expires_at"`
	// Set when an existing user links an account.
	UserID         string `json:"user_id,omitempty"`
	CredentialHash string `json:"credential_hash,omitempty"`
	ReturnPath     string `json:"return_path,omitempty"`
	// Set when an admin lets the app make notes in the company's folder.
	TenantID string `json:"tenant_id,omitempty"`
	FolderID string `json:"folder_id,omitempty"`
	Scope    string `json:"scope,omitempty"` // asked besides who they are
}

// purpose is what the state of f starts with.
func (f googleFlow) purpose() string {
	switch {
	case f.TenantID != "":
		return googleDriveState
	case f.UserID != "":
		return googleLinkState
	}
	return googleSignInState
}

type googleClaims struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Nonce         string `json:"nonce"`
	jwt.RegisteredClaims
}

// googleGrant is what Google gave for a code: who they are, and what else they
// allowed.
type googleGrant struct {
	googleClaims
	RefreshToken string
	Scopes       []string
}

func NewGoogleAuthHandler(cfg *config.Config) *GoogleAuthHandler {
	// A key of its own: nothing else encrypted by the app opens as a flow.
	mac := hmac.New(sha256.New, []byte(cfg.EncryptionKey))
	_, _ = mac.Write([]byte("google-oauth-flow"))
	return &GoogleAuthHandler{
		clientID:     strings.TrimSpace(cfg.GoogleOAuthClientID),
		clientSecret: strings.TrimSpace(cfg.GoogleOAuthClientSecret),
		flowKey:      string(mac.Sum(nil)),
		tokenURL:     googleTokenURL,
		httpClient: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:           time.Now,
		connectAuthor: drivekb.New(cfg).ConnectAuthor,
	}
}

func (h *GoogleAuthHandler) enabled() bool { return h.clientID != "" && h.clientSecret != "" }

// PublicConfig tells the sign-in page whether to offer Google.
func (h *GoogleAuthHandler) PublicConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"enabled": h.enabled()})
}

// StartSignIn returns the Google address to continue at.
func (h *GoogleAuthHandler) StartSignIn(c *gin.Context) {
	h.start(c, googleFlow{})
}

// StartLink does the same for a signed-in user who confirmed their password.
func (h *GoogleAuthHandler) StartLink(c *gin.Context) {
	var req struct {
		CurrentPassword string `json:"current_password" binding:"required"`
		ReturnPath      string `json:"return_path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	user, ok := googleConfirmPassword(c, req.CurrentPassword)
	if !ok {
		return
	}
	h.start(c, googleFlow{
		UserID: user.ID, CredentialHash: hashFacebookOAuthSecret(user.PasswordHash), ReturnPath: safeFacebookAccountReturnPath(req.ReturnPath),
	})
}

func (h *GoogleAuthHandler) start(c *gin.Context, flow googleFlow) {
	c.Header("Cache-Control", "no-store")
	if !h.enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "google_login_not_configured"})
		return
	}
	var secrets [3]string
	for i := range secrets {
		secret, err := pkg.GenerateRandomString(32)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "connect_failed"})
			return
		}
		secrets[i] = strings.TrimRight(secret, "=")
	}
	origin := browserRequestOrigin(c)
	if origin == "" {
		origin = getBaseURL(c)
	}
	flow.State, flow.Nonce, flow.Verifier = flow.purpose()+secrets[0], secrets[1], secrets[2]
	flow.RedirectURI, flow.ExpiresAt = origin+googleCallbackPath, h.now().Add(googleFlowTTL).Unix()
	raw, err := json.Marshal(flow)
	if err == nil {
		raw, err = pkg.Encrypt(raw, h.flowKey)
	}
	if err != nil {
		log.Printf("[google-auth] seal flow failed: error=%v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "connect_failed"})
		return
	}
	setGoogleFlowCookie(c, base64.RawURLEncoding.EncodeToString(raw), int(googleFlowTTL.Seconds()))
	challenge := sha256.Sum256([]byte(flow.Verifier))
	query := url.Values{
		"client_id": {h.clientID}, "redirect_uri": {flow.RedirectURI}, "response_type": {"code"}, "scope": {"openid email"},
		"state": {flow.State}, "nonce": {flow.Nonce}, "prompt": {"select_account"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	if flow.Scope != "" {
		// A token that outlives the visit comes only with a fresh consent.
		query.Set("scope", "openid email "+flow.Scope)
		query.Set("access_type", "offline")
		query.Set("prompt", "select_account consent")
	}
	c.JSON(http.StatusOK, gin.H{"redirect_url": googleAuthorizeURL + "?" + query.Encode()})
}

func setGoogleFlowCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: googleFlowCookie, Value: value, Path: googleCallbackPath, MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

// openFlow returns the flow this browser started, if state belongs to it.
func (h *GoogleAuthHandler) openFlow(c *gin.Context, state string) (googleFlow, bool) {
	var flow googleFlow
	cookie, err := c.Cookie(googleFlowCookie)
	if err != nil {
		return flow, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil {
		return flow, false
	}
	raw, err := pkg.Decrypt(sealed, h.flowKey)
	if err != nil || json.Unmarshal(raw, &flow) != nil {
		return flow, false
	}
	return flow, flow.State != "" && subtle.ConstantTimeCompare([]byte(flow.State), []byte(state)) == 1 &&
		h.now().Unix() < flow.ExpiresAt && strings.HasPrefix(state, flow.purpose())
}

// Callback is where Google returns to, whatever the flow is for.
func (h *GoogleAuthHandler) Callback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	state := c.Query("state")
	flow, ok := h.openFlow(c, state)
	finish := func(result string) {
		if strings.HasPrefix(state, googleLinkState) {
			c.Redirect(http.StatusFound, safeFacebookAccountReturnPath(flow.ReturnPath)+"?google_link="+url.QueryEscape(result))
			return
		}
		if strings.HasPrefix(state, googleDriveState) {
			c.Redirect(http.StatusFound, driveAuthorReturn(flow, result))
			return
		}
		c.Redirect(http.StatusFound, "/login?google_login="+url.QueryEscape(result))
	}
	if !ok {
		// The cookie stays: it may belong to a newer attempt in another tab.
		log.Printf("[security] Google callback rejected: ip=%s", c.ClientIP())
		finish("session_expired")
		return
	}
	setGoogleFlowCookie(c, "", -1)
	if !h.enabled() {
		finish("google_login_not_configured")
		return
	}
	code := strings.TrimSpace(c.Query("code"))
	if c.Query("error") != "" || code == "" {
		finish("oauth_denied")
		return
	}
	grant, err := h.exchange(c.Request.Context(), code, flow)
	if err != nil {
		log.Printf("[google-auth] verification failed: ip=%s error=%v", c.ClientIP(), err)
		if errors.Is(err, errGoogleUnavailable) {
			finish("google_service_unavailable")
		} else {
			finish("google_rejected")
		}
		return
	}
	account := models.GoogleIdentity{Subject: grant.Subject, Email: strings.ToLower(strings.TrimSpace(grant.Email))}
	switch flow.purpose() {
	case googleDriveState:
		finish(h.keepDriveAuthor(c, flow, grant, account.Email))
	case googleLinkState:
		finish(h.link(c, flow, account))
	default:
		finish(h.signIn(c, account))
	}
}

// exchange trades the code for the ID token and checks that it was issued by
// Google, to this app, for this flow. The token comes straight from Google
// over TLS, which stands in for checking its signature:
// https://developers.google.com/identity/openid-connect/openid-connect#obtainuserinfo
func (h *GoogleAuthHandler) exchange(ctx context.Context, code string, flow googleFlow) (googleGrant, error) {
	var grant googleGrant
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {h.clientID}, "client_secret": {h.clientSecret},
		"redirect_uri": {flow.RedirectURI}, "code_verifier": {flow.Verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return grant, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return grant, fmt.Errorf("%w: %v", errGoogleUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests {
		return grant, fmt.Errorf("%w: token status %d", errGoogleUnavailable, resp.StatusCode)
	}
	var out struct {
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.IDToken == "" {
		return grant, fmt.Errorf("%w: token status %d", errGoogleRejected, resp.StatusCode)
	}
	grant.RefreshToken, grant.Scopes = out.RefreshToken, strings.Fields(out.Scope)
	if _, _, err := jwt.NewParser().ParseUnverified(out.IDToken, &grant.googleClaims); err != nil {
		return grant, fmt.Errorf("%w: unreadable ID token", errGoogleRejected)
	}
	validator := jwt.NewValidator(jwt.WithAudience(h.clientID), jwt.WithExpirationRequired(), jwt.WithLeeway(time.Minute), jwt.WithTimeFunc(h.now))
	if err := validator.Validate(grant.googleClaims); err != nil {
		return grant, fmt.Errorf("%w: %v", errGoogleRejected, err)
	}
	switch {
	case grant.Issuer != "https://accounts.google.com" && grant.Issuer != "accounts.google.com":
		return grant, fmt.Errorf("%w: issuer", errGoogleRejected)
	case subtle.ConstantTimeCompare([]byte(grant.Nonce), []byte(flow.Nonce)) != 1:
		return grant, fmt.Errorf("%w: nonce", errGoogleRejected)
	case grant.Subject == "" || grant.Email == "" || !grant.EmailVerified:
		return grant, fmt.Errorf("%w: no verified account", errGoogleRejected)
	}
	return grant, nil
}

// signIn starts a session for the user who linked this Google account.
func (h *GoogleAuthHandler) signIn(c *gin.Context, account models.GoogleIdentity) string {
	ctx := c.Request.Context()
	var identity models.GoogleIdentity
	// One query reads the link with the token version: a password reset in
	// between would otherwise hand a removed link a valid session.
	err := db.DB.WithContext(ctx).Joins("User").Where("google_identities.subject = ?", account.Subject).Take(&identity).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[security] Google sign-in rejected: ip=%s reason=account_not_linked", c.ClientIP())
		return "google_account_not_linked"
	}
	if err == nil {
		err = db.DB.WithContext(ctx).Model(&models.GoogleIdentity{}).
			Where("user_id = ? AND subject = ?", identity.UserID, account.Subject).Update("email", account.Email).Error
	}
	if err != nil {
		log.Printf("[google-auth] sign-in lookup failed: ip=%s error=%v", c.ClientIP(), err)
		return "database_error"
	}
	refreshToken, err := middleware.GenerateRefreshToken(identity.UserID, identity.User.TokenVersion)
	if err != nil {
		log.Printf("[google-auth] refresh token failed: user=%s error=%v", identity.UserID, err)
		return "database_error"
	}
	setRefreshCookie(c, refreshToken)
	googleLogActivity(c, identity.User, "user.login_google", "Google login from "+c.ClientIP())
	return "success"
}

// link attaches the account to the user who started the flow, unless their
// password was replaced since: then whoever started it may no longer own it.
func (h *GoogleAuthHandler) link(c *gin.Context, flow googleFlow, account models.GoogleIdentity) string {
	account.UserID = flow.UserID
	var user models.User
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&user, "id = ?", flow.UserID).Error; err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(hashFacebookOAuthSecret(user.PasswordHash)), []byte(flow.CredentialHash)) != 1 {
			return errGoogleSessionExpired
		}
		var linked []models.GoogleIdentity
		if err := tx.Where("subject = ? OR user_id = ?", account.Subject, account.UserID).Find(&linked).Error; err != nil {
			return err
		}
		if len(linked) == 1 && linked[0].UserID == account.UserID && linked[0].Subject == account.Subject {
			return tx.Model(&linked[0]).Update("email", account.Email).Error
		}
		if len(linked) > 0 {
			return errGoogleAlreadyLinked
		}
		err := tx.Omit("User").Create(&account).Error
		if isMySQLDuplicateEntry(err) {
			return errGoogleAlreadyLinked
		}
		return err
	})
	switch {
	case errors.Is(err, errGoogleAlreadyLinked):
		return "google_account_already_linked"
	case errors.Is(err, errGoogleSessionExpired), errors.Is(err, gorm.ErrRecordNotFound):
		return "session_expired"
	case err != nil:
		log.Printf("[google-auth] link failed: user=%s error=%v", flow.UserID, err)
		return "connect_failed"
	}
	googleLogActivity(c, user, "user.google_linked", "Đã liên kết tài khoản Google")
	return "success"
}

// LinkStatus reports the Google account linked to the signed-in user.
func (h *GoogleAuthHandler) LinkStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var identity models.GoogleIdentity
	err := db.DB.WithContext(c.Request.Context()).Where("user_id = ?", middleware.GetUserID(c)).Take(&identity).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusOK, gin.H{"enabled": h.enabled(), "linked": false})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "database_error"})
	default:
		c.JSON(http.StatusOK, gin.H{"enabled": h.enabled(), "linked": true, "google_name": identity.Email})
	}
}

// Unlink removes the Google account and signs out the user's other sessions.
// It works without Google being configured, and never locks anyone out: the
// password always remains.
func (h *GoogleAuthHandler) Unlink(c *gin.Context) {
	var req struct {
		CurrentPassword string `json:"current_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	user, ok := googleConfirmPassword(c, req.CurrentPassword)
	if !ok {
		return
	}
	confirmed := user.PasswordHash
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// A password reset meanwhile must win: the caller may no longer own the
		// account, and would get a valid session here.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&user, "id = ?", user.ID).Error; err != nil {
			return err
		}
		if user.PasswordHash != confirmed {
			return errGoogleSessionExpired
		}
		if err := tx.Model(&user).UpdateColumn("token_version", gorm.Expr("token_version + 1")).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", user.ID).Delete(&models.GoogleIdentity{}).Error; err != nil {
			return err
		}
		return tx.Select("token_version").Take(&user, "id = ?", user.ID).Error
	})
	if errors.Is(err, errGoogleSessionExpired) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wrong_current_password"})
		return
	}
	if err != nil {
		log.Printf("[google-auth] unlink failed: user=%s error=%v", user.ID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "database_error"})
		return
	}
	refreshToken, err := middleware.GenerateRefreshToken(user.ID, user.TokenVersion)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token_generation_failed"})
		return
	}
	setRefreshCookie(c, refreshToken)
	googleLogActivity(c, user, "user.google_unlinked", "Đã hủy liên kết tài khoản Google")
	c.JSON(http.StatusOK, gin.H{"linked": false})
}

// googleConfirmPassword checks the signed-in user's password, with the same
// lockout as signing in.
func googleConfirmPassword(c *gin.Context, password string) (models.User, bool) {
	var user models.User
	lockoutKey := "google-link:" + middleware.GetUserID(c)
	if checkLockout(lockoutKey) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "account_locked"})
		return user, false
	}
	if err := db.DB.WithContext(c.Request.Context()).Take(&user, "id = ?", middleware.GetUserID(c)).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "database_error"})
		return user, false
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		recordFailedLogin(lockoutKey)
		c.JSON(http.StatusBadRequest, gin.H{"error": "wrong_current_password"})
		return user, false
	}
	clearFailedLogin(lockoutKey)
	return user, true
}

func googleLogActivity(c *gin.Context, user models.User, action, detail string) {
	db.LogActivity(resolveFirstTenantByEmail(user.Email), user.ID, user.Email, action, "user", user.ID, detail, "", c.ClientIP())
}
