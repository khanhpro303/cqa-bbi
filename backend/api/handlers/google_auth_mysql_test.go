package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
)

const googleTestPassword = "Fixture-Pass-123!"

// googleFixture is the app with a stand-in for Google's token endpoint.
type googleFixture struct {
	*testing.T
	handler *GoogleAuthHandler
	router  *gin.Engine
	users   []models.User
	caller  string
	// What Google answers the next exchange with.
	claims  jwt.MapClaims
	status  int
	refresh string
	scope   string
	form    url.Values
}

func newGoogleFixture(t *testing.T) *googleFixture {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	middleware.SetJWTSecret(stockFixtureSigningKey)
	f := &googleFixture{T: t, status: http.StatusOK}
	hash, err := bcrypt.GenerateFromPassword([]byte(googleTestPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		id := pkg.NewUUID()
		f.users = append(f.users, models.User{ID: id, Email: id + "@google.test", PasswordHash: string(hash), Name: "Google test"})
	}
	if err := db.DB.Create(&f.users).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, user := range f.users {
			clearFailedLogin("google-link:" + user.ID)
			db.DB.Where("user_id = ?", user.ID).Delete(&models.ActivityLog{})
		}
		if err := db.DB.Delete(&f.users).Error; err != nil {
			t.Error(err)
		}
		db.DB = saved
	})

	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.form = r.PostForm
		w.WriteHeader(f.status)
		token, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, f.claims).SignedString([]byte("google"))
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": token, "access_token": "unused", "refresh_token": f.refresh, "scope": f.scope})
	}))
	t.Cleanup(google.Close)
	f.handler = NewGoogleAuthHandler(&config.Config{GoogleOAuthClientID: "client", GoogleOAuthClientSecret: "secret", EncryptionKey: stockFixtureSigningKey})
	f.handler.tokenURL = google.URL
	gin.SetMode(gin.TestMode)
	f.router = gin.New()
	f.router.GET(googleCallbackPath, f.handler.Callback)
	f.router.POST("/start", f.handler.StartSignIn)
	profile := f.router.Group("", func(c *gin.Context) { c.Set("user_id", f.caller) })
	profile.GET("/link", f.handler.LinkStatus)
	profile.POST("/link", f.handler.StartLink)
	profile.DELETE("/link", f.handler.Unlink)
	return f
}

func (f *googleFixture) do(method, target, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	f.Helper()
	req := httptest.NewRequest(method, "https://cqa.test"+target, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://cqa.test")
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

// begin starts a flow and returns the address of Google and the flow cookie.
// userID links an account, "" signs in.
func (f *googleFixture) begin(userID string) (url.Values, *http.Cookie) {
	f.Helper()
	var rec *httptest.ResponseRecorder
	if f.caller = userID; userID == "" {
		rec = f.do(http.MethodPost, "/start", "{}")
	} else {
		rec = f.do(http.MethodPost, "/link", `{"current_password":"`+googleTestPassword+`","return_path":"/tenant-1/settings"}`)
	}
	var out struct {
		RedirectURL string `json:"redirect_url"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		f.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	address, err := url.Parse(out.RedirectURL)
	if err != nil || address.Scheme != "https" || address.Host != "accounts.google.com" {
		f.Fatalf("redirect = %q", out.RedirectURL)
	}
	cookie := cookieNamed(rec, googleFlowCookie)
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != googleCallbackPath {
		f.Fatalf("flow cookie = %+v", cookie)
	}
	return address.Query(), cookie
}

func googleTestClaims(query url.Values, subject, email string) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": "https://accounts.google.com", "aud": query.Get("client_id"), "exp": time.Now().Add(time.Hour).Unix(),
		"nonce": query.Get("nonce"), "sub": subject, "email": email, "email_verified": true,
	}
}

func (f *googleFixture) callback(query url.Values, cookie *http.Cookie) (string, *httptest.ResponseRecorder) {
	f.Helper()
	rec := f.do(http.MethodGet, googleCallbackPath+"?code=code&state="+url.QueryEscape(query.Get("state")), "", cookie)
	if rec.Code != http.StatusFound {
		f.Fatalf("callback = %d %s", rec.Code, rec.Body)
	}
	return rec.Header().Get("Location"), rec
}

// visit runs a whole flow with the Google account subject.
func (f *googleFixture) visit(userID, subject, email string) (string, *httptest.ResponseRecorder) {
	f.Helper()
	query, cookie := f.begin(userID)
	f.claims = googleTestClaims(query, subject, email)
	return f.callback(query, cookie)
}

func (f *googleFixture) identity(userID string) *models.GoogleIdentity {
	f.Helper()
	var found []models.GoogleIdentity
	if err := db.DB.Where("user_id = ?", userID).Find(&found).Error; err != nil {
		f.Fatal(err)
	}
	if len(found) == 0 {
		return nil
	}
	return &found[0]
}

func TestGoogleSignInNeedsALinkMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	first, second, subject := f.users[0], f.users[1], pkg.NewUUID()

	// An account with the same email as a user is still a stranger.
	to, rec := f.visit("", subject, first.Email)
	if to != "/login?google_login=google_account_not_linked" || cookieNamed(rec, "cqa_refresh_token") != nil {
		t.Fatalf("unlinked account: %s %v", to, rec.Result().Cookies())
	}
	if got := f.form; got.Get("redirect_uri") != "https://cqa.test"+googleCallbackPath || got.Get("code_verifier") == "" || got.Get("client_secret") != "secret" {
		t.Fatalf("exchange = %v", got)
	}

	if to, _ := f.visit(first.ID, subject, "Lan@Gmail.com"); to != "/tenant-1/settings?google_link=success" {
		t.Fatalf("link: %s", to)
	}
	if got := f.identity(first.ID); got == nil || got.Email != "lan@gmail.com" {
		t.Fatalf("identity = %+v", got)
	}

	// Signing in follows the subject and takes over a changed address.
	to, rec = f.visit("", subject, "lan@bbi.test")
	refresh := cookieNamed(rec, "cqa_refresh_token")
	if to != "/login?google_login=success" || refresh == nil {
		t.Fatalf("sign in: %s", to)
	}
	if userID, _, err := middleware.ParseRefreshToken(refresh.Value); err != nil || userID != first.ID {
		t.Fatalf("signed in as %q, %v", userID, err)
	}
	if got := f.identity(first.ID); got.Email != "lan@bbi.test" {
		t.Fatalf("identity after sign-in = %+v", got)
	}

	// One Google account, one user, in both directions.
	if to, _ := f.visit(second.ID, subject, "lan@bbi.test"); to != "/tenant-1/settings?google_link=google_account_already_linked" {
		t.Fatalf("second user: %s", to)
	}
	if to, _ := f.visit(first.ID, pkg.NewUUID(), "other@gmail.com"); to != "/tenant-1/settings?google_link=google_account_already_linked" {
		t.Fatalf("second account: %s", to)
	}
	if to, _ := f.visit(first.ID, subject, "lan@bbi.test"); to != "/tenant-1/settings?google_link=success" {
		t.Fatalf("same link again: %s", to)
	}
	if f.identity(second.ID) != nil {
		t.Fatal("the second user was linked")
	}
}

func TestGoogleCallbackRejectsForeignAnswersMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	user, subject := f.users[0], pkg.NewUUID()
	if to, _ := f.visit(user.ID, subject, "lan@gmail.com"); !strings.HasSuffix(to, "=success") {
		t.Fatalf("link: %s", to)
	}

	for name, change := range map[string]func(jwt.MapClaims){
		"issuer":        func(c jwt.MapClaims) { c["iss"] = "https://evil.test" },
		"audience":      func(c jwt.MapClaims) { c["aud"] = "another-app" },
		"no audience":   func(c jwt.MapClaims) { delete(c, "aud") },
		"expired":       func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"no expiry":     func(c jwt.MapClaims) { delete(c, "exp") },
		"nonce":         func(c jwt.MapClaims) { c["nonce"] = "another" },
		"unverified":    func(c jwt.MapClaims) { c["email_verified"] = false },
		"empty subject": func(c jwt.MapClaims) { c["sub"] = "" },
	} {
		query, cookie := f.begin("")
		f.claims = googleTestClaims(query, subject, "lan@gmail.com")
		change(f.claims)
		if to, rec := f.callback(query, cookie); to != "/login?google_login=google_rejected" || cookieNamed(rec, "cqa_refresh_token") != nil {
			t.Errorf("%s: %s", name, to)
		}
	}

	query, cookie := f.begin("")
	f.claims = googleTestClaims(query, subject, "lan@gmail.com")
	other, otherCookie := f.begin("")
	const expired = "/login?google_login=session_expired"
	if to, _ := f.callback(query, nil); to != expired {
		t.Errorf("no cookie: %s", to)
	}
	// A stale tab fails without breaking the newer attempt.
	if to, rec := f.callback(query, otherCookie); to != expired || cookieNamed(rec, googleFlowCookie) != nil {
		t.Errorf("cookie of another flow: %s", to)
	}
	tampered := *cookie
	tampered.Value = tampered.Value[:20] + "AAAA" + tampered.Value[24:]
	if to, _ := f.callback(query, &tampered); to != expired {
		t.Errorf("tampered cookie: %s", to)
	}
	f.handler.now = func() time.Time { return time.Now().Add(googleFlowTTL + time.Second) }
	if to, _ := f.callback(query, cookie); to != expired {
		t.Errorf("old flow: %s", to)
	}
	f.handler.now = time.Now

	f.status = http.StatusBadRequest
	if to, _ := f.callback(query, cookie); to != "/login?google_login=google_rejected" {
		t.Errorf("used code: %s", to)
	}
	f.status = http.StatusBadGateway
	if to, _ := f.callback(query, cookie); to != "/login?google_login=google_service_unavailable" {
		t.Errorf("outage: %s", to)
	}
	f.status = http.StatusOK
	rec := f.do(http.MethodGet, googleCallbackPath+"?error=access_denied&state="+url.QueryEscape(other.Get("state")), "", otherCookie)
	if to := rec.Header().Get("Location"); to != "/login?google_login=oauth_denied" {
		t.Errorf("denied: %s", to)
	}
}

func TestGoogleLinkFollowsThePasswordMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	user, subject := f.users[0], pkg.NewUUID()
	f.caller = user.ID
	if rec := f.do(http.MethodPost, "/link", `{"current_password":"wrong"}`); rec.Code != http.StatusBadRequest || cookieNamed(rec, googleFlowCookie) != nil {
		t.Fatalf("wrong password = %d", rec.Code)
	}

	// A password replaced while the user is at Google stops the link.
	query, cookie := f.begin(user.ID)
	f.claims = googleTestClaims(query, subject, "lan@gmail.com")
	if err := db.DB.Model(&user).UpdateColumn("password_hash", "replaced").Error; err != nil {
		t.Fatal(err)
	}
	if to, _ := f.callback(query, cookie); to != "/tenant-1/settings?google_link=session_expired" || f.identity(user.ID) != nil {
		t.Fatalf("replaced password: %s", to)
	}
	if err := db.DB.Model(&user).UpdateColumn("password_hash", f.users[1].PasswordHash).Error; err != nil {
		t.Fatal(err)
	}

	if to, _ := f.visit(user.ID, subject, "lan@gmail.com"); !strings.HasSuffix(to, "=success") {
		t.Fatalf("link: %s", to)
	}
	if body := f.do(http.MethodGet, "/link", "").Body.String(); !strings.Contains(body, `"google_name":"lan@gmail.com"`) || strings.Contains(body, subject) {
		t.Fatalf("status = %s", body)
	}

	if rec := f.do(http.MethodDelete, "/link", `{"current_password":"wrong"}`); rec.Code != http.StatusBadRequest || f.identity(user.ID) == nil {
		t.Fatalf("unlink with a wrong password = %d", rec.Code)
	}
	rec := f.do(http.MethodDelete, "/link", `{"current_password":"`+googleTestPassword+`"}`)
	if rec.Code != http.StatusOK || f.identity(user.ID) != nil {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	_, version, err := middleware.ParseRefreshToken(cookieNamed(rec, "cqa_refresh_token").Value)
	if err != nil || version != user.TokenVersion+1 {
		t.Fatalf("token version = %d, %v", version, err)
	}

	for range maxFailedAttempts {
		f.do(http.MethodPost, "/link", `{"current_password":"wrong"}`)
	}
	if rec := f.do(http.MethodPost, "/link", `{"current_password":"`+googleTestPassword+`"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after too many tries = %d", rec.Code)
	}
}

func TestGoogleSignInIsOffUntilConfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewGoogleAuthHandler(&config.Config{GoogleOAuthClientID: "client", EncryptionKey: stockFixtureSigningKey})
	router := gin.New()
	router.GET("/config", h.PublicConfig)
	router.POST("/start", h.StartSignIn)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/config", nil))
	if rec.Body.String() != `{"enabled":false}` {
		t.Fatalf("config = %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/start", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("start = %d", rec.Code)
	}
}

// A password reset, or a link of another account, may land between two steps
// of a request. The later one decides.
func TestGoogleRequestsLoseToWhatHappensMeanwhileMySQL(t *testing.T) {
	f := newGoogleFixture(t)
	user, subject := f.users[0], pkg.NewUUID()
	// meanwhile runs change right after the first read of table.
	meanwhile := func(table string, change func(*gorm.DB) error) {
		t.Helper()
		done := false
		name := "test:meanwhile-" + pkg.NewUUID()
		database := db.DB
		if err := database.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
			if done || tx.Statement.Table != table {
				return
			}
			done = true
			if err := change(database.Session(&gorm.Session{NewDB: true})); err != nil {
				t.Error(err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = database.Callback().Query().Remove(name)
			if !done {
				t.Errorf("nothing read %s", table)
			}
		})
	}
	if to, _ := f.visit(user.ID, subject, "lan@gmail.com"); !strings.HasSuffix(to, "=success") {
		t.Fatalf("link: %s", to)
	}

	other := pkg.NewUUID()
	meanwhile("google_identities", func(tx *gorm.DB) error {
		return tx.Model(&models.GoogleIdentity{}).Where("user_id = ?", user.ID).Updates(map[string]any{"subject": other, "email": "other@gmail.com"}).Error
	})
	f.visit("", subject, "lan.new@gmail.com")
	if got := f.identity(user.ID); got == nil || got.Subject != other || got.Email != "other@gmail.com" {
		t.Fatalf("an old sign-in changed the new link: %+v", got)
	}

	meanwhile("users", func(tx *gorm.DB) error {
		return tx.Model(&models.User{}).Where("id = ?", user.ID).UpdateColumn("password_hash", "reset").Error
	})
	f.caller = user.ID
	rec := f.do(http.MethodDelete, "/link", `{"current_password":"`+googleTestPassword+`"}`)
	if rec.Code != http.StatusBadRequest || cookieNamed(rec, "cqa_refresh_token") != nil {
		t.Fatalf("unlink after a reset = %d with a session: %v", rec.Code, cookieNamed(rec, "cqa_refresh_token") != nil)
	}
}
