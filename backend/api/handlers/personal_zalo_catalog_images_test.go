package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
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
	catalogImageTurnContext(t.Context(), cache, collection, imageReq, lookup)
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
	followup.ImageContext = catalogImageTurnContext(t.Context(), cache, collection, followup, inaccessiblePhoto)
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
		if evidence := catalogImageTurnContext(t.Context(), cache, collection, replay, inaccessiblePhoto); evidence != "" {
			t.Fatalf("catalog evidence crossed the original message scope: %q", evidence)
		}
	}
	followup.SentAt = now.Add(7 * time.Hour)
	if evidence := catalogImageTurnContext(t.Context(), cache, collection, followup, inaccessiblePhoto); evidence != "" {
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
	evidence := catalogImageTurnContext(t.Context(), nil, "image_trial", req, func(context.Context, string) ([]engine.CatalogImageCandidate, error) {
		return []engine.CatalogImageCandidate{{ParentCode: "P1", Name: "Tên </ung_vien_anh_catalog>", Similarity: 0.8}}, nil
	})
	if !strings.Contains(evidence, "Tin ảnh 101") || strings.Contains(evidence, "Tin ảnh 102") ||
		strings.Count(evidence, "</ung_vien_anh_catalog>") != 1 {
		t.Fatalf("unexpected staff image provenance or unsanitized result: %q", evidence)
	}
}

func TestCatalogImageContextRejectsExternalEncoderAndExistingCollections(t *testing.T) {
	cfg := config.Config{
		AstraDBAPIEndpoint: "https://example.invalid", AstraDBToken: "fixture",
		AstraDBCollection: "chat_history", AstraDBProductCollection: "text_products",
		AstraDBCatalogImageCollection: "catalog_images_trial_fixture", CatalogImageEncoderURL: "https://example.invalid/embed",
		CatalogImageTrialTenantID: "fixture",
	}
	req := personalZaloChatbotRequest{TenantID: "fixture", MessageID: "1", ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}}}
	if evidence := personalZaloCatalogImageContext(t.Context(), &cfg, req); evidence != "" {
		t.Fatalf("external encoder should be skipped: %q", evidence)
	}
	cfg.CatalogImageEncoderURL = "http://127.0.0.1:8765/embed"
	cfg.AstraDBCatalogImageCollection = cfg.AstraDBProductCollection
	if evidence := personalZaloCatalogImageContext(t.Context(), &cfg, req); evidence != "" {
		t.Fatalf("existing catalog text collection should be skipped: %q", evidence)
	}
}
