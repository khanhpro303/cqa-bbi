package personalzaloalerts

import (
	"bytes"
	"encoding/json"
	"github.com/vietbui/chat-quality-agent/config"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaffMediaBoundToThread(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("x", 32))
	messages := make(chan map[string]string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/accounts":
			w.Write([]byte(`{"accounts":[` + noticeAccount + `]}`))
		case "/api/v1/accounts/bound-account/orders/receipt":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			messages <- body
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	cfg := &config.Config{PersonalZaloGatewayBaseURL: server.URL}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	send := func(group bool) map[string]string {
		t.Helper()
		if err := SendStaffImage(t.Context(), cfg, noticeChannel(), "101", group, "test", "chart.png", buf.Bytes(), "Chart"); err != nil {
			t.Fatal(err)
		}
		return <-messages
	}
	group, retry, user := send(true), send(true), send(false)
	if group["groupId"] != "101" || group["userId"] != "" || user["userId"] != "101" || user["groupId"] != "" || group["imageBase64"] == "" || group["deliveryId"] != retry["deliveryId"] || group["deliveryId"] == user["deliveryId"] {
		t.Fatal("wrong media binding or retry identity")
	}
}
