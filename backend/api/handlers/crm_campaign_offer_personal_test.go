package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func writeCampaignTestJPEG(t *testing.T, path string, width, height int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	random := rand.New(rand.NewSource(1))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{uint8(random.Intn(256)), uint8(random.Intn(256)), uint8(random.Intn(256)), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCampaignImagePNGFitsTheGatewayLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "noise.jpg")
	// Random noise is the worst case for PNG: full size would be ~12 MB.
	writeCampaignTestJPEG(t, path, 2000, 1500)
	page, err := campaignImagePNG(path)
	if err != nil || len(page) > personalZaloImageMaxBytes {
		t.Fatalf("png = %d bytes, %v", len(page), err)
	}
	decoded, err := png.Decode(bytes.NewReader(page))
	if err != nil || decoded.Bounds().Dx() >= 2000 {
		t.Fatalf("decoded = %v, %v", decoded.Bounds(), err)
	}
	if _, err := campaignImagePNG(filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Fatal("a missing image must fail")
	}
}

func TestCampaignOfferPersonalChatbotSendsTextThenImagesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.PersonalZaloThreadApproval{}, &models.ZaloCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	const tenantID, channelID, accountID, groupID = "offer-tenant", "offer-personal", "111", "555"
	createFacebookOAuthTenant(t, database, tenantID)
	if err := agentswitch.Set(database, tenantID, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	channel := models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Personal", ExternalID: accountID, IsActive: true,
		PersonalZaloAutoReplyEnabled: true, Metadata: `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`, CredentialsEncrypted: []byte("fixture")}
	group := models.CRMGroup{ID: "crm-offer", TenantID: tenantID, Name: "Shop A", ChannelID: channelID, ZaloGroupID: groupID, CustomerCode: "S084"}
	approval := models.PersonalZaloThreadApproval{ChannelID: channelID, AccountExternalID: accountID, ThreadType: "group", ThreadID: groupID,
		Present: true, Status: personalZaloApproved, FirstSeenAt: now.Add(-time.Minute)}
	for _, row := range []any{&channel, &group, &approval} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	previousRoot := campaignOfferImageRoot
	campaignOfferImageRoot = root
	t.Cleanup(func() { campaignOfferImageRoot = previousRoot })
	images := []string{tenantID + "/campaigns/0b0c7c3e-8d6b-4c55-9d1f-6f9f6d3a1a01.jpg", tenantID + "/campaigns/0b0c7c3e-8d6b-4c55-9d1f-6f9f6d3a1a02.jpg"}
	for _, rel := range images {
		writeCampaignTestJPEG(t, filepath.Join(root, rel), 64, 48)
	}

	var mu sync.Mutex
	var order []string
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		switch r.URL.Path {
		case "/api/v1/accounts":
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "account", TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID, ZaloUID: accountID, Status: "connected",
			}}})
			return
		case "/api/v1/accounts/account/orders/notice":
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["groupId"] != groupID {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			order = append(order, "text:"+payload["text"])
			mu.Unlock()
		case "/api/v1/accounts/account/orders/receipt":
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["groupId"] != groupID || !strings.HasSuffix(payload["filename"], ".png") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, err := base64.StdEncoding.DecodeString(payload["imageBase64"])
			if err != nil || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			order = append(order, "image:"+payload["caption"])
			mu.Unlock()
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))

	send := sendCampaignOfferPersonalNotice(&config.Config{PersonalZaloGatewayBaseURL: gateway.URL})
	result, err := send(t.Context(), engine.CampaignOfferNotice{
		TenantID: tenantID, ChannelID: channelID, GroupID: group.ID, ZaloGroupID: groupID, CustomerCode: "S084",
		DeliveryID: strings.Repeat("a", 64), Text: "Chào Shop A,\nMẫu mới", DraftText: "[Internbot] bản nháp",
		Images: images, Captions: []string{"Ảnh 1/2", "Ảnh 2/2"}, At: now,
	})
	if err != nil || result.Status != engine.CampaignDebtSent || result.ImagesSent != 2 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	want := []string{"text:Chào Shop A,\nMẫu mới", "image:Ảnh 1/2", "image:Ảnh 2/2"}
	if strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("gateway calls = %q", order)
	}
	// A group the Chatbot may no longer write in gets nothing.
	if err := database.Model(&approval).Update("status", personalZaloRejected).Error; err != nil {
		t.Fatal(err)
	}
	result, err = send(t.Context(), engine.CampaignOfferNotice{
		TenantID: tenantID, ChannelID: channelID, GroupID: group.ID, ZaloGroupID: groupID, CustomerCode: "S084",
		DeliveryID: strings.Repeat("b", 64), Text: "Chào", DraftText: "Nháp", At: now,
	})
	if err != nil || result.Status != engine.CampaignDebtSkipped || len(order) != 3 {
		t.Fatalf("revoked group = %+v, %v, calls %d", result, err, len(order))
	}
}
