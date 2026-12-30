package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// observedOASender reports a delivered DM the way the OA adapter does.
type observedOASender struct {
	*fakeAIFailureSender
	messageID string
	observe   func(context.Context, channels.SentMessage)
}

func (s *observedOASender) SetSentObserver(fn func(context.Context, channels.SentMessage)) {
	s.observe = fn
}

func (s *observedOASender) SendTextMessage(ctx context.Context, userID, text string) error {
	if err := s.fakeAIFailureSender.SendTextMessage(ctx, userID, text); err != nil {
		return err
	}
	if s.observe != nil {
		s.observe(ctx, channels.SentMessage{UserID: userID, MessageID: s.messageID, Text: text})
	}
	return nil
}

func TestMySQLInternalWorkSender(t *testing.T) {
	tenant := connectAIUsageMySQL(t)
	now := time.Now().UTC()
	oa := models.Channel{TenantID: tenant, ID: pkg.NewUUID(), ChannelType: "zalo_oa", ExternalID: "11001", IsActive: true, CredentialsEncrypted: []byte("test"), Metadata: "{}"}
	bot := models.Channel{TenantID: tenant, ID: pkg.NewUUID(), ChannelType: "personal_zalo_import", ExternalID: "22001", IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test"), Metadata: "{}"}
	staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: oa.ID, UserID: pkg.NewUUID(), ZaloUserID: "11002", Status: "active"}
	uid := "22002"
	link := models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: bot.ID, AccountExternalID: bot.ExternalID, TargetID: staff.ID, Kind: "staff", SenderID: &uid, VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)}
	approval := models.PersonalZaloThreadApproval{ChannelID: bot.ID, AccountExternalID: bot.ExternalID, ThreadType: "user", ThreadID: uid, Status: "approved", Present: true, FirstSeenAt: now}
	old := aiFailureSenderFor
	t.Cleanup(func() {
		aiFailureSenderFor = old
		db.DB.Where("channel_id=?", bot.ID).Delete(&models.PersonalZaloThreadApproval{})
		for _, m := range []any{&models.NotificationLog{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.PersonalZaloIdentityLink{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id=?", tenant).Delete(m)
		}
		db.DB.Where("id=?", staff.UserID).Delete(&models.User{})
		db.DB.Where("id=?", tenant).Delete(&models.Tenant{})
	})
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "test", Slug: tenant, Settings: "{}"}, &oa, &bot,
		&models.User{ID: staff.UserID, Email: staff.UserID + "@example.test"}, &models.UserTenant{TenantID: tenant, UserID: staff.UserID, Role: "member", Permissions: "{}"},
		&staff, &link, &approval,
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	var gatewayStatus, gatewaySent atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct{ TenantID, ChannelID, AccountExternalID, RecipientID, Text string }
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.TenantID != tenant || msg.ChannelID != bot.ID || msg.AccountExternalID != bot.ExternalID || msg.RecipientID != uid || msg.Text == "" {
			t.Errorf("wrong personal DM: %+v", msg)
		}
		if code := gatewayStatus.Load(); code != 0 {
			w.WriteHeader(int(code))
			_, _ = w.Write([]byte(`{"status":"unavailable"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":"sent","messageId":"%d"}`, 1000+gatewaySent.Add(1))
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	rejected := fmt.Errorf("OA: %w", &channels.ZaloAPIError{Code: -230})
	update := func(t *testing.T, row any, key string, value, restore any) {
		t.Helper()
		if err := db.DB.Model(row).Update(key, value).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.DB.Model(row).Update(key, restore).Error; err != nil {
				t.Error(err)
			}
		})
	}
	for _, tc := range []struct {
		name                           string
		source                         models.Channel
		assigned, localStaff, userOnly bool
		oaErr, setupErr                error
		before, duringOA, beforeReplay func(*testing.T)
		gatewayStatus                  int
		followup, uncertain            bool
		priorReceipt                   string
		wantOA, wantPersonal           int64
		wantSent                       bool
	}{
		{name: "personal default via OA staff link", source: bot, wantPersonal: 1, wantSent: true},
		{name: "personal assignee", source: bot, assigned: true, wantPersonal: 1, wantSent: true},
		{name: "personal assignee by CQA user only", source: bot, assigned: true, localStaff: true, userOnly: true, wantPersonal: 1, wantSent: true},
		{name: "OA success", source: oa, wantOA: 1, wantSent: true},
		{name: "OA source with personal default", source: oa, localStaff: true, wantOA: 1, wantSent: true},
		{name: "OA source with personal default rejected", source: oa, localStaff: true, oaErr: rejected, wantOA: 1, wantPersonal: 1, wantSent: true},
		{name: "OA assignee rejected", source: oa, assigned: true, oaErr: rejected, wantOA: 1, wantPersonal: 1, wantSent: true},
		{name: "OA default rejected", source: oa, oaErr: rejected, wantOA: 1, wantPersonal: 1, wantSent: true},
		{name: "OA setup failed", source: oa, setupErr: errors.New("invalid credentials"), wantOA: 1, wantPersonal: 1, wantSent: true},
		{name: "OA timeout", source: oa, assigned: true, oaErr: context.DeadlineExceeded, uncertain: true, wantOA: 1},
		{name: "OA sent first chunk", source: oa, assigned: true, oaErr: errors.Join(channels.ErrPartiallySent, rejected), uncertain: true, wantOA: 1},
		{name: "internbot excluded", source: oa, oaErr: rejected, wantOA: 1, before: func(t *testing.T) { update(t, &bot, "metadata", `{"chatbot_mode":"internbot"}`, "{}") }},
		{name: "paused chatbot", source: oa, oaErr: rejected, wantOA: 1, before: func(t *testing.T) { update(t, &bot, "personal_zalo_auto_reply_enabled", false, true) }},
		{name: "unverified peer", source: oa, oaErr: rejected, wantOA: 1, before: func(t *testing.T) { update(t, &link, "verified_at", nil, now) }},
		{name: "approval revoked", source: oa, assigned: true, oaErr: rejected, wantOA: 1, before: func(t *testing.T) { update(t, &approval, "present", false, true) }},
		{name: "employee changed during send", source: oa, oaErr: rejected, wantOA: 1, duringOA: func(t *testing.T) { update(t, &staff, "user_id", "", staff.UserID) }},
		{name: "verified staff without CQA login", source: bot, wantPersonal: 1, wantSent: true, before: func(t *testing.T) { update(t, &staff, "user_id", "", staff.UserID) }},
		{name: "followup replay", source: oa, followup: true, oaErr: rejected, wantOA: 1, wantPersonal: 1, wantSent: true},
		{name: "previous OA receipt confirmed", source: bot, followup: true, priorReceipt: "confirmed", wantSent: true},
		{name: "previous OA receipt uncertain", source: bot, followup: true, priorReceipt: "unconfirmed"},
		{name: "followup changes channel after uncertain DM", source: bot, followup: true, gatewayStatus: http.StatusUnprocessableEntity, wantPersonal: 1,
			beforeReplay: func(t *testing.T) { update(t, &approval, "present", false, true) }},
		{name: "assignee keeps CQA identity after whitelist removal", source: bot, assigned: true, localStaff: true, followup: true, gatewayStatus: http.StatusUnprocessableEntity, wantPersonal: 1,
			beforeReplay: func(t *testing.T) { update(t, &staff, "status", "inactive", "active") }},
		{name: "reassigned OA whitelist", source: oa, assigned: true, before: func(t *testing.T) { update(t, &staff, "user_id", pkg.NewUUID(), staff.UserID) }},
		{name: "reassigned personal whitelist link", source: bot, assigned: true, before: func(t *testing.T) { update(t, &staff, "user_id", pkg.NewUUID(), staff.UserID) }},
		{name: "same assignee and default both transports fail", source: oa, assigned: true, oaErr: rejected, gatewayStatus: http.StatusServiceUnavailable, wantOA: 1, wantPersonal: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gatewayStatus.Store(int32(tc.gatewayStatus))
			sender := &observedOASender{fakeAIFailureSender: &fakeAIFailureSender{dms: map[string]string{}, err: tc.oaErr}, messageID: "oa-" + pkg.NewUUID()}
			aiFailureSenderFor = func(ch models.Channel) (aiFailureSender, error) {
				if ch.ID != oa.ID {
					t.Fatalf("wrong OA %s", ch.ID)
				}
				if tc.duringOA != nil {
					tc.duringOA(t)
				}
				return sender, tc.setupErr
			}
			// The inbound handler can supply a partial channel without the chatbot switch.
			tc.source.PersonalZaloAutoReplyEnabled = false
			work := models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: tc.source.ID, CaseKind: "internal_work", WorkRef: pkg.NewUUID()[:12], Images: "[]", Title: tc.name, Status: "open", CreatedAt: now}
			settings := InternalWorkAlertSettings{Enabled: true, NotifyAssignee: true, DefaultStaffID: staff.ID}
			if tc.localStaff {
				local := models.ZaloWhitelist{TenantID: tenant, ID: pkg.NewUUID(), ChannelID: bot.ID, UserID: staff.UserID, ZaloUserID: uid, Status: "active"}
				if err := db.DB.Create(&local).Error; err != nil {
					t.Fatal(err)
				}
				defer db.DB.Delete(&local)
				settings.DefaultStaffID = local.ID
			}
			if tc.assigned {
				work.AssigneeWhitelistID, work.AssigneeID, work.AssigneeZaloID = staff.ID, staff.UserID, staff.ZaloUserID
				if tc.source.ID == bot.ID {
					work.AssigneeZaloID = uid
				}
				if tc.userOnly {
					update(t, &staff, "status", "inactive", "active")
					work.AssigneeWhitelistID, work.AssigneeZaloID = "", ""
				}
				if !tc.uncertain && tc.gatewayStatus == 0 {
					settings.DefaultStaffID = ""
				}
			}
			if err := db.DB.Create(&work).Error; err != nil {
				t.Fatal(err)
			}
			if tc.before != nil {
				tc.before(t)
			}
			if tc.followup {
				oldRedis := db.RedisClient
				db.RedisClient = unansweredHandoverTestRedis(t)
				defer func() { db.RedisClient = oldRedis }()
				event := models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: tenant, CaseID: work.ID, Kind: "followup", Text: "check", Images: "[]"}
				if err := db.DB.Create(&event).Error; err != nil {
					t.Fatal(err)
				}
				if tc.priorReceipt != "" {
					key := "internal_work_followup:" + zaloWorkDigest(tenant, event.ID, oa.ID, "false", staff.ZaloUserID)
					if err := db.RedisClient.Set(t.Context(), key, tc.priorReceipt, time.Minute).Err(); err != nil {
						t.Fatal(err)
					}
				}
				for attempt := range 2 {
					if attempt == 1 && tc.beforeReplay != nil {
						tc.beforeReplay(t)
					}
					if sent := NotifyInternalWorkFollowup(t.Context(), tc.source, settings, casework.Result{Work: work, Event: event}); sent != tc.wantSent {
						t.Errorf("followup attempt %d sent=%t", attempt, sent)
					}
				}
			} else {
				if sent := NotifyNewInternalWork(t.Context(), tc.source, settings, work); sent != tc.wantSent {
					t.Errorf("sent=%t", sent)
				}
				if (tc.wantSent || tc.uncertain) && NotifyNewInternalWork(t.Context(), tc.source, settings, work) {
					t.Error("replayed a delivered or uncertain item")
				}
			}
			if tc.wantOA > 0 && tc.setupErr == nil && sender.dms[staff.ZaloUserID] == "" {
				t.Errorf("wrong OA recipient: %v", sender.dms)
			}
			// The alert that arrived is tied to its work, in the chat it arrived in.
			var alerts []models.InternalWorkAlertMessage
			if err := db.DB.Where("tenant_id=? AND case_id=?", tenant, work.ID).Find(&alerts).Error; err != nil {
				t.Fatal(err)
			}
			switch {
			case !tc.wantSent || tc.wantOA+tc.wantPersonal == 0:
				if len(alerts) != 0 {
					t.Errorf("undelivered alert was linked: %+v", alerts)
				}
			case len(alerts) != 1:
				t.Errorf("linked alerts=%d, want 1", len(alerts))
			case tc.wantPersonal > 0:
				if got := alerts[0]; got.ChannelID != bot.ID || got.RecipientID != uid || got.MessageID != fmt.Sprint(1000+gatewaySent.Load()) {
					t.Errorf("personal alert link: %+v", got)
				}
			default:
				if got := alerts[0]; got.ChannelID != oa.ID || got.RecipientID != staff.ZaloUserID || got.MessageID != sender.messageID {
					t.Errorf("OA alert link: %+v", got)
				}
			}
			for channel, want := range map[string]int64{oa.ChannelType: tc.wantOA, bot.ChannelType: tc.wantPersonal} {
				var n int64
				if err := db.DB.Model(&models.NotificationLog{}).Where("tenant_id=? AND source=? AND channel_type=? AND body LIKE ?", tenant, "internal_work", channel, "%"+work.WorkRef+"%").Count(&n).Error; err != nil || n != want {
					t.Errorf("%s attempts=%d want=%d err=%v", channel, n, want, err)
				}
			}
		})
	}
}
