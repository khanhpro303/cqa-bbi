package promotions

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type fetchFunc func(context.Context, []string) ([]Program, error)

func (f fetchFunc) Fetch(ctx context.Context, codes []string) ([]Program, error) {
	return f(ctx, codes)
}

func setupPromotionTestDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN local fixture not set")
	}
	store, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to MySQL fixture failed")
	}
	if err := store.AutoMigrate(&models.PromotionSync{}, &models.CachedProduct{}); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	t.Cleanup(func() {
		store.Where("tenant_id = ?", tenant).Delete(&models.CachedProduct{})
		store.Where("tenant_id = ?", tenant).Delete(&models.PromotionSync{})
		if conn, err := store.DB(); err == nil {
			conn.Close()
		}
	})
	return store, tenant
}

func TestRefreshPersistsAndInvalidatesSnapshotMySQL(t *testing.T) {
	store, tenant := setupPromotionTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)
	var loadErr error
	programs := []Program{{ProgramCode: "KM", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		Conditions: []Condition{{BuyQuantity: 5, BuySKUs: []string{"A1"}, GiftQuantity: 1, GiftSKUs: []string{"B"}}}}}
	svc := New(store, fetchFunc(func(_ context.Context, codes []string) ([]Program, error) {
		if !reflect.DeepEqual(codes, []string{"KM"}) {
			t.Fatalf("source codes = %v", codes)
		}
		return programs, loadErr
	})).ForTenant(tenant)
	svc.now = func() time.Time { return now }
	wereApproved := []Approval{{ProgramCode: " km ", CustomerCodes: []string{"s052"}}}
	if _, err := svc.Refresh(ctx, tenant); err != ErrNoApprovals {
		t.Fatalf("refresh without approvals = %v", err)
	}
	if err := svc.SaveApprovals(ctx, tenant, wereApproved); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(&models.CachedProduct{ID: uuid.NewString(), TenantID: tenant, MA: "A1", TEN: "Đồ bảo hộ"}).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Refresh(ctx, tenant); err != nil || got != 1 {
		t.Fatalf("refresh = %d, %v", got, err)
	}
	request := LookupRequest{CustomerCode: "S052", Search: "do bao ho", Items: []Item{{SKU: "A1", Quantity: 5}}}
	catalog, err := svc.Lookup(ctx, tenant, request)
	if err != nil || catalog.State != StateCurrent || len(catalog.Programs) != 1 || catalog.Programs[0].Conditions[0].EarnedGiftQuantity == nil ||
		catalog.Programs[0].Audience != nil || catalog.LastAttemptAt == nil || catalog.LastSuccessAt == nil {
		t.Fatalf("catalog = %+v, err = %v", catalog, err)
	}
	if err := svc.SaveApprovals(ctx, tenant, wereApproved); err != nil {
		t.Fatal(err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateCurrent {
		t.Fatalf("unchanged approvals invalidated catalog = %+v, err = %v", catalog, err)
	}
	loadErr = errors.New("fixture source error")
	if _, err := svc.Refresh(ctx, tenant); err != ErrSourceUnavailable {
		t.Fatalf("source error = %v", err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateStale || len(catalog.Programs) != 0 {
		t.Fatalf("stale AI lookup = %+v, err = %v", catalog, err)
	}
	request.IncludeStale = true
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateStale || len(catalog.Programs) != 1 ||
		catalog.Programs[0].Conditions[0].EarnedGiftQuantity != nil {
		t.Fatalf("stale CRM lookup = %+v, err = %v", catalog, err)
	}
	loadErr, programs = nil, []Program{}
	if got, err := svc.Refresh(ctx, tenant); err != nil || got != 0 {
		t.Fatalf("empty refresh = %d, %v", got, err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateCurrent || len(catalog.Programs) != 0 {
		t.Fatalf("verified empty catalog = %+v, err = %v", catalog, err)
	}
}

func TestRefreshLeaseAndApprovalFencingMySQL(t *testing.T) {
	store, tenant := setupPromotionTestDB(t)
	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	svc := New(store, fetchFunc(func(ctx context.Context, _ []string) ([]Program, error) {
		close(started)
		select {
		case <-release:
			return []Program{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})).ForTenant(tenant)
	if err := svc.SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "KM", AllCustomers: true}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := svc.Refresh(ctx, tenant); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("refresh exited before visiting source: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("refresh never visited source")
	}
	if _, err := svc.Refresh(ctx, tenant); err != ErrRunning {
		t.Fatalf("overlapping refresh = %v", err)
	}
	if err := store.Transaction(func(tx *gorm.DB) error {
		return svc.WithDB(tx).SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "KM", CustomerCodes: []string{"S052"}}})
	}); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != ErrApprovalsChanged {
		t.Fatalf("outdated refresh = %v", err)
	}
	svc.source = fetchFunc(func(context.Context, []string) ([]Program, error) { return []Program{}, nil })
	if _, err := svc.Refresh(ctx, tenant); err != nil {
		t.Fatalf("refresh after old lease released = %v", err)
	}
}
