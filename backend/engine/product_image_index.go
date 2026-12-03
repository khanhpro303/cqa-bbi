package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

const (
	catalogImageSearchDocuments = 32
	catalogImageMinSimilarity   = 0.86
	catalogImageMinParentMargin = 0.015
)

// CatalogImageCandidate is a catalog product matched by an image vector.
type CatalogImageCandidate struct {
	SKU        string
	ParentCode string
	Name       string
	Category   string
	Similarity float32
}

type catalogImageDocument struct {
	ID         string    `json:"_id"`
	TenantID   string    `json:"tenant_id"`
	ImageID    string    `json:"image_id"`
	ParentCode string    `json:"parent_code"`
	Name       string    `json:"name"`
	Category   string    `json:"category"`
	Vector     []float32 `json:"$vector"`
}

// EnsureCatalogImageCollection creates the explicitly configured image-vector
// collection when it is absent. It never falls back to the text product
// embedding collection.
func EnsureCatalogImageCollection(ctx context.Context, cfg ProductEmbeddingConfig, dimension int) error {
	collection, err := validateCatalogImageConfig(cfg)
	if err != nil {
		return fmt.Errorf("ensure catalog image collection: %w", err)
	}
	if dimension <= 0 {
		return fmt.Errorf("ensure catalog image collection: dimension must be positive")
	}

	url := fmt.Sprintf("%s/api/json/v1/%s", strings.TrimRight(cfg.AstraEndpoint, "/"), cfg.keyspace())
	cmd := map[string]interface{}{
		"createCollection": map[string]interface{}{
			"name": collection,
			"options": map[string]interface{}{
				"indexing": map[string]interface{}{
					"allow": []string{"tenant_id"},
				},
				"vector": map[string]interface{}{
					"dimension": dimension,
					"metric":    "cosine",
				},
			},
		},
	}
	var resp struct {
		Errors []map[string]interface{} `json:"errors"`
	}
	if err := astraPost(ctx, url, cfg.AstraToken, cmd, &resp); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "already exists") {
			return nil
		}
		return fmt.Errorf("ensure catalog image collection: %w", err)
	}
	if len(resp.Errors) > 0 {
		rawErrors, _ := json.Marshal(resp.Errors)
		if strings.Contains(strings.ToLower(string(rawErrors)), "already exists") {
			return nil
		}
		return fmt.Errorf("ensure catalog image collection: create errors: %v", resp.Errors)
	}
	return nil
}

// UpsertCatalogImage stores one catalog image and its client-computed vector.
// imageID only needs to be unique inside a tenant.
func UpsertCatalogImage(ctx context.Context, cfg ProductEmbeddingConfig, tenantID, imageID, parentCode, name, category string, vector []float32) error {
	collection, err := validateCatalogImageConfig(cfg)
	if err != nil {
		return fmt.Errorf("upsert catalog image: %w", err)
	}
	tenantID = strings.TrimSpace(tenantID)
	imageID = strings.TrimSpace(imageID)
	parentCode = strings.TrimSpace(parentCode)
	if tenantID == "" || imageID == "" || parentCode == "" {
		return fmt.Errorf("upsert catalog image: tenant, image ID, and parent code are required")
	}
	if err := validateCatalogImageVector(vector); err != nil {
		return fmt.Errorf("upsert catalog image: %w", err)
	}

	doc := catalogImageDocument{
		ID:         tenantID + ":" + imageID,
		TenantID:   tenantID,
		ImageID:    imageID,
		ParentCode: parentCode,
		Name:       strings.TrimSpace(name),
		Category:   strings.TrimSpace(category),
		Vector:     vector,
	}
	cmd := map[string]interface{}{
		"findOneAndReplace": map[string]interface{}{
			"filter":      map[string]interface{}{"_id": doc.ID, "tenant_id": tenantID},
			"replacement": doc,
			"options":     map[string]interface{}{"upsert": true},
		},
	}
	var resp struct {
		Errors []map[string]interface{} `json:"errors"`
	}
	if err := astraCollectionCall(ctx, cfg, collection, cmd, &resp); err != nil {
		return fmt.Errorf("upsert catalog image: %w", err)
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("upsert catalog image: replace errors: %v", resp.Errors)
	}
	return nil
}

// SearchCatalogImage returns distinct colorways of a confidently matched line.
// The visible score is Astra's normalized cosine similarity.
func SearchCatalogImage(ctx context.Context, cfg ProductEmbeddingConfig, tenantID string, vector []float32) ([]CatalogImageCandidate, error) {
	collection, err := validateCatalogImageConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("search catalog image: %w", err)
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return nil, fmt.Errorf("search catalog image: tenant is required")
	}
	if err := validateCatalogImageVector(vector); err != nil {
		return nil, fmt.Errorf("search catalog image: %w", err)
	}

	cmd := map[string]interface{}{
		"find": map[string]interface{}{
			"filter": map[string]interface{}{"tenant_id": tenantID},
			"sort":   map[string]interface{}{"$vector": vector},
			"projection": map[string]interface{}{
				"sku":         1,
				"parent_code": 1,
				"name":        1,
				"category":    1,
			},
			"options": map[string]interface{}{
				"limit":             catalogImageSearchDocuments,
				"includeSimilarity": true,
			},
		},
	}
	var resp struct {
		Data *struct {
			Documents []json.RawMessage `json:"documents"`
		} `json:"data"`
		Errors []map[string]interface{} `json:"errors"`
	}
	if err := astraCollectionCall(ctx, cfg, collection, cmd, &resp); err != nil {
		return nil, fmt.Errorf("search catalog image: %w", err)
	}
	if len(resp.Errors) > 0 {
		return nil, fmt.Errorf("search catalog image: find errors: %v", resp.Errors)
	}
	if resp.Data == nil || resp.Data.Documents == nil {
		return nil, fmt.Errorf("search catalog image: malformed response")
	}

	candidates := make([]CatalogImageCandidate, 0, len(resp.Data.Documents))
	for i, raw := range resp.Data.Documents {
		var doc struct {
			SKU        string   `json:"sku"`
			ParentCode string   `json:"parent_code"`
			Name       string   `json:"name"`
			Category   string   `json:"category"`
			Similarity *float64 `json:"$similarity"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("search catalog image: malformed document %d: %w", i, err)
		}
		doc.ParentCode = strings.TrimSpace(doc.ParentCode)
		if doc.ParentCode == "" || doc.Similarity == nil || math.IsNaN(*doc.Similarity) || math.IsInf(*doc.Similarity, 0) || *doc.Similarity > math.MaxFloat32 || *doc.Similarity < -math.MaxFloat32 {
			return nil, fmt.Errorf("search catalog image: malformed document %d", i)
		}
		candidates = append(candidates, CatalogImageCandidate{
			SKU:        strings.TrimSpace(doc.SKU),
			ParentCode: doc.ParentCode,
			Name:       strings.TrimSpace(doc.Name),
			Category:   strings.TrimSpace(doc.Category),
			Similarity: float32(*doc.Similarity),
		})
	}
	return confidentCatalogImageLine(candidates), nil
}

func confidentCatalogImageLine(candidates []CatalogImageCandidate) []CatalogImageCandidate {
	if len(candidates) == 0 || candidates[0].Similarity < catalogImageMinSimilarity {
		return nil
	}
	best := candidates[0]
	seen := make(map[string]struct{}, len(candidates))
	var colorways []CatalogImageCandidate
	for _, candidate := range candidates {
		if candidate.ParentCode != best.ParentCode {
			if best.Similarity-candidate.Similarity < catalogImageMinParentMargin {
				return nil
			}
			continue
		}
		key := candidate.SKU + "\x00" + normalizeCatalogImageName(candidate.Name)
		if _, exists := seen[key]; exists || candidate.Similarity < catalogImageMinSimilarity {
			continue
		}
		seen[key] = struct{}{}
		colorways = append(colorways, candidate)
	}
	return colorways
}

func normalizeCatalogImageName(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

func validateCatalogImageConfig(cfg ProductEmbeddingConfig) (string, error) {
	if strings.TrimSpace(cfg.AstraEndpoint) == "" || strings.TrimSpace(cfg.AstraToken) == "" {
		return "", fmt.Errorf("astra not configured")
	}
	collection := strings.TrimSpace(cfg.AstraCollection)
	if collection == "" {
		return "", fmt.Errorf("image collection must be set explicitly")
	}
	return collection, nil
}

func validateCatalogImageVector(vector []float32) error {
	if len(vector) == 0 {
		return fmt.Errorf("vector is required")
	}
	for i, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return fmt.Errorf("vector value %d is not finite", i)
		}
	}
	return nil
}
