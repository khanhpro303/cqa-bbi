package zaloimage

import (
	"encoding/json"
	"fmt"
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
		if settings, ok := q.Statement.Dest.(*[]models.AppSetting); ok {
			*settings = []models.AppSetting{
				{SettingKey: engine.AITaskModelSettingPrefix + engine.PromptImageReader, ValuePlain: `{"provider":"openai","model":"fixture-vision"}`},
				{SettingKey: ai.ProviderBaseURLSettingKey("openai"), ValuePlain: server.URL},
				{SettingKey: ai.ProviderAPIKeySettingKey("openai"), ValuePlain: "fixture-key"},
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	img := ai.ImageInput{MediaType: "image/png", Data: []byte("photo")}
	description, err := Describe(t.Context(), &config.Config{}, "tenant", "channel", img, "Xem phiếu này")
	if err != nil || description != "Phiếu xuất kho DH-TEST" {
		t.Fatalf("vision description = %q, err=%v", description, err)
	}
}
