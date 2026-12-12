package channels

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestSendInternalWorkInboxReplyUsesOnlyTheExactOARecipient(t *testing.T) {
	for _, tc := range []struct {
		name, providerReply string
		wantErr             error
	}{
		{"confirmed", `{"error":0,"data":{"message_id":"ack-1","user_id":"10001"}}`, nil},
		{"explicit refusal", `{"error":-201,"message":"refused"}`, ErrInternalWorkUnavailable},
		{"ambiguous acknowledgment", `{"error":0,"data":{"message_id":"ack-1","user_id":"10002"}}`, ErrInternalWorkSendUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "fixture"}, func(r *http.Request) (*http.Response, error) {
				requests++
				var wire struct {
					Recipient map[string]string `json:"recipient"`
					Message   map[string]string `json:"message"`
				}
				if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
					t.Fatal(err)
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v3.0/oa/message/cs" ||
					len(wire.Recipient) != 1 || wire.Recipient["user_id"] != "10001" ||
					wire.Message["text"] != "Đã ghi nhận (@10002]" {
					t.Fatalf("invalid inbox reply: %s %s, %+v", r.Method, r.URL.Path, wire)
				}
				return jsonResponse(tc.providerReply), nil
			})
			err := adapter.SendInternalWorkInboxReply(t.Context(), "10001", "Đã ghi nhận [@10002]")
			if !errors.Is(err, tc.wantErr) || requests != 1 {
				t.Fatalf("err=%v, requests=%d", err, requests)
			}
		})
	}
}
