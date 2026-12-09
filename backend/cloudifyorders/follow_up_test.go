package cloudifyorders

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestFollowUpConfigCoversAllCloudifyTriggers(t *testing.T) {
	for _, trigger := range []string{KindCreated, KindOrderApproved, KindOrderPacked, KindStatusChanged, KindUpdated,
		KindDeliveryStarted, KindDeliveryCompleted, KindDeliveryStatus} {
		cfg := models.CampaignFollowUpConfig{Trigger: trigger, Days: 2, Time: "09:00"}
		if err := ValidateFollowUpConfig(&cfg, "Anh/chị đã nhận được đầy đủ hàng hoá của đơn {ma_don} chưa ạ?"); err != nil {
			t.Fatalf("%s not supported: %v", trigger, err)
		}
		if !followUpMatches(cfg, models.CloudifyOrderEvent{Kind: trigger, PrevStatus: "1", Status: "2"}) {
			t.Fatalf("%s did not match its event", trigger)
		}
	}
	cfg := models.CampaignFollowUpConfig{Trigger: KindDeliveryStatus, Days: 2, Time: "09:00", FromStatus: "DANG_GIAO", ToStatus: "DA_GIAO"}
	row := models.CloudifyOrderEvent{Kind: KindDeliveryStatus, PrevStatus: "Đang giao", Status: "DA_GIAO"}
	if err := ValidateFollowUpConfig(&cfg, "Đơn {ma_don}, bảng {so_bang_ke}"); err != nil || !followUpMatches(cfg, row) {
		t.Fatalf("delivery status filters: %v", err)
	}
	row.Status = "KHONG_THANH_CONG"
	if followUpMatches(cfg, row) {
		t.Fatal("delivery failure matched delivered filter")
	}
	cfg = models.CampaignFollowUpConfig{Trigger: KindStatusChanged, Days: 2, Time: "09:00", ToStatus: "2"}
	if !followUpMatches(cfg, models.CloudifyOrderEvent{Kind: KindStatusChanged, PrevStatus: "1", Status: "Hoàn thành"}) ||
		followUpMatches(cfg, models.CloudifyOrderEvent{Kind: KindStatusChanged, PrevStatus: "2", Status: "Hoàn thành"}) {
		t.Fatal("order transitions must compare canonical statuses")
	}
	if err := ValidateFollowUpConfig(&cfg, "Đơn {ma_don}, bảng {so_bang_ke}"); err == nil {
		t.Fatal("template accepted a delivery-only variable for an order trigger")
	}
	for _, invalid := range []string{"9:00", "24:00", "09:60", "09:00:00"} {
		cfg.Time = invalid
		if err := ValidateFollowUpConfig(&cfg, "{ma_don}"); err == nil {
			t.Fatalf("invalid clock accepted: %q", invalid)
		}
	}

	cfg.Time = "09:00"
	observed := time.Date(2026, 12, 9, 23, 50, 0, 0, vietnamTime)
	want := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	if got := followUpDueAt(cfg, observed); !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFollowUpDeliveryCompletionSchedulesAndSendsOnce(t *testing.T) {
	db := testDatabase(t)
	if err := db.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignFollowUpEvent{},
		&models.CampaignFollowUpDelivery{}, &models.CachedCustomer{}, &models.Channel{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	const tenant = "dealer"
	if err := db.Create(&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	const order = "DHWS606343"
	const date = "2026-12-09 07:00:00"
	const text = "Anh/chị đã nhận được đầy đủ hàng hoá của đơn DHWS606343 chưa ạ?"
	observed := time.Date(2026, 12, 9, 15, 20, 0, 0, vietnamTime).UTC()
	activeSince := observed.Add(-time.Hour)
	if err := db.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, ERP_ID: 42, MA: "S062 - Shop"}).Error; err != nil {
		t.Fatal(err)
	}

	for _, lane := range []struct{ channel, kind, group string }{
		{"oa", "zalo_oa", "oa-client"}, {"personal", "personal_zalo_import", "personal-client"},
		{"internbot", "personal_zalo_import", "internbot-client"},
	} {
		ch := models.Channel{ID: lane.channel, TenantID: tenant, ChannelType: lane.kind, ExternalID: lane.channel, IsActive: true, CredentialsEncrypted: []byte("local-test-fixture"), Metadata: "{}"}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
		g := models.CRMGroup{ID: lane.group, TenantID: tenant, ChannelID: lane.channel, ZaloGroupID: lane.group, Name: lane.group, CustomerCode: "S062 - Shop"}
		if err := db.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
		campaign := models.Campaign{ID: lane.channel + "-campaign", TenantID: tenant, ChannelID: lane.channel, Status: "active",
			MessageText: "Anh/chị đã nhận được đầy đủ hàng hoá của đơn {ma_don} chưa ạ?",
			FollowUp:    &models.CampaignFollowUpConfig{Trigger: KindDeliveryCompleted, Days: 2, Time: "09:00", ActiveSince: &activeSince}}
		if err := db.Create(&campaign).Error; err != nil {
			t.Fatal(err)
		}
	}
	setSetting(t, db, tenant, KeyDeliveryWatchEnabled, "true")
	setSetting(t, db, tenant, KeyDeliveryNotifyEnabled, "false")
	setSetting(t, db, tenant, KeyDeliveryEndpoint, "giao_hang_bang_ke/search")

	first := deliveryLine(1, "PX01", order, "S062 - Shop", 42, date)
	other := deliveryLine(2, "PX02", "DHWS606344", "S062 - Shop", 42, date)
	otherFailed := deliveryLine(3, "PX03", "DHWS606344", "S062 - Shop", 42, date)
	otherFailed["TRANG_THAI"] = "KHONG_THANH_CONG"
	completed := deliveryList(11, "BKGH1", date, first, other, otherFailed)
	open := deliveryList(11, "BKGH1", date, first, other, otherFailed)
	open["TRANG_THAI"] = "DANG_GIAO"
	second := deliveryLine(4, "PX04", order, "S062 - Shop", 42, date)
	pending := deliveryList(12, "BKGH2", date, second)
	pending["TRANG_THAI"] = "DANG_GIAO"
	finished := deliveryList(12, "BKGH2", date, second)

	var state atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/web/session/authenticate":
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "test-follow-up"})
			fmt.Fprint(w, `{"result":{"uid":1}}`)
		case "/rest_api/private/saorders/search":
			fmt.Fprint(w, `[{"id":9001,"SO_DON_HANG":"DHWS606343","TRANG_THAI":"2","MA_KHACH_HANG":[42,"S062 - Shop"],"NGAY_LAP":"2026-12-08"}]`)
		case "/rest_api/private/giao_hang_bang_ke/search":
			rows := []map[string]any{completed, pending}
			if state.Load() > 0 {
				rows[1] = finished
			}
			_ = json.NewEncoder(w).Encode(rows)
		case "/web/dataset/call_kw":
			fmt.Fprint(w, `{"result":[]}`) // This fixture already includes order references.
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(server.Close)
	setSetting(t, db, tenant, "erp_api_url", server.URL)
	setSetting(t, db, tenant, "erp_api_db", "test-follow-up")
	setSetting(t, db, tenant, "erp_api_username", "test-user")
	setSetting(t, db, tenant, "erp_api_password", "local-fixture")
	importRows := func(rows []map[string]any, seed bool, at time.Time) IngestResult {
		t.Helper()
		result, err := IngestDeliveries(ctx, db, tenant, rows, SourcePoll, DiffOptions{Seeding: seed}, at)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if got := importRows([]map[string]any{open, pending}, true, observed.Add(-time.Minute)); len(got.Events) != 0 {
		t.Fatalf("baseline scheduled follow-ups: %+v", got.Events)
	}
	got := importRows([]map[string]any{completed, pending}, false, observed)
	if len(got.Events) != 1 || got.Events[0].Kind != KindDeliveryCompleted || got.Events[0].OrderCode != order {
		t.Fatalf("wrong completion event: %+v", got.Events)
	}
	importRows([]map[string]any{completed, pending}, false, observed.Add(time.Second))

	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, customerMA: "S062 - Shop", targets: []InternbotDraftRecipient{
		{ChannelID: "personal", GroupID: "personal-client", CustomerDelivery: true}, {ChannelID: "internbot", GroupID: "supervisors"},
	}}}
	runner := NewFollowUpRunner(db, "", personal)
	var oa []string
	addOA := func(runner *FollowUpRunner) {
		runner.send = func(ctx context.Context, channel models.Channel, job models.CampaignFollowUpDelivery, message string, at time.Time) (string, string, error) {
			if channel.ChannelType != "zalo_oa" {
				return runner.sendNotice(ctx, channel, job, message, at)
			}
			if job.ZaloGroupID != "oa-client" || job.OrderID != 9001 {
				t.Fatalf("invalid OA target: %+v", job)
			}
			oa = append(oa, message)
			return followUpSent, "oa-msg-1", nil
		}
	}
	addOA(runner)
	tick := func(at time.Time) {
		t.Helper()
		if err := runner.tick(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	due := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	tick(observed.Add(time.Minute))
	tick(due.Add(-time.Second))
	var jobs []models.CampaignFollowUpDelivery
	if err := db.Order("channel_id").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || len(oa)+len(personal.notices) != 0 {
		t.Fatalf("jobs=%d, OA=%d, personal=%d", len(jobs), len(oa), len(personal.notices))
	}
	for _, job := range jobs {
		if !job.DueAt.Equal(due) || job.Status != followUpPending || job.OrderCode != order {
			t.Fatalf("bad job %+v", job)
		}
	}
	tick(due)
	if len(oa)+len(personal.notices) != 0 {
		t.Fatal("customer was asked before the remaining shipment was delivered")
	}

	state.Store(1)
	importRows([]map[string]any{completed, finished}, false, due.Add(time.Minute))
	// A fresh runner must pick up stored jobs and consume each only once even
	// when the same order has another manifest completion event.
	runner = NewFollowUpRunner(db, "", personal)
	addOA(runner)
	tick(due.Add(followUpRetry))
	tick(due.Add(followUpRetry + time.Minute))
	if len(oa) != 1 || oa[0] != text || len(personal.notices) != 2 {
		t.Fatalf("OA=%v personal=%+v", oa, personal.notices)
	}
	for _, notice := range personal.notices {
		switch notice.group {
		case "personal-client":
			if notice.text != text {
				t.Fatalf("wrong customer notice: %q", notice.text)
			}
		case "supervisors":
			if !strings.HasPrefix(notice.text, "[Internbot] BẢN NHÁP") || !strings.HasSuffix(notice.text, text) {
				t.Fatalf("wrong draft: %q", notice.text)
			}
		default:
			t.Fatalf("unexpected personal destination %q", notice.group)
		}
	}
	jobs = nil
	if err := db.Order("channel_id").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].Status != followUpDrafted || jobs[1].Status != followUpSent || jobs[1].OutboundMessageID != "oa-msg-1" || jobs[2].Status != followUpSent {
		t.Fatalf("unexpected completed deliveries: %+v", jobs)
	}
}
