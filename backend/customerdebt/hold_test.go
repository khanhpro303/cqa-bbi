package customerdebt

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"gorm.io/gorm"
)

func withHoldFixtures(t *testing.T, settings HoldSettings, report Report, fetchErr error) *int {
	t.Helper()
	oldSettings, oldConfig, oldFetch := holdLoadSettings, holdLoadJobConfig, holdFetch
	holdLoadSettings = func(context.Context, *gorm.DB, string) (HoldSettings, error) { return settings, nil }
	holdLoadJobConfig = func(context.Context, *gorm.DB, string) (Config, error) { return Config{}, nil }
	calls := 0
	holdFetch = func(context.Context, *gorm.DB, string, string, Config, []string, time.Time) (Report, error) {
		calls++
		return report, fetchErr
	}
	t.Cleanup(func() {
		holdLoadSettings, holdLoadJobConfig, holdFetch = oldSettings, oldConfig, oldFetch
	})
	return &calls
}

func holdReport(overdue, unknown Amount, days int, estimated bool) Report {
	return Report{
		DueDatesEstimated: estimated,
		Currency:          "VND",
		Customers: []Customer{{
			Code: "S001", ClosingBalance: overdue + unknown, MaxOverdueDays: days, OldestDueDate: "2026-11-01",
			Totals: Totals{OverdueAmount: overdue, UnknownDueAmount: unknown},
		}},
	}
}

func TestEvaluateHoldAppliesCreationThresholds(t *testing.T) {
	settings := HoldSettings{Mode: HoldModeOn, MinOverdueDays: 7, MinOverdueAmount: 1_000_000_00}
	for _, tc := range []struct {
		name    string
		report  Report
		blocked bool
		reason  string
	}{
		{name: "over both thresholds", report: holdReport(1_500_000_00, 0, 8, true), blocked: true, reason: HoldReasonOverdueDebt},
		{name: "amount below threshold", report: holdReport(900_000_00, 0, 8, false), reason: HoldReasonUnderThreshold},
		{name: "days below threshold", report: holdReport(1_500_000_00, 0, 6, false), reason: HoldReasonUnderThreshold},
		{name: "unknown due only", report: holdReport(0, 1_500_000_00, 0, true), reason: HoldReasonUnknownDue},
		{name: "no debt", report: holdReport(0, 0, 0, false), reason: HoldReasonUnderThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHoldFixtures(t, settings, tc.report, nil)
			hold, err := EvaluateHold(context.Background(), nil, "tenant", "key", "S001", settings)
			if err != nil || hold.Blocked != tc.blocked || hold.Reason != tc.reason {
				t.Fatalf("hold = %+v, err = %v", hold, err)
			}
			if tc.report.DueDatesEstimated && !hold.Estimated {
				t.Fatalf("estimated flag lost: %+v", hold)
			}
			if hold.Currency != "VND" {
				t.Fatalf("currency lost: %+v", hold)
			}
		})
	}
}

func TestEvaluateHoldHonorsExactExemptionAndPreviewsOffMode(t *testing.T) {
	settings := HoldSettings{Mode: HoldModeOff, ExemptCustomerCodes: []string{"S001 - Shop"}}
	calls := withHoldFixtures(t, settings, holdReport(2_000_000_00, 0, 10, false), nil)
	hold, err := EvaluateHold(context.Background(), nil, "tenant", "key", "S001", settings)
	if err != nil || !hold.Blocked || hold.Reason != HoldReasonOverdueDebt || *calls != 1 {
		t.Fatalf("off preview = %+v, calls = %d, err = %v", hold, *calls, err)
	}
	hold, err = EvaluateHold(context.Background(), nil, "tenant", "key", "S001 - Shop", settings)
	if err != nil || hold.Blocked || hold.Reason != HoldReasonExempt || *calls != 1 {
		t.Fatalf("exact exemption = %+v, calls = %d, err = %v", hold, *calls, err)
	}
}

func TestCheckHoldOffSkipsCloudify(t *testing.T) {
	settings := HoldSettings{Mode: HoldModeOff}
	calls := withHoldFixtures(t, settings, holdReport(2_000_000_00, 0, 10, false), nil)
	hold, err := CheckHold(context.Background(), nil, "tenant", "key", "S001")
	if err != nil || hold.Blocked || hold.Reason != HoldReasonOff || *calls != 0 {
		t.Fatalf("hold = %+v, calls = %d, err = %v", hold, *calls, err)
	}
}

func TestCheckApprovalHoldIsFreshStrictAndModeAware(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		report    Report
		blocked   bool
		reason    string
		wantError bool
	}{
		{name: "on blocks any overdue", mode: HoldModeOn, report: holdReport(1, 1_000_000_00, 1, true), blocked: true, reason: HoldReasonOverdueDebt},
		{name: "staff observes overdue", mode: HoldModeStaffOnly, report: holdReport(1, 0, 1, false), reason: HoldReasonOverdueDebt},
		{name: "on fails closed for unknown due", mode: HoldModeOn, report: holdReport(0, 1_000_000_00, 0, true), blocked: true, reason: HoldReasonUnknownDue, wantError: true},
		{name: "staff reports unknown due", mode: HoldModeStaffOnly, report: holdReport(0, 1_000_000_00, 0, false), reason: HoldReasonUnknownDue, wantError: true},
		{name: "on allows verified clean account", mode: HoldModeOn, report: holdReport(0, 0, 0, false), reason: HoldReasonUnderThreshold},
		{name: "on fails closed for empty scoped report", mode: HoldModeOn, report: Report{}, blocked: true, reason: HoldReasonNoRecords, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := HoldSettings{Mode: tc.mode, MinOverdueDays: 99, MinOverdueAmount: 99_000_000_00, ExemptCustomerCodes: []string{"S001"}}
			calls := withHoldFixtures(t, settings, tc.report, nil)
			hold, err := CheckApprovalHold(context.Background(), nil, "tenant", "key", "S001")
			if (err != nil) != tc.wantError || hold.Blocked != tc.blocked || hold.Reason != tc.reason || *calls != 1 {
				t.Fatalf("hold = %+v, calls = %d, err = %v", hold, *calls, err)
			}
		})
	}
}

func TestCheckApprovalHoldFailsClosedOnUnavailableData(t *testing.T) {
	settings := HoldSettings{Mode: HoldModeOn}
	withHoldFixtures(t, settings, Report{}, errors.New("Cloudify unavailable"))
	hold, err := CheckApprovalHold(context.Background(), nil, "tenant", "key", "S001")
	if err == nil || !hold.Blocked || hold.Reason != HoldReasonERPError {
		t.Fatalf("hold = %+v, err = %v", hold, err)
	}

	holdLoadJobConfig = func(context.Context, *gorm.DB, string) (Config, error) { return Config{}, gorm.ErrRecordNotFound }
	hold, err = CheckApprovalHold(context.Background(), nil, "tenant", "key", "S001")
	if err == nil || !hold.Blocked || hold.Reason != HoldReasonNotConfigured {
		t.Fatalf("not configured = %+v, err = %v", hold, err)
	}
}

func TestHoldCheckUsesFourSecondBudget(t *testing.T) {
	settings := HoldSettings{Mode: HoldModeOn}
	oldConfig := holdLoadJobConfig
	holdLoadJobConfig = func(ctx context.Context, _ *gorm.DB, _ string) (Config, error) {
		<-ctx.Done()
		return Config{}, ctx.Err()
	}
	t.Cleanup(func() { holdLoadJobConfig = oldConfig })
	started := time.Now()
	hold, err := EvaluateHold(context.Background(), nil, "tenant", "key", "S001", settings)
	elapsed := time.Since(started)
	if err == nil || hold.Reason != HoldReasonERPError || elapsed < 3*time.Second || elapsed > 5*time.Second {
		t.Fatalf("hold = %+v after %s, err = %v", hold, elapsed, err)
	}
}

func TestCheckHoldCachesResultWhenRedisIsAvailable(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6390"
	}
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Skipf("Redis unavailable at %s: %v", addr, err)
	}
	oldRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = oldRedis
		_ = client.Close()
	})
	settings := HoldSettings{Mode: HoldModeOn}
	calls := withHoldFixtures(t, settings, holdReport(1_500_000_00, 0, 8, false), nil)
	key := holdCacheKey("tenant-cache-test", "S001")
	_ = client.Del(context.Background(), key).Err()
	t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })
	for range 2 {
		hold, err := CheckHold(context.Background(), nil, "tenant-cache-test", "key", "S001")
		if err != nil || !hold.Blocked {
			t.Fatalf("cached hold = %+v, err = %v", hold, err)
		}
	}
	if *calls != 1 {
		t.Fatalf("Cloudify called %d times, want 1", *calls)
	}

	errorSettings := HoldSettings{Mode: HoldModeStaffOnly}
	errorCalls := withHoldFixtures(t, errorSettings, Report{}, errors.New("Cloudify unavailable"))
	errorKey := holdCacheKey("tenant-error-cache-test", "S001")
	_ = client.Del(context.Background(), errorKey).Err()
	t.Cleanup(func() { _ = client.Del(context.Background(), errorKey).Err() })
	for range 2 {
		hold, err := CheckHold(context.Background(), nil, "tenant-error-cache-test", "key", "S001")
		if err == nil || hold.Reason != HoldReasonERPError {
			t.Fatalf("cached error = %+v, err = %v", hold, err)
		}
	}
	if *errorCalls != 1 {
		t.Fatalf("Cloudify error called %d times, want 1", *errorCalls)
	}
}

func TestValidateHoldSettings(t *testing.T) {
	for _, settings := range []HoldSettings{
		{Mode: "invalid"},
		{Mode: HoldModeOn, MinOverdueDays: -1},
		{Mode: HoldModeOn, MinOverdueAmount: -1},
		{Mode: HoldModeOn, ExemptCustomerCodes: []string{"S001", "S001"}},
		{Mode: HoldModeOn, ExemptCustomerCodes: []string{"S001,S002"}},
	} {
		if ValidateHoldSettings(settings) == nil {
			t.Fatalf("accepted invalid settings: %+v", settings)
		}
	}
	if err := ValidateHoldSettings(HoldSettings{Mode: HoldModeStaffOnly, MinOverdueAmount: 1_000_000_00}); err != nil {
		t.Fatal(err)
	}
}
