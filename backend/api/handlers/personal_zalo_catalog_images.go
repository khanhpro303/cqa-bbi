package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const catalogImageLookupBudget = 6 * time.Second
const catalogImageCacheLifetime = 6 * time.Hour
const catalogImageEncoderModel = "openai/clip-vit-base-patch32"
const catalogImageEncoderRevision = "3d74acf9a28c67741b2f4f2ea7635f0aaf6f0268"

type catalogImageMessage struct {
	id, sender string
	sentAt     time.Time
	photos     []personalZaloPhoto
}

type catalogImageMatches struct {
	Photo      int                            `json:"photo"`
	Candidates []engine.CatalogImageCandidate `json:"candidates"`
}

type catalogImageLookup func(context.Context, string) ([]engine.CatalogImageCandidate, error)

var catalogImageEncoderClient = &http.Client{
	Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func personalZaloCatalogImageContext(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest) string {
	if cfg == nil || cfg.AstraDBCatalogImageCollection == "" || cfg.AstraDBAPIEndpoint == "" || cfg.AstraDBToken == "" {
		return ""
	}
	if cfg.CatalogImageTrialTenantID == "" || req.TenantID != cfg.CatalogImageTrialTenantID ||
		!strings.HasPrefix(cfg.AstraDBCatalogImageCollection, "catalog_images_trial_") {
		return ""
	}
	if cfg.AstraDBCatalogImageCollection == cfg.AstraDBProductCollection ||
		cfg.AstraDBCatalogImageCollection == cfg.AstraDBCollection {
		return ""
	}
	endpoint, err := url.Parse(cfg.CatalogImageEncoderURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil {
		return ""
	}
	ip := net.ParseIP(endpoint.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return ""
	}
	astra := engine.ProductEmbeddingConfig{
		AstraEndpoint: cfg.AstraDBAPIEndpoint, AstraToken: cfg.AstraDBToken,
		AstraKeyspace: cfg.AstraDBKeyspace, AstraCollection: cfg.AstraDBCatalogImageCollection,
	}
	lookup := func(ctx context.Context, photoURL string) ([]engine.CatalogImageCandidate, error) {
		image, err := zaloimage.DownloadPersonalPhoto(ctx, photoURL)
		if err != nil {
			return nil, err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(image.Data))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", image.MediaType)
		response, err := catalogImageEncoderClient.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("catalog image encoder returned HTTP %d", response.StatusCode)
		}
		var embedding struct {
			Model    string    `json:"model"`
			Revision string    `json:"revision"`
			Vector   []float32 `json:"vector"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&embedding); err != nil {
			return nil, err
		}
		if embedding.Model != catalogImageEncoderModel || embedding.Revision != catalogImageEncoderRevision || len(embedding.Vector) != 512 {
			return nil, fmt.Errorf("catalog image encoder does not match the trial index")
		}
		return engine.SearchCatalogImage(ctx, astra, req.TenantID, embedding.Vector)
	}
	readCtx, cancel := context.WithTimeout(ctx, catalogImageLookupBudget)
	defer cancel()
	var cache redis.Cmdable
	if db.RedisClient != nil {
		cache = db.RedisClient
	}
	return catalogImageTurnContext(readCtx, cache, astra.AstraCollection, req, lookup)
}

func catalogImageTurnContext(ctx context.Context, cache redis.Cmdable, collection string, req personalZaloChatbotRequest, lookup catalogImageLookup) string {
	messages := catalogImageMessages(req)
	keys := make([]string, 0, len(messages))
	for _, message := range messages {
		keys = append(keys, catalogImageMessageKey(collection, req, message.id))
	}
	var cached []any
	if cache != nil && len(keys) > 0 {
		cached, _ = cache.MGet(ctx, keys...).Result()
	}
	var lines []string
	matchedMessages, lookedUpMessages := 0, 0
	for i, message := range messages {
		var matches []catalogImageMatches
		cacheHit := false
		if i < len(cached) {
			if payload, ok := cached[i].(string); ok {
				cacheHit = json.Unmarshal([]byte(payload), &matches) == nil
			}
		}
		if !cacheHit && len(message.photos) > 0 && lookedUpMessages < 2 {
			lookedUpMessages++
			var complete bool
			matches, complete = matchCatalogPhotos(ctx, message.photos, lookup)
			if cache != nil && complete && len(matches) > 0 {
				if payload, err := json.Marshal(matches); err == nil {
					_ = cache.Set(ctx, keys[i], payload, catalogImageCacheLifetime).Err()
				}
			}
		}
		if len(matches) == 0 {
			continue
		}
		for _, match := range matches {
			var candidates []string
			for _, candidate := range match.Candidates {
				candidates = append(candidates, fmt.Sprintf("%s (%s; loại %s; độ giống %.3f)",
					candidate.Name, candidate.ParentCode, candidate.Category, candidate.Similarity))
			}
			if len(candidates) == 0 {
				continue
			}
			line := fmt.Sprintf("Tin ảnh %s, %s của %s, ảnh số %d: %s",
				message.id, message.sentAt.In(time.FixedZone("ICT", 7*60*60)).Format("15:04:05"),
				message.sender, match.Photo, strings.Join(candidates, " | "))
			lines = append(lines, engine.UntrustedText(engine.RedactPersonalZaloSecrets(line)))
		}
		matchedMessages++
		if matchedMessages == 2 {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\nẢnh đối chiếu catalog chỉ cho các ứng viên nhìn giống. Dùng theo đúng tin chứa ảnh và câu hỏi hiện tại. Một ứng viên cần căn cứ bổ sung trước khi xác nhận mã; độ giống không xác minh size, tồn kho hoặc lựa chọn của khách.\n" +
		"<ung_vien_anh_catalog>\n" + strings.Join(lines, "\n") + "\n</ung_vien_anh_catalog>"
}

func catalogImageMessages(req personalZaloChatbotRequest) []catalogImageMessage {
	var messages []catalogImageMessage
	seen := make(map[string]bool)
	add := func(id, sender string, sentAt time.Time, photos []personalZaloPhoto) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		messages = append(messages, catalogImageMessage{id: id, sender: sender, sentAt: sentAt, photos: photos})
	}
	if personalZaloHasPhoto(req.ImageAttachments) {
		add(req.MessageID, "khách", req.SentAt, req.ImageAttachments)
	}
	for i := len(req.InternbotTurnMessages) - 1; i >= 0 && len(messages) < 2; i-- {
		message := req.InternbotTurnMessages[i]
		if personalZaloHasPhoto(message.ImageAttachments) {
			add(message.MessageID, "khách", message.SentAt, message.ImageAttachments)
		}
	}
	if len(messages) > 0 {
		return messages
	}
	for i := len(req.RecentMessages) - 1; i >= 0; i-- {
		message := req.RecentMessages[i]
		if message.MessageID == req.MessageID || message.SentAt.IsZero() || message.SentAt.After(req.SentAt) ||
			message.SentAt.Before(req.SentAt.Add(-catalogImageCacheLifetime)) {
			continue
		}
		photos := message.CatalogImageAttachments
		if len(photos) == 0 {
			photos = message.ImageAttachments
		}
		if message.FromAccount || (message.SenderID != "" && message.SenderID == req.AccountExternalID) {
			add(message.MessageID, "nhân viên của tài khoản Zalo", message.SentAt, photos)
		} else if req.SenderID != "" && message.SenderID == req.SenderID {
			add(message.MessageID, "khách", message.SentAt, photos)
		}
	}
	return messages
}

func catalogImageMessageKey(collection string, req personalZaloChatbotRequest, messageID string) string {
	parts, _ := json.Marshal([]string{collection, req.TenantID, req.ChannelID,
		req.AccountExternalID, req.ThreadType, req.ThreadID, messageID})
	return fmt.Sprintf("zalo_catalog_image:v1:%x", sha256.Sum256(parts))
}

func matchCatalogPhotos(ctx context.Context, photos []personalZaloPhoto, lookup catalogImageLookup) ([]catalogImageMatches, bool) {
	var matches []catalogImageMatches
	complete := true
	for i, photo := range photos {
		if !personalZaloHasPhoto([]personalZaloPhoto{photo}) {
			continue
		}
		candidates, err := lookup(ctx, photo.URL)
		if err != nil {
			complete = false
			continue
		}
		if len(candidates) > 0 {
			matches = append(matches, catalogImageMatches{Photo: i + 1, Candidates: candidates})
		}
	}
	return matches, complete
}
