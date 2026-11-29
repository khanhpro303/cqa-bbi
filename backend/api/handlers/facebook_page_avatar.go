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
	data, err := pkg.Decrypt(record.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return ""
	}
	var credentials struct {
		channels.FacebookCredentials
		AppSecret string `json:"app_secret"`
	}
	if err := json.Unmarshal(data, &credentials); err != nil {
		return ""
	}
	token := strings.TrimSpace(credentials.AccessToken)
	pageID := strings.TrimSpace(record.ExternalID)
	if pageID == "" {
		pageID = strings.TrimSpace(credentials.PageID)
	}
	if _, err := strconv.ParseUint(pageID, 10, 64); err != nil || token == "" {
		return ""
	}

	endpoint := facebookGraphBaseURL + "/" + url.PathEscape(facebookAPIVersion(cfg)) + "/" + pageID + "/picture"
	query := url.Values{"redirect": {"0"}, "width": {"96"}, "height": {"96"}}
	if secret := strings.TrimSpace(credentials.AppSecret); secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(token))
		query.Set("appsecret_proof", hex.EncodeToString(mac.Sum(nil)))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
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
	avatar, err := url.Parse(picture.Data.URL)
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
