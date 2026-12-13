package sepay

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	OAuthIssuer      = "https://my.sepay.vn/oauth"
	sepayMCPEndpoint = "https://my.sepay.vn/mcp"
	oauthClientID    = "sepay-mcp"
	oauthReadScopes  = "mcp mcp:transaction:read mcp:bank-account:read mcp:va:read mcp:webhook-log:read mcp:webhook:read"
)

var (
	ErrReconnect         = errors.New("SePay MCP connection needs authorization")
	ErrConnectionChanged = errors.New("SePay MCP connection changed during authorization")
)

type Status struct {
	Connected         bool   `json:"connected"`
	Company           string `json:"company,omitempty"`
	ReconnectRequired bool   `json:"reconnect_required,omitempty"`
}

type ConnectionStore struct {
	key        string
	httpClient *http.Client
}

func NewConnectionStore(key string) *ConnectionStore {
	return &ConnectionStore{
		key: key,
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func AuthorizationURL(redirectURI, state, verifier string) string {
	challenge := sha256.Sum256([]byte(verifier))
	params := url.Values{
		"client_id":             {oauthClientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"scope":                 {oauthReadScopes},
		"state":                 {state},
		"resource":              {sepayMCPEndpoint},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	return OAuthIssuer + "/authorize?" + params.Encode()
}

// Revision identifies the state observed when authorization starts. An older
// browser callback may not overwrite a new connection or undo a disconnect.
func (s *ConnectionStore) Revision(ctx context.Context, tenantID string) (string, error) {
	var row models.SePayMCPConnection
	err := db.DB.WithContext(ctx).Select("revision").Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return row.Revision, err
}

func (s *ConnectionStore) Status(ctx context.Context, tenantID string) (Status, error) {
	var row models.SePayMCPConnection
	err := db.DB.WithContext(ctx).Select("company", "active", "reconnect_required").
		Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return Status{Connected: row.Active, Company: row.Company, ReconnectRequired: row.ReconnectRequired}, nil
}

func (s *ConnectionStore) Connect(ctx context.Context, tenantID, revision, code, verifier, redirectURI string) (Status, error) {
	tokens, expiresAt, err := s.exchange(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirectURI},
	})
	if err != nil {
		return Status{}, err
	}
	company, err := GetConnectionInfo(ctx, tokens.AccessToken)
	if err != nil {
		return Status{}, err
	}
	encrypted, err := s.encrypt(tenantID, tokens)
	if err != nil {
		return Status{}, err
	}
	row := models.SePayMCPConnection{
		TenantID: tenantID, Revision: pkg.NewUUID(), Company: company,
		Credentials: encrypted, ExpiresAt: expiresAt, Active: true,
	}
	if err := saveConnection(db.DB.WithContext(ctx), revision, row); err != nil {
		return Status{}, err
	}
	return Status{Connected: true, Company: company}, nil
}

func saveConnection(database *gorm.DB, previousRevision string, row models.SePayMCPConnection) error {
	if previousRevision == "" {
		err := database.Create(&row).Error
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
			return ErrConnectionChanged
		}
		return err
	}
	result := database.Model(&models.SePayMCPConnection{}).
		Where("tenant_id = ? AND revision = ?", row.TenantID, previousRevision).
		Updates(map[string]any{
			"revision": row.Revision, "company": row.Company, "credentials": row.Credentials,
			"expires_at": row.ExpiresAt, "active": true, "reconnect_required": false,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrConnectionChanged
	}
	return nil
}

func (s *ConnectionStore) Disconnect(ctx context.Context, tenantID string) error {
	// Keep a new revision after disconnect so a delayed first-time callback
	// cannot treat this tenant as a workspace that has never authorized.
	row := models.SePayMCPConnection{TenantID: tenantID, Revision: pkg.NewUUID(), ExpiresAt: time.Now().UTC()}
	return db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"revision": row.Revision, "company": "", "credentials": nil, "expires_at": row.ExpiresAt,
			"active": false, "reconnect_required": false,
		}),
	}).Create(&row).Error
}

// AccessToken reads credentials only within the given tenant. Refreshes of
// rotating tokens are serialized with the connection row across workers.
func (s *ConnectionStore) AccessToken(ctx context.Context, tenantID string) (string, error) {
	database := db.DB.WithContext(ctx)
	row, err := loadConnection(database, tenantID)
	if err != nil {
		return "", err
	}
	if time.Until(row.ExpiresAt) > 30*time.Second {
		tokens, err := s.decrypt(row)
		return tokens.AccessToken, err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A canceled chat must not discard the replacement after SePay rotates
	// the refresh token. Bound this transaction independently of the chat.
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	token, err := s.refresh(database.WithContext(refreshCtx), tenantID)
	if err == nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	return token, err
}

func loadConnection(query *gorm.DB, tenantID string) (models.SePayMCPConnection, error) {
	var row models.SePayMCPConnection
	err := query.Take(&row, "tenant_id = ?", tenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !row.Active) {
		return row, ErrReconnect
	}
	return row, err
}

func (s *ConnectionStore) refresh(database *gorm.DB, tenantID string) (string, error) {
	var accessToken string
	err := database.Transaction(func(tx *gorm.DB) error {
		row, err := loadConnection(tx.Clauses(clause.Locking{Strength: "UPDATE"}), tenantID)
		if err != nil {
			return err
		}
		tokens, err := s.decrypt(row)
		if err != nil {
			return err
		}
		if time.Until(row.ExpiresAt) > 30*time.Second {
			accessToken = tokens.AccessToken
			return nil
		}
		update := tx.Model(&models.SePayMCPConnection{}).Where("tenant_id = ?", tenantID)
		reconnect := map[string]any{"active": false, "reconnect_required": true, "credentials": nil}
		if tokens.RefreshToken == "" {
			if time.Until(row.ExpiresAt) > 0 {
				accessToken = tokens.AccessToken
				return nil
			}
			return update.Updates(reconnect).Error
		}
		fresh, expiresAt, err := s.exchange(tx.Statement.Context, url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {tokens.RefreshToken},
		})
		if errors.Is(err, ErrReconnect) {
			return update.Updates(reconnect).Error
		}
		if err != nil {
			return err
		}
		if fresh.RefreshToken == "" {
			fresh.RefreshToken = tokens.RefreshToken
		}
		ciphertext, err := s.encrypt(tenantID, fresh)
		if err != nil {
			return err
		}
		accessToken = fresh.AccessToken
		return update.Updates(map[string]any{"credentials": ciphertext, "expires_at": expiresAt}).Error
	})
	if err != nil {
		return "", err
	}
	if accessToken == "" {
		return "", ErrReconnect
	}
	return accessToken, nil
}

type oauthTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

func (s *ConnectionStore) encrypt(tenantID string, tokens oauthTokens) ([]byte, error) {
	raw, err := json.Marshal(tokens)
	if err != nil {
		return nil, err
	}
	return pkg.Encrypt(append([]byte(tenantID+"\x00"), raw...), s.key)
}

func (s *ConnectionStore) decrypt(row models.SePayMCPConnection) (oauthTokens, error) {
	raw, err := pkg.Decrypt(row.Credentials, s.key)
	if err != nil {
		return oauthTokens{}, err
	}
	tenantID, payload, ok := strings.Cut(string(raw), "\x00")
	var tokens oauthTokens
	if !ok || tenantID != row.TenantID || json.Unmarshal([]byte(payload), &tokens) != nil || tokens.AccessToken == "" {
		return oauthTokens{}, errors.New("invalid encrypted SePay credentials")
	}
	return tokens, nil
}

func (s *ConnectionStore) exchange(ctx context.Context, params url.Values) (oauthTokens, time.Time, error) {
	params.Set("client_id", oauthClientID)
	params.Set("resource", sepayMCPEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, OAuthIssuer+"/token", strings.NewReader(params.Encode()))
	if err != nil {
		return oauthTokens{}, time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := s.httpClient.Do(req)
	if err != nil {
		return oauthTokens{}, time.Time{}, err
	}
	defer res.Body.Close()
	var result struct {
		oauthTokens
		TokenType string `json:"token_type"`
		ExpiresIn int64  `json:"expires_in"`
		Error     string `json:"error"`
		Scope     string `json:"scope"`
	}
	const responseLimit = 32 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		return oauthTokens{}, time.Time{}, err
	}
	if len(body) > responseLimit {
		return oauthTokens{}, time.Time{}, errors.New("oversized SePay OAuth token response")
	}
	if json.Unmarshal(body, &result) != nil || res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusBadRequest && result.Error == "invalid_grant" {
			return oauthTokens{}, time.Time{}, ErrReconnect
		}
		return oauthTokens{}, time.Time{}, fmt.Errorf("SePay OAuth token exchange failed (HTTP %d)", res.StatusCode)
	}
	if result.AccessToken == "" || !strings.EqualFold(result.TokenType, "Bearer") ||
		result.ExpiresIn <= 0 || result.ExpiresIn > int64((365*24*time.Hour)/time.Second) {
		return oauthTokens{}, time.Time{}, errors.New("invalid SePay OAuth token response")
	}
	for _, scope := range strings.Fields(result.Scope) {
		if scope != "mcp" && !strings.HasSuffix(scope, ":read") {
			return oauthTokens{}, time.Time{}, errors.New("SePay OAuth connection granted a non-read scope")
		}
	}
	expiresAt := time.Now().UTC().Add(time.Duration(result.ExpiresIn) * time.Second)
	return result.oauthTokens, expiresAt, nil
}
