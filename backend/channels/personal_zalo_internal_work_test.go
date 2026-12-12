package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPersonalZaloInternalWorkGatewayContract(t *testing.T) {
	secret := strings.Repeat("t", 32)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
	channel := models.Channel{ID: "channel-1", TenantID: "tenant-1", ExternalID: "123456", ChannelType: "personal_zalo_import"}

	for _, tc := range []struct {
		name, body, messageID string
		input                 PersonalZaloInternalWorkMessage
		status                int
		wantErr               error
	}{
		{"confirmed text", `{"status":"sent","messageId":"999"}`, "999", PersonalZaloInternalWorkMessage{Text: "Báo Châu"}, 200, nil},
		{"confirmed media", `{"status":"sent","messageId":"998"}`, "998", PersonalZaloInternalWorkMessage{Filename: "Thông báo.pdf", Data: []byte("%PDF-1.7")}, 200, nil},
		{"safe retry", `{"status":"unavailable"}`, "", PersonalZaloInternalWorkMessage{Text: "Nhắc Châu"}, 503, ErrInternalWorkUnavailable},
		{"unknown is terminal", `{"status":"unknown"}`, "", PersonalZaloInternalWorkMessage{Text: "Nhắc Châu"}, 422, ErrInternalWorkSendUnconfirmed},
		{"missing receipt", `{"status":"sent"}`, "", PersonalZaloInternalWorkMessage{Text: "Nhắc Châu"}, 200, ErrInternalWorkSendUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			input.RecipientID, input.DeliveryID = "123457", "work-delivery-1"
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/internal-work/delivery" || r.Header.Get("Authorization") != "Bearer "+secret {
					t.Error("unexpected gateway request")
				}
				var payload personalZaloInternalWorkRequest
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("request body: %v", err)
				}
				if payload.TenantID != channel.TenantID || payload.ChannelID != channel.ID || payload.AccountExternalID != channel.ExternalID ||
					payload.RecipientID != input.RecipientID || payload.DeliveryID != input.DeliveryID || payload.Text != input.Text ||
					string(payload.Data) != string(input.Data) || r.Header.Get("X-CQA-Internal-Work-Signature") != payload.signature(secret) {
					t.Errorf("unexpected payload: %+v", payload)
				}
				if _, err := time.Parse(time.RFC3339, payload.SentAt); err != nil {
					t.Errorf("invalid timestamp: %v", err)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer gateway.Close()
			got, err := SendPersonalZaloInternalWork(context.Background(), &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}, channel, input)
			if got != tc.messageID || !errors.Is(err, tc.wantErr) {
				t.Fatalf("receipt %q, error %v, want %q, %v", got, err, tc.messageID, tc.wantErr)
			}
		})
	}
}
