package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Who asked for a run is shown with the photo the Messages page has of them:
// CQA's own of a staff member, else the one their Zalo channel gives. Only
// those who may see the run are told.
func TestRecordedRunRequesterPhotoMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	if err := database.AutoMigrate(&models.PersonalZaloIdentityLink{}, &models.CRMGroupZaloMember{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const key = "0123456789abcdef0123456789abcdef"
	tenant, personal, oa := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	run := func(channel, requester, tier string) *models.AgentSession {
		return &models.AgentSession{ID: strings.ReplaceAll(pkg.NewUUID(), "-", ""), TenantID: tenant, Source: "chat", Runtime: "native", Status: "succeeded", Title: "Hỏi", ChannelID: channel,
			RequesterID: requester, RequesterName: "Ai đó", Tier: tier, StartedAt: now, UpdatedAt: now}
	}
	kept, asked, customer := run(personal, "111", "private"), run(personal, "112", "private"), run(oa, "703", "public")
	unknown, noChannel, gone := run(personal, "113", "public"), run("", "111", "private"), run(pkg.NewUUID(), "111", "private")
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.Channel{ID: personal, TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo", ExternalID: "900", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x")},
		&models.Channel{ID: oa, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "600", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x")},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal, ZaloUserID: "111", Name: "Lan", Avatar: "https://img.example/lan.jpg", Status: "active", CreatedAt: now, UpdatedAt: now},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal, ZaloUserID: "112", Name: "Minh Khôi", Status: "active", CreatedAt: now, UpdatedAt: now},
		kept, asked, customer, unknown, noChannel, gone,
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentSession{}, &models.ZaloWhitelist{}, &models.Channel{}} {
			database.Where("tenant_id = ?", tenant).Delete(m)
		}
		database.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	var gatewayReads, oaPeople, oaGroups atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gatewayReads.Add(1)
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{"accounts": []map[string]string{{"id": "acc", "tenantId": tenant, "channelId": personal, "accountExternalId": "900", "zaloUid": "900", "status": "connected"}}})
		case strings.HasSuffix(r.URL.Path, "/profiles"):
			_, _ = w.Write([]byte(`{"account_external_id":"900","profiles":[{"id":"112","name":"K","avatar":"https://img.example/112.jpg"}]}`))
		}
	}))
	t.Cleanup(gateway.Close)
	previousOA, previousCache := openZaloOAPhotoReader, peerPhotos
	openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
		return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
	}
	peerPhotos = newPeerPhotoCache()
	t.Cleanup(func() { openZaloOAPhotoReader, peerPhotos = previousOA, previousCache })
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "unused")
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("g", 32))

	api := NewAgentSessionsAPI()
	api.Config = &config.Config{EncryptionKey: key}
	reader := agentSessionsRouter(api, tenant, `{"ai_agent_management":"r"}`)
	photo := func(id string) string {
		t.Helper()
		res := sessionCall(reader, http.MethodGet, "/t/agent-sessions/run:"+id+"/requester-photo", "")
		var body struct{ Avatar string }
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusOK {
			t.Fatalf("photo = %d %s", res.Code, res.Body)
		}
		return body.Avatar
	}
	for range 2 {
		for name, c := range map[string]struct {
			run  *models.AgentSession
			want string
		}{
			"staff with a photo in CQA":   {kept, "https://img.example/lan.jpg"},
			"staff without one":           {asked, "https://img.example/112.jpg"},
			"a customer of the OA":        {customer, "https://img.example/oa-703.jpg"},
			"someone Zalo does not show":  {unknown, ""},
			"a run without a channel":     {noChannel, ""},
			"a run of a channel now gone": {gone, ""},
		} {
			if got := photo(c.run.ID); got != c.want {
				t.Errorf("%s = %q, want %q", name, got, c.want)
			}
		}
	}
	if oaPeople.Load() != 1 || oaGroups.Load() != 0 || gatewayReads.Load() > 4 {
		t.Errorf("asked again: OA %d, gateway %d", oaPeople.Load(), gatewayReads.Load())
	}
	if res := sessionCall(agentSessionsRouter(api, tenant, `{}`), http.MethodGet, "/t/agent-sessions/run:"+kept.ID+"/requester-photo", ""); res.Code != http.StatusForbidden {
		t.Errorf("without the right = %d", res.Code)
	}
	if res := sessionCall(agentSessionsRouter(api, pkg.NewUUID(), `{"ai_agent_management":"r"}`), http.MethodGet, "/t/agent-sessions/run:"+kept.ID+"/requester-photo", ""); res.Code != http.StatusNotFound {
		t.Errorf("another company = %d", res.Code)
	}
}
