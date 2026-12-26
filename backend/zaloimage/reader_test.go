package zaloimage

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/imagefit"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestSniffImageType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if sniffImageType(png) != "image/png" || sniffImageType([]byte("<html>")) != "" {
		t.Fatal("sniff")
	}
}

func TestImageDialerRefusesPrivateAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.5", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fe80::1", "fc00::1"} {
		if publicAddress(net.ParseIP(ip)) {
			t.Errorf("%s must be refused", ip)
		}
		if err := imageDialer.Control("tcp", net.JoinHostPort(ip, "443"), nil); err == nil {
			t.Errorf("dialer allowed %s", ip)
		}
	}
	for _, ip := range []string{"14.225.1.1", "2001:4860::8888"} {
		if !publicAddress(net.ParseIP(ip)) {
			t.Errorf("%s must be allowed", ip)
		}
	}
}

func TestDescribeUsesSharedVisionTaskAndSendsImageBytes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "fixture-vision" || len(body.Messages) != 2 {
			t.Errorf("wrong configured model or message shape: %q, %v", body.Model, err)
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		if !strings.Contains(string(body.Messages[0].Content), "mã đơn hàng") ||
			!strings.Contains(string(body.Messages[1].Content), "Lời khách: Xem phiếu này") ||
			!strings.Contains(string(body.Messages[1].Content), "data:image/png;base64,cGhvdG8=") {
			t.Error("vision request did not include the OA prompt, caption and encoded image bytes")
		}
		_, _ = fmt.Fprint(w, `{"model":"fixture-vision","choices":[{"message":{"content":"Phiếu xuất kho DH-TEST"}}]}`)
	}))
	t.Cleanup(server.Close)
	stubVisionSettings(t, []models.AppSetting{
		{SettingKey: engine.AITaskModelSettingPrefix + engine.PromptImageReader, ValuePlain: `{"provider":"openai","model":"fixture-vision"}`},
		{SettingKey: ai.ProviderBaseURLSettingKey("openai"), ValuePlain: server.URL},
		{SettingKey: ai.ProviderAPIKeySettingKey("openai"), ValuePlain: "fixture-key"},
	})
	img := ai.ImageInput{MediaType: "image/png", Data: []byte("photo")}
	description, err := Describe(t.Context(), &config.Config{}, "tenant", "channel", img, "Xem phiếu này")
	if err != nil || description != "Phiếu xuất kho DH-TEST" {
		t.Fatalf("vision description = %q, err=%v", description, err)
	}
}

func TestDescribeCompressesImageBeforeProviderFallback(t *testing.T) {
	original := noisyVisionJPEG(t, 840, 1080)
	if len(original) <= maxVisionImageBytes {
		t.Fatal("test image must need compression")
	}

	requests := make(chan []byte, 2)
	checkImage := func(w http.ResponseWriter, r *http.Request, model string) {
		t.Helper()
		if r.ContentLength > imagefit.RelayBytes {
			t.Errorf("%s request has %d bytes, exceeds relay limit", model, r.ContentLength)
		}
		var request struct {
			Model    string
			Messages []struct {
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != model || len(request.Messages) != 2 {
			t.Errorf("unexpected %s request model or shape: %v", model, err)
			return
		}
		var contents []struct {
			ImageURL struct{ URL string } `json:"image_url"`
		}
		if err := json.Unmarshal(request.Messages[1].Content, &contents); err != nil || len(contents) != 2 {
			t.Errorf("unexpected %s request contents: %v", model, err)
			return
		}
		encoded, ok := strings.CutPrefix(contents[1].ImageURL.URL, "data:image/jpeg;base64,")
		data, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil || len(data) > maxVisionImageBytes || len(data) == 0 {
			t.Errorf("%s got an invalid or too large image: %d bytes, %v", model, len(data), err)
			return
		}
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			t.Errorf("%s got an invalid JPEG: %v", model, err)
		}
		select {
		case requests <- data:
		default:
			t.Errorf("unexpected extra request to %s", model)
		}
	}
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkImage(w, r, "fixture-primary")
		http.Error(w, "rate limit", http.StatusTooManyRequests)
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkImage(w, r, "cx/gpt-6-luna")
		_, _ = fmt.Fprint(w, `{"model":"gpt-6-luna","choices":[{"message":{"content":"Đã đọc ảnh"}}]}`)
	}))
	t.Cleanup(fallback.Close)
	stubVisionSettings(t, []models.AppSetting{
		{SettingKey: engine.AITaskModelSettingPrefix + engine.PromptImageReader, ValuePlain: `{"provider":"openrouter","model":"fixture-primary","fallbacks":[{"provider":"9router","model":"cx/gpt-6-luna"}]}`},
		{SettingKey: ai.ProviderBaseURLSettingKey("openrouter"), ValuePlain: primary.URL},
		{SettingKey: ai.ProviderAPIKeySettingKey("openrouter"), ValuePlain: "fixture-key"},
		{SettingKey: ai.ProviderBaseURLSettingKey("9router"), ValuePlain: fallback.URL + "/v1"},
		{SettingKey: ai.ProviderAPIKeySettingKey("9router"), ValuePlain: "fixture-key"},
	})
	caption := strings.Repeat("<", 7_500)
	description, err := Describe(t.Context(), &config.Config{}, "tenant", "channel", ai.ImageInput{MediaType: "image/jpeg", Data: original}, caption)
	if err != nil || description != "Đã đọc ảnh" {
		t.Fatalf("fallback description = %q, err=%v", description, err)
	}
	if len(requests) != 2 {
		t.Fatalf("got %d valid model requests, want 2", len(requests))
	}
	if !bytes.Equal(<-requests, <-requests) {
		t.Fatal("primary and fallback received different images")
	}
}

func noisyVisionJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	pixels := image.NewGray(image.Rect(0, 0, width, height))
	random := rand.New(rand.NewPCG(1, 2))
	for i := range pixels.Pix {
		pixels.Pix[i] = byte(random.Uint32())
	}
	var data bytes.Buffer
	if err := jpeg.Encode(&data, pixels, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func stubVisionSettings(t *testing.T, settings []models.AppSetting) {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(localhost:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		_ = sqlDB.Close()
	})
	err = database.Callback().Query().After("gorm:query").Register("test:image_model", func(q *gorm.DB) {
		if dest, ok := q.Statement.Dest.(*[]models.AppSetting); ok {
			*dest = settings
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
