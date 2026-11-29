package engine

import (
	"context"
	"fmt"
)

// ProductVector is one SKU's stored vector in the Astra product embedding
// collection, as Astra's vectorize service computed it from the SKU label.
type ProductVector struct {
	MA        string
	MaCha     string
	LabelHash string
	Vector    []float32
}

// AstraProductEmbeddingConfig returns the product embedding collection's
// coordinates from the app settings, or ok=false when Astra is not set up.
func AstraProductEmbeddingConfig(endpoint, token, keyspace, collection string) (ProductEmbeddingConfig, bool) {
	cfg := ProductEmbeddingConfig{AstraEndpoint: endpoint, AstraToken: token, AstraKeyspace: keyspace, AstraCollection: collection}
	return cfg, cfg.configured()
}

// maxProductVectorPages bounds one EachProductVector walk: Astra pages hold 20
// documents, so this allows 100k SKUs.
const maxProductVectorPages = 5000

// EachProductVector pages through every SKU document of the tenant in the
// product embedding collection with its $vector and calls fn for each one.
// The recommender keeps a local copy of these vectors (see package
// recommend); the search path above never reads them.
func EachProductVector(ctx context.Context, cfg ProductEmbeddingConfig, tenantID string, fn func(ProductVector) error) error {
	if !cfg.configured() {
		return fmt.Errorf("product vectors: astra not configured")
	}
	var pageState string
	for page := 0; ; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if page >= maxProductVectorPages {
			return fmt.Errorf("product vectors: more than %d pages, stopped (page state loop?)", maxProductVectorPages)
		}
		options := map[string]interface{}{}
		if pageState != "" {
			options["pageState"] = pageState
		}
		cmd := map[string]interface{}{
			"find": map[string]interface{}{
				"filter":     map[string]interface{}{"tenant_id": tenantID},
				"projection": map[string]interface{}{"ma": 1, "ma_cha": 1, "label_hash": 1, "$vector": 1},
				"options":    options,
			},
		}
		var resp struct {
			Data struct {
				Documents []struct {
					MA        string    `json:"ma"`
					MaCha     string    `json:"ma_cha"`
					LabelHash string    `json:"label_hash"`
					Vector    []float32 `json:"$vector"`
				} `json:"documents"`
				NextPageState string `json:"nextPageState"`
			} `json:"data"`
			Errors []map[string]interface{} `json:"errors"`
		}
		if err := astraCollectionCall(ctx, cfg, cfg.collection(), cmd, &resp); err != nil {
			return err
		}
		if len(resp.Errors) > 0 {
			return fmt.Errorf("find errors: %v", resp.Errors)
		}
		for _, d := range resp.Data.Documents {
			if d.MA == "" || len(d.Vector) == 0 {
				continue
			}
			if err := fn(ProductVector{MA: d.MA, MaCha: d.MaCha, LabelHash: d.LabelHash, Vector: d.Vector}); err != nil {
				return err
			}
		}
		if resp.Data.NextPageState == "" {
			return nil
		}
		pageState = resp.Data.NextPageState
	}
}
