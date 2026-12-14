package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func TestSePayCollectedOAInboxRequiresVerifiedActiveDirectSession(t *testing.T) {
	channel := models.Channel{ID: "channel", TenantID: "tenant", ChannelType: "zalo_oa", ExternalID: "16500", IsActive: true}
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "16500"}
	payload := ZaloWebhookPayload{
		AppID: "app", EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true,
	}
	payload.Sender.ID = "10001"
	payload.Recipient.ID = "16500"
	payload.Message.MsgID = "message-1"
	payload.Message.Text = "Hôm nay đã nhận bao nhiêu?"
	merged, ok := mergeZaloTurn(zaloTurnState{SessionID: "active", Messages: []ZaloWebhookPayload{payload}})
	if !ok {
		t.Fatal("could not create a collected turn")
	}
	ctx := withSePayCollectedOAInbox(t.Context(), merged, channel, credentials, "active")
	if !sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID) || sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, "10002") {
		t.Fatal("collection grant not bound to the verified sender")
	}
	for _, tc := range []struct {
		name    string
		session string
		mutate  func(*ZaloWebhookPayload)
	}{
		{name: "stale session", session: "closed"},
		{name: "unsigned", session: "active", mutate: func(p *ZaloWebhookPayload) { p.SignatureVerified = false }},
		{name: "missing message IDs", session: "active", mutate: func(p *ZaloWebhookPayload) { p.CollectedMsgIDs = nil }},
		{name: "other OA", session: "active", mutate: func(p *ZaloWebhookPayload) { p.Recipient.ID = "16600" }},
		{name: "group", session: "active", mutate: func(p *ZaloWebhookPayload) { p.EventName, p.OAID = "user_send_group_text", "16500" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := merged
			if tc.mutate != nil {
				tc.mutate(&candidate)
			}
			ctx := withSePayCollectedOAInbox(t.Context(), candidate, channel, credentials, tc.session)
			if sepay.VerifiedOAInbox(ctx, channel.TenantID, channel.ID, payload.Sender.ID) {
				t.Fatal("unsafe collected turn accepted")
			}
		})
	}
}

type oaSePayReportAuthorizer struct {
	agents.Runtime
	checks int
	revoke bool
}

func (a *oaSePayReportAuthorizer) AuthorizeSePayReport(_ context.Context, in agents.RunInput) bool {
	a.checks++
	return in.SenderID == "10001" && (!a.revoke || a.checks == 1)
}

func TestSePayOAReportOnlyUploadsAndSendsToAuthorizedDirectSender(t *testing.T) {
	var report bytes.Buffer
	if err := png.Encode(&report, image.NewRGBA(image.Rect(0, 0, 5, 7))); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, tier, group        string
		revoke                   bool
		wantChecks, wantRequests int
	}{
		{name: "staff direct", tier: agents.TierPrivate, wantChecks: 2, wantRequests: 2},
		{name: "revoked after upload", tier: agents.TierPrivate, revoke: true, wantChecks: 2, wantRequests: 1},
		{name: "staff group", tier: agents.TierPrivate, group: "group"},
		{name: "customer direct", tier: agents.TierPublic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authorizer := &oaSePayReportAuthorizer{revoke: tc.revoke}
			in := agents.RunInput{Tier: tc.tier, SenderID: "10001"}
			previousTransport := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = previousTransport })
			requests := 0
			http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if authorizer.checks != requests {
					t.Fatalf("request %d arrived without a fresh check", requests)
				}
				var body string
				switch r.URL.Path {
				case "/v2.0/oa/upload/image":
					reader, err := r.MultipartReader()
					if err != nil {
						t.Fatal(err)
					}
					part, err := reader.NextPart()
					if err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(part)
					if err != nil || part.FileName() != "bao-cao-sepay.png" || !bytes.Equal(data, report.Bytes()) {
						t.Fatalf("upload does not contain the report PNG: %v", err)
					}
					body = `{"error":0,"data":{"attachment_id":"report"}}`
				case "/v3.0/oa/message/cs":
					var payload struct {
						Recipient map[string]string
						Message   struct {
							Attachment struct {
								Payload struct {
									Elements []map[string]string
								}
							}
						}
					}
					err := json.NewDecoder(r.Body).Decode(&payload)
					elements := payload.Message.Attachment.Payload.Elements
					if err != nil || len(payload.Recipient) != 1 || payload.Recipient["user_id"] != in.SenderID ||
						len(elements) != 1 || elements[0]["attachment_id"] != "report" {
						t.Fatalf("image reply is not bound to the expected sender and uploaded image: %+v, %v", payload, err)
					}
					body = `{"error":0,"data":{"user_id":"10001","message_id":"sent"}}`
				default:
					t.Fatalf("unexpected request path: %s", r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			adapter := channels.NewZaloOAAdapter(channels.ZaloOACredentials{AccessToken: "access"})
			err := sendZaloOASePayReport(t.Context(), adapter, authorizer, in, tc.group, report.Bytes())
			if authorizer.checks != tc.wantChecks || requests != tc.wantRequests ||
				(tc.wantRequests == 2 && err != nil) || (tc.wantRequests < 2 && !errors.Is(err, channels.ErrInternalWorkUnavailable)) {
				t.Fatalf("authorization checks = %d, requests = %d, err = %v", authorizer.checks, requests, err)
			}
		})
	}
}
