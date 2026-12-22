package workers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A protected OA order edit re-reads the order on Cloudify before Commit.
// That read takes seconds, so the group authority is checked again before
// anything it returned is answered: a group that no longer admits the sender
// gets no reply, not "the order changed".
func TestOAOrderDraftRechecksAuthorityAfterRevisionReadMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	if err := testDB.AutoMigrate(&models.ZaloCustomer{}, &models.ZaloCustomerCode{}, &models.CRMGroupCustomer{},
		&models.ZaloWhitelist{}, &models.CRMGroupEmployee{}, &models.ERPEndpoint{}, &models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})

	now := time.Now()
	tenant, code := pkg.NewUUID(), "S"+strconv.FormatInt(now.UnixNano()%1_000_000, 10)
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8],
		Name: "OA", IsActive: true, AutoReplyEnabled: true, Metadata: "{}", CredentialsEncrypted: []byte("x"), CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "group-" + tenant[:8],
		Name: "Customer", CustomerCode: code, CreatedAt: now, UpdatedAt: now}
	sender := "sender-" + tenant[:8]

	// While a read is in flight, staff may add a code to the group in CRM.
	var reads atomic.Int32
	var changeGroup atomic.Bool
	erp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			reads.Add(1)
			if changeGroup.Load() {
				if err := testDB.Create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID,
					CustomerCode: "OTHER", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
					t.Error(err)
				}
			}
			// The order was edited on Cloudify since the draft: a new revision.
			fmt.Fprint(w, `{"code":200,"data":[{"id":7,"SO_DON_HANG":"DH7","GHI_CHU":"edited"}]}`)
		default:
			t.Errorf("unexpected ERP request %s %s", r.Method, r.URL.Path)
		}
	}))
	t.Cleanup(erp.Close)

	rows := []any{
		&models.Tenant{ID: tenant, Name: "Tenant", Slug: "tenant-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&channel, &group,
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_integration_active", ValuePlain: "true"},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: agentswitch.SettingKey, ValuePlain: "true"},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_api_url", ValuePlain: erp.URL},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_api_username", ValuePlain: "bot"},
		&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "erp_api_password", ValuePlain: "secret"},
		&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID, CustomerCode: code, IsPrimary: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, resource := range []string{orderactions.ResourceOrderCreate, orderactions.ResourceOrderUpdate} {
		rows = append(rows, &models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: group.ID,
			Resource: resource, IsEnabled: true, ScopeType: "own", CreatedAt: now, UpdatedAt: now})
	}
	for _, row := range rows {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	// Replies go out through the Zalo OA API; everything else (Cloudify) is real HTTP.
	var sent []string
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "openapi.zalo.me" {
			return previousTransport.RoundTrip(r)
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, string(body))
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"m1"}}`))}, nil
	})
	adapter := channels.NewZaloOAAdapter(channels.ZaloOACredentials{AccessToken: "access"})
	var noteErr error
	mayConfirmNote := func(context.Context, string) (bool, error) { return noteErr == nil, noteErr }

	confirm := func(label string) (*models.OrderAction, bool, error) {
		t.Helper()
		workKey := "oa-draft-revision:" + pkg.NewUUID()
		draft := models.OrderAction{ID: pkg.NewUUID(), TenantID: tenant, Kind: orderactions.KindUpdate, Status: orderactions.StatusPending,
			AgentType: "public", WorkKey: workKey, ChannelID: channel.ID, ZaloUserID: sender, ZaloGroupID: group.ZaloGroupID,
			CustomerCode: code, OrderCode: "DH7-" + label, Payload: `{"_cqa_oa_order_note_revision":"draft-time"}`,
			Summary: "Sửa ghi chú đơn", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}
		if err := testDB.Create(&draft).Error; err != nil {
			t.Fatal(err)
		}
		payload := ZaloWebhookPayload{EventName: "user_send_group_text", SignatureVerified: true,
			Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10)}
		payload.Sender.ID, payload.Recipient.ID = sender, group.ZaloGroupID
		payload.Message.MsgID, payload.Message.Text = "msg-"+label, "ok"
		arrival, err := engine.ResolveZaloGroupAccess(t.Context(), channel, group.ZaloGroupID, sender)
		if err != nil || !arrival.Allowed {
			t.Fatalf("%s: arrival access %+v %v", label, arrival, err)
		}
		handled, err := handleOrderDraftReply(t.Context(), &config.Config{}, adapter, tenant, workKey, group.ZaloGroupID,
			payload, channel, arrival, mayConfirmNote, nil)
		var after models.OrderAction
		if err := testDB.Take(&after, "id = ?", draft.ID).Error; err != nil {
			t.Fatal(err)
		}
		return &after, handled, err
	}

	// The harness reaches the branch: an unchanged group hears the order changed.
	draft, handled, err := confirm("unchanged")
	if !handled || err != nil || reads.Load() != 1 || draft.Status != orderactions.StatusDeclined ||
		len(sent) != 1 || !strings.Contains(sent[0], "thông tin đơn đã thay đổi") {
		t.Fatalf("unchanged group: handled=%v err=%v reads=%d status=%s sent=%q", handled, err, reads.Load(), draft.Status, sent)
	}
	// An ERP grant that cannot be read is not a refusal: the draft stays
	// pending for the next confirmation and nothing is read from Cloudify.
	noteErr = errors.New("db down")
	draft, handled, err = confirm("unreadable")
	if !handled || err != nil || reads.Load() != 1 || draft.Status != orderactions.StatusPending ||
		len(sent) != 2 || !strings.Contains(sent[1], "Chưa kết nối được hệ thống ERP") {
		t.Fatalf("unreadable grant: handled=%v err=%v reads=%d status=%s sent=%q", handled, err, reads.Load(), draft.Status, sent)
	}
	noteErr = nil
	// The group changes during the read: nothing read is answered.
	changeGroup.Store(true)
	draft, handled, err = confirm("changed")
	if !handled || err != nil || reads.Load() != 2 || draft.Status != orderactions.StatusDeclined || len(sent) != 2 {
		t.Fatalf("changed group: handled=%v err=%v reads=%d status=%s sent=%q", handled, err, reads.Load(), draft.Status, sent)
	}
}
