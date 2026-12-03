package catalogimage

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type Match struct {
	SKU        string  `json:"sku"`
	ParentCode string  `json:"parent_code"`
	Name       string  `json:"name"`
	Category   string  `json:"category"`
	Similarity float32 `json:"similarity"`
}

type SearchResult struct {
	State      string  `json:"state"`
	Candidates []Match `json:"candidates,omitempty"`
}

// Search accepts only an attachment reference registered for this signed
// turn. It rechecks current bot access and catalog visibility on cache hits.
func Search(ctx context.Context, cfg *config.Config, perm *engine.GroupPermissionContext, ref string, download func(context.Context, string) (ai.ImageInput, error)) SearchResult {
	if !permitted(cfg, perm) || !BotToolAllowed(ctx, perm) {
		return SearchResult{State: "forbidden_scope"}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	body, err := db.RedisClient.Get(ctx, turnKey(perm)).Bytes()
	var refs map[string]imageRef
	if err != nil || json.Unmarshal(body, &refs) != nil {
		return SearchResult{State: "image_unavailable"}
	}
	photo, ok := refs[ref]
	if !ok {
		return SearchResult{State: "image_unavailable"}
	}
	candidates, state := imageCandidates(ctx, cfg, perm.TenantID, photo, download)
	if state != "" {
		return SearchResult{State: state}
	}
	visible, err := visibleCandidates(ctx, perm, candidates)
	switch {
	case err != nil:
		return SearchResult{State: "lookup_unavailable"}
	case len(visible) == 0:
		return SearchResult{State: "no_visible_match"}
	default:
		return SearchResult{State: "candidates", Candidates: visible}
	}
}

func imageCandidates(ctx context.Context, cfg *config.Config, tenantID string, photo imageRef, download func(context.Context, string) (ai.ImageInput, error)) ([]engine.CatalogImageCandidate, string) {
	var candidates []engine.CatalogImageCandidate
	cached, _ := db.RedisClient.MGet(ctx, photo.Key, photo.LegacyKey).Result()
	if len(cached) == 2 {
		if raw, ok := cached[0].(string); ok && json.Unmarshal([]byte(raw), &candidates) == nil {
			return candidates, ""
		}
		if candidates = legacyMatches(cached[1], photo.Photo); len(candidates) > 0 {
			return candidates, ""
		}
	}
	if photo.URL == "" {
		return nil, "image_unavailable"
	}
	image, err := download(ctx, photo.URL)
	if err != nil {
		return nil, "image_unavailable"
	}
	encoder, err := engine.NewCatalogImageEncoder(cfg.CatalogImageEncoderURL)
	if err != nil {
		return nil, "lookup_unavailable"
	}
	embedding, err := encoder.Embed(ctx, image.Data, image.MediaType)
	if err != nil {
		return nil, "lookup_unavailable"
	}
	astra := engine.ProductEmbeddingConfig{
		AstraEndpoint: cfg.AstraDBAPIEndpoint, AstraToken: cfg.AstraDBToken,
		AstraKeyspace: cfg.AstraDBKeyspace, AstraCollection: cfg.AstraDBCatalogImageCollection,
	}
	candidates, err = engine.SearchCatalogImageWithAppearance(ctx, astra, tenantID, embedding)
	if err != nil {
		return nil, "lookup_unavailable"
	}
	if body, err := json.Marshal(candidates); err == nil {
		_ = db.RedisClient.Set(ctx, photo.Key, body, ImageLifetime).Err()
	}
	return candidates, ""
}

func legacyMatches(payload any, photo int) []engine.CatalogImageCandidate {
	data, ok := payload.(string)
	if !ok {
		return nil
	}
	var matches []struct {
		Photo      int                            `json:"photo"`
		Candidates []engine.CatalogImageCandidate `json:"candidates"`
	}
	if json.Unmarshal([]byte(data), &matches) == nil {
		for _, match := range matches {
			if match.Photo == photo {
				return match.Candidates
			}
		}
	}
	return nil
}

func candidateKey(sku, parent string) string {
	return strings.ToUpper(strings.TrimSpace(sku)) + "\x00" + strings.ToUpper(strings.TrimSpace(parent))
}

func visibleCandidates(ctx context.Context, perm *engine.GroupPermissionContext, candidates []engine.CatalogImageCandidate) ([]Match, error) {
	if len(candidates) == 0 || db.DB == nil {
		return nil, nil
	}
	_, _, groups := perm.IsResourceAllowed("products")
	brands, allBrands := perm.ResolveBrandFilter("products")
	codes := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if sku := strings.TrimSpace(candidate.SKU); sku != "" && strings.TrimSpace(candidate.ParentCode) != "" {
			codes = append(codes, sku)
		}
	}
	if len(codes) == 0 {
		return nil, nil
	}
	var rows []models.CachedProduct
	if err := db.DB.WithContext(ctx).Select("ma", "ma_cha", "list_ten_nhom_vthh", "nhan_hieu_name").
		Where("tenant_id = ? AND ma IN ?", perm.TenantID, codes).Scopes(engine.ExcludeDKCopies).Find(&rows).Error; err != nil {
		return nil, err
	}
	visible := make(map[string]bool, len(rows))
	for _, row := range rows {
		parent := strings.TrimSpace(row.MA_CHA)
		if parent == "" {
			parent = row.MA
		}
		key := candidateKey(row.MA, parent)
		if previous, seen := visible[key]; !seen || previous {
			visible[key] = engine.WarehouseProductAllowed(row.LIST_TEN_NHOM_VTHH, row.NHAN_HIEU_NAME, groups, brands, allBrands)
		}
	}
	const maxCandidates = 3
	matches := make([]Match, 0, maxCandidates)
	seen := make(map[string]bool)
	for _, candidate := range candidates {
		if !visible[candidateKey(candidate.SKU, candidate.ParentCode)] {
			continue
		}
		name := strings.ToLower(strings.Join(strings.Fields(candidate.Name), " "))
		if seen[name] {
			continue
		}
		seen[name] = true
		matches = append(matches, Match{
			SKU: safeCatalogText(candidate.SKU), ParentCode: safeCatalogText(candidate.ParentCode),
			Name: safeCatalogText(candidate.Name), Category: safeCatalogText(candidate.Category), Similarity: candidate.Similarity,
		})
		if len(matches) == maxCandidates {
			break
		}
	}
	return matches, nil
}

func safeCatalogText(s string) string {
	return engine.UntrustedText(engine.RedactPersonalZaloSecrets(s))
}
