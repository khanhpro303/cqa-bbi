package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The photos of who the conversations of the Messages list are with: the
// customer's, or the group's. The page asks for them after it has the list, so
// a slow provider never holds the list back. A photo is only shown; a
// conversation without one keeps its initials.

const (
	conversationAvatarMax    = 100
	conversationAvatarBudget = 8 * time.Second
	conversationAvatarReads  = 4 // calls to one provider at a time

	// How long an answer is kept. A provider is asked about one person once in
	// this time, however often the list is opened.
	peerPhotoTTL       = 6 * time.Hour
	peerPhotoRetryTTL  = 2 * time.Minute  // the provider did not answer
	peerPhotoZaloRetry = 15 * time.Minute // the gateway does not say why
	peerPhotoCooldown  = time.Hour        // the channel as a whole is refused
	peerPhotoLimit     = 5000

	// An OA's calls are counted against a quota its chatbot lives on too, so a
	// photo is kept a day and only so many are read in an hour.
	peerPhotoOATTL        = 24 * time.Hour
	peerPhotoOAHourlyRead = 300
)

// peerPhotoKey names one person or group as one account of one channel sees it.
type peerPhotoKey struct {
	channelID, account, threadType, id string
}

type peerPhotoEntry struct {
	url       string
	expiresAt time.Time
}

type peerPhotoSpent struct {
	since time.Time
	reads int
}

type peerPhotoCache struct {
	mu      sync.Mutex
	entries map[peerPhotoKey]peerPhotoEntry
	// paused holds what is not to be asked until then: out of quota, or not
	// allowed to read profiles. A key is a provider, the channel and its
	// credentials, so connecting it again ends the pause.
	paused map[string]time.Time
	// spent counts the reads of a channel in the hour that began at since.
	spent map[string]peerPhotoSpent
	// turns lets one request at a time read a channel: the next one finds the
	// answers kept.
	turns sync.Map
}

var peerPhotos = newPeerPhotoCache()

func newPeerPhotoCache() *peerPhotoCache {
	return &peerPhotoCache{entries: map[peerPhotoKey]peerPhotoEntry{}, paused: map[string]time.Time{}, spent: map[string]peerPhotoSpent{}}
}

// spend takes one read out of the channel's hour, false when none is left.
func (cache *peerPhotoCache) spend(channelID string, limit int) bool {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	spent := cache.spent[channelID]
	if time.Since(spent.since) >= time.Hour {
		spent = peerPhotoSpent{since: time.Now()}
	}
	if spent.reads >= limit {
		return false
	}
	spent.reads++
	cache.spent[channelID] = spent
	return true
}

func (cache *peerPhotoCache) get(key peerPhotoKey) (string, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[key]
	if !ok || !time.Now().Before(entry.expiresAt) {
		return "", false
	}
	return entry.url, true
}

func (cache *peerPhotoCache) put(key peerPhotoKey, url string, ttl time.Duration) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := time.Now()
	if _, exists := cache.entries[key]; !exists && len(cache.entries) >= peerPhotoLimit {
		for candidate, entry := range cache.entries {
			if !now.Before(entry.expiresAt) {
				delete(cache.entries, candidate)
			}
		}
		// Still full: any one makes room.
		for candidate := range cache.entries {
			if len(cache.entries) < peerPhotoLimit {
				break
			}
			delete(cache.entries, candidate)
		}
	}
	cache.entries[key] = peerPhotoEntry{url: url, expiresAt: now.Add(ttl)}
}

// The providers a channel's photos come from; each is paused on its own.
const (
	photosFromZaloOA  = "zalo_oa"
	photosFromGraph   = "graph"
	photosFromPancake = "pancake"
)

func pauseKey(channel models.Channel, provider string) string {
	hash := sha256.Sum256(channel.CredentialsEncrypted)
	return provider + "|" + channel.ID + "|" + string(hash[:])
}

func (cache *peerPhotoCache) isPaused(channel models.Channel, provider string) bool {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return time.Now().Before(cache.paused[pauseKey(channel, provider)])
}

func (cache *peerPhotoCache) pause(channel models.Channel, provider string, reason error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	key := pauseKey(channel, provider)
	if !time.Now().Before(cache.paused[key]) {
		log.Printf("[conversation-avatar] %s of channel %s paused for %s: %v", provider, channel.ID, peerPhotoCooldown, reason)
	}
	cache.paused[key] = time.Now().Add(peerPhotoCooldown)
}

// wait takes the channel's turn; false when the request ran out of time first.
func (cache *peerPhotoCache) wait(ctx context.Context, channelID string) (func(), bool) {
	value, _ := cache.turns.LoadOrStore(channelID, make(chan struct{}, 1))
	turn := value.(chan struct{})
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, true
	case <-ctx.Done():
		return nil, false
	}
}

// conversationPeer is who one conversation is with.
type conversationPeer struct {
	conversation models.Conversation
	threadType   string // personalZaloThreadUser or personalZaloThreadGroup
	id           string
}

// avatarIDs reads a list of IDs parted by commas, each once.
func avatarIDs(list string) []string {
	var ids []string
	for id := range strings.SplitSeq(list, ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// GetConversationAvatars answers {conversation id: photo URL} for the given
// conversations of the tenant, leaving out those without a photo.
func GetConversationAvatars(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ids := avatarIDs(c.Query("ids"))
		if len(ids) == 0 || len(ids) > conversationAvatarMax {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_conversation_ids"})
			return
		}
		tenantID := middleware.GetTenantID(c)
		ctx, cancel := context.WithTimeout(c.Request.Context(), conversationAvatarBudget)
		defer cancel()

		var conversations []models.Conversation
		if err := db.DB.WithContext(ctx).Select("id", "tenant_id", "channel_id", "external_conversation_id", "external_user_id", "metadata").
			Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&conversations).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "conversations_query_failed"})
			return
		}
		byChannel := map[string][]models.Conversation{}
		channelIDs := []string{}
		for _, conversation := range conversations {
			if _, seen := byChannel[conversation.ChannelID]; !seen {
				channelIDs = append(channelIDs, conversation.ChannelID)
			}
			byChannel[conversation.ChannelID] = append(byChannel[conversation.ChannelID], conversation)
		}
		var records []models.Channel
		if len(channelIDs) > 0 {
			if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id IN ?", tenantID, channelIDs).Find(&records).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "channels_query_failed"})
				return
			}
		}

		data := map[string]string{}
		var mu sync.Mutex
		var reads errgroup.Group
		for _, channel := range records {
			reads.Go(func() error {
				found := channelPeerPhotos(ctx, cfg, channel, byChannel[channel.ID])
				mu.Lock()
				defer mu.Unlock()
				for id, url := range found {
					data[id] = url
				}
				return nil
			})
		}
		_ = reads.Wait()
		c.Header("Cache-Control", "private, no-store")
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

// conversationPeers tells who each conversation of one channel is with, leaving
// out those no provider can be asked about.
func conversationPeers(ctx context.Context, channel models.Channel, conversations []models.Conversation) []conversationPeer {
	peers := make([]conversationPeer, 0, len(conversations))
	// Zalo OA keys a group's conversation by the group's ID, as it keys a
	// person's by theirs.
	oaGroups := map[string]bool{}
	if channel.ChannelType == "zalo_oa" {
		keys := make([]string, len(conversations))
		for i, conversation := range conversations {
			keys[i] = conversation.ExternalConversationID
		}
		var known []string
		if err := db.DB.WithContext(ctx).Unscoped().Model(&models.CRMGroup{}).
			Where("tenant_id = ? AND channel_id = ? AND zalo_group_id IN ?", channel.TenantID, channel.ID, keys).
			Pluck("zalo_group_id", &known).Error; err != nil {
			log.Printf("[conversation-avatar] groups of channel %s: %v", channel.ID, err)
		}
		for _, id := range known {
			oaGroups[id] = true
		}
	}
	for _, conversation := range conversations {
		peer := conversationPeer{conversation: conversation, threadType: personalZaloThreadUser}
		switch channel.ChannelType {
		case "personal_zalo_import":
			account := parseConversationMetadata(conversation.Metadata).AccountExternalID
			if account != "" && account != channel.ExternalID {
				continue // read by the account the channel had before
			}
			threadType, id, ok := strings.Cut(conversation.ExternalConversationID, ":")
			if !ok || (threadType != personalZaloThreadUser && threadType != personalZaloThreadGroup) {
				continue
			}
			peer.threadType, peer.id = threadType, id
		case "zalo_oa":
			var metadata struct {
				GroupID string `json:"zalo_group_id"`
			}
			_ = json.Unmarshal([]byte(conversation.Metadata), &metadata)
			peer.id = conversation.ExternalConversationID
			if oaGroups[peer.id] || metadata.GroupID == peer.id {
				peer.threadType = personalZaloThreadGroup
			}
		case "facebook":
			peer.id = conversation.ExternalUserID
			if peer.id == channel.ExternalID {
				continue
			}
		default:
			continue
		}
		if peer.askable(channel) {
			peers = append(peers, peer)
		}
	}
	return peers
}

// askable tells whether the ID is one its provider can be asked about. An OA's
// group IDs are not always digits.
func (peer conversationPeer) askable(channel models.Channel) bool {
	if channel.ChannelType == "zalo_oa" && peer.threadType == personalZaloThreadGroup {
		return engine.ValidInternalWorkZaloID(peer.id)
	}
	return personalZaloUIDPattern.MatchString(peer.id)
}

// channelPeerPhotos finds the photos for the conversations of one channel.
func channelPeerPhotos(ctx context.Context, cfg *config.Config, channel models.Channel, conversations []models.Conversation) map[string]string {
	peers := conversationPeers(ctx, channel, conversations)
	photos := peerPhotosOf(ctx, cfg, channel, peers)
	found := map[string]string{}
	for _, peer := range peers {
		if url := photos[peer.photoKey(channel)]; url != "" {
			found[peer.conversation.ID] = url
		}
	}
	return found
}

func (peer conversationPeer) photoKey(channel models.Channel) peerPhotoKey {
	return peerPhotoKey{channel.ID, channel.ExternalID, peer.threadType, peer.id}
}

// peerPhotosOf finds the photos of people and groups of one channel: what is
// kept first, then what CQA saved, then the provider.
func peerPhotosOf(ctx context.Context, cfg *config.Config, channel models.Channel, peers []conversationPeer) map[peerPhotoKey]string {
	found := map[peerPhotoKey]string{}
	if len(peers) == 0 {
		return found
	}
	// kept takes what the cache has and leaves the rest.
	kept := func(peers []conversationPeer) (rest []conversationPeer) {
		for _, peer := range peers {
			if url, ok := peerPhotos.get(peer.photoKey(channel)); !ok {
				rest = append(rest, peer)
			} else if url != "" {
				found[peer.photoKey(channel)] = url
			}
		}
		return rest
	}
	missing := kept(peers)
	if len(missing) == 0 {
		return found
	}
	release, ok := peerPhotos.wait(ctx, channel.ID)
	if !ok {
		return found
	}
	defer release()
	if missing = kept(missing); len(missing) == 0 {
		return found
	}
	// keep records an answer, also "has no photo", and shows it.
	var mu sync.Mutex
	keep := func(peer conversationPeer, url string, ttl time.Duration) {
		peerPhotos.put(peer.photoKey(channel), url, ttl)
		if url != "" {
			mu.Lock()
			defer mu.Unlock()
			found[peer.photoKey(channel)] = url
		}
	}

	switch channel.ChannelType {
	case "personal_zalo_import":
		items := make([]models.PersonalZaloThreadApproval, len(missing))
		for i, peer := range missing {
			items[i] = models.PersonalZaloThreadApproval{ThreadType: peer.threadType, ThreadID: peer.id}
		}
		photos := personalZaloApprovalPhotos(ctx, channel, items)
		for _, peer := range missing {
			url := photos[personalZaloRosterEntryKey{peer.threadType, peer.id}]
			if url == "" && peer.id == channel.ExternalID && peer.threadType == personalZaloThreadUser {
				// Zalo describes the account's contacts, not the account.
				url = personalZaloOwnPhoto(ctx, cfg.PersonalZaloGatewayBaseURL, channel)
			}
			ttl := peerPhotoTTL
			if url == "" {
				if ctx.Err() != nil {
					continue // out of time, which says nothing about them
				}
				ttl = peerPhotoZaloRetry
			}
			keep(peer, url, ttl)
		}
	case "zalo_oa":
		zaloOAPeerPhotos(ctx, cfg, channel, missing, keep)
	case "facebook":
		facebookPeerPhotos(ctx, cfg, channel, missing, keep)
	}
	return found
}

// personalZaloOwnPhoto is the photo of the channel's own account, "" when the
// gateway is signed in with another one.
func personalZaloOwnPhoto(ctx context.Context, gatewayBaseURL string, channel models.Channel) string {
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, gatewayBaseURL)
	if err != nil {
		log.Printf("[personal-zalo] own photo of channel %s: %v", channel.ID, personalZaloGatewayErrorCause(err))
		return ""
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ZaloUID != channel.ExternalID {
		return ""
	}
	return personalZaloMemberAvatar(account.AvatarURL)
}

type keepPeerPhoto func(conversationPeer, string, time.Duration)

type zaloOAPhotoReader interface {
	zaloWhitelistProfileReader
	FetchGMFGroupAvatar(context.Context, string) (string, error)
}

var openZaloOAPhotoReader = func(channel models.Channel, encryptionKey string) (zaloOAPhotoReader, error) {
	raw, err := pkg.Decrypt(channel.CredentialsEncrypted, encryptionKey)
	if err != nil {
		return nil, err
	}
	var credentials channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &credentials); err != nil {
		return nil, err
	}
	return zalotoken.NewAdapter(channel.ID, credentials, encryptionKey), nil
}

// savedZaloOAPhotos are the photos CQA already has of the people an OA knows:
// linked customers and staff.
func savedZaloOAPhotos(ctx context.Context, channel models.Channel, ids []string) map[string]string {
	photos := map[string]string{}
	var people []struct{ ZaloUserID, Avatar string }
	read := func(query string, model any, args ...any) {
		people = people[:0]
		if err := db.DB.WithContext(ctx).Model(model).Select("zalo_user_id", "avatar").Where(query, args...).Scan(&people).Error; err != nil {
			log.Printf("[conversation-avatar] saved photos of channel %s: %v", channel.ID, err)
			return
		}
		for _, person := range people {
			if url := personalZaloMemberAvatar(person.Avatar); url != "" {
				photos[person.ZaloUserID] = url
			}
		}
	}
	read("tenant_id = ? AND zalo_user_id IN ? AND avatar <> ''", &models.ZaloCustomer{}, channel.TenantID, ids)
	read("tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND zalo_user_id IN ? AND avatar <> ''",
		&models.ZaloWhitelist{}, channel.TenantID, channel.ID, ids)
	return photos
}

// zaloOAPeerPhotos reads the OA's API one call at a time per person, which its
// quota counts, so it stops at the first sign that the OA is out of it.
func zaloOAPeerPhotos(ctx context.Context, cfg *config.Config, channel models.Channel, peers []conversationPeer, keep keepPeerPhoto) {
	var people []string
	for _, peer := range peers {
		if peer.threadType == personalZaloThreadUser {
			people = append(people, peer.id)
		}
	}
	saved := map[string]string{}
	if len(people) > 0 {
		saved = savedZaloOAPhotos(ctx, channel, people)
	}
	var unknown []conversationPeer
	for _, peer := range peers {
		if url := saved[peer.id]; url != "" && peer.threadType == personalZaloThreadUser {
			keep(peer, url, peerPhotoOATTL)
		} else {
			unknown = append(unknown, peer)
		}
	}
	if len(unknown) == 0 || !channel.IsActive || peerPhotos.isPaused(channel, photosFromZaloOA) {
		return
	}
	reader, err := openZaloOAPhotoReader(channel, cfg.EncryptionKey)
	if err != nil {
		log.Printf("[conversation-avatar] open OA %s: %v", channel.ID, err)
		return
	}
	var reads errgroup.Group
	reads.SetLimit(conversationAvatarReads)
	for _, peer := range unknown {
		reads.Go(func() error {
			if ctx.Err() != nil || peerPhotos.isPaused(channel, photosFromZaloOA) || !peerPhotos.spend(channel.ID, peerPhotoOAHourlyRead) {
				return nil
			}
			var url string
			var err error
			if peer.threadType == personalZaloThreadGroup {
				url, err = reader.FetchGMFGroupAvatar(ctx, peer.id)
			} else {
				var profile *channels.ZaloUserProfile
				if profile, err = reader.FetchUserProfile(ctx, peer.id); err == nil && profile != nil {
					url = profile.Avatar
				}
			}
			var refused *channels.ZaloAPIError
			switch {
			case channels.IsZaloQuotaError(err) || errors.Is(err, channels.ErrZaloReauthRequired):
				peerPhotos.pause(channel, photosFromZaloOA, err)
			case ctx.Err() != nil:
				// Out of time: ask again with the next request.
			case err != nil && !errors.As(err, &refused):
				keep(peer, "", peerPhotoRetryTTL)
			default:
				keep(peer, personalZaloMemberAvatar(url), peerPhotoOATTL)
			}
			return nil
		})
	}
	_ = reads.Wait()
}
