package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestConversationSenderAvatarsPerChannel(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.Conversation{}, &models.Message{}, &models.ZaloWhitelist{}, &models.ZaloCustomer{},
		&models.PersonalZaloIdentityLink{}, &models.CRMGroup{}, &models.CRMGroupZaloMember{}, &models.PancakeLabelState{}, &models.ChatSession{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")
	const key = "0123456789abcdef0123456789abcdef"
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"page-token"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	channel := func(id, kind, external string) models.Channel {
		return models.Channel{ID: id, TenantID: "tenant-a", ChannelType: kind, Name: id, ExternalID: external, IsActive: true, Metadata: "{}", CredentialsEncrypted: credentials}
	}
	conversation := func(id, channel, external, user, metadata string) models.Conversation {
		return models.Conversation{ID: id, TenantID: "tenant-a", ChannelID: channel, ExternalConversationID: external, ExternalUserID: user, Metadata: metadata}
	}
	message := func(id, conversation, kind, sender, raw string) models.Message {
		return models.Message{ID: id, TenantID: "tenant-a", ConversationID: conversation, ExternalMessageID: id, SenderType: kind, SenderExternalID: sender, RawData: raw, Attachments: "[]", SentAt: time.Now()}
	}
	for _, rows := range []any{
		&[]models.Channel{channel("fb", "facebook", "500"), channel("oa", "zalo_oa", "600"), channel("personal", "personal_zalo_import", "900"), channel("ig", "pancake_instagram", "igo_1")},
		&[]models.Conversation{
			conversation("fb-1", "fb", "t_1", "801", "{}"),
			conversation("oa-1", "oa", "701", "701", "{}"),
			conversation("oa-group", "oa", "abc", "", `{"zalo_group_id":"abc"}`),
			conversation("group", "personal", "group:222", "", `{"account_external_id":"900"}`),
			conversation("direct", "personal", "user:115", "115", `{"account_external_id":"900"}`),
			conversation("old-account", "personal", "group:223", "", `{"account_external_id":"899"}`),
			conversation("ig-1", "ig", "ig_1", "901", "{}"),
		},
		&[]models.Message{
			message("fb-in", "fb-1", "customer", "", "{}"), message("fb-out", "fb-1", "agent", "500", "{}"),
			message("oa-in", "oa-1", "customer", "", "{}"), message("oa-out", "oa-1", "agent", "600", "{}"),
			message("oa-member", "oa-group", "customer", "703", "{}"), message("oa-unknown", "oa-group", "customer", "", "{}"),
			message("oa-staff", "oa-group", "agent", "704", `{"cqa_source":"staff"}`), message("oa-bot", "oa-group", "agent", "600", "{}"),
			message("staff", "group", "customer", "", `{"sender_uid":"111"}`), message("guest", "group", "customer", "", `{"sender_uid":"112"}`),
			message("guest-again", "group", "customer", "", `{"sender_uid":"112"}`), message("faceless", "group", "customer", "", `{"sender_uid":"113"}`),
			message("self", "group", "agent", "", `{"sender_uid":"900"}`), message("notice", "group", "system", "", `{"sender_uid":"112"}`),
			message("direct-in", "direct", "customer", "", "{}"),
			message("old", "old-account", "customer", "", `{"sender_uid":"112"}`),
			message("ig-in", "ig-1", "customer", "901", "{}"),
		},
		&models.ZaloWhitelist{ID: "staff", TenantID: "tenant-a", ChannelID: "personal", ZaloUserID: "111", Name: "Staff", Avatar: "https://img.example/staff.jpg", Status: "active"},
	} {
		if err := database.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}

	signedIn := "900"
	var profileReads, oaPeople, oaGroups atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/accounts":
			_, _ = w.Write([]byte(`{"accounts":[{"id":"acc","tenantId":"tenant-a","channelId":"personal","accountExternalId":"900","zaloUid":"` + signedIn + `","avatarUrl":"https://img.example/self.jpg","status":"connected"}]}`))
		case strings.HasSuffix(r.URL.Path, "/profiles"):
			profileReads.Add(1)
			_, _ = w.Write([]byte(`{"account_external_id":"900","profiles":[{"id":"112","name":"Guest","avatar":"https://img.example/guest.jpg"},{"id":"113","name":"Faceless","avatar":""},{"id":"115","name":"Direct","avatar":"https://img.example/direct.jpg"}]}`))
		}
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "unused")
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("g", 32))

	previousDB, previousClient, previousOA, previousCache := db.DB, facebookPageAvatars.client, openZaloOAPhotoReader, peerPhotos
	t.Cleanup(func() {
		db.DB, facebookPageAvatars.client, openZaloOAPhotoReader, peerPhotos = previousDB, previousClient, previousOA, previousCache
	})
	db.DB, peerPhotos = database, newPeerPhotoCache()
	facebookPageAvatars.client = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/801") {
			t.Errorf("unexpected facebook request %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"profile_pic":"https://platform-lookaside.fbsbx.com/801.jpg"}`))}, nil
	})}
	openZaloOAPhotoReader = func(models.Channel, string) (zaloOAPhotoReader, error) {
		return fakeZaloOAPhotos{&oaPeople, &oaGroups}, nil
	}
	cfg := &config.Config{EncryptionKey: key, FacebookAPIVersion: "v26.0", PersonalZaloGatewayBaseURL: gateway.URL}

	call := func(handler gin.HandlerFunc, tenant, conversation, query string, out any) int {
		t.Helper()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, nil)
		c.Params = gin.Params{{Key: "conversationId", Value: conversation}}
		c.Set("tenant_id", tenant)
		handler(c)
		if recorder.Code == http.StatusOK {
			if err := json.Unmarshal(recorder.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return recorder.Code
	}
	type sent struct {
		ID     string `json:"id"`
		Avatar string `json:"sender_avatar_url"`
		Key    string `json:"sender_key"`
	}
	read := func(conversation string) map[string]sent {
		var body struct{ Messages []sent }
		if code := call(GetConversationMessages, "tenant-a", conversation, "transcript_page=1", &body); code != http.StatusOK {
			t.Fatalf("messages of %s: status %d", conversation, code)
		}
		out := map[string]sent{}
		for _, m := range body.Messages {
			out[m.ID] = m
		}
		return out
	}

	for _, c := range []struct {
		conversation, ids string
		want              map[string]string
	}{
		{"fb-1", "fb-in,fb-out", map[string]string{"fb-in": "https://platform-lookaside.fbsbx.com/801.jpg"}},
		{"oa-1", "oa-in,oa-out", map[string]string{"oa-in": "https://img.example/oa-701.jpg"}},
		{"oa-group", "oa-member,oa-unknown,oa-staff,oa-bot", map[string]string{"oa-member": "https://img.example/oa-703.jpg", "oa-staff": "https://img.example/oa-704.jpg"}},
		{"group", "staff,guest,guest-again,faceless,self,notice,direct-in", map[string]string{
			"staff": "https://img.example/staff.jpg", "guest": "https://img.example/guest.jpg", "guest-again": "https://img.example/guest.jpg", "self": "https://img.example/self.jpg"}},
		{"direct", "direct-in", map[string]string{"direct-in": "https://img.example/direct.jpg"}},
		{"old-account", "old", map[string]string{}},
		{"ig-1", "ig-in", map[string]string{}},
	} {
		for round := range 2 {
			var body struct{ Data map[string]string }
			if code := call(GetConversationSenderAvatars(cfg), "tenant-a", c.conversation, "message_ids="+c.ids, &body); code != http.StatusOK {
				t.Fatalf("%s: status %d", c.conversation, code)
			}
			if len(body.Data) != len(c.want) {
				t.Errorf("%s round %d: got %v, want %v", c.conversation, round, body.Data, c.want)
			}
			for id, url := range c.want {
				if body.Data[id] != url {
					t.Errorf("%s round %d: %s = %q, want %q", c.conversation, round, id, body.Data[id], url)
				}
			}
		}
	}
	// The second round is answered from what is kept, also for one without a photo.
	if profileReads.Load() != 2 || oaPeople.Load() != 3 || oaGroups.Load() != 0 {
		t.Errorf("reads: gateway=%d oa people=%d oa groups=%d", profileReads.Load(), oaPeople.Load(), oaGroups.Load())
	}

	// What is kept comes with the messages, and one person has one key.
	group := read("group")
	if group["guest"].Avatar != "https://img.example/guest.jpg" || group["staff"].Avatar != "https://img.example/staff.jpg" || group["faceless"].Avatar != "" {
		t.Errorf("photos with the messages: %+v", group)
	}
	if group["guest"].Key == "" || group["guest"].Key != group["guest-again"].Key || group["guest"].Key == group["faceless"].Key || group["notice"].Key != "" {
		t.Errorf("sender keys: %+v", group)
	}
	if strings.Contains(group["guest"].Key, "112") || read("ig-1")["ig-in"].Key != "" || read("old-account")["old"].Key != "" {
		t.Error("a key tells the Zalo ID, or offers a photo no channel gives")
	}

	// The gateway is signed in with another account than the channel's messages are of.
	signedIn, peerPhotos = "901", newPeerPhotoCache()
	var other struct{ Data map[string]string }
	if code := call(GetConversationSenderAvatars(cfg), "tenant-a", "group", "message_ids=self", &other); code != http.StatusOK || len(other.Data) != 0 {
		t.Errorf("the photo of another account: status %d, %v", code, other.Data)
	}

	for query, want := range map[string]int{"message_ids=": http.StatusBadRequest, "message_ids=" + manyIDs(101): http.StatusBadRequest} {
		if code := call(GetConversationSenderAvatars(cfg), "tenant-a", "group", query, nil); code != want {
			t.Errorf("status %d, want %d", code, want)
		}
	}
	if code := call(GetConversationSenderAvatars(cfg), "tenant-b", "group", "message_ids=guest", nil); code != http.StatusNotFound {
		t.Errorf("another company: status %d", code)
	}
}

func manyIDs(count int) string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = pkg.NewUUID()
	}
	return strings.Join(ids, ",")
}
