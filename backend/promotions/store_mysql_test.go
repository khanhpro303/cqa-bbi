package promotions

import (
	"context"
	"errors"
	"os"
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

func TestRefreshDiscoversAndGatesSnapshotMySQL(t *testing.T) {
	store, tenant := setupPromotionTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)
	var loadErr error
	current := Program{ProgramCode: "KM", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		Conditions: []Condition{{BuyQuantity: 5, BuySKUs: []string{"A1"}, GiftQuantity: 1, GiftSKUs: []string{"B"}}}}
	draft := current
	draft.ProgramCode, draft.SourceStatus = "DRAFT", "inactive"
	incomplete := current
	incomplete.ProgramCode, incomplete.Conditions = "INCOMPLETE", nil
	programs := []Program{current, draft, incomplete}
	svc := New(store, fetchFunc(func(_ context.Context, codes []string) ([]Program, error) {
		if codes != nil {
			t.Fatalf("source received code filter: %v", codes)
		}
		return programs, loadErr
	})).ForTenant(tenant)
	svc.now = func() time.Time { return now }
	wereApproved := []Approval{{ProgramCode: " km ", CustomerCodes: []string{"s052"}}}
	zero := uint64(0)
	if err := svc.SaveApprovals(ctx, tenant, wereApproved, &zero); err != ErrProgramNotDiscovered {
		t.Fatalf("approval before discovery = %v", err)
	}
	if err := store.Create(&models.CachedProduct{ID: uuid.NewString(), TenantID: tenant, MA: "A1", TEN: "Đồ bảo hộ"}).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Refresh(ctx, tenant); err != nil || got != 3 {
		t.Fatalf("discovery without approvals = %d, %v", got, err)
	}
	request := LookupRequest{CustomerCode: "S052", Search: "do bao ho", Items: []Item{{SKU: "A1", Quantity: 5}}}
	catalog, err := svc.Lookup(ctx, tenant, request)
	if err != nil || catalog.State != StateCurrent || len(catalog.Programs) != 0 || len(catalog.PendingPrograms) != 0 {
		t.Fatalf("AI saw pending programs = %+v, err = %v", catalog, err)
	}
	catalog, err = svc.Lookup(ctx, tenant, LookupRequest{IncludePending: true})
	if err != nil || len(catalog.PendingPrograms) != 3 || len(catalog.Programs) != 0 {
		t.Fatalf("CRM discovery = %+v, err = %v", catalog, err)
	}
	for _, code := range []string{"UNKNOWN", "INCOMPLETE"} {
		if err = svc.SaveApprovals(ctx, tenant, []Approval{{ProgramCode: code, AllCustomers: true}}, &zero); err != ErrProgramNotDiscovered {
			t.Fatalf("approval for %s = %v", code, err)
		}
	}
	if err = svc.SaveApprovals(ctx, tenant, wereApproved, &zero); err != nil {
		t.Fatal(err)
	}
	if err = svc.SaveApprovals(ctx, tenant, nil, &zero); err != ErrApprovalRevisionConflict {
		t.Fatalf("save at mismatching revision = %v", err)
	}
	catalog, err = svc.Lookup(ctx, tenant, request)
	if err != nil || catalog.State != StateCurrent || len(catalog.Programs) != 1 || catalog.Programs[0].Conditions[0].EarnedGiftQuantity == nil ||
		catalog.Programs[0].Audience != nil || catalog.LastAttemptAt == nil || catalog.LastSuccessAt == nil {
		t.Fatalf("catalog = %+v, err = %v", catalog, err)
	}
	if err := svc.SaveApprovals(ctx, tenant, wereApproved, nil); err != nil {
		t.Fatal(err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateCurrent {
		t.Fatalf("unchanged approvals invalidated catalog = %+v, err = %v", catalog, err)
	}
	withDraft := append(wereApproved, Approval{ProgramCode: "DRAFT", AllCustomers: true})
	if err := svc.SaveApprovals(ctx, tenant, withDraft, nil); err != nil {
		t.Fatal(err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S052"}); err != nil || len(catalog.Programs) != 1 || catalog.Programs[0].ProgramCode != "KM" {
		t.Fatalf("inactive approved program became visible: %+v, %v", catalog, err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, LookupRequest{CustomerCode: "S000"}); err != nil || len(catalog.Programs) != 0 {
		t.Fatalf("unapproved dealer saw a program: %+v, %v", catalog, err)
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
	if err := svc.SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "INCOMPLETE", AllCustomers: true}}, nil); err != ErrProgramNotDiscovered {
		t.Fatalf("approval against stale catalog = %v", err)
	}
	if err := svc.SaveApprovals(ctx, tenant, nil, nil); err != nil {
		t.Fatal(err)
	}
	if catalog, err = svc.Lookup(ctx, tenant, request); err != nil || catalog.State != StateStale || len(catalog.Programs) != 0 {
		t.Fatalf("revocation did not apply to stale CRM snapshot: %+v, %v", catalog, err)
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
	now := time.Now()
	km := Program{ProgramCode: "KM", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour), Conditions: []Condition{{BuyQuantity: 1}}}
	svc := New(store, fetchFunc(func(context.Context, []string) ([]Program, error) { return []Program{km}, nil })).ForTenant(tenant)
	if _, err := svc.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "KM", AllCustomers: true}}, nil); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	svc.source = fetchFunc(func(ctx context.Context, _ []string) ([]Program, error) {
		close(started)
		select {
		case <-release:
			return []Program{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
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
		return svc.WithDB(tx).SaveApprovals(ctx, tenant, []Approval{{ProgramCode: "KM", CustomerCodes: []string{"S052"}}}, nil)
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

func TestRefreshPreservesApprovedProgramsWhenDiscoveryIsLimitedMySQL(t *testing.T) {
	store, tenant := setupPromotionTestDB(t)
	ctx := context.Background()
	now := time.Now()
	approvedProgram := Program{ProgramCode: "APPROVED", StartsAt: now.Add(-time.Hour), EndsAt: now.Add(time.Hour),
		Conditions: []Condition{{BuyQuantity: 1, BuySKUs: []string{"A"}, GiftQuantity: 1, GiftSKUs: []string{"B"}}}}
	fullErr, fallbackErr := errSnapshotCapacity, error(nil)
	fallbackCalls := 0
	svc := New(store, fetchFunc(func(_ context.Context, codes []string) ([]Program, error) {
		if codes == nil {
			return []Program{approvedProgram}, fullErr
		}
		fallbackCalls++
		if len(codes) != 1 || codes[0] != approvedProgram.ProgramCode {
			t.Fatalf("fallback codes = %v", codes)
		}
		return []Program{approvedProgram}, fallbackErr
	})).ForTenant(tenant)

	if count, err := svc.Refresh(ctx, tenant); err != nil || count != 0 || fallbackCalls != 0 {
		t.Fatalf("limited refresh with no approvals = %d, %v, calls %d", count, err, fallbackCalls)
	}
	request := LookupRequest{IncludePending: true}
	if result, err := svc.Lookup(ctx, tenant, request); err != nil || !result.DiscoveryLimited || result.State != StateCurrent || len(result.PendingPrograms) != 0 {
		t.Fatalf("CRM limited catalog = %+v, %v", result, err)
	}
	fullErr = nil
	if _, err := svc.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	approvals := []Approval{{ProgramCode: approvedProgram.ProgramCode, AllCustomers: true}}
	if err := svc.SaveApprovals(ctx, tenant, approvals, nil); err != nil {
		t.Fatal(err)
	}

	fullErr = errSnapshotCapacity
	if count, err := svc.Refresh(ctx, tenant); err != nil || count != 1 || fallbackCalls != 1 {
		t.Fatalf("limited refresh with approval = %d, %v, calls %d", count, err, fallbackCalls)
	}
	if result, err := svc.Lookup(ctx, tenant, request); err != nil || !result.DiscoveryLimited || len(result.Programs) != 1 {
		t.Fatalf("CRM did not keep approved program during limited discovery: %+v, %v", result, err)
	}
	if result, err := svc.Lookup(ctx, tenant, LookupRequest{}); err != nil || result.DiscoveryLimited || len(result.Programs) != 1 {
		t.Fatalf("AI did not keep approved program or saw discovery flags: %+v, %v", result, err)
	}

	fallbackErr = errSnapshotCapacity
	if _, err := svc.Refresh(ctx, tenant); err != ErrSourceUnavailable || fallbackCalls != 2 {
		t.Fatalf("approved snapshot exceeds capacity = %v, calls %d", err, fallbackCalls)
	}
	fullErr = errors.New("CDP disconnected")
	if _, err := svc.Refresh(ctx, tenant); err != ErrSourceUnavailable || fallbackCalls != 2 {
		t.Fatalf("source failure unexpectedly attempted fallback: %v, calls %d", err, fallbackCalls)
	}
	fullErr = nil
	if _, err := svc.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	if result, err := svc.Lookup(ctx, tenant, request); err != nil || result.DiscoveryLimited || len(result.Programs) != 1 {
		t.Fatalf("CRM did not clear limited state after recovery: %+v, %v", result, err)
	}
}
