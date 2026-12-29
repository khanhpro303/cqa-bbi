package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/sync/errgroup"
)

const (
	facebookAvatarTimeout    = 2 * time.Second
	facebookAvatarTTL        = 6 * time.Hour
	facebookAvatarFailureTTL = time.Minute
	facebookAvatarCacheLimit = 1024
)

var facebookPageAvatars = facebookAvatarLookup{
	client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}},
	cache: make(map[facebookAvatarKey]facebookAvatarEntry),
}

type facebookAvatarKey struct {
	tenantID        string
	channelID       string
	pageID          string
	credentialsHash [sha256.Size]byte
}

type facebookAvatarEntry struct {
	url       string
	expiresAt time.Time
}

type facebookAvatarLookup struct {
	client *http.Client
	mu     sync.Mutex
	cache  map[facebookAvatarKey]facebookAvatarEntry
}

func (lookup *facebookAvatarLookup) enrich(ctx context.Context, cfg *config.Config, records []models.Channel, results []ChannelResponse) {
	ctx, cancel := context.WithTimeout(ctx, facebookAvatarTimeout)
	defer cancel()
	var group errgroup.Group
	group.SetLimit(6)
	for i, record := range records {
		if record.ChannelType != "facebook" || len(record.CredentialsEncrypted) == 0 {
			continue
		}
		key := facebookAvatarKey{record.TenantID, record.ID, record.ExternalID, sha256.Sum256(record.CredentialsEncrypted)}
		lookup.mu.Lock()
		entry := lookup.cache[key]
		lookup.mu.Unlock()
		if time.Now().Before(entry.expiresAt) {
			results[i].AvatarURL = entry.url
			continue
		}
		if ctx.Err() != nil {
			continue
		}
		group.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			avatarURL := lookup.fetch(ctx, cfg, record)
			results[i].AvatarURL = avatarURL
			if ctx.Err() == nil {
				lookup.store(key, avatarURL)
			}
			return nil
		})
	}
	_ = group.Wait()
}

func (lookup *facebookAvatarLookup) store(key facebookAvatarKey, avatarURL string) {
	now := time.Now()
	ttl := facebookAvatarTTL
	if avatarURL == "" {
		ttl = facebookAvatarFailureTTL
	}
	lookup.mu.Lock()
	defer lookup.mu.Unlock()
	if current := lookup.cache[key]; avatarURL == "" && current.url != "" && now.Before(current.expiresAt) {
		return
	}
	if _, exists := lookup.cache[key]; !exists && len(lookup.cache) >= facebookAvatarCacheLimit {
		var oldestKey facebookAvatarKey
		var oldestExpiry time.Time
		for candidate, entry := range lookup.cache {
			if oldestExpiry.IsZero() || entry.expiresAt.Before(oldestExpiry) {
				oldestKey, oldestExpiry = candidate, entry.expiresAt
			}
		}
		delete(lookup.cache, oldestKey)
	}
	lookup.cache[key] = facebookAvatarEntry{url: avatarURL, expiresAt: now.Add(ttl)}
}

func (lookup *facebookAvatarLookup) fetch(ctx context.Context, cfg *config.Config, record models.Channel) string {
	page, ok := facebookPageAccess(cfg, record)
	if !ok {
		return ""
	}
	query := page.query()
	query.Set("redirect", "0")
	query.Set("width", "96")
	query.Set("height", "96")
	req, err := page.get(ctx, cfg, page.pageID+"/picture", query)
	if err != nil {
		return ""
	}
	resp, err := lookup.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var picture struct {
		Data struct {
			URL          string `json:"url"`
			IsSilhouette bool   `json:"is_silhouette"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&picture); err != nil || picture.Data.IsSilhouette {
		return ""
	}
	return facebookPhotoURL(picture.Data.URL)
}

// facebookPage is what a Graph read about a Page's picture or people needs.
type facebookPage struct {
	pageID, token, appSecret string
}

func facebookPageAccess(cfg *config.Config, record models.Channel) (facebookPage, bool) {
	data, err := pkg.Decrypt(record.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return facebookPage{}, false
	}
	var credentials struct {
		channels.FacebookCredentials
		AppSecret string `json:"app_secret"`
	}
	if err := json.Unmarshal(data, &credentials); err != nil {
		return facebookPage{}, false
	}
	page := facebookPage{
		token:     strings.TrimSpace(credentials.AccessToken),
		pageID:    strings.TrimSpace(record.ExternalID),
		appSecret: strings.TrimSpace(credentials.AppSecret),
	}
	if page.pageID == "" {
		page.pageID = strings.TrimSpace(credentials.PageID)
	}
	if _, err := strconv.ParseUint(page.pageID, 10, 64); err != nil || page.token == "" {
		return facebookPage{}, false
	}
	return page, true
}

// query carries the proof that the token is used by its app.
func (page facebookPage) query() url.Values {
	query := url.Values{}
	if page.appSecret != "" {
		mac := hmac.New(sha256.New, []byte(page.appSecret))
		mac.Write([]byte(page.token))
		query.Set("appsecret_proof", hex.EncodeToString(mac.Sum(nil)))
	}
	return query
}

func (page facebookPage) get(ctx context.Context, cfg *config.Config, path string, query url.Values) (*http.Request, error) {
	endpoint := facebookGraphBaseURL + "/" + url.PathEscape(facebookAPIVersion(cfg)) + "/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+page.token)
	return req, nil
}

// facebookPhotoURL keeps a picture address only when it is Facebook's own and
// carries no credentials, "" otherwise.
func facebookPhotoURL(raw string) string {
	avatar, err := url.Parse(raw)
	if err != nil || avatar.Scheme != "https" || avatar.User != nil {
		return ""
	}
	host := strings.ToLower(avatar.Hostname())
	if !strings.HasSuffix(host, ".fbcdn.net") && !strings.HasSuffix(host, ".fbsbx.com") {
		return ""
	}
	if query := avatar.Query(); query.Has("access_token") || query.Has("appsecret_proof") {
		return ""
	}
	return avatar.String()
}
