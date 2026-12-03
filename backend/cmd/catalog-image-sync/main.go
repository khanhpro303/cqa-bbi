package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	var opts engine.CatalogImageSyncOptions
	tenantID := flag.String("tenant", "", "exact ERP catalog tenant ID")
	tenantSlug := flag.String("tenant-slug", "", "resolve tenant ID by exact slug")
	queryVector := flag.Bool("query-vector-stdin", false, "query Astra with one JSON encoder result or legacy vector from stdin")
	timeout := flag.Duration("timeout", 3*time.Hour, "overall time limit")
	flag.StringVar(&opts.ParentCode, "parent-code", "", "limit sync to one exact catalog parent code")
	flag.BoolVar(&opts.Apply, "apply", false, "create or update the dedicated Astra collection")
	flag.BoolVar(&opts.Verify, "verify", false, "read-only comparison of cached catalog and Astra index")
	flag.BoolVar(&opts.Prune, "prune", false, "remove stale documents after a successful full-scope apply")
	flag.BoolVar(&opts.Refresh, "refresh", false, "re-download and re-encode even if metadata is unchanged")
	flag.IntVar(&opts.Limit, "limit", 0, "maximum changed images to apply (0 means unlimited)")
	flag.Parse()
	*tenantID, *tenantSlug = strings.TrimSpace(*tenantID), strings.TrimSpace(*tenantSlug)
	opts.ParentCode = strings.TrimSpace(opts.ParentCode)
	if (*tenantID == "") == (*tenantSlug == "") || flag.NArg() != 0 || *timeout <= 0 {
		return fmt.Errorf("catalog image sync requires exactly one of --tenant or --tenant-slug, and a positive timeout")
	}
	if *queryVector && opts != (engine.CatalogImageSyncOptions{}) {
		return fmt.Errorf("--query-vector-stdin cannot be combined with sync options")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	collection := cfg.AstraDBCatalogImageCollection
	if collection == "" {
		collection = engine.ProductionCatalogImageCollection
	}
	if collection != engine.ProductionCatalogImageCollection ||
		collection == cfg.AstraDBProductCollection || collection == cfg.AstraDBCollection {
		return fmt.Errorf("set a dedicated production catalog image collection, %s", engine.ProductionCatalogImageCollection)
	}
	astra := engine.ProductEmbeddingConfig{
		AstraEndpoint: cfg.AstraDBAPIEndpoint, AstraToken: cfg.AstraDBToken,
		AstraKeyspace: cfg.AstraDBKeyspace, AstraCollection: collection,
	}
	if err := db.Connect(cfg.DSN(), true); err != nil {
		return err
	}
	defer db.Close()
	var tenant models.Tenant
	query := db.DB.WithContext(ctx).Select("id")
	if *tenantID != "" {
		query = query.Where("id = ?", *tenantID)
	} else {
		query = query.Where("slug = ?", *tenantSlug)
	}
	if err := query.Take(&tenant).Error; err != nil {
		return fmt.Errorf("resolve catalog tenant: %w", err)
	}
	if *queryVector {
		candidates, err := queryCatalogVector(ctx, astra, tenant.ID, os.Stdin)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(candidates)
	}
	var encoder *engine.CatalogImageEncoder
	if opts.Apply {
		encoder, err = engine.NewCatalogImageEncoder(cfg.CatalogImageEncoderURL)
		if err != nil {
			return err
		}
	}
	stats, err := engine.SyncCatalogImages(ctx, db.DB, astra, encoder, tenant.ID, opts, log.Printf)
	report := struct {
		TenantID   string `json:"tenant_id"`
		Collection string `json:"collection"`
		engine.CatalogImageSyncStats
	}{
		TenantID: tenant.ID, Collection: collection, CatalogImageSyncStats: stats,
	}
	return errors.Join(err, json.NewEncoder(os.Stdout).Encode(report))
}

func queryCatalogVector(ctx context.Context, cfg engine.ProductEmbeddingConfig, tenantID string, input io.Reader) ([]engine.CatalogImageCandidate, error) {
	const maxEmbeddingBytes = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(input, maxEmbeddingBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read image embedding: %w", err)
	}
	if len(raw) > maxEmbeddingBytes {
		return nil, fmt.Errorf("catalog image embedding exceeds %d bytes", maxEmbeddingBytes)
	}
	raw = bytes.TrimSpace(raw)
	var embedding engine.CatalogImageEmbedding
	if bytes.HasPrefix(raw, []byte("[")) {
		err = json.Unmarshal(raw, &embedding.Vector)
	} else {
		err = json.Unmarshal(raw, &embedding)
	}
	if err != nil {
		return nil, fmt.Errorf("decode image embedding: %w", err)
	}
	if len(embedding.Vector) != engine.CatalogImageVectorDimension {
		return nil, fmt.Errorf("catalog vector must contain %d values", engine.CatalogImageVectorDimension)
	}
	return engine.SearchCatalogImageWithAppearance(ctx, cfg, tenantID, embedding)
}
