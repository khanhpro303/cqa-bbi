package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type fakeZaloOAPhotos struct{ people, groups *atomic.Int32 }

func (f fakeZaloOAPhotos) FetchUserProfile(_ context.Context, id string) (*channels.ZaloUserProfile, error) {
	f.people.Add(1)
	if id == "702" {
		return nil, &channels.ZaloAPIError{Code: -213, Message: "user has not followed OA"}
	}
	return &channels.ZaloUserProfile{UserID: id, Avatar: "https://img.example/oa-" + id + ".jpg"}, nil
}

func (f fakeZaloOAPhotos) FetchGMFGroupAvatar(_ context.Context, id string) (string, error) {
	f.groups.Add(1)
	return "https://img.example/oa-group-" + id + ".jpg", nil
}

func TestConversationAvatarsPerChannel(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Conversation{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{},
		&models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.PancakeLabelState{}); err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")

	const key = "0123456789abcdef0123456789abcdef"
	encrypted := func(raw string) []byte {
		data, err := pkg.Encrypt([]byte(raw), key)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	records := []models.Channel{
		{ID: "fb", TenantID: "tenant-a", ChannelType: "facebook", Name: "Page", ExternalID: "500", IsActive: true, Metadata: "{}", CredentialsEncrypted: encrypted(`{"access_token":"page-token"}`)},
		{ID: "oa", TenantID: "tenant-a", ChannelType: "zalo_oa", Name: "OA", ExternalID: "600", IsActive: true, Metadata: "{}", CredentialsEncrypted: encrypted(`{}`)},
		{ID: "personal", TenantID: "tenant-a", ChannelType: "personal_zalo_import", Name: "Personal", ExternalID: "900", IsActive: true, Metadata: "{}", CredentialsEncrypted: encrypted(`{}`)},
		{ID: "fb-pancake", TenantID: "tenant-a", ChannelType: "facebook", Name: "In Pancake", ExternalID: "550", IsActive: true, Metadata: "{}", CredentialsEncrypted: encrypted(`{"access_token":"page-token"}`)},
		{ID: "fb-b", TenantID: "tenant-b", ChannelType: "facebook", Name: "Other", ExternalID: "501", IsActive: true, Metadata: "{}", CredentialsEncrypted: encrypted(`{"access_token":"other-token"}`)},
	}
	if err := database.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	conversation := func(id, tenant, channel, external, user, metadata string) models.Conversation {
		return models.Conversation{ID: id, TenantID: tenant, ChannelID: channel, ExternalConversationID: external, ExternalUserID: user, Metadata: metadata}
	}
	conversations := []models.Conversation{
		conversation("fb-1", "tenant-a", "fb", "t_1", "801", "{}"),
		conversation("fb-none", "tenant-a", "fb", "t_2", "802", "{}"),
		conversation("pancake-1", "tenant-a", "fb-pancake", "t_3", "803", "{}"),
		conversation("pancake-none", "tenant-a", "fb-pancake", "t_4", "804", "{}"),
		conversation("oa-saved", "tenant-a", "oa", "701", "701", "{}"),
		conversation("oa-unfollowed", "tenant-a", "oa", "702", "702", "{}"),
		conversation("oa-read", "tenant-a", "oa", "703", "703", "{}"),
		conversation("oa-group", "tenant-a", "oa", "abc", "", `{"zalo_group_id":"abc"}`),
		conversation("oa-group-digits", "tenant-a", "oa", "710", "", `{"zalo_group_id":"710"}`),
		conversation("zalo-user", "tenant-a", "personal", "user:111", "111", `{"account_external_id":"900"}`),
		conversation("zalo-group", "tenant-a", "personal", "group:222", "", `{"account_external_id":"900"}`),
		conversation("zalo-old-account", "tenant-a", "personal", "user:333", "333", `{"account_external_id":"899"}`),
		conversation("other-tenant", "tenant-b", "fb-b", "t_9", "809", "{}"),
	}
	if err := database.Create(&conversations).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.ZaloCustomer{ID: "customer", TenantID: "tenant-a", ZaloUserID: "701", Name: "Saved", Avatar: "https://img.example/saved.jpg"}).Error; err != nil {
		t.Fatal(err)
	}

	for _, record := range records {
		if record.ID == "fb-pancake" {
			if err := pancakelabels.SavePageToken(database, record, "pancake-token", key); err != nil {
				t.Fatal(err)
			}
		}
	}

	var facebookReads, pancakeReads, gatewayReads, oaPeople, oaGroups atomic.Int32
	previousClient := facebookPageAvatars.client
	// The real client follows no redirect either.
	facebookPageAvatars.client = &http.Client{CheckRedirect: previousClient.CheckRedirect, Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "pages.fm" {
			pancakeReads.Add(1)
			// Only the Page in Pancake is asked about, and without its token.
			if !strings.HasPrefix(r.URL.Path, "/api/v1/pages/550/avatar/") || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
				t.Errorf("unexpected pancake request %s", r.URL)
			}
			if strings.HasSuffix(r.URL.Path, "/803") {
				header := http.Header{"Location": {"https://content.pancake.vn/2.1/avatars/abc"}}
				return &http.Response{StatusCode: http.StatusMovedPermanently, Header: header, Body: http.NoBody}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: http.NoBody}, nil
		}
		facebookReads.Add(1)
		if r.Header.Get("Authorization") != "Bearer page-token" || r.URL.Query().Get("fields") != "profile_pic" {
			t.Errorf("unexpected facebook request %s", r.URL)
		}
		body := `{}`
		if strings.HasSuffix(r.URL.Path, "/801") {
			body = `{"profile_pic":"https://platform-lookaside.fbsbx.com/801.jpg"}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	previousOA := openZaloOAPhotoReader
	openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
		return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
	}
	previousCache := peerPhotos
	peerPhotos = newPeerPhotoCache()
	t.Cleanup(func() {
		facebookPageAvatars.client, openZaloOAPhotoReader, peerPhotos = previousClient, previousOA, previousCache
	})

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gatewayReads.Add(1)
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"id":"acc","tenantId":"tenant-a","channelId":"personal","accountExternalId":"900","zaloUid":"900","status":"connected"}]}`))
		case strings.HasSuffix(r.URL.Path, "/profiles"):
			_, _ = w.Write([]byte(`{"account_external_id":"900","profiles":[{"id":"111","name":"A","avatar":"https://img.example/111.jpg"}]}`))
		case strings.HasSuffix(r.URL.Path, "/group-memberships"):
			_, _ = w.Write([]byte(`{"account_external_id":"900","groups":[{"group_id":"222","total":2,"captured_at":"2026-12-29T00:00:00Z","status":"partial","avatar":"https://img.example/group.jpg"}]}`))
		}
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	// personalZaloApprovalPhotos loads the configuration itself.
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "unused")
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("g", 32))

	ask := func(ids ...string) map[string]string {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/?ids="+strings.Join(ids, ","), nil)
		c.Set("tenant_id", "tenant-a")
		GetConversationAvatars(&config.Config{EncryptionKey: key, FacebookAPIVersion: "v26.0"})(c)
		if recorder.Code != http.StatusOK {
			t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
		}
		var body struct{ Data map[string]string }
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data
	}
	ids := make([]string, len(conversations))
	for i := range conversations {
		ids[i] = conversations[i].ID
	}
	want := map[string]string{
		"fb-1":            "https://platform-lookaside.fbsbx.com/801.jpg",
		"pancake-1":       "https://content.pancake.vn/2.1/avatars/abc",
		"oa-saved":        "https://img.example/saved.jpg",
		"oa-read":         "https://img.example/oa-703.jpg",
		"oa-group":        "https://img.example/oa-group-abc.jpg",
		"oa-group-digits": "https://img.example/oa-group-710.jpg",
		"zalo-user":       "https://img.example/111.jpg",
		"zalo-group":      "https://img.example/group.jpg",
	}
	for round := range 2 {
		got := ask(ids...)
		if len(got) != len(want) {
			t.Fatalf("round %d: got %v", round, got)
		}
		for id, url := range want {
			if got[id] != url {
				t.Errorf("round %d: %s = %q, want %q", round, id, got[id], url)
			}
		}
	}
	// The second round is answered from what is kept.
	if facebookReads.Load() != 3 || pancakeReads.Load() != 2 || oaPeople.Load() != 2 || oaGroups.Load() != 2 {
		t.Errorf("reads: facebook=%d pancake=%d oa people=%d oa groups=%d", facebookReads.Load(), pancakeReads.Load(), oaPeople.Load(), oaGroups.Load())
	}
	if reads := gatewayReads.Load(); reads > 4 {
		t.Errorf("gateway asked %d times", reads)
	}
}

func TestConversationAvatarsPauseARefusedPage(t *testing.T) {
	previousClient, previousCache := facebookPageAvatars.client, peerPhotos
	peerPhotos = newPeerPhotoCache()
	var reads atomic.Int32
	facebookPageAvatars.client = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		reads.Add(1)
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":190}}`))}, nil
	})}
	previousPage := pancakeAvatarPage
	pancakeAvatarPage = func(context.Context, *config.Config, models.Channel) string { return "" }
	t.Cleanup(func() {
		facebookPageAvatars.client, peerPhotos, pancakeAvatarPage = previousClient, previousCache, previousPage
	})

	const key = "0123456789abcdef0123456789abcdef"
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"page-token"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: "fb", ChannelType: "facebook", ExternalID: "500", IsActive: true, CredentialsEncrypted: credentials}
	peers := make([]conversationPeer, 20)
	for i := range peers {
		peers[i] = conversationPeer{threadType: personalZaloThreadUser, id: "801"}
	}
	cfg := &config.Config{EncryptionKey: key, FacebookAPIVersion: "v26.0"}
	keep := func(conversationPeer, string, time.Duration) {}
	facebookPeerPhotos(context.Background(), cfg, channel, peers, keep)
	first := reads.Load()
	facebookPeerPhotos(context.Background(), cfg, channel, peers, keep)
	if first > 2 || reads.Load() != first {
		t.Fatalf("a refused Page was asked %d then %d times", first, reads.Load())
	}
}
