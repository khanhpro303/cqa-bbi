package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
)

func TestPersonalZaloFollowUpGatewayTransportUncertainty(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	for _, test := range []struct {
		name      string
		status    int
		body      string
		uncertain bool
	}{
		{"processing reservation", http.StatusAccepted, `{"status":"delivery_in_progress"}`, true},
		{"unknown proxy failure", http.StatusBadGateway, "", true},
		{"disconnected gateway", http.StatusServiceUnavailable, `{"error":"account_not_connected"}`, false},
		{"roster lookup before send", http.StatusServiceUnavailable, `{"error":"group_roster_unavailable"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			err := postPersonalZaloOrderDraft(t.Context(), server.URL, "/notice", map[string]string{"text": "draft"})
			var uncertainty *cloudifyorders.PersonalNoticeDeliveryUncertain
			if err == nil || errors.As(err, &uncertainty) != test.uncertain {
				t.Fatalf("error=%v, want uncertainty=%t", err, test.uncertain)
			}
		})
	}
}
