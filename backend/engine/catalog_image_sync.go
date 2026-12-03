package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

type CatalogImageSyncOptions struct {
	ParentCode string
	Apply      bool
	Verify     bool
	Prune      bool
	Refresh    bool
	Limit      int
}

type CatalogImageSyncStats struct {
	Sources   int `json:"sources"`
	Unchanged int `json:"unchanged"`
	Indexed   int `json:"indexed"`
	Remaining int `json:"remaining"`
	Stale     int `json:"stale"`
	Removed   int `json:"removed"`
	Failed    int `json:"failed"`
}

type catalogImageSyncDocument struct {
	ID              string `json:"_id"`
	TenantID        string `json:"tenant_id"`
	ImageID         string `json:"image_id"`
	ParentCode      string `json:"parent_code"`
	SKU             string `json:"sku"`
	Name            string `json:"name"`
	Category        string `json:"category"`
	Fingerprint     string `json:"fingerprint"`
	EncoderRevision string `json:"encoder_revision"`
}

// SyncCatalogImages reads one tenant's product cache. Only an explicit apply
// can write to Astra; MySQL operations use read-only source snapshots.
func SyncCatalogImages(ctx context.Context, conn *gorm.DB, cfg ProductEmbeddingConfig, encoder *CatalogImageEncoder, tenantID string, opts CatalogImageSyncOptions, logf func(string, ...any)) (CatalogImageSyncStats, error) {
	if tenantID == "" {
		return CatalogImageSyncStats{}, fmt.Errorf("catalog image sync needs a tenant ID")
	}
	if opts.Limit < 0 || (opts.Verify && opts.Apply) || (!opts.Apply && (opts.Prune || opts.Refresh || opts.Limit != 0)) ||
		(opts.Prune && opts.Limit != 0) || (opts.Refresh && opts.Limit != 0) {
		return CatalogImageSyncStats{}, fmt.Errorf("incompatible catalog image sync options")
	}
	if cfg.AstraCollection != ProductionCatalogImageCollection {
		return CatalogImageSyncStats{}, fmt.Errorf("catalog image sync requires collection %s", ProductionCatalogImageCollection)
	}
	if !opts.Apply {
		return syncCatalogImages(ctx, conn, cfg, encoder, tenantID, opts, logf)
	}
	if encoder == nil {
		return CatalogImageSyncStats{}, fmt.Errorf("catalog image sync needs an encoder")
	}

	var stats CatalogImageSyncStats
	err := conn.WithContext(ctx).Connection(func(locked *gorm.DB) error {
		// Named MySQL locks are connection-scoped. Use the same connection
		// until apply finishes, so simultaneous full or partial runs can't race.
		lockName := "cqa:catalog-image:" + catalogImageFingerprint(tenantID)[:32]
		var acquired sql.NullInt64
		if err := locked.Raw("SELECT GET_LOCK(?, 0)", lockName).Row().Scan(&acquired); err != nil {
			return fmt.Errorf("acquire catalog image sync lock: %w", err)
		}
		if !acquired.Valid || acquired.Int64 != 1 {
			return fmt.Errorf("another catalog image sync is running for this tenant")
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			locked.WithContext(releaseCtx).Exec("DO RELEASE_LOCK(?)", lockName)
		}()
		var err error
		stats, err = syncCatalogImages(ctx, locked, cfg, encoder, tenantID, opts, logf)
		return err
	})
	return stats, err
}

func syncCatalogImages(ctx context.Context, conn *gorm.DB, cfg ProductEmbeddingConfig, encoder *CatalogImageEncoder, tenantID string, opts CatalogImageSyncOptions, logf func(string, ...any)) (CatalogImageSyncStats, error) {
	source, err := loadCatalogImageSources(ctx, conn, tenantID, opts.ParentCode, opts.Prune)
	if err != nil {
		return CatalogImageSyncStats{}, err
	}
	stats := CatalogImageSyncStats{Sources: len(source.sources)}
	if !opts.Apply && !opts.Verify {
		return stats, nil
	}
	if opts.Apply && stats.Sources == 0 && (!opts.Prune || opts.ParentCode == "") {
		return stats, fmt.Errorf("ERP catalog scope has no eligible images")
	}
	if opts.Apply {
		if err := EnsureCatalogImageCollection(ctx, cfg, CatalogImageVectorDimension); err != nil {
			return stats, err
		}
	}
	existing, err := loadIndexedCatalogImages(ctx, cfg, tenantID, opts.ParentCode)
	if err != nil {
		return stats, err
	}
	todo, stale := planCatalogImageSync(source.sources, existing, opts.Refresh)
	stats.Unchanged = stats.Sources - len(todo)
	stats.Stale = len(stale)
	stats.Remaining = len(todo)
	if !opts.Apply {
		return stats, nil
	}
	if opts.Limit > 0 && len(todo) > opts.Limit {
		todo = todo[:opts.Limit]
	}
	if logf != nil {
		logf("catalog image sync sources=%d unchanged=%d planned=%d stale=%d", stats.Sources, stats.Unchanged, len(todo), stats.Stale)
	}
	if err := indexCatalogImages(ctx, cfg, encoder, todo, &stats, logf); err != nil {
		return stats, err
	}
	if opts.Prune && stats.Failed == 0 && len(stale) > 0 {
		current, err := loadCatalogImageSources(ctx, conn, tenantID, opts.ParentCode, true)
		if err != nil {
			return stats, err
		}
		if !sameCatalogImageSources(current, source) {
			return stats, fmt.Errorf("ERP catalog changed during sync; rerun for safe pruning")
		}
		stats.Removed, err = deleteIndexedCatalogImages(ctx, cfg, tenantID, stale)
		if err != nil {
			return stats, err
		}
		stats.Stale -= stats.Removed
	}
	return stats, nil
}

func planCatalogImageSync(sources map[string]catalogImageSource, existing map[string]string, refresh bool) (todo []catalogImageSource, stale []string) {
	for _, id := range slices.Sorted(maps.Keys(sources)) {
		source := sources[id]
		if refresh || source.Fingerprint != existing[id] {
			todo = append(todo, source)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(existing)) {
		if _, ok := sources[id]; !ok {
			stale = append(stale, id)
		}
	}
	return todo, stale
}

func indexCatalogImages(ctx context.Context, cfg ProductEmbeddingConfig, encoder *CatalogImageEncoder, todo []catalogImageSource, stats *CatalogImageSyncStats, logf func(string, ...any)) error {
	group, workCtx := errgroup.WithContext(ctx)
	group.SetLimit(3)
	var mu sync.Mutex
	for _, source := range todo {
		if workCtx.Err() != nil {
			break
		}
		group.Go(func() error {
			if workCtx.Err() != nil {
				return workCtx.Err()
			}
			image, err := channels.FetchPublicImage(workCtx, source.imageURL)
			var embedding CatalogImageEmbedding
			if err == nil {
				embedding, err = encoder.Embed(workCtx, image.Bytes, image.MediaType)
				if err != nil && !errors.Is(err, errCatalogImageRejected) {
					return fmt.Errorf("catalog encoder for SKU %s: %w", source.SKU, err)
				}
			}
			if err != nil {
				mu.Lock()
				stats.Failed++
				if logf != nil && stats.Failed <= 5 {
					logf("catalog image source SKU %s: %v", source.SKU, err)
				}
				mu.Unlock()
				return nil
			}
			if err := upsertIndexedCatalogImage(workCtx, cfg, source.catalogImageSyncDocument, embedding); err != nil {
				return err
			}
			mu.Lock()
			stats.Indexed++
			stats.Remaining--
			if logf != nil && stats.Indexed%100 == 0 {
				logf("catalog image sync indexed=%d remaining=%d failed=%d", stats.Indexed, stats.Remaining, stats.Failed)
			}
			mu.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}

func loadIndexedCatalogImages(ctx context.Context, cfg ProductEmbeddingConfig, tenantID, parentCode string) (map[string]string, error) {
	out := make(map[string]string)
	pageStates := make(map[string]bool)
	var page string
	for {
		find := map[string]any{
			"filter":     map[string]string{"tenant_id": tenantID},
			"projection": map[string]int{"_id": 1, "parent_code": 1, "fingerprint": 1, "encoder_revision": 1},
		}
		if page != "" {
			find["options"] = map[string]string{"pageState": page}
		}
		var response struct {
			Data *struct {
				Documents     []catalogImageSyncDocument `json:"documents"`
				NextPageState string                     `json:"nextPageState"`
			} `json:"data"`
			Errors []map[string]any `json:"errors"`
		}
		if err := astraCollectionCall(ctx, cfg, cfg.AstraCollection, map[string]any{"find": find}, &response); err != nil {
			return nil, fmt.Errorf("list indexed catalog images: %w", err)
		}
		if len(response.Errors) > 0 {
			return nil, fmt.Errorf("list indexed catalog images: %v", response.Errors)
		}
		if response.Data == nil || response.Data.Documents == nil {
			return nil, fmt.Errorf("list indexed catalog images: malformed response")
		}
		for _, doc := range response.Data.Documents {
			if strings.HasPrefix(doc.ID, managedCatalogImageID+tenantID+":") &&
				(parentCode == "" || strings.EqualFold(doc.ParentCode, parentCode)) {
				if doc.EncoderRevision != CatalogImageEncoderRevision {
					doc.Fingerprint = ""
				}
				out[doc.ID] = doc.Fingerprint
			}
		}
		page = response.Data.NextPageState
		if page == "" {
			return out, nil
		}
		if pageStates[page] {
			return nil, fmt.Errorf("list indexed catalog images: repeated pagination state")
		}
		pageStates[page] = true
	}
}

func upsertIndexedCatalogImage(ctx context.Context, cfg ProductEmbeddingConfig, doc catalogImageSyncDocument, embedding CatalogImageEmbedding) error {
	replacement := struct {
		catalogImageSyncDocument
		Vector     []float32 `json:"$vector"`
		Appearance string    `json:"appearance,omitempty"`
	}{doc, embedding.Vector, embedding.Appearance}
	cmd := map[string]any{"findOneAndReplace": map[string]any{
		"filter":      map[string]string{"_id": doc.ID, "tenant_id": doc.TenantID},
		"replacement": replacement,
		"projection":  map[string]int{"_id": 1},
		"options":     map[string]bool{"upsert": true},
	}}
	var resp struct {
		Errors []map[string]any `json:"errors"`
	}
	if err := astraCollectionCall(ctx, cfg, cfg.AstraCollection, cmd, &resp); err != nil {
		return fmt.Errorf("index catalog image SKU %s: %w", doc.SKU, err)
	}
	if len(resp.Errors) > 0 {
		return fmt.Errorf("index catalog image SKU %s: %v", doc.SKU, resp.Errors)
	}
	return nil
}

func deleteIndexedCatalogImages(ctx context.Context, cfg ProductEmbeddingConfig, tenantID string, ids []string) (int, error) {
	removed := 0
	// The Astra Data API deletes at most 20 documents per collection request.
	for len(ids) > 0 {
		batchSize := min(20, len(ids))
		cmd := map[string]any{"deleteMany": map[string]any{"filter": map[string]any{
			"tenant_id": tenantID, "_id": map[string][]string{"$in": ids[:batchSize]},
		}}}
		var resp struct {
			Status *struct {
				DeletedCount int `json:"deletedCount"`
			} `json:"status"`
			Errors []map[string]any `json:"errors"`
		}
		if err := astraCollectionCall(ctx, cfg, cfg.AstraCollection, cmd, &resp); err != nil {
			return removed, fmt.Errorf("prune indexed catalog images: %w", err)
		}
		if len(resp.Errors) > 0 {
			return removed, fmt.Errorf("prune indexed catalog images: %v", resp.Errors)
		}
		if resp.Status == nil {
			return removed, fmt.Errorf("prune indexed catalog images: malformed response")
		}
		removed += resp.Status.DeletedCount
		ids = ids[batchSize:]
	}
	return removed, nil
}
