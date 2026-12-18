package handlers

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestCatalogImageMessagesOnlyIncludesCurrentCustomerAndStaff(t *testing.T) {
	now := time.Now()
	req := personalZaloChatbotRequest{
		MessageID: "question", SenderID: "100", AccountExternalID: "200", SentAt: now,
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: "old", SenderID: "100", SentAt: now.Add(-catalogimage.ImageLifetime - time.Second),
				CatalogImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}},
			{MessageID: "other-customer", SenderID: "300", SentAt: now.Add(-time.Minute),
				CatalogImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}},
			{MessageID: "own", SenderID: "100", SentAt: now.Add(-time.Minute)},
			{MessageID: "staff", SenderID: "200", SentAt: now.Add(-time.Minute), FromAccount: true,
				CatalogImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}},
		},
	}
	got := catalogImageMessages(req)
	if len(got) != 2 || got[0].ID != "staff" || len(got[0].URLs) != 1 || got[1].ID != "own" || len(got[1].URLs) != 0 {
		t.Fatalf("unexpected image references: %+v", got)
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

func TestCatalogImageMCPRespectsERPActivation(t *testing.T) {
	installCatalogImagePermissionDB(t, func(query *gorm.DB) {
		if rows, ok := query.Statement.Dest.(*[]models.AppSetting); ok {
			*rows = []models.AppSetting{{SettingKey: "erp_integration_active", ValuePlain: "false"}}
		}
	})
	permissions := &engine.GroupPermissionContext{TenantID: "tenant", AgentType: "public", ChannelID: "oa", TurnID: "turn"}
	result := handleCatalogImageTool(t.Context(), permissions, map[string]json.RawMessage{
		"image_ref": json.RawMessage(`"anh_demo_1"`),
	})
	body, err := json.Marshal(result)
	if err != nil || result["isError"] != true || !strings.Contains(string(body), "forbidden_scope") {
		t.Fatalf("catalog image MCP accepted an OA turn with ERP off: %s", body)
	}
}

func TestOACatalogImageMissRecordsHandoverForSignedAttempt(t *testing.T) {
	const tenant = "s084-catalog-fixture"
	const collection = "catalog_images_s084_fixture"
	const channel = "oa"
	const conversation = "s084"
	const messageID = "s084-photo"
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	t.Setenv("CATALOG_IMAGE_TENANT_ID", tenant)
	t.Setenv("ASTRA_DB_CATALOG_IMAGE_COLLECTION", collection)
	t.Setenv("ASTRA_DB_API_ENDPOINT", "https://example.invalid")
	t.Setenv("ASTRA_DB_TOKEN", "fixture")
	t.Setenv("CATALOG_IMAGE_ENCODER_URL", "http://127.0.0.1:0/embed")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	installCatalogImagePermissionDB(t, func(query *gorm.DB) {
		switch rows := query.Statement.Dest.(type) {
		case *[]models.AppSetting:
			*rows = []models.AppSetting{
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
				{SettingKey: "catalog_image_tool_zalo_oa", ValuePlain: "true"},
				{SettingKey: "catalog_image_tool_personal_zalo", ValuePlain: "true"},
				{SettingKey: "catalog_image_tool_internbot", ValuePlain: "true"},
			}
		case *[]models.CachedProduct:
			*rows = []models.CachedProduct{{TenantID: tenant, MA: "CAT-01", MA_CHA: "CAT", LIST_TEN_NHOM_VTHH: "Nón"}}
		}
	})
	cache := installZaloHandoverNoteRedis(t)
	permissions := engine.GroupPermissionContext{
		TenantID: tenant, AgentType: agents.TierPublic, ChannelID: channel,
		ZaloUserID: "customer", TurnID: "turn", UnansweredLookupID: "image-lookup",
		Groups: []engine.GroupPermission{{GroupID: "buyer", Resources: []engine.ResourcePermission{{
			Resource: "products", IsEnabled: true, ScopeType: "own",
		}}}},
	}
	parts, err := json.Marshal([]string{collection, tenant, channel, conversation, messageID})
	if err != nil {
		t.Fatal(err)
	}
	cacheKey := fmt.Sprintf("catalog_image_photo:%x:1", sha256.Sum256(parts))
	message := catalogimage.Message{ID: messageID, Sender: "khách", SentAt: time.Now(), URLs: []string{testPersonalPhotoURL}}
	for _, tc := range []struct {
		name, state string
		change      func(*engine.GroupPermissionContext)
		handover    bool
		productMiss bool
	}{
		{name: "S084 no match", state: "no_visible_match", handover: true, productMiss: true},
		{name: "candidate", state: "candidates"},
		{name: "missing reference", state: "image_unavailable"},
		{name: "OA without unanswered handover", state: "no_visible_match", change: func(p *engine.GroupPermissionContext) { p.UnansweredLookupID = "" }},
		{name: "dry run", state: "no_visible_match", change: func(p *engine.GroupPermissionContext) { p.DryRun = true }},
		{name: "personal Zalo", state: "no_visible_match", handover: true, productMiss: true, change: func(p *engine.GroupPermissionContext) { p.PersonalZalo = true }},
		{name: "Internbot", state: "no_visible_match", productMiss: true, change: func(p *engine.GroupPermissionContext) { p.PersonalZalo, p.Simulate = true, true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			perm := permissions
			perm.UnansweredLookupID += ":" + tc.name
			if tc.change != nil {
				tc.change(&perm)
			}
			cache.values[cacheKey] = "[]"
			if tc.state == "candidates" {
				cache.values[cacheKey] = `[{"SKU":"CAT-01","ParentCode":"CAT","Name":"Nón mẫu","Similarity":0.95}]`
			}
			guide, cleanup := catalogimage.PrepareTurn(t.Context(), cfg, &perm, conversation, []catalogimage.Message{message})
			defer cleanup()
			ref := regexp.MustCompile(`anh_[a-f0-9]+_1`).FindString(guide)
			if ref == "" {
				t.Fatal("catalog lookup did not offer the image")
			}
			if tc.state == "image_unavailable" {
				ref = "anh_missing_1"
			}
			result := handleCatalogImageTool(t.Context(), &perm, map[string]json.RawMessage{"image_ref": json.RawMessage(fmt.Sprintf("%q", ref))})
			content, ok := result["content"].([]gin.H)
			if result["isError"] != false || !ok || len(content) != 1 {
				t.Fatalf("invalid catalog response: %+v", result)
			}
			var outcome struct {
				State            string `json:"state"`
				HandoverRequired bool   `json:"handover_required"`
			}
			if err := json.Unmarshal([]byte(fmt.Sprint(content[0]["text"])), &outcome); err != nil || outcome.State != tc.state {
				t.Fatalf("catalog response = %+v, want %s: %v", content, tc.state, err)
			}
			if outcome.HandoverRequired != tc.handover ||
				engine.HasUnansweredLookup(t.Context(), &perm) != tc.handover ||
				engine.HasZaloProductLookupMiss(t.Context(), &perm) != tc.productMiss {
				t.Fatalf("wrong handover evidence for %s: %+v", tc.state, outcome)
			}
			perm.UnansweredLookupID += "-retry"
			if engine.HasUnansweredLookup(t.Context(), &perm) || engine.HasZaloProductLookupMiss(t.Context(), &perm) {
				t.Fatal("the image miss receipt leaked to a different attempt")
			}
		})
	}
}

func TestCatalogImageToolReusesCacheWithinScope(t *testing.T) {
	const tenant, collection = "tenant-catalog-permissions", "catalog_images_v1"
	const channel, account, thread = "channel", "account", "thread"
	key, _ := catalogimage.SettingKey(catalogimage.BotModePersonalZalo)
	enabled := true
	var readCount int
	installCatalogImagePermissionDB(t, func(query *gorm.DB) {
		switch rows := query.Statement.Dest.(type) {
		case *[]models.AppSetting:
			if enabled {
				*rows = []models.AppSetting{{SettingKey: key, ValuePlain: "true"}}
			}
		case *[]models.CachedProduct:
			readCount++
			if !slices.Contains(query.Statement.Vars, any(tenant)) || !strings.Contains(query.Statement.SQL.String(), "tenant_id = ? AND ma IN") {
				t.Errorf("expected tenant-scoped batch SKU lookup, got %s %v", query.Statement.SQL.String(), query.Statement.Vars)
			}
			*rows = []models.CachedProduct{
				{TenantID: tenant, MA: "allowed", MA_CHA: "parent", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
				{TenantID: tenant, MA: "other-brand", MA_CHA: "parent", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "Other"},
				{TenantID: tenant, MA: "other-parent", MA_CHA: "other", LIST_TEN_NHOM_VTHH: "Nón", NHAN_HIEU_NAME: "LS2"},
			}
		}
	})
	cache := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	stored := &catalogReplayRedis{values: make(map[string]string)}
	cache.AddHook(stored)
	previousRedis := db.RedisClient
	db.RedisClient = cache
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = cache.Close()
	})
	// Seed the message-keyed cache format used before the MCP tool existed.
	parts, _ := json.Marshal([]string{collection, tenant, channel, account, "user", thread, "original"})
	stored.values[fmt.Sprintf("zalo_catalog_image:v2:%x", sha256.Sum256(parts))] = `[{"photo":1,"candidates":[
		{"SKU":"other-brand","ParentCode":"parent","Name":"Brand restricted"},
		{"SKU":"other-parent","ParentCode":"parent","Name":"Parent mismatch"},
		{"SKU":"allowed","ParentCode":"parent","Name":"Allowed candidate"}
	]}]`
	cfg := &config.Config{
		CatalogImageTenantID: tenant, AstraDBCatalogImageCollection: collection,
		AstraDBAPIEndpoint: "https://example.invalid", AstraDBToken: "fixture", CatalogImageEncoderURL: "http://127.0.0.1:0/embed",
	}
	perm := engine.GroupPermissionContext{
		TenantID: tenant, AgentType: "public", ChannelID: channel, PersonalZalo: true,
		ZaloUserID: "user", TurnID: "followup", Groups: []engine.GroupPermission{{
			GroupID: "g1", Resources: []engine.ResourcePermission{{
				Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"nón"}, Brands: []string{"ls2"},
			}},
		}},
	}
	ctx := t.Context()
	messages := []catalogimage.Message{{ID: "original", Sender: "khách", SentAt: time.Now().Add(-40 * time.Minute)}}
	conversation := strings.Join([]string{account, "user", thread}, "\x00")
	guide, cleanup := catalogimage.PrepareTurn(ctx, cfg, &perm, conversation, messages)
	defer cleanup()
	ref := regexp.MustCompile(`anh_[a-f0-9]+_1`).FindString(guide)
	if ref == "" || readCount != 0 || strings.Contains(guide, "Allowed candidate") {
		t.Fatalf("preparing the turn should expose only an attachment reference: %q", guide)
	}
	search := func(p *engine.GroupPermissionContext, id string) catalogimage.SearchResult {
		return catalogimage.Search(ctx, cfg, p, id, func(context.Context, string) (ai.ImageInput, error) {
			t.Error("cached or unauthorized image must not download")
			return ai.ImageInput{}, fmt.Errorf("unexpected download")
		})
	}
	if got := search(&perm, ref); got.State != "candidates" || len(got.Candidates) != 1 || got.Candidates[0].Name != "Allowed candidate" {
		t.Fatalf("expected only the visible product from the cache, got %+v", got)
	}
	if got := search(&perm, "https://photo.zdn.vn/mock.jpg"); got.State != "image_unavailable" {
		t.Fatalf("tool accepted an arbitrary URL: %+v", got)
	}
	for _, change := range []func(*engine.GroupPermissionContext){
		func(p *engine.GroupPermissionContext) { p.TurnID = "other-turn" },
		func(p *engine.GroupPermissionContext) { p.ZaloUserID = "other-user" },
		func(p *engine.GroupPermissionContext) { p.ChannelID = "other-channel" },
	} {
		replay := perm
		change(&replay)
		if got := search(&replay, ref); got.State != "image_unavailable" {
			t.Fatalf("reference was reusable by another turn: %+v", got)
		}
	}
	if leaked, done := catalogimage.PrepareTurn(ctx, cfg, &perm, conversation+"-other", messages); leaked != "" {
		done()
		t.Fatalf("cache from another thread was offered: %q", leaked)
	}
	perm.Groups[0].Resources[0].Brands = []string{"new-brand"}
	if got := search(&perm, ref); got.State != "no_visible_match" {
		t.Fatalf("cached candidates escaped changed visibility: %+v", got)
	}
	enabled = false
	if got := search(&perm, ref); got.State != "forbidden_scope" {
		t.Fatalf("old turn ignored opt-out: %+v", got)
	}
	enabled = true
	perm.AgentKey = "agent-without-tool"
	if got, done := catalogimage.PrepareTurn(ctx, cfg, &perm, conversation, messages); got != "" {
		done()
		t.Fatalf("agent without selected tool was offered references: %q", got)
	}
	perm.AgentTools = []string{agents.ToolSearchProductByImage}
	if got, done := catalogimage.PrepareTurn(ctx, cfg, &perm, conversation, messages); got == "" {
		done()
		t.Fatal("agent with selected tool could not use the cache")
	} else {
		done()
	}
}
