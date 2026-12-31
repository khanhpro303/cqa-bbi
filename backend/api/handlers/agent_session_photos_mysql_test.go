package handlers

import (
	"context"
	"encoding/json"
	"maps"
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

// The list shows a face for every run: who asked, and the group it was asked in
// or for. One request answers for the page it has, each person and group is
// asked about once, and only runs the viewer may see are answered for.
func TestRecordedRunListPhotosMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	if err := database.AutoMigrate(&models.PersonalZaloIdentityLink{}, &models.CRMGroupZaloMember{}, &models.Conversation{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	const key = "0123456789abcdef0123456789abcdef"
	tenant, oa, silent := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	started := now
	run := func(change func(*models.AgentSession)) *models.AgentSession {
		started = started.Add(-time.Minute)
		row := &models.AgentSession{ID: strings.ReplaceAll(pkg.NewUUID(), "-", ""), TenantID: tenant, Source: "chat", Runtime: "native", Status: "succeeded", Title: "Hỏi", ChannelID: oa,
			RequesterID: "703", RequesterName: "Khách", Tier: "public", StartedAt: started, UpdatedAt: started}
		change(row)
		return row
	}
	group := &models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Đại lý Miền Nam", ZaloGroupID: "g-buys", ChannelID: oa}
	inGroup := run(func(r *models.AgentSession) { r.ZaloGroupID = "g-chat" })
	again := run(func(r *models.AgentSession) { r.ZaloGroupID = "g-chat"; r.RequesterID = "704" })
	forGroup := run(func(r *models.AgentSession) { r.GroupID, r.GroupName = group.ID, group.Name })
	staff := run(func(r *models.AgentSession) { r.RequesterID, r.Tier = "111", "private" })
	noChannel := run(func(r *models.AgentSession) { r.ChannelID = "" })
	noPhotos := run(func(r *models.AgentSession) { r.ChannelID = silent })
	badID := run(func(r *models.AgentSession) { r.RequesterID = "not a zalo id" })
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.Channel{ID: oa, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", ExternalID: "600", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("x")},
		&models.Channel{ID: silent, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA tắt", ExternalID: "601", IsActive: false, Metadata: "{}", CredentialsEncrypted: []byte("x")},
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa, ZaloUserID: "111", Name: "Lan", Avatar: "https://img.example/lan.jpg", Status: "active", CreatedAt: now, UpdatedAt: now},
		group, inGroup, again, forGroup, staff, noChannel, noPhotos, badID,
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// gorm writes the column default over a false.
	if err := database.Model(&models.Channel{}).Where("id = ?", silent).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentSession{}, &models.ZaloWhitelist{}, &models.CRMGroup{}, &models.Channel{}} {
			database.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
		}
		database.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	var oaPeople, oaGroups atomic.Int32
	previousOA, previousCache := openZaloOAPhotoReader, peerPhotos
	openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
		return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
	}
	peerPhotos = newPeerPhotoCache()
	t.Cleanup(func() { openZaloOAPhotoReader, peerPhotos = previousOA, previousCache })

	api := NewAgentSessionsAPI()
	api.Config = &config.Config{EncryptionKey: key}
	reader := agentSessionsRouter(api, tenant, `{"ai_agent_management":"r"}`)
	type faces struct{ Requester, Group string }
	photos := func(query string) map[string]faces {
		t.Helper()
		res := sessionCall(reader, http.MethodGet, "/t/agent-sessions/photos"+query, "")
		var body struct{ Photos map[string]faces }
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusOK || body.Photos == nil {
			t.Fatalf("photos%s = %d %s", query, res.Code, res.Body)
		}
		return body.Photos
	}
	want := map[string]faces{
		"run:" + inGroup.ID:  {"https://img.example/oa-703.jpg", "https://img.example/oa-group-g-chat.jpg"},
		"run:" + again.ID:    {"https://img.example/oa-704.jpg", "https://img.example/oa-group-g-chat.jpg"},
		"run:" + forGroup.ID: {"https://img.example/oa-703.jpg", "https://img.example/oa-group-g-buys.jpg"},
		"run:" + staff.ID:    {"https://img.example/lan.jpg", ""},
	}
	for range 2 {
		if got := photos("?limit=100"); !maps.Equal(got, want) {
			t.Errorf("photos = %v, want %v", got, want)
		}
	}
	if oaPeople.Load() != 2 || oaGroups.Load() != 2 {
		t.Errorf("asked the OA about %d people and %d groups, want 2 and 2", oaPeople.Load(), oaGroups.Load())
	}
	// The filters and the page are those of the list.
	if got := photos("?limit=1"); len(got) != 1 || got["run:"+inGroup.ID].Group == "" {
		t.Errorf("first page = %v", got)
	}
	if got := photos("?source=console"); len(got) != 0 {
		t.Errorf("other source = %v", got)
	}

	// The list says which runs were asked in a group: a customer alone may buy for one.
	res := sessionCall(reader, http.MethodGet, "/t/agent-sessions?limit=100", "")
	var page struct {
		Sessions []struct {
			ID      string
			InGroup bool `json:"in_group"`
		}
	}
	if err := json.Unmarshal(res.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	for _, session := range page.Sessions {
		if want := session.ID == "run:"+inGroup.ID || session.ID == "run:"+again.ID; session.InGroup != want {
			t.Errorf("%s in_group = %v, want %v", session.ID, session.InGroup, want)
		}
	}

	// A run opened by its link, off the list, has the group's photo too.
	res = sessionCall(reader, http.MethodGet, "/t/agent-sessions/run:"+inGroup.ID+"/requester-photo", "")
	var one struct {
		Avatar string
		Group  string `json:"group_avatar"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &one); err != nil || one.Avatar != "https://img.example/oa-703.jpg" || one.Group != "https://img.example/oa-group-g-chat.jpg" {
		t.Errorf("one run = %+v (%v)", one, err)
	}

	// Time that runs out while a provider answers is told, so that the page asks again.
	partial := func(ctx context.Context, path string) bool {
		t.Helper()
		res := httptest.NewRecorder()
		reader.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx))
		var body struct{ Partial *bool }
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusOK || body.Partial == nil {
			t.Fatalf("%s = %d %s", path, res.Code, res.Body)
		}
		return *body.Partial
	}
	for _, path := range []string{"/t/agent-sessions/photos?limit=100", "/t/agent-sessions/run:" + inGroup.ID + "/requester-photo"} {
		if partial(t.Context(), path) {
			t.Errorf("%s is partial although every photo is known", path)
		}
		peerPhotos = newPeerPhotoCache()
		ctx, cancel := context.WithCancel(t.Context())
		openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
			cancel()
			return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
		}
		if !partial(ctx, path) {
			t.Errorf("%s does not say it was cut short", path)
		}
		cancel()
		openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
			return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
		}
		photos("?limit=100")
	}

	if res := sessionCall(agentSessionsRouter(api, tenant, `{}`), http.MethodGet, "/t/agent-sessions/photos", ""); res.Code != http.StatusForbidden {
		t.Errorf("without the right = %d", res.Code)
	}
	if res := sessionCall(agentSessionsRouter(api, pkg.NewUUID(), `{"ai_agent_management":"r"}`), http.MethodGet, "/t/agent-sessions/photos", ""); res.Code != http.StatusOK || strings.Contains(res.Body.String(), "img.example") {
		t.Errorf("another company = %d %s", res.Code, res.Body)
	}
	if res := sessionCall(reader, http.MethodGet, "/t/agent-sessions/photos?before=yesterday", ""); res.Code != http.StatusBadRequest {
		t.Errorf("bad cursor = %d", res.Code)
	}
}
