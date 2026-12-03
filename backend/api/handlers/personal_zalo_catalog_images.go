package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const catalogImageLookupBudget = 6 * time.Second
const catalogImageCacheLifetime = 6 * time.Hour
const catalogImageMaxColorways = 3

var downloadCatalogImage = zaloimage.DownloadPersonalPhoto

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

type catalogImageTurnMatch struct {
	message catalogImageMessage
	images  []catalogImageMatches
}

func personalZaloCatalogImageContext(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, perm *engine.GroupPermissionContext) string {
	if cfg == nil || cfg.AstraDBCatalogImageCollection == "" || cfg.AstraDBAPIEndpoint == "" || cfg.AstraDBToken == "" {
		return ""
	}
	if cfg.CatalogImageTenantID == "" || req.TenantID != cfg.CatalogImageTenantID ||
		!strings.HasPrefix(cfg.AstraDBCatalogImageCollection, "catalog_images_") {
		return ""
	}
	if cfg.AstraDBCatalogImageCollection == cfg.AstraDBProductCollection ||
		cfg.AstraDBCatalogImageCollection == cfg.AstraDBCollection {
		return ""
	}
	if perm == nil || perm.TenantID != req.TenantID || db.DB == nil {
		return ""
	}
	allowed, _, groups := perm.IsResourceAllowed("products")
	if !allowed {
		return ""
	}
	encoder, err := engine.NewCatalogImageEncoder(cfg.CatalogImageEncoderURL)
	if err != nil {
		return ""
	}
	astra := engine.ProductEmbeddingConfig{
		AstraEndpoint: cfg.AstraDBAPIEndpoint, AstraToken: cfg.AstraDBToken,
		AstraKeyspace: cfg.AstraDBKeyspace, AstraCollection: cfg.AstraDBCatalogImageCollection,
	}
	lookup := func(ctx context.Context, photoURL string) ([]engine.CatalogImageCandidate, error) {
		image, err := downloadCatalogImage(ctx, photoURL)
		if err != nil {
			return nil, err
		}
		embedding, err := encoder.Embed(ctx, image.Data, image.MediaType)
		if err != nil {
			return nil, err
		}
		return engine.SearchCatalogImageWithAppearance(ctx, astra, req.TenantID, embedding)
	}
	readCtx, cancel := context.WithTimeout(ctx, catalogImageLookupBudget)
	defer cancel()
	var cache redis.Cmdable
	if db.RedisClient != nil {
		cache = db.RedisClient
	}
	matches := catalogImageTurnMatches(readCtx, cache, astra.AstraCollection, req, lookup)
	brands, allBrands := perm.ResolveBrandFilter("products")
	visible := catalogImageVisibleCandidates(readCtx, req.TenantID, matches, groups, brands, allBrands)
	return renderCatalogImageTurnMatches(matches, func(candidate engine.CatalogImageCandidate) bool {
		return visible[catalogImageCandidateKey(candidate.SKU, candidate.ParentCode)]
	})
}

func catalogImageTurnMatches(ctx context.Context, cache redis.Cmdable, collection string, req personalZaloChatbotRequest, lookup catalogImageLookup) []catalogImageTurnMatch {
	messages := catalogImageMessages(req)
	keys := make([]string, 0, len(messages))
	for _, message := range messages {
		keys = append(keys, catalogImageMessageKey(collection, req, message.id))
	}
	var cached []any
	if cache != nil && len(keys) > 0 {
		cached, _ = cache.MGet(ctx, keys...).Result()
	}
	var matched []catalogImageTurnMatch
	lookedUpMessages := 0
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
		matched = append(matched, catalogImageTurnMatch{message: message, images: matches})
		if len(matched) == 2 {
			break
		}
	}
	return matched
}

func catalogImageCandidateKey(sku, parent string) string {
	return strings.ToUpper(strings.TrimSpace(sku)) + "\x00" + strings.ToUpper(strings.TrimSpace(parent))
}

// Recheck permissions even on a Redis hit because CRM grants and catalog
// classifications can change while a message's visual candidates are cached.
func catalogImageVisibleCandidates(ctx context.Context, tenantID string, matches []catalogImageTurnMatch, groups, brands []string, allBrands bool) map[string]bool {
	skus := make(map[string]struct{})
	for _, match := range matches {
		for _, image := range match.images {
			for _, candidate := range image.Candidates {
				if sku := strings.TrimSpace(candidate.SKU); sku != "" && strings.TrimSpace(candidate.ParentCode) != "" {
					skus[sku] = struct{}{}
				}
			}
		}
	}
	if len(skus) == 0 {
		return nil
	}
	codes := make([]string, 0, len(skus))
	for sku := range skus {
		codes = append(codes, sku)
	}
	var rows []models.CachedProduct
	if err := db.DB.WithContext(ctx).Select("ma", "ma_cha", "list_ten_nhom_vthh", "nhan_hieu_name").
		Where("tenant_id = ? AND ma IN ?", tenantID, codes).Scopes(engine.ExcludeDKCopies).Find(&rows).Error; err != nil {
		return nil
	}
	visible := make(map[string]bool, len(rows))
	for _, row := range rows {
		parent := strings.TrimSpace(row.MA_CHA)
		if parent == "" {
			parent = row.MA
		}
		key := catalogImageCandidateKey(row.MA, parent)
		if previous, seen := visible[key]; !seen || previous {
			visible[key] = engine.WarehouseProductAllowed(row.LIST_TEN_NHOM_VTHH, row.NHAN_HIEU_NAME, groups, brands, allBrands)
		}
	}
	return visible
}

func renderCatalogImageTurnMatches(matches []catalogImageTurnMatch, visible func(engine.CatalogImageCandidate) bool) string {
	var lines []string
	for _, turn := range matches {
		message := turn.message
		for _, match := range turn.images {
			candidates := make([]string, 0, catalogImageMaxColorways)
			seen := make(map[string]bool, catalogImageMaxColorways)
			for _, candidate := range match.Candidates {
				if !visible(candidate) {
					continue
				}
				name := strings.ToLower(strings.Join(strings.Fields(candidate.Name), " "))
				if seen[name] {
					continue
				}
				seen[name] = true
				candidates = append(candidates, fmt.Sprintf("%s (%s; loại %s; độ giống %.3f)",
					candidate.Name, candidate.ParentCode, candidate.Category, candidate.Similarity))
				if len(candidates) == catalogImageMaxColorways {
					break
				}
			}
			if len(candidates) == 0 {
				continue
			}
			line := fmt.Sprintf("Tin ảnh %s, %s của %s, ảnh số %d: %s",
				message.id, message.sentAt.In(time.FixedZone("ICT", 7*60*60)).Format("15:04:05"),
				message.sender, match.Photo, strings.Join(candidates, " | "))
			lines = append(lines, engine.UntrustedText(engine.RedactPersonalZaloSecrets(line)))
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
	return fmt.Sprintf("zalo_catalog_image:v2:%x", sha256.Sum256(parts))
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
