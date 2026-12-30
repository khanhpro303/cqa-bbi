package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestRouteTaggedZaloHandover(t *testing.T) {
	for _, tc := range []struct {
		name           string
		recipient      string
		sendErr        error
		fallbackSent   bool
		fallbackExists bool
		want           taggedHandoverStatus
		wantFallback   bool
	}{
		{name: "confirmed DM", recipient: "123", want: taggedHandoverSent},
		{name: "no verified tag", fallbackSent: true, fallbackExists: true, want: taggedHandoverSent, wantFallback: true},
		{name: "definite rejection", recipient: "123", sendErr: fmt.Errorf("rejected: %w", channels.ErrInternalWorkUnavailable), fallbackSent: true,
			fallbackExists: true, want: taggedHandoverSent, wantFallback: true},
		{name: "fallback also unconfirmed", recipient: "123", sendErr: channels.ErrInternalWorkUnavailable, fallbackExists: true,
			want: taggedHandoverUnconfirmed, wantFallback: true},
		{name: "no configured fallback", fallbackExists: false, want: taggedHandoverNoDestination, wantFallback: true},
		{name: "timeout", recipient: "123", sendErr: context.DeadlineExceeded, want: taggedHandoverUnconfirmed},
		{name: "missing receipt", recipient: "123", sendErr: channels.ErrInternalWorkSendUnconfirmed, want: taggedHandoverUnconfirmed},
		{name: "other ambiguous error", recipient: "123", sendErr: errors.New("disconnected"), want: taggedHandoverUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directAttempts, fallbackAttempts := 0, 0
			state := routeTaggedZaloHandover(t.Context(), tc.recipient, func(_ context.Context, id string) error {
				directAttempts++
				if id != tc.recipient || id == "" {
					t.Fatalf("unexpected direct recipient %q", id)
				}
				return tc.sendErr
			}, func(context.Context) (bool, bool) {
				fallbackAttempts++
				return tc.fallbackSent, tc.fallbackExists
			})
			wantDirect, wantFallback := 0, 0
			if tc.recipient != "" {
				wantDirect++
			}
			if tc.wantFallback {
				wantFallback++
			}
			if state != tc.want || directAttempts != wantDirect || fallbackAttempts != wantFallback {
				t.Fatalf("result %s, direct %d, fallback %d", state, directAttempts, fallbackAttempts)
			}
		})
	}
}

func TestTaggedZaloHandoverRedisClaim(t *testing.T) {
	client := unansweredHandoverTestRedis(t)
	original := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = original })

	alert := HandoverAlert{TenantID: pkg.NewUUID(), Channel: models.Channel{ID: "channel"}}
	alert.Channel.TenantID = alert.TenantID
	turn := "tagged-turn"
	key := taggedZaloHandoverKey(alert.TenantID, alert.Channel.ID, turn)
	t.Cleanup(func() { client.Del(context.Background(), key) })
	mentions := []InternalWorkMention{{UserID: "123", DisplayName: "Lan"}}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var sends atomic.Int32
	fallback := func(context.Context) (bool, bool) {
		if sends.Add(1) == 1 {
			close(started)
			<-release
		}
		return true, true
	}
	go func() {
		defer close(done)
		DeliverTaggedZaloHandover(t.Context(), nil, alert, turn, mentions, fallback)
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("the fallback never started")
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("timed out waiting for the fallback")
	}
	attempted, err := TaggedZaloHandoverAttempted(t.Context(), alert.Channel, turn)
	confirmed, configured := DeliverTaggedZaloHandover(t.Context(), nil, alert, turn, nil, fallback)
	close(release)
	<-done
	if err != nil || !attempted || confirmed || !configured {
		t.Fatal("a concurrent retry must treat the original attempt as unconfirmed")
	}
	if confirmed, _ := DeliverTaggedZaloHandover(t.Context(), nil, alert, turn, nil, fallback); !confirmed || sends.Load() != 1 {
		t.Fatalf("confirmed replay delivered again, sends = %d", sends.Load())
	}
}

func TestMySQLFirstTaggedZaloStaff(t *testing.T) {
	t.Run("who wrote is named by the same staff list", zaloSendersMySQL)
	tenant := connectAIUsageMySQL(t)
	ctx := t.Context()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.NotificationLog{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.PersonalZaloIdentityLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.ZaloWhitelist{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	oa := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "OA", ChannelType: "zalo_oa", ExternalID: "100", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fixture")}
	otherOA := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Other OA", ChannelType: "zalo_oa", ExternalID: "101", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fixture")}
	personal := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Personal", ChannelType: "personal_zalo_import", ExternalID: "102", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("fixture")}
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "202", Name: "Lan", Status: "active"}
	second := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "203", Name: "Hậu", Status: "active"}
	foreignAccount := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: otherOA.ID, ZaloUserID: "201", Name: "Other", Status: "active"}
	now := time.Now()
	lan, hau := "302", "303"
	personalLan := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		Kind: "staff", TargetID: staff.ID, SenderID: &lan, VerifiedAt: &now, ExpiresAt: now}
	personalHau := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		Kind: "staff", TargetID: second.ID, SenderID: &hau, VerifiedAt: &now, ExpiresAt: now}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: tenant, Settings: "{}"}, &oa, &otherOA, &personal,
		&second, &staff, &foreignAccount, &personalHau, &personalLan} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.DB.Where("channel_id=?", personal.ID).Delete(&models.PersonalZaloThreadApproval{}) })
	for _, uid := range []string{lan, hau} {
		if err := db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID, ThreadType: "user", ThreadID: uid, Present: true, Status: "approved", FirstSeenAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		channel models.Channel
		first   string
		want    string
		second  string
	}{
		{name: "OA skips a verified staff ID from a different OA", channel: oa, first: "201", want: "202", second: "203"},
		{name: "personal skips a raw OA ID with no matching personal link", channel: personal, first: "202", want: "302", second: "303"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alert := HandoverAlert{TenantID: tenant, Channel: tc.channel, ZaloUserID: "999"}
			mentions := []InternalWorkMention{{UserID: alert.ZaloUserID}, {UserID: tc.channel.ExternalID},
				{UserID: tc.first}, {UserID: tc.want}, {UserID: tc.second}}
			id, err := firstTaggedZaloStaff(ctx, alert, mentions)
			if err != nil || id != tc.want {
				t.Fatalf("firstTaggedZaloStaff = %q, %v, want %q", id, err, tc.want)
			}
		})
	}
	t.Run("personal delivery receipts control fallback and retries", func(t *testing.T) {
		client := unansweredHandoverTestRedis(t)
		savedRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = savedRedis })
		t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "tagged-handover-test-gateway-secret")
		for _, test := range []struct {
			name          string
			status        int
			body          string
			wantConfirmed bool
			wantFallback  int
			wantJournal   string
		}{
			{"confirmed", 200, `{"status":"sent","messageId":"777"}`, true, 0, "sent"},
			{"definitely unavailable", 503, `{"status":"unavailable"}`, true, 1, "failed"},
			{"unconfirmed", 422, `{"status":"unknown"}`, false, 0, "unconfirmed"},
		} {
			t.Run(test.name, func(t *testing.T) {
				var attempts atomic.Int32
				gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var request map[string]string
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("decode DM: %v", err)
					}
					if request["channelId"] != personal.ID || request["accountExternalId"] != personal.ExternalID || request["recipientId"] != lan {
						t.Errorf("DM must go from %s to the first linked tag %s, got %v", personal.ID, lan, request)
					}
					attempts.Add(1)
					w.WriteHeader(test.status)
					fmt.Fprint(w, test.body)
				}))
				t.Cleanup(gateway.Close)
				alert := HandoverAlert{TenantID: tenant, Channel: personal, ZaloUserID: "999", Message: test.name}
				turn := pkg.NewUUID()
				key := "tagged_zalo_handover:" + zaloWorkDigest(tenant, personal.ID, turn)
				t.Cleanup(func() { client.Del(context.Background(), key) })
				fallbacks := 0
				fallback := func(context.Context) (bool, bool) {
					fallbacks++
					return true, true
				}
				mentions := []InternalWorkMention{{UserID: staff.ZaloUserID}, {UserID: lan}, {UserID: hau}}
				cfg := &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}
				for _, attemptMentions := range [][]InternalWorkMention{mentions, nil} {
					confirmed, hasDestination := DeliverTaggedZaloHandover(t.Context(), cfg, alert, turn, attemptMentions, fallback)
					if confirmed != test.wantConfirmed || !hasDestination {
						t.Fatalf("confirmed = %t, hasDestination = %t", confirmed, hasDestination)
					}
				}
				attempted, err := TaggedZaloHandoverAttempted(t.Context(), personal, turn)
				if err != nil || !attempted {
					t.Fatalf("retry guard did not find the original attempt: %t, %v", attempted, err)
				}
				if attempts.Load() != 1 || fallbacks != test.wantFallback {
					t.Fatalf("sent %d DMs and %d fallbacks", attempts.Load(), fallbacks)
				}
				var n int64
				if err := db.DB.Model(&models.NotificationLog{}).
					Where("tenant_id = ? AND recipient = ? AND status = ? AND body LIKE ?", tenant, lan, test.wantJournal, "%"+test.name+"%").Count(&n).Error; err != nil || n != 1 {
					t.Fatalf("notification journal status %s = %d, err = %v", test.wantJournal, n, err)
				}
			})
		}
	})

	t.Run("configured fallback keeps its personal account for either source", func(t *testing.T) {
		client := unansweredHandoverTestRedis(t)
		previousRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = previousRedis })
		t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", "tagged-handover-test-gateway-secret")
		target := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, Name: "Configured sender", ChannelType: "personal_zalo_import",
			ExternalID: "103", Metadata: "{}", IsActive: true, CredentialsEncrypted: []byte("fixture")}
		fallbackStaff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: target.ID,
			ZaloUserID: "304", Name: "Fallback", Status: "active"}
		approval := models.PersonalZaloThreadApproval{ChannelID: target.ID, AccountExternalID: target.ExternalID, ThreadType: "user", ThreadID: fallbackStaff.ZaloUserID, Status: "approved", Present: true, FirstSeenAt: time.Now()}
		t.Cleanup(func() { db.DB.Where("channel_id=?", target.ID).Delete(&models.PersonalZaloThreadApproval{}) })
		for _, fixture := range []any{&target, &fallbackStaff, &approval} {
			if err := db.DB.Create(fixture).Error; err != nil {
				t.Fatal(err)
			}
		}

		var calls atomic.Int32
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode configured fallback DM: %v", err)
			}
			if request["channelId"] != target.ID || request["accountExternalId"] != target.ExternalID || request["recipientId"] != fallbackStaff.ZaloUserID {
				t.Errorf("configured fallback sent through wrong account: %v", request)
			}
			calls.Add(1)
			fmt.Fprint(w, `{"status":"sent","messageId":"888"}`)
		}))
		defer gateway.Close()
		cfg := &config.Config{PersonalZaloGatewayBaseURL: gateway.URL}
		for _, origin := range []models.Channel{oa, personal} {
			alert := HandoverAlert{TenantID: tenant, Channel: origin, ZaloUserID: "999", Message: "Cho em gặp nhân viên"}
			selection := ZaloStaffRecipient{Kind: "staff", ID: fallbackStaff.ID}
			turnID := pkg.NewUUID()
			t.Cleanup(func() {
				client.Del(context.Background(), "configured_zalo_handover:"+zaloWorkDigest(tenant, origin.ID, target.ID, turnID, fallbackStaff.ZaloUserID))
			})
			for range 2 {
				if sent, configured := NotifyConfiguredZaloStaffHandover(t.Context(), cfg, alert, selection, "401", turnID); !sent || !configured {
					t.Fatalf("configured fallback from %s was not confirmed", origin.ChannelType)
				}
			}
		}
		if calls.Load() != 2 {
			t.Fatalf("gateway received %d calls, want one per surface", calls.Load())
		}
	})

}
