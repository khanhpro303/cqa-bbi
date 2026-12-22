package dropship

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// fakeSurface records what a registered surface was asked to deliver.
type fakeSurface struct {
	mu       sync.Mutex
	notReady error
	offline  map[string]bool
	readied  int
	sent     []NoticeTarget
	texts    []string
}

func (f *fakeSurface) ReadyGroups(_ context.Context, _ string, groups []NoticeTarget) map[string]bool {
	ready := map[string]bool{}
	for _, group := range groups {
		ready[group.CRMGroupID] = !f.offline[group.CRMGroupID]
	}
	return ready
}

func (f *fakeSurface) Ready(context.Context, NoticeTarget) error {
	f.readied++
	return f.notReady
}

func (f *fakeSurface) SendText(_ context.Context, to NoticeTarget, text string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent, f.texts = append(f.sent, to), append(f.texts, text)
	return "msg-" + to.DeliveryID[:8], nil
}

func (f *fakeSurface) SendImage(context.Context, NoticeTarget, []byte, string, string) (string, error) {
	return "", errors.New("unexpected image")
}

// Notices follow the group's surface, whichever channel it lives on, and a
// shipment with no group is still tracked: it just tells no one.
func TestNoticesFollowTheGroupSurfaceMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipShipment{}, &models.DropshipNotice{}, &models.Tenant{}, &models.Channel{},
		&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupOwner{}, &models.ZaloCustomer{}, &models.CachedCustomer{},
		&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	surface := &fakeSurface{}
	kind := "test_surface_" + uuid.NewString()[:8]
	RegisterGroupSurface(kind, surface)
	t.Cleanup(func() { RegisterGroupSurface(kind, nil) })

	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: kind, CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true}
	unknown := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "no_surface_" + kind, CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, Name: "Đại lý A", CustomerCode: "S300", ChannelID: channel.ID, ZaloGroupID: "chat-a"}
	hidden := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, Name: "Đại lý B", CustomerCode: "S301", ChannelID: unknown.ID, ZaloGroupID: "chat-b"}
	for _, record := range []any{&models.Tenant{ID: tenant, Name: "Công ty Mẫu", Slug: tenant, Settings: "{}"}, &channel, &unknown, &group, &hidden} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: dropshipAccountingSettingKey,
		ValuePlain: `{"enabled":true,"branch_field":"branch_id","branch_id":7}`}).Error; err != nil {
		t.Fatal(err)
	}

	// Groups on any registered surface are offered; others are not. The
	// surface says which ones it can reach now.
	groups, err := service.Groups(ctx, tenant)
	if err != nil || len(groups) != 1 || groups[0].ID != group.ID || groups[0].Surface != kind || !groups[0].DebtReady || !groups[0].Ready {
		t.Fatalf("groups = %+v, %v", groups, err)
	}
	surface.offline = map[string]bool{group.ID: true}
	if groups, _ := service.Groups(ctx, tenant); len(groups) != 1 || groups[0].Ready {
		t.Fatalf("an unreachable group = %+v", groups)
	}
	surface.offline = nil

	shipment := func(withGroup bool, debt string) models.DropshipShipment {
		row := models.DropshipShipment{
			ID: uuid.NewString(), TenantID: tenant, ConnectionID: uuid.NewString(), RequestID: uuid.NewString(),
			ClientRef: "DS" + strings.ToUpper(uuid.NewString()[:8]), Provider: "goship", OrderReference: "SO-" + uuid.NewString()[:8],
			CustomerCode: "S300", CreatedBy: uuid.NewString(), State: "created", CarrierCode: "GS" + uuid.NewString()[:6],
			Carrier: "ghn", DebtState: debt, Details: []byte("{}"),
		}
		if withGroup {
			row.CRMGroupID, row.ChannelID, row.ZaloGroupID = group.ID, channel.ID, group.ZaloGroupID
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	// noticeAt queues a notice whose group has been unreachable since then
	// (now: not unreachable yet).
	noticeAt := func(row models.DropshipShipment, kind string, since time.Time) models.DropshipNotice {
		job := models.DropshipNotice{ID: uuid.NewString(), ShipmentID: row.ID, Kind: kind, State: "queued", NextAttempt: time.Now().Add(-time.Second)}
		if time.Since(since) > time.Minute {
			job.UnreachableSince = &since
		}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		if err := service.sendNotice(ctx, job); err != nil {
			t.Fatal(err)
		}
		if err := db.Take(&job, "id = ?", job.ID).Error; err != nil {
			t.Fatal(err)
		}
		return job
	}
	notice := func(row models.DropshipShipment, kind string) models.DropshipNotice {
		return noticeAt(row, kind, time.Now())
	}

	// A grouped shipment is told on its surface, in the company's name.
	grouped := shipment(true, trackingOnly)
	job := notice(grouped, "tracking")
	if job.State != "sent" || len(surface.sent) != 1 || !strings.HasPrefix(job.MessageID, "msg-") {
		t.Fatalf("tracking notice = %+v, sent %d", job, len(surface.sent))
	}
	to := surface.sent[0]
	if to.CRMGroupID != group.ID || to.ZaloGroupID != "chat-a" || to.CustomerCode != "S300" || to.Priced ||
		!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(to.DeliveryID) {
		t.Fatalf("target = %+v", to)
	}
	if !strings.Contains(surface.texts[0], "Công ty Mẫu") || strings.Contains(surface.texts[0], "BBI") {
		t.Fatalf("notice text = %q", surface.texts[0])
	}
	setAccounting := func(enabled bool) {
		t.Helper()
		value := `{"enabled":false}`
		if enabled {
			value = `{"enabled":true,"branch_field":"branch_id","branch_id":7}`
		}
		if err := db.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).
			Update("value_plain", value).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenant, dropshipAccountingSettingKey).
		Update("value_plain", "{").Error; err != nil {
		t.Fatal(err)
	}
	pending := models.DropshipNotice{ID: uuid.NewString(), ShipmentID: shipment(true, "qr_queued").ID,
		Kind: "debt_text", State: "queued", NextAttempt: time.Now().Add(-time.Second)}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.sendNotice(ctx, pending); err == nil {
		t.Fatal("missing configuration error")
	}
	if err := db.Take(&pending, "id = ?", pending.ID).Error; err != nil || pending.State != "queued" || !pending.NextAttempt.After(time.Now()) {
		t.Fatalf("bad configuration did not defer the pending notice: %+v, %v", pending, err)
	}
	setAccounting(false)
	pausedDebt := shipment(true, "qr_queued")
	if job := notice(pausedDebt, "debt_text"); job.State != "queued" || job.UnreachableSince != nil || !job.NextAttempt.After(time.Now()) {
		t.Fatalf("disabled accounting consumed a debt notice: %+v", job)
	}
	if err := db.Take(&pausedDebt, "id = ?", pausedDebt.ID).Error; err != nil || pausedDebt.DebtState != "qr_queued" {
		t.Fatalf("disabled accounting changed debt state to %q: %v", pausedDebt.DebtState, err)
	}
	offTracking := shipment(false, trackingOnly)
	if job := notice(offTracking, "tracking"); job.State != "skipped" {
		t.Fatalf("disabled accounting blocked independent tracking processing: %+v", job)
	}
	setAccounting(true)

	// A surface that cannot reach the group yet makes the notice wait.
	surface.notReady = errors.New("account offline")
	job = notice(grouped, "delivery_started")
	if job.State != "queued" || !job.NextAttempt.After(time.Now()) || len(surface.sent) != 1 {
		t.Fatalf("not-ready notice = %+v", job)
	}
	// A notice that waited long for other reasons only starts counting when
	// its group first turns out unreachable.
	old := models.DropshipNotice{ID: uuid.NewString(), ShipmentID: grouped.ID, Kind: "delivery_return", State: "queued",
		NextAttempt: time.Now().Add(-time.Second), CreatedAt: time.Now().Add(-30 * time.Hour)}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.sendNotice(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := db.Take(&old, "id = ?", old.ID).Error; err != nil || old.State != "queued" || old.UnreachableSince == nil {
		t.Fatalf("an old notice on its first unreachable pass = %+v, %v", old, err)
	}

	// It stops waiting after a day: a status notice is dropped as stale and
	// a debt notice goes to staff.
	if job := noticeAt(grouped, "delivery_cancel", time.Now().Add(-25*time.Hour)); job.State != "skipped" {
		t.Fatalf("stale unreachable notice = %+v", job)
	}
	waiting := shipment(true, trackingOnly)
	if err := db.Model(&waiting).UpdateColumn("tracking_notice", "queued").Error; err != nil {
		t.Fatal(err)
	}
	if job := noticeAt(waiting, "tracking", time.Now().Add(-25*time.Hour)); job.State != "skipped" {
		t.Fatalf("stale tracking notice = %+v", job)
	}
	if err := db.Take(&waiting, "id = ?", waiting.ID).Error; err != nil || waiting.TrackingNotice != "skipped" {
		t.Fatalf("the shipment still shows its tracking notice as %q, %v", waiting.TrackingNotice, err)
	}
	owedLate := shipment(true, "qr_queued")
	if job := noticeAt(owedLate, "debt_text", time.Now().Add(-25*time.Hour)); job.State != "skipped" {
		t.Fatalf("stale unreachable debt notice = %+v", job)
	}
	if err := db.Take(&owedLate, "id = ?", owedLate.ID).Error; err != nil || owedLate.DebtState != "qr_recipient_review" {
		t.Fatalf("stale debt state = %q, %v", owedLate.DebtState, err)
	}
	surface.notReady = nil

	// A valid debt recipient can outlast a temporarily inactive channel or
	// unavailable surface. A mismatched customer remains blocked immediately.
	if err := db.Model(&channel).UpdateColumn("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	paused := shipment(true, "qr_queued")
	if job := notice(paused, "debt_text"); job.State != "queued" || job.UnreachableSince == nil || !job.NextAttempt.After(time.Now()) {
		t.Fatalf("debt notice during channel pause = %+v", job)
	}
	wrongCustomer := shipment(true, "qr_queued")
	if err := db.Model(&wrongCustomer).UpdateColumn("customer_code", "KH_KHAC").Error; err != nil {
		t.Fatal(err)
	}
	if job := notice(wrongCustomer, "debt_text"); job.State != "skipped" || job.UnreachableSince != nil {
		t.Fatalf("debt notice to wrong customer during channel pause = %+v", job)
	}
	if err := db.Model(&channel).UpdateColumn("is_active", true).Error; err != nil {
		t.Fatal(err)
	}
	RegisterGroupSurface(kind, nil)
	unregistered := shipment(true, "qr_queued")
	if job := notice(unregistered, "debt_text"); job.State != "queued" || job.UnreachableSince == nil || !job.NextAttempt.After(time.Now()) {
		t.Fatalf("debt notice with unavailable surface = %+v", job)
	}
	RegisterGroupSurface(kind, surface)

	// Money never goes to a group whose owner gets prices privately; that is
	// decided before the surface is asked.
	owner := models.ZaloCustomer{ID: uuid.NewString(), TenantID: tenant, Name: "Chủ đại lý", Status: "approved"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.CRMGroupOwner{GroupID: group.ID, ZaloCustomerID: owner.ID, TenantID: tenant}).Error; err != nil {
		t.Fatal(err)
	}
	asked := surface.readied
	hiding := shipment(true, "qr_queued")
	if job := notice(hiding, "debt_text"); job.State != "skipped" || surface.readied != asked {
		t.Fatalf("debt notice to a price-hiding group = %+v (surface asked %d times)", job, surface.readied-asked)
	}
	if err := db.Take(&hiding, "id = ?", hiding.ID).Error; err != nil || hiding.DebtState != "qr_recipient_review" {
		t.Fatalf("price-hiding debt state = %q, %v", hiding.DebtState, err)
	}

	// No group: status notices are skipped, a debt notice is held for staff.
	single := shipment(false, trackingOnly)
	if job := notice(single, "tracking"); job.State != "skipped" || len(surface.sent) != 1 {
		t.Fatalf("ungrouped tracking notice = %+v", job)
	}
	owed := shipment(false, "qr_queued")
	if job := notice(owed, "debt_text"); job.State != "skipped" {
		t.Fatalf("ungrouped debt notice = %+v", job)
	}
	if err := db.Take(&owed, "id = ?", owed.ID).Error; err != nil || owed.DebtState != "qr_recipient_review" || len(surface.sent) != 1 {
		t.Fatalf("ungrouped debt state = %q, %v", owed.DebtState, err)
	}

	// Once its surface is gone, a group's notices wait instead of failing.
	RegisterGroupSurface(kind, nil)
	if job := notice(grouped, "delivery_done"); job.State != "queued" || len(surface.sent) != 1 {
		t.Fatalf("notice without a surface = %+v", job)
	}

	// A billed booking needs a code the company knows: its customer list or
	// a CRM group. Staff find it by code or name.
	if err := db.Create(&models.CachedCustomer{ID: uuid.NewString(), TenantID: tenant, MA: "KH_77", HO_VA_TEN: "Cửa hàng Bảy"}).Error; err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]bool{"S300": true, " KH_77 ": true, "KH-77": false, "S30": false, "s300": false, "kh_77": false, "": false} {
		if known, err := knownCustomer(db, tenant, code); err != nil || known != want {
			t.Errorf("knownCustomer(%q) = %v, %v", code, known, err)
		}
	}
	if found, err := service.Customers(ctx, tenant, "bảy"); err != nil || len(found) != 1 || found[0].Code != "KH_77" || found[0].Name != "Cửa hàng Bảy" {
		t.Fatalf("search by name = %+v, %v", found, err)
	}
	// Every CRM group's code counts, whatever channel the group is on.
	if found, _ := service.Customers(ctx, tenant, "S30"); len(found) != 2 || found[0].Code != "S300" || found[1].Code != "S301" {
		t.Fatalf("search by code = %+v", found)
	}
	if found, _ := service.Customers(ctx, tenant, "KH_"); len(found) != 1 {
		t.Fatalf("an underscore is a character, not a wildcard: %+v", found)
	}
	if found, _ := service.Customers(ctx, tenant, "%"); len(found) != 0 {
		t.Fatalf("a percent sign matched %+v", found)
	}
}
