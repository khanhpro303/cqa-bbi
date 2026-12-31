package dropship

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// identityFixture is one tenant with two customers, three notice groups and
// two staff members, on a MySQL database (CQA_DROPSHIP_TEST_MYSQL_DSN).
type identityFixture struct {
	t                    *testing.T
	db                   *gorm.DB
	service              *Service
	tenant               string
	alice, bob           string // staff user ids
	solo, shared, second models.CRMGroup
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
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
	if err := db.AutoMigrate(&models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipShipmentEvent{}, &models.DropshipNotice{},
		&models.DropshipVoucherJob{}, &models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupOwner{}, &models.ZaloCustomer{}, &models.CachedCustomer{}, &models.AppSetting{}, &models.User{}, &models.UserTenant{}, &models.ZaloWhitelist{},
		&models.CloudifyOrderSnapshot{}, &models.CloudifyOrderEvent{}, &models.CloudifyOrderExportSnapshot{}, &models.CloudifyDeliverySnapshot{}); err != nil {
		t.Fatal(err)
	}
	f := &identityFixture{t: t, db: db, service: New(db, uuid.NewString()[:32]), tenant: uuid.NewString(),
		alice: uuid.NewString(), bob: uuid.NewString()}
	channel := models.Channel{ID: uuid.NewString(), TenantID: f.tenant, ChannelType: "zalo_oa", CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true}
	f.solo = models.CRMGroup{ID: uuid.NewString(), TenantID: f.tenant, Name: "Nhóm KH1", CustomerCode: "KH1", ChannelID: channel.ID, ZaloGroupID: "zg-1"}
	f.shared = models.CRMGroup{ID: uuid.NewString(), TenantID: f.tenant, Name: "Nhóm chung", CustomerCode: "KH2", ChannelID: channel.ID, ZaloGroupID: "zg-2"}
	f.second = models.CRMGroup{ID: uuid.NewString(), TenantID: f.tenant, Name: "Nhóm KH2 phụ", CustomerCode: "KH2", ChannelID: channel.ID, ZaloGroupID: "zg-3"}
	records := []any{
		&models.Tenant{ID: f.tenant, Name: "Kho thử", Slug: f.tenant, Settings: "{}"}, &channel, &f.solo, &f.shared, &f.second,
		&models.User{ID: f.alice, Email: f.alice + "@example.test", Name: "Alice", CreatedAt: time.Now()},
		&models.User{ID: f.bob, Email: f.bob + "@example.test", CreatedAt: time.Now()},
		&models.UserTenant{UserID: f.alice, TenantID: f.tenant, Role: "member"},
		&models.UserTenant{UserID: f.bob, TenantID: f.tenant, Role: "member"},
		&models.CachedCustomer{ID: uuid.NewString(), TenantID: f.tenant, MA: "KH1", HO_VA_TEN: "Shop Một"},
		&models.CachedCustomer{ID: uuid.NewString(), TenantID: f.tenant, MA: "KH2", HO_VA_TEN: "Shop Hai"},
	}
	for _, record := range records {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// order saves a Cloudify order of customer ma, made `age` ago.
func (f *identityFixture) order(code, ma string, age time.Duration, status string) {
	f.t.Helper()
	now := time.Now()
	if err := f.db.Create(&models.CloudifyOrderSnapshot{TenantID: f.tenant, OrderID: now.UnixNano() % 1e9, OrderCode: code, CustomerCode: ma,
		CustomerERPLabel: ma, Status: status, OrderDate: now.Add(-age).In(time.FixedZone("ICT", 7*3600)).Format("2006-01-02 15:04:05"),
		Fingerprint: strings.Repeat("0", 64), FirstSeenAt: now, UpdatedAt: now}).Error; err != nil {
		f.t.Fatal(err)
	}
}

// parcel saves a shipment; carrier parcels wait for an assignment.
func (f *identityFixture) parcel(origin, reference string, edit func(*models.DropshipShipment)) models.DropshipShipment {
	f.t.Helper()
	id := uuid.NewString()
	row := models.DropshipShipment{
		ID: id, TenantID: f.tenant, ConnectionID: uuid.NewString(), RequestID: id, ClientRef: "RX" + strings.ToUpper(strings.ReplaceAll(id, "-", "")[:24]),
		Origin: origin, Provider: "goship", OrderReference: "EXT-" + id, CarrierReference: reference, CarrierCode: "GS" + strings.ToUpper(id[:8]),
		CarrierStatus: "900", Carrier: "ghn", TrackingCode: "GHN" + strings.ToUpper(id[:6]), State: "created", DebtState: awaitingIdentity,
	}
	if origin != carrierOrigin {
		row.DebtState, row.CreatedBy = trackingOnly, f.alice
	}
	if edit != nil {
		edit(&row)
	}
	if err := f.db.Create(&row).Error; err != nil {
		f.t.Fatal(err)
	}
	return row
}

func (f *identityFixture) reload(id string) models.DropshipShipment {
	f.t.Helper()
	var row models.DropshipShipment
	if err := f.db.Where("id = ?", id).Take(&row).Error; err != nil {
		f.t.Fatal(err)
	}
	return row
}

func (f *identityFixture) notice(id, kind string) models.DropshipNotice {
	f.t.Helper()
	var job models.DropshipNotice
	f.db.Where("shipment_id = ? AND kind = ?", id, kind).Take(&job)
	return job
}

func TestShipmentListFiltersAndNamesMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	booked := f.parcel("cqa", "", func(row *models.DropshipShipment) {
		row.CustomerCode, row.CRMGroupID = "KH1", f.solo.ID
	})
	now := time.Now()
	assigned := f.parcel(carrierOrigin, "DH-F1", func(row *models.DropshipShipment) {
		row.CustomerCode, row.CRMGroupID, row.AssignedAt, row.AssignedBy, row.DebtState = "KH2", f.shared.ID, &now, f.bob, trackingOnly
	})
	auto := f.parcel(carrierOrigin, "DH-F2", func(row *models.DropshipShipment) {
		row.CustomerCode, row.AssignedAt, row.AssignedBy, row.DebtState = "KH1", &now, assignedByAuto, trackingOnly
	})
	waiting := f.parcel(carrierOrigin, "DH-F3", nil)

	ids := func(filter ShipmentFilter) []string {
		t.Helper()
		rows, err := f.service.Find(ctx, f.tenant, filter)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, row := range rows {
			out = append(out, row.ID)
		}
		return out
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for _, id := range want {
			found := false
			for _, item := range got {
				found = found || item == id
			}
			if !found {
				return false
			}
		}
		return true
	}
	if got := ids(ShipmentFilter{Customer: "KH1"}); !same(got, booked.ID, auto.ID) {
		t.Fatalf("customer KH1 = %v", got)
	}
	if got := ids(ShipmentFilter{Customer: noCustomer}); !same(got, waiting.ID) {
		t.Fatalf("unassigned = %v", got)
	}
	if got := ids(ShipmentFilter{Group: f.shared.ID}); !same(got, assigned.ID) {
		t.Fatalf("group = %v", got)
	}
	if got := ids(ShipmentFilter{Staff: f.alice}); !same(got, booked.ID) {
		t.Fatalf("staff alice = %v", got)
	}
	if got := ids(ShipmentFilter{Staff: f.bob, Reference: "DH-F1"}); !same(got, assigned.ID) {
		t.Fatalf("staff bob with reference = %v", got)
	}
	if _, err := f.service.Find(ctx, f.tenant, ShipmentFilter{Group: "not-a-uuid"}); !errors.Is(err, errInvalid) {
		t.Fatalf("bad group id err = %v", err)
	}

	views, err := f.service.Views(ctx, f.tenant, []models.DropshipShipment{f.reload(booked.ID), f.reload(assigned.ID), f.reload(auto.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if views[0].CreatedByName != "Alice" || views[0].GroupName != "Nhóm KH1" {
		t.Fatalf("booked view = %+v", views[0])
	}
	if views[1].AssignedByName != f.bob+"@example.test" || views[1].GroupName != "Nhóm chung" || views[1].AssignedVia != "" || !views[1].Replaceable {
		t.Fatalf("assigned view = %+v", views[1])
	}
	if views[2].AssignedVia != assignedByAuto || views[2].AssignedByName != "" || views[2].GroupName != "" {
		t.Fatalf("auto view = %+v", views[2])
	}

	options, err := f.service.ListFilters(ctx, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, option := range options.Customers {
		counts[option.Value] = option.Count
	}
	if counts["KH1"] != 2 || counts["KH2"] != 1 || counts[noCustomer] != 1 {
		t.Fatalf("customer options = %+v", options.Customers)
	}
	staff := map[string]string{}
	for _, option := range options.Staff {
		staff[option.Value] = option.Label
	}
	if len(options.Groups) != 2 || options.Groups[0].Label != "Nhóm chung" || len(staff) != 2 ||
		staff[f.alice] != "Alice" || staff[f.bob] != f.bob+"@example.test" {
		t.Fatalf("group/staff options = %+v %+v", options.Groups, options.Staff)
	}
}

func TestAutoIdentityMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	f.order("DH-AUTO-1", "KH1", time.Hour, "1")
	f.order("DH-AUTO-2", "KH2", time.Hour, "1")
	f.order("DH-AUTO-OLD", "KH1", 60*24*time.Hour, "1")
	f.order("DH-AUTO-X", "KH1", time.Hour, "3")

	run := func(row models.DropshipShipment) models.DropshipNotice {
		t.Helper()
		if err := queueNotice(f.db, row.ID, autoIdentityJob); err != nil {
			t.Fatal(err)
		}
		job := f.notice(row.ID, autoIdentityJob)
		if err := f.service.runAutoIdentity(ctx, job); err != nil {
			t.Fatal(err)
		}
		return f.notice(row.ID, autoIdentityJob)
	}

	one := f.parcel(carrierOrigin, "DH-AUTO-1", nil)
	if job := run(one); job.State != "sent" {
		t.Fatalf("one group: job = %+v", job)
	}
	got := f.reload(one.ID)
	if got.CustomerCode != "KH1" || got.CRMGroupID != f.solo.ID || got.OrderCode != "DH-AUTO-1" || got.AssignedBy != assignedByAuto ||
		got.BillShipping || got.DebtState != trackingOnly || got.TrackingNotice != "queued" {
		t.Fatalf("auto-assigned row = %+v", got)
	}
	if f.notice(one.ID, "tracking").State != "queued" {
		t.Fatal("the group should hear about an auto-assigned parcel")
	}

	for _, test := range []struct{ reference, reason string }{
		{"DH-AUTO-2", "several_groups"},
		{"DH-AUTO-OLD", "order_not_recent"},
		{"DH-AUTO-X", "order_cancelled"},
	} {
		row := f.parcel(carrierOrigin, test.reference, nil)
		if job := run(row); job.State != "skipped" || job.MessageID != test.reason {
			t.Fatalf("%s: job = %+v", test.reference, job)
		}
		if f.reload(row.ID).AssignedAt != nil {
			t.Fatalf("%s should wait for staff", test.reference)
		}
	}
	// CQA learned of the parcel late (the sync read it back): its carrier
	// events date it, and an order made since cannot be its order.
	f.order("DH-AUTO-LATE", "KH1", time.Hour, "1")
	late := f.parcel(carrierOrigin, "DH-AUTO-LATE", nil)
	if err := f.db.Create(&models.DropshipShipmentEvent{ID: uuid.NewString(), TenantID: f.tenant, ShipmentID: late.ID, Key: "900-old",
		At: time.Now().Add(-10 * 24 * time.Hour), Code: "900", Source: "lookup"}).Error; err != nil {
		t.Fatal(err)
	}
	if job := run(late); job.State != "skipped" || job.MessageID != "order_not_recent" {
		t.Fatalf("late parcel: job = %+v", job)
	}
	// Cloudify may learn the order later: asked again, not given up.
	unknown := f.parcel(carrierOrigin, "DH-AUTO-LATER", nil)
	if job := run(unknown); job.State != "queued" || job.MessageID != "order_unknown" || !job.NextAttempt.After(time.Now().Add(5*time.Minute)) {
		t.Fatalf("unknown order: job = %+v", job)
	}
	// Staff assigned it meanwhile: the attempt stops.
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, unknown.ID, IdentityInput{CustomerCode: "KH1"}); err != nil {
		t.Fatal(err)
	}
	f.db.Model(&models.DropshipNotice{}).Where("shipment_id = ? AND kind = ?", unknown.ID, autoIdentityJob).Update("next_attempt", time.Now())
	if err := f.service.runAutoIdentity(ctx, f.notice(unknown.ID, autoIdentityJob)); err != nil {
		t.Fatal(err)
	}
	if job := f.notice(unknown.ID, autoIdentityJob); job.State != "skipped" || f.reload(unknown.ID).AssignedBy != f.alice {
		t.Fatalf("staff assignment overridden: %+v", job)
	}
}

func TestReplaceIdentityMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	f.order("DH-R1", "KH2", time.Hour, "1")
	row := f.parcel(carrierOrigin, "", nil)
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, row.ID, IdentityInput{CustomerCode: "KH1"}); err != nil {
		t.Fatal(err)
	}
	f.db.Model(&models.DropshipNotice{}).Where("shipment_id = ? AND kind = ?", row.ID, "tracking").Update("state", "sent")
	f.db.Create(&models.DropshipNotice{ID: uuid.NewString(), ShipmentID: row.ID, Kind: "delivered", State: "queued", NextAttempt: time.Now().Add(time.Hour)})
	sentToOld, waiting := f.notice(row.ID, "tracking"), f.notice(row.ID, "delivered")

	// A version the caller did not check is refused.
	stale := f.reload(row.ID).Version + 7
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH2", CRMGroupID: f.shared.ID, ExpectVersion: &stale}); !errors.Is(err, errState) {
		t.Fatalf("stale version err = %v", err)
	}
	// Wrong customer: the right one, its order and its group.
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH2", CRMGroupID: f.shared.ID, OrderCode: "DH-R1"}); err != nil {
		t.Fatal(err)
	}
	got := f.reload(row.ID)
	if got.CustomerCode != "KH2" || got.CRMGroupID != f.shared.ID || got.ZaloGroupID != "zg-2" || got.OrderCode != "DH-R1" || got.AssignedBy != f.bob {
		t.Fatalf("replaced row = %+v", got)
	}
	// The new group hears about the parcel and gets what was still waiting,
	// each as a new delivery: the old group's must not stand in for it.
	tracking, delivered := f.notice(row.ID, "tracking"), f.notice(row.ID, "delivered")
	if tracking.State != "queued" || tracking.ID == sentToOld.ID || delivered.State != "queued" || delivered.ID == waiting.ID {
		t.Fatalf("readdressed notices: tracking %+v delivered %+v", tracking, delivered)
	}
	// Only the order changes, the group stays: the group is not told twice.
	f.order("DH-R2", "KH2", time.Hour, "1")
	f.db.Model(&models.DropshipNotice{}).Where("id = ?", tracking.ID).Update("state", "sent")
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH2", CRMGroupID: f.shared.ID, OrderCode: "DH-R2"}); err != nil {
		t.Fatal(err)
	}
	if got := f.reload(row.ID); got.OrderCode != "DH-R2" || f.notice(row.ID, "tracking").State != "sent" || f.notice(row.ID, "delivered").ID != delivered.ID {
		t.Fatalf("order-only correction resent notices: %+v", got)
	}
	// Same customer, several groups and none named: staff must choose.
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH2"}); !errors.Is(err, errIdentityChoice) {
		t.Fatalf("ambiguous group err = %v", err)
	}
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH1", BillShipping: true}); !errors.Is(err, errInvalid) {
		t.Fatalf("billing on a correction err = %v", err)
	}
	// Once money moved, the assignment stays.
	f.db.Model(&models.DropshipShipment{}).Where("id = ?", row.ID).Updates(map[string]any{"bill_shipping": true, "debt_state": "awaiting_fee"})
	if _, err := f.service.ReplaceIdentity(ctx, f.tenant, f.bob, row.ID, IdentityInput{CustomerCode: "KH1"}); !errors.Is(err, errState) {
		t.Fatalf("billed parcel err = %v", err)
	}

	// A parcel assigned without a group gets one on completion.
	plain := f.parcel(carrierOrigin, "", nil)
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, plain.ID, IdentityInput{CustomerCode: "KH9"}); err != nil {
		t.Fatal(err)
	}
	f.db.Create(&models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: f.tenant, GroupID: f.solo.ID, CustomerCode: "KH9", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, plain.ID, IdentityInput{CustomerCode: "KH9", CRMGroupID: f.solo.ID}); err != nil {
		t.Fatal(err)
	}
	if got := f.reload(plain.ID); got.CRMGroupID != f.solo.ID || got.TrackingNotice != "queued" || f.notice(plain.ID, "tracking").State != "queued" {
		t.Fatalf("completed group = %+v", got)
	}
}

func TestAssignForAgentMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	f.order("DH-AI-1", "KH1", time.Hour, "1")
	onlyKH1 := func(code string) bool { return strings.EqualFold(code, "KH1") }

	row := f.parcel(carrierOrigin, "DH-AI-1", nil)
	// The order names the customer; a staff member scoped to KH2 may not.
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{}, AgentAssignment{Code: row.CarrierCode, OrderCode: "DH-AI-1",
		MayActFor: func(code string) bool { return code == "KH2" }}); !errors.Is(err, errAgentScope) {
		t.Fatalf("out of scope err = %v", err)
	}
	done, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{}, AgentAssignment{Code: row.TrackingCode, OrderCode: "DH-AI-1", MayActFor: onlyKH1})
	if err != nil || done.Action != "assigned" || done.View.CustomerCode != "KH1" || done.View.GroupName != "Nhóm KH1" || done.View.AssignedVia != assignedByAI {
		t.Fatalf("assigned = %+v, %v", done, err)
	}
	if again, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: row.CarrierCode, CustomerCode: "kh1"}); err != nil || again.Action != "unchanged" {
		t.Fatalf("again = %+v, %v", again, err)
	}
	// A code typed in another letter case takes the company's spelling, and
	// with it the customer's group.
	lower := f.parcel(carrierOrigin, "", nil)
	if typed, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: lower.CarrierCode, CustomerCode: "kh1"}); err != nil ||
		typed.View.CustomerCode != "KH1" || typed.View.CRMGroupID != f.solo.ID {
		t.Fatalf("typed in lower case = %+v, %v", typed, err)
	}
	// Wrong customer: corrected, with the group named by its name.
	fixed, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH2", Group: "nhóm chung"})
	if err != nil || fixed.Action != "replaced" || fixed.View.CustomerCode != "KH2" || fixed.View.CRMGroupID != f.shared.ID || fixed.View.OrderCode != "" ||
		fixed.View.AssignedByName != "Alice" {
		t.Fatalf("replaced = %+v, %v", fixed, err)
	}
	// A staff member scoped to KH1 cannot take KH2's parcel.
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH1", MayActFor: onlyKH1}); !errors.Is(err, errAgentScope) {
		t.Fatalf("taking another customer's parcel err = %v", err)
	}

	// Completion: a parcel assigned without a group gets the one named.
	bare := f.parcel(carrierOrigin, "", nil)
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, bare.ID, IdentityInput{CustomerCode: "KH2"}); !errors.Is(err, errIdentityChoice) {
		t.Fatalf("KH2 has two groups: err = %v", err)
	}
	if _, err := f.service.AssignIdentity(ctx, f.tenant, f.alice, bare.ID, IdentityInput{CustomerCode: "KH7"}); err != nil {
		t.Fatal(err)
	}
	f.db.Create(&models.CRMGroupCustomerCode{ID: uuid.NewString(), TenantID: f.tenant, GroupID: f.second.ID, CustomerCode: "KH7", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	completed, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.bob}, AgentAssignment{Code: bare.CarrierCode, Group: "Nhóm KH2 phụ"})
	if err != nil || completed.Action != "completed" || completed.View.CRMGroupID != f.second.ID || completed.View.AssignedByName != "Alice" {
		t.Fatalf("completed = %+v, %v", completed, err)
	}

	// A code on several parcels lists them.
	f.parcel(carrierOrigin, "DH-TWO", nil)
	f.parcel(carrierOrigin, "DH-TWO", func(row *models.DropshipShipment) { row.CreatedAt = time.Now().Add(-time.Minute) })
	if done, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: "DH-TWO", CustomerCode: "KH1"}); !errors.Is(err, errAgentAmbiguous) || len(done.Matches) != 2 {
		t.Fatalf("ambiguous = %+v, %v", done, err)
	}
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: "NOPE", CustomerCode: "KH1"}); !errors.Is(err, errMissing) {
		t.Fatalf("missing err = %v", err)
	}
	// Parcels of customers outside the scope are neither listed nor taken.
	now := time.Now()
	f.parcel(carrierOrigin, "DH-MIX", func(row *models.DropshipShipment) { row.CustomerCode, row.AssignedAt = "KH2", &now })
	free := f.parcel(carrierOrigin, "DH-MIX", func(row *models.DropshipShipment) { row.CreatedAt = now.Add(-time.Minute) })
	if mixed, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: "DH-MIX", CustomerCode: "KH1", MayActFor: onlyKH1}); err != nil ||
		mixed.View.ID != free.ID || len(mixed.Matches) != 0 {
		t.Fatalf("scoped match = %+v, %v", mixed, err)
	}
	f.parcel(carrierOrigin, "DH-HIDDEN", func(row *models.DropshipShipment) { row.CustomerCode, row.AssignedAt = "KH2", &now })
	if hidden, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: "DH-HIDDEN", CustomerCode: "KH1", MayActFor: onlyKH1}); !errors.Is(err, errAgentScope) || len(hidden.Matches) != 0 {
		t.Fatalf("hidden = %+v, %v", hidden, err)
	}
}

// A preview says what the same call then does, and saves nothing.
// A Zalo that is staff without a CQA account still has a name: the parcel says
// who assigned it, not that the assistant did.
func TestAssignForAgentNamesZaloStaffMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	other := models.Channel{ID: uuid.NewString(), TenantID: uuid.NewString(), ChannelType: "zalo_oa", CredentialsEncrypted: []byte("x"), Metadata: "{}"}
	if err := f.db.Create(&models.Tenant{ID: other.TenantID, Name: "Công ty khác", Slug: other.TenantID, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	lan := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: f.tenant, ChannelID: f.solo.ChannelID, ZaloUserID: "30003", Name: "Lan kho", Status: "active"}
	elsewhere := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: other.TenantID, ChannelID: other.ID, ZaloUserID: "30004", Name: "Người công ty khác", Status: "active"}
	if err := f.db.Create([]models.ZaloWhitelist{lan, elsewhere}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.db.Where("id IN ?", []string{lan.ID, elsewhere.ID}).Delete(&models.ZaloWhitelist{})
		f.db.Delete(&other)
		f.db.Where("id = ?", other.TenantID).Delete(&models.Tenant{})
	})
	for _, tc := range []struct {
		name          string
		by            AgentStaff
		want, wantVia string
	}{
		{"no account", AgentStaff{WhitelistID: lan.ID}, "Lan kho", ""},
		{"an account comes first", AgentStaff{UserID: f.alice, WhitelistID: lan.ID}, "Alice", ""},
		{"nobody known", AgentStaff{}, "", assignedByAI},
		{"another company's record", AgentStaff{WhitelistID: elsewhere.ID}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := f.parcel(carrierOrigin, "", nil)
			done, err := f.service.AssignForAgent(ctx, f.tenant, tc.by, AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH1"})
			if err != nil || done.View.AssignedByName != tc.want || done.View.AssignedVia != tc.wantVia {
				t.Fatalf("assigned by %q via %q, %v", done.View.AssignedByName, done.View.AssignedVia, err)
			}
		})
	}
	// The list's staff filter offers and finds them by that name.
	filters, err := f.service.ListFilters(ctx, f.tenant)
	if err != nil || !slices.ContainsFunc(filters.Staff, func(o FilterOption) bool { return o.Value == lan.ID && o.Label == "Lan kho" }) {
		t.Fatalf("staff filter = %+v, %v", filters.Staff, err)
	}
	if rows, err := f.service.Find(ctx, f.tenant, ShipmentFilter{Staff: lan.ID}); err != nil || len(rows) != 1 {
		t.Fatalf("Lan's parcels = %d, %v", len(rows), err)
	}
}

func TestPreviewAssignForAgentMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	f.order("DH-PV-1", "KH1", time.Hour, "1")
	row := f.parcel(carrierOrigin, "DH-PV-1", nil)
	check := func(name string, in AgentAssignment) {
		t.Helper()
		before := f.reload(row.ID)
		in.Preview = true
		seen, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := f.reload(row.ID); after.Version != before.Version || after.CustomerCode != before.CustomerCode || after.TrackingNotice != before.TrackingNotice {
			t.Fatalf("%s: the preview saved %+v", name, after)
		}
		if seen.Was.Version != before.Version || seen.Was.CustomerCode != before.CustomerCode || seen.Was.CRMGroupID != before.CRMGroupID {
			t.Errorf("%s: was = %+v", name, seen.Was)
		}
		in.Preview, in.ExpectVersion = false, &before.Version
		done, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if done.View.CustomerCode != seen.View.CustomerCode || done.View.CRMGroupID != seen.View.CRMGroupID || done.View.OrderCode != seen.View.OrderCode {
			t.Errorf("%s: previewed %s %s %s, did %s %s %s", name, seen.View.CustomerCode, seen.View.CRMGroupID, seen.View.OrderCode,
				done.View.CustomerCode, done.View.CRMGroupID, done.View.OrderCode)
		}
	}
	first := row.Version
	check("assigned by its order", AgentAssignment{Code: row.CarrierCode, OrderCode: "DH-PV-1"})
	check("corrected to another customer", AgentAssignment{Code: row.CarrierCode, CustomerCode: "kh2", Group: "nhóm chung"})
	check("another group of the same customer", AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH2", Group: "Nhóm KH2 phụ"})
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH1", ExpectVersion: &first}); !errors.Is(err, errState) {
		t.Errorf("a parcel that changed since: err = %v", err)
	}
	// What the assignment refuses, the preview refuses.
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: f.parcel(carrierOrigin, "", nil).CarrierCode, CustomerCode: "KH2", Preview: true}); !errors.Is(err, errIdentityChoice) {
		t.Errorf("two groups to choose from: err = %v", err)
	}
	f.db.Model(&models.DropshipShipment{}).Where("id = ?", row.ID).Updates(map[string]any{"bill_shipping": true, "debt_state": "awaiting_fee"})
	if _, err := f.service.AssignForAgent(ctx, f.tenant, AgentStaff{UserID: f.alice}, AgentAssignment{Code: row.CarrierCode, CustomerCode: "KH1", Preview: true}); !errors.Is(err, errState) {
		t.Errorf("a billed parcel: err = %v", err)
	}
}

func TestFindForAgentUnassignedMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	mine := f.parcel(carrierOrigin, "DH-U1", func(row *models.DropshipShipment) { now := time.Now(); row.CustomerCode, row.AssignedAt = "KH1", &now })
	loose := f.parcel(carrierOrigin, "DH-U2", nil)
	other := f.parcel(carrierOrigin, "DH-U3", func(row *models.DropshipShipment) { now := time.Now(); row.CustomerCode, row.AssignedAt = "KH2", &now })
	find := func(search, mode string) []string {
		t.Helper()
		found, err := FindForAgent(ctx, f.db, f.tenant, AgentQuery{Customers: []string{"KH1"}, Search: search, Unassigned: mode, Since: time.Now().Add(-time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, item := range found.Shipments {
			ids = append(ids, item.View.ID)
		}
		return ids
	}
	if got := find(loose.TrackingCode, ""); len(got) != 0 {
		t.Fatalf("no unassigned without the mode: %v", got)
	}
	if got := find(loose.TrackingCode, UnassignedTracking); len(got) != 1 || got[0] != loose.ID {
		t.Fatalf("customer with the tracking code: %v", got)
	}
	if got := find("DH-U2", UnassignedTracking); len(got) != 0 {
		t.Fatalf("a customer cannot reach a loose parcel by its order code: %v", got)
	}
	if got := find("DH-U2", UnassignedAny); len(got) != 1 || got[0] != loose.ID {
		t.Fatalf("staff by order code: %v", got)
	}
	if got := find(other.TrackingCode, UnassignedAny); len(got) != 0 {
		t.Fatalf("another customer's parcel leaked: %v", got)
	}
	if got := find("", UnassignedAny); len(got) != 1 || got[0] != mine.ID {
		t.Fatalf("a list never adds loose parcels: %v", got)
	}
}

func TestSyncShipmentsMySQL(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := t.Context()
	connection := models.DropshipConnection{ID: uuid.NewString(), TenantID: f.tenant, Provider: "goship", Enabled: true}
	var err error
	if connection.Token, err = pkg.Encrypt([]byte("token"), f.service.Key); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&connection).Error; err != nil {
		t.Fatal(err)
	}
	known := f.parcel(carrierOrigin, "DH-S0", func(row *models.DropshipShipment) {
		row.ConnectionID, row.CarrierCode, row.CarrierKey = connection.ID, "GSSYNC0", nil
	})
	item := func(code, order string) map[string]any {
		return map[string]any{"id": code, "order_id": order, "status_code": 900, "status_text": "Chờ lấy hàng",
			"carrier_short_name": "ghn", "carrier_code": "GHN" + code, "updated_at": "21/12/2026 10:00"}
	}
	var pages []string
	var windows [][2]int64
	totalPages := "2"
	f.service.Client = &http.Client{Transport: inboxTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/api/v2/shipments/search" || request.Header.Get("Authorization") != "Bearer token" {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewReader(nil)), Header: http.Header{}}, nil
		}
		query := request.URL.Query()
		page := query.Get("page")
		pages = append(pages, page)
		from, _ := strconv.ParseInt(query.Get("from"), 10, 64)
		to, _ := strconv.ParseInt(query.Get("to"), 10, 64)
		windows = append(windows, [2]int64{from, to})
		body := map[string]any{"meta": map[string]any{"pagination": map[string]any{"current_page": len(pages), "total_pages": totalPages}}}
		if page == "1" {
			body["data"] = []any{item("GSSYNC0", "DH-S0"), item("GSSYNC1", "DH-S1")}
		} else {
			body["data"] = []any{item("GSSYNC2", "DH-S2")}
		}
		data, _ := json.Marshal(body)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
	})}
	result, err := f.service.SyncShipments(ctx, connection, time.Now().Add(-time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if result.Read != 3 || result.Added != 2 || result.Failed != 0 || result.Partial || strings.Join(pages, ",") != "1,2" {
		t.Fatalf("sync = %+v pages=%v", result, pages)
	}
	var count int64
	f.db.Model(&models.DropshipShipment{}).Where("connection_id = ? AND carrier_code IN ?", connection.ID, []string{"GSSYNC1", "GSSYNC2"}).Count(&count)
	if count != 2 {
		t.Fatalf("synced rows = %d", count)
	}
	if again, err := f.service.SyncShipments(ctx, connection, time.Now().Add(-time.Hour), time.Minute); err != nil || again.Added != 0 {
		t.Fatalf("second sync = %+v, %v", again, err)
	}
	if got := f.reload(known.ID); got.CarrierStatus != "900" {
		t.Fatalf("known parcel = %+v", got)
	}

	// A long window is read slice by slice, newest first, without gaps.
	since := time.Now().Add(-20 * time.Hour)
	pages, windows, totalPages = nil, nil, "1"
	if _, err := f.service.SyncShipments(ctx, connection, since, time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || windows[0][0] <= windows[1][0] || windows[1][1] != windows[0][0]-1 || windows[1][0] != since.Unix() {
		t.Fatalf("slices = %v (since %d)", windows, since.Unix())
	}
	// A source that never runs out stops at the page bound and says so.
	pages, totalPages = nil, "1000"
	capped, err := f.service.SyncShipments(ctx, connection, since, time.Minute)
	if err != nil || !capped.Partial || len(pages) != syncMaxPages {
		t.Fatalf("capped sync = %+v pages=%d, %v", capped, len(pages), err)
	}
	if spent, err := f.service.SyncShipments(ctx, connection, since, 0); err != nil || !spent.Partial || spent.Read != 0 {
		t.Fatalf("no budget = %+v, %v", spent, err)
	}
}
