package channels

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const reconciliationTestFilename = "DoiSoat_Thang7_QA72_XuatNgay_20260914_1519.pdf"

var reconciliationTestPDF = []byte("%PDF-1.7\ntest-file-only")

func TestOAReconciliationPDFSendsOnlyToAuthorizedRecipient(t *testing.T) {
	for _, scope := range []struct {
		field string
		path  string
		group bool
	}{
		{"user_id", "/v3.0/oa/message/cs", false},
		{"group_id", "/v3.0/oa/group/message", true},
	} {
		t.Run(scope.field, func(t *testing.T) {
			var checked, requests int
			adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "test-access"}, func(r *http.Request) (*http.Response, error) {
				requests++
				if requests != checked || r.Method != http.MethodPost || r.Header["access_token"][0] != "test-access" {
					t.Fatalf("request arrived without authorizing this stage")
				}
				switch r.URL.Path {
				case "/v2.0/oa/upload/file":
					reader, err := r.MultipartReader()
					if err != nil {
						t.Fatal(err)
					}
					part, err := reader.NextPart()
					if err != nil || part.FormName() != "file" || part.FileName() != reconciliationTestFilename || part.Header.Get("Content-Type") != "application/pdf" {
						t.Fatalf("bad PDF part: %v", err)
					}
					body, _ := io.ReadAll(part)
					if string(body) != string(reconciliationTestPDF) {
						t.Fatal("wrong PDF body")
					}
					return jsonResponse(`{"error":0,"data":{"token":"one-upload-token"}}`), nil
				case scope.path:
					var payload struct {
						Recipient map[string]string `json:"recipient"`
						Message   struct {
							Attachment struct {
								Type    string            `json:"type"`
								Payload map[string]string `json:"payload"`
							} `json:"attachment"`
						} `json:"message"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Recipient) != 1 ||
						payload.Recipient[scope.field] != "target" || payload.Message.Attachment.Type != "file" || payload.Message.Attachment.Payload["token"] != "one-upload-token" {
						t.Fatalf("invalid scoped file message: %v", err)
					}
					return jsonResponse(`{"error":0,"data":{"message_id":"receipt","` + scope.field + `":"target","quota":{"type":"reply"}}}`), nil
				default:
					t.Fatalf("unexpected path: %s", r.URL.Path)
					return nil, nil
				}
			})
			id, err := adapter.SendReconciliationPDF(t.Context(), "target", scope.group, reconciliationTestFilename, reconciliationTestPDF, func(context.Context) error {
				checked++
				return nil
			})
			if id != "receipt" || err != nil || requests != 2 || checked != 2 {
				t.Fatalf("receipt=%q err=%v requests=%d permission checks=%d", id, err, requests, checked)
			}
		})
	}
}

func TestOAReconciliationPDFStopsOnRevocationAndAmbiguousSend(t *testing.T) {
	tests := []struct {
		name         string
		revoke       bool
		response     string
		sentRequests int
		wantErr      error
	}{
		{"revoked after upload", true, "", 0, context.Canceled},
		{"mismatched destination", false, `{"error":0,"data":{"user_id":"other","message_id":"receipt"}}`, 1, ErrZaloReconciliationNotConfirmed},
		{"missing receipt", false, `{"error":0,"data":{"user_id":"target"}}`, 1, ErrZaloReconciliationNotConfirmed},
		{"missing status", false, `{"data":{"user_id":"target","message_id":"receipt"}}`, 1, ErrZaloReconciliationNotConfirmed},
		{"uncertain network outcome", false, "", 1, ErrZaloReconciliationNotConfirmed},
		{"provider rejection contains a secret", false, `{"error":-216,"message":"do-not-disclose"}`, 1, ErrZaloReconciliationUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var checked, requests int
			adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "test-access"}, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/v2.0/oa/upload/file" {
					return jsonResponse(`{"error":0,"data":{"token":"one-upload-token"}}`), nil
				}
				requests++
				if tt.response == "" {
					return nil, errors.New("do-not-disclose")
				}
				return jsonResponse(tt.response), nil
			})
			id, err := adapter.SendReconciliationPDF(t.Context(), "target", false, reconciliationTestFilename, reconciliationTestPDF, func(context.Context) error {
				checked++
				if tt.revoke && checked == 2 {
					return context.Canceled
				}
				return nil
			})
			if id != "" || !errors.Is(err, tt.wantErr) || requests != tt.sentRequests || strings.Contains(err.Error(), "do-not-disclose") {
				t.Fatalf("receipt=%q err=%v send requests=%d", id, err, requests)
			}
		})
	}
}

func TestOAReconciliationPDFAuthorizesAgainAfterExplicitExpiredTokenRejection(t *testing.T) {
	var sends, permissionChecks, refreshes int
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "old", RefreshToken: "test-refresh"}, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "oauth.zaloapp.com" {
			refreshes++
			return jsonResponse(`{"access_token":"new","refresh_token":"new-refresh"}`), nil
		}
		if r.URL.Path == "/v2.0/oa/upload/file" {
			return jsonResponse(`{"error":0,"data":{"token":"one-upload-token"}}`), nil
		}
		sends++
		if r.Header["access_token"][0] == "old" {
			return jsonResponse(`{"error":-216}`), nil
		}
		return jsonResponse(`{"error":0,"data":{"user_id":"user","message_id":"sent"}}`), nil
	})
	id, err := adapter.SendReconciliationPDF(t.Context(), "user", false, reconciliationTestFilename, reconciliationTestPDF, func(context.Context) error {
		permissionChecks++
		return nil
	})
	if id != "sent" || err != nil || sends != 2 || refreshes != 1 || permissionChecks != 3 {
		t.Fatalf("receipt=%q err=%v sends=%d refreshes=%d permission checks=%d", id, err, sends, refreshes, permissionChecks)
	}
}

func TestPersonalReconciliationPDFSignsAllBoundFields(t *testing.T) {
	fixtureSigningKey := strings.Repeat("fixture-", 5)
	const grantID = "c669b493-b56e-4187-9b1b-44bd98dbdb76"
	target := PersonalZaloReconciliationTarget{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "10001",
		ThreadID: "50005", IsGroup: true, SenderID: "20001", InboundMessageID: "30001", GrantID: grantID}
	var requests int
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != http.MethodPost || r.URL.Path != personalReconciliationPath || r.Header.Get("Authorization") != "Bearer "+fixtureSigningKey || r.Header.Get("Content-Type") != "application/pdf" {
			t.Error("unexpected reconciliation gateway request")
		}
		metadata := strings.Split(r.Header.Get("X-Reconciliation-Metadata"), " ")
		if len(metadata) != 10 || strings.Join(metadata[1:], " ") != "tenant channel 10001 group 50005 20001 30001 "+grantID+" "+reconciliationTestFilename {
			t.Error("unexpected signed gateway destination")
		}
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(fixtureSigningKey))
		_, _ = mac.Write(append([]byte("zalo-reconciliation-v1\x00"+strings.Join(metadata, "\x00")+"\x00"), body...))
		if string(body) != string(reconciliationTestPDF) || r.Header.Get("X-Reconciliation-Signature") != hex.EncodeToString(mac.Sum(nil)) {
			t.Error("mismatched signed body")
		}
		return jsonResponse(`{"message_id":"12345"}`), nil
	})}
	if id, err := sendPersonalZaloReconciliationPDF(t.Context(), client, "http://gateway.invalid", fixtureSigningKey, target, reconciliationTestFilename, reconciliationTestPDF); id != "12345" || err != nil {
		t.Fatalf("receipt=%q err=%v", id, err)
	}
	target.IsGroup = false // The sender is not the direct-thread destination.
	if _, err := sendPersonalZaloReconciliationPDF(t.Context(), client, "http://gateway.invalid", fixtureSigningKey, target, reconciliationTestFilename, reconciliationTestPDF); !errors.Is(err, ErrZaloReconciliationUnavailable) || requests != 1 {
		t.Fatalf("mismatched direct target: err=%v, requests=%d", err, requests)
	}
}

func TestPersonalReconciliationReplySignsAllBoundFields(t *testing.T) {
	fixtureSigningKey := strings.Repeat("fixture-", 5)
	const grantID = "c669b493-b56e-4187-9b1b-44bd98dbdb76"
	const answer = "Đối soát tháng 8 có tổng giá trị 12.345.000đ."
	target := PersonalZaloReconciliationTarget{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "10001",
		ThreadID: "50005", IsGroup: true, SenderID: "20001", InboundMessageID: "30001", GrantID: grantID}
	var requests int
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != http.MethodPost || r.URL.Path != personalReconciliationPath ||
			r.Header.Get("Authorization") != "Bearer "+fixtureSigningKey || r.Header.Get("Content-Type") != personalReconciliationReplyType {
			t.Error("unexpected reconciliation reply gateway request")
		}
		metadata := strings.Split(r.Header.Get("X-Reconciliation-Metadata"), " ")
		if len(metadata) != 10 || strings.Join(metadata[1:], " ") != "tenant channel 10001 group 50005 20001 30001 "+grantID+" reply" {
			t.Error("unexpected signed gateway destination")
		}
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(fixtureSigningKey))
		_, _ = mac.Write(append([]byte("zalo-reconciliation-v2\x00"+strings.Join(metadata, "\x00")+"\x00"), body...))
		if string(body) != answer || r.Header.Get("X-Reconciliation-Signature") != hex.EncodeToString(mac.Sum(nil)) {
			t.Error("mismatched signed reply body")
		}
		return jsonResponse(`{"message_id":"12345"}`), nil
	})}
	if id, err := sendPersonalZaloReconciliationReply(t.Context(), client, "http://gateway.invalid", fixtureSigningKey, target, answer); id != "12345" || err != nil {
		t.Fatalf("receipt=%q err=%v", id, err)
	}
	for _, invalid := range []string{"", " leading", "trailing ", strings.Repeat("a", MaxZaloReconciliationReplyRunes+1), "a\x00b"} {
		if _, err := sendPersonalZaloReconciliationReply(t.Context(), client, "http://gateway.invalid", fixtureSigningKey, target, invalid); !errors.Is(err, ErrZaloReconciliationUnavailable) {
			t.Fatalf("invalid reply %q: err=%v", invalid, err)
		}
	}
	if requests != 1 {
		t.Fatalf("requests=%d, want 1", requests)
	}
}
