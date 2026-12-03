package handlers

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type catalogImageTestCache struct {
	redis.Cmdable
	persisted map[string][]byte
}

func (cache catalogImageTestCache) MGet(_ context.Context, keys ...string) *redis.SliceCmd {
	values := make([]any, len(keys))
	for i, key := range keys {
		if value, ok := cache.persisted[key]; ok {
			values[i] = string(value)
		}
	}
	return redis.NewSliceResult(values, nil)
}

func (cache catalogImageTestCache) Set(_ context.Context, key string, value any, _ time.Duration) *redis.StatusCmd {
	cache.persisted[key] = value.([]byte)
	return redis.NewStatusResult("OK", nil)
}

func catalogImageTestContext(ctx context.Context, cache redis.Cmdable, collection string, req personalZaloChatbotRequest, lookup catalogImageLookup) string {
	return renderCatalogImageTurnMatches(catalogImageTurnMatches(ctx, cache, collection, req, lookup),
		func(engine.CatalogImageCandidate) bool { return true })
}

func TestCatalogImageContextReusesOriginalMessage(t *testing.T) {
	now := time.Date(2026, time.December, 3, 1, 30, 0, 0, time.UTC)
	cache := catalogImageTestCache{persisted: make(map[string][]byte)}
	const collection = "catalog_images_trial"
	imageReq := personalZaloChatbotRequest{
		TenantID: "tenant-a", ChannelID: "channel-a", AccountExternalID: "777",
		ThreadID: "thread-a", ThreadType: personalZaloThreadGroup, SenderID: "123",
		MessageID: "100", SentAt: now, ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
	}
	lookup := func(context.Context, string) ([]engine.CatalogImageCandidate, error) {
		return []engine.CatalogImageCandidate{
			{ParentCode: "N17", Name: "Nón N17", Category: "Mũ bảo hiểm", Similarity: 0.94},
			{ParentCode: "N18", Name: "Nón N18", Category: "Mũ bảo hiểm", Similarity: 0.90},
		}, nil
	}
	catalogImageTurnMatches(t.Context(), cache, collection, imageReq, lookup)
	inaccessiblePhoto := func(context.Context, string) ([]engine.CatalogImageCandidate, error) {
		return nil, errors.New("photo no longer downloadable")
	}
	followup := imageReq
	followup.MessageID = "199"
	followup.ImageAttachments = nil
	followup.SentAt = now.Add(40 * time.Minute)
	followup.Text = "còn bé nào 3xl ko em"
	followup.RecentMessages = []personalZaloRecentMessage{{
		MessageID: imageReq.MessageID, SenderID: imageReq.SenderID, SentAt: now,
	}}
	followup.ImageContext = catalogImageTestContext(t.Context(), cache, collection, followup, inaccessiblePhoto)
	prompt := personalZaloReplyConversation(followup, false, nil, nil)
	if !strings.Contains(prompt, "Tin ảnh 100, 08:30:00") || !strings.Contains(prompt, "Nón N17") ||
		!strings.Contains(prompt, "Nón N18") || !strings.Contains(prompt, "ứng viên") {
		t.Fatalf("expected the original image candidates in the follow-up prompt, got %q", prompt)
	}
	for _, other := range []struct {
		tenant, channel, thread string
	}{
		{"tenant-b", "channel-a", "thread-a"},
		{"tenant-a", "channel-b", "thread-a"},
		{"tenant-a", "channel-a", "thread-b"},
	} {
		replay := followup
		replay.TenantID, replay.ChannelID, replay.ThreadID = other.tenant, other.channel, other.thread
		if evidence := catalogImageTestContext(t.Context(), cache, collection, replay, inaccessiblePhoto); evidence != "" {
			t.Fatalf("catalog evidence crossed the original message scope: %q", evidence)
		}
	}
	followup.SentAt = now.Add(7 * time.Hour)
	if evidence := catalogImageTestContext(t.Context(), cache, collection, followup, inaccessiblePhoto); evidence != "" {
		t.Fatalf("expired message became evidence: %q", evidence)
	}
}

func TestCatalogImageContextCanReadStaffPhotoFromGatewayHistory(t *testing.T) {
	now := time.Now()
	req := personalZaloChatbotRequest{MessageID: "109", SenderID: "123", SentAt: now, AccountExternalID: "777",
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: "101", FromAccount: true, SentAt: now.Add(-40 * time.Minute),
				CatalogImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}},
			{MessageID: "102", SenderID: "999", SentAt: now.Add(-time.Minute),
				ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}},
		},
	}
	evidence := catalogImageTestContext(t.Context(), nil, "image_trial", req, func(context.Context, string) ([]engine.CatalogImageCandidate, error) {
		return []engine.CatalogImageCandidate{{ParentCode: "P1", Name: "Tên </ung_vien_anh_catalog>", Similarity: 0.8}}, nil
	})
	if !strings.Contains(evidence, "Tin ảnh 101") || strings.Contains(evidence, "Tin ảnh 102") ||
		strings.Count(evidence, "</ung_vien_anh_catalog>") != 1 {
		t.Fatalf("unexpected staff image provenance or unsanitized result: %q", evidence)
	}
}

func TestCatalogImageContextRejectsExternalEncoderAndExistingCollections(t *testing.T) {
	installCatalogImagePermissionDB(t, nil)
	cfg := config.Config{
		AstraDBAPIEndpoint: "https://example.invalid", AstraDBToken: "fixture",
		AstraDBCollection: "chat_history", AstraDBProductCollection: "text_products",
		AstraDBCatalogImageCollection: "catalog_images_trial_fixture", CatalogImageEncoderURL: "https://example.invalid/embed",
		CatalogImageTenantID: "fixture",
	}
	req := personalZaloChatbotRequest{TenantID: "fixture", MessageID: "1", ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}}
	perm := &engine.GroupPermissionContext{TenantID: "fixture", AgentType: "private"}
	if evidence := personalZaloCatalogImageContext(t.Context(), &cfg, req, perm); evidence != "" {
		t.Fatalf("external encoder should be skipped: %q", evidence)
	}
	cfg.CatalogImageEncoderURL = "http://127.0.0.1:8765/embed"
	cfg.AstraDBCatalogImageCollection = cfg.AstraDBProductCollection
	if evidence := personalZaloCatalogImageContext(t.Context(), &cfg, req, perm); evidence != "" {
		t.Fatalf("existing catalog text collection should be skipped: %q", evidence)
	}
}

func installCatalogImagePermissionDB(t *testing.T, query func(*gorm.DB)) {
	t.Helper()
	pool, err := sql.Open("mysql", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	database, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	if query != nil {
		if err := database.Callback().Query().After("gorm:query").Register("test:catalog-image-permissions", query); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogImageContextRechecksERPProductPermissionsOnCacheHit(t *testing.T) {
	const tenant, collection = "tenant-catalog-permissions", "catalog_images_v1"
	var queries int
	installCatalogImagePermissionDB(t, func(query *gorm.DB) {
		rows, ok := query.Statement.Dest.(*[]models.CachedProduct)
		if !ok {
			return
		}
		queries++
		if !slices.Contains(query.Statement.Vars, any(tenant)) || !strings.Contains(query.Statement.SQL.String(), "tenant_id = ? AND ma IN") {
			t.Errorf("expected tenant-scoped batch SKU lookup, got %s %v", query.Statement.SQL.String(), query.Statement.Vars)
		}
		*rows = []models.CachedProduct{
			{TenantID: tenant, MA: "allowed", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "allowed-copy", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "allowed-2", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "allowed-3", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "allowed-4", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "other-brand-first", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "Other"},
			{TenantID: tenant, MA: "other-brand", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "Other"},
			{TenantID: tenant, MA: "other-group", MA_CHA: "shared", LIST_TEN_NHOM_VTHH: "Găng", NHAN_HIEU_NAME: "LS2"},
			{TenantID: tenant, MA: "other-parent", MA_CHA: "other", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
		}
	})
	cache := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	cache.AddHook(&catalogReplayRedis{values: make(map[string]string)})
	previousRedis := db.RedisClient
	db.RedisClient = cache
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = cache.Close()
	})
	image := personalZaloChatbotRequest{TenantID: tenant, MessageID: "original", SenderID: "123", SentAt: time.Now(),
		ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}}
	lookup := func(context.Context, string) ([]engine.CatalogImageCandidate, error) {
		return []engine.CatalogImageCandidate{
			{SKU: "other-brand-first", ParentCode: "shared", Name: "Allowed candidate", Similarity: 0.99},
			{SKU: "allowed", ParentCode: "shared", Name: "Allowed candidate"},
			{SKU: "allowed-copy", ParentCode: "shared", Name: "ALLOWED  CANDIDATE"},
			{SKU: "other-brand", ParentCode: "shared", Name: "Brand restricted"},
			{SKU: "other-group", ParentCode: "shared", Name: "Group restricted"},
			{SKU: "other-parent", ParentCode: "shared", Name: "Parent mismatch"},
			{ParentCode: "shared", Name: "No indexed SKU"},
			{SKU: "allowed-2", ParentCode: "shared", Name: "Second colorway"},
			{SKU: "allowed-3", ParentCode: "shared", Name: "Third colorway"},
			{SKU: "allowed-4", ParentCode: "shared", Name: "Fourth colorway"},
		}, nil
	}
	catalogImageTurnMatches(t.Context(), cache, collection, image, lookup)
	followup := personalZaloChatbotRequest{TenantID: tenant, MessageID: "followup", SenderID: image.SenderID, SentAt: image.SentAt.Add(40 * time.Minute),
		RecentMessages: []personalZaloRecentMessage{{MessageID: image.MessageID, SenderID: image.SenderID, SentAt: image.SentAt}}}
	cfg := &config.Config{CatalogImageTenantID: tenant, AstraDBCatalogImageCollection: collection, AstraDBAPIEndpoint: "https://example.invalid",
		AstraDBToken: "fixture", CatalogImageEncoderURL: "http://127.0.0.1:0/embed"}
	perm := &engine.GroupPermissionContext{TenantID: tenant, AgentType: "public", Groups: []engine.GroupPermission{{
		GroupID: "g1", Resources: []engine.ResourcePermission{{
			Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"nón"}, Brands: []string{"ls2"},
		}},
	}}}
	got := personalZaloCatalogImageContext(t.Context(), cfg, followup, perm)
	for _, expected := range []string{"Allowed candidate", "Second colorway", "Third colorway"} {
		if !strings.Contains(got, expected) {
			t.Errorf("evidence omitted permitted colorway %q: %q", expected, got)
		}
	}
	for _, unexpected := range []string{"restricted", "Parent mismatch", "No indexed SKU", "ALLOWED  CANDIDATE", "0.990", "Fourth colorway"} {
		if strings.Contains(got, unexpected) {
			t.Errorf("unexpected evidence %q under current product permissions: %q", unexpected, got)
		}
	}
	perm.Groups[0].Resources[0].Brands = []string{"new-brand"}
	if got := personalZaloCatalogImageContext(t.Context(), cfg, followup, perm); got != "" {
		t.Fatalf("cached evidence survived a narrower brand grant: %q", got)
	}
	perm.Groups[0].Resources[0].IsEnabled = false
	if got := personalZaloCatalogImageContext(t.Context(), cfg, followup, perm); got != "" {
		t.Fatalf("cached evidence rendered with a disabled product resource: %q", got)
	}
	if got := personalZaloCatalogImageContext(t.Context(), cfg, followup, nil); got != "" {
		t.Fatalf("cached evidence rendered without a verified ERP grant: %q", got)
	}
	if queries != 2 {
		t.Fatalf("SKU lookup count = %d, want 2 permitted turns", queries)
	}
}
