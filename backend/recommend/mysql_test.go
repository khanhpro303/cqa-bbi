package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// Needs MySQL 8, e.g.
//
//	CQA_TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3307)/cqa?parseTime=true&loc=UTC&charset=utf8mb4' go test ./recommend
func connectTestMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
}

func createRecommendTestTenant(t *testing.T) string {
	t.Helper()
	id := pkg.NewUUID()
	if err := db.DB.Create(&models.Tenant{ID: id, Name: id, Slug: id, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("id = ?", id).Delete(&models.Tenant{}) })
	return id
}

func TestTenantDeletionRefreshLockMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant := createRecommendTestTenant(t)
	ctx := context.Background()
	runner := &Runner{}
	release, err := LockTenantDeletion(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.StartJob(models.Job{ID: pkg.NewUUID(), TenantID: tenant, JobType: JobType}); !errors.Is(err, ErrRunning) {
		release()
		t.Fatalf("refresh during tenant deletion: %v", err)
	}
	if err := db.DB.Where("id = ?", tenant).Delete(&models.Tenant{}).Error; err != nil {
		release()
		t.Fatal(err)
	}
	release()
	if err := runner.StartJob(models.Job{ID: pkg.NewUUID(), TenantID: tenant, JobType: JobType}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("refresh after tenant deletion: %v", err)
	}
}

type fakeHistory []Purchase

func (f fakeHistory) Purchases(_ context.Context, salesTenant string, since time.Time, fn func(Purchase) error) error {
	if salesTenant != "bbi" {
		return fmt.Errorf("unexpected sales tenant %q", salesTenant)
	}
	for _, p := range f {
		if p.OrderDate.Before(since) {
			continue
		}
		if err := fn(p); err != nil {
			return err
		}
	}
	return nil
}

type fakeLifecycle map[string]string

func (f fakeLifecycle) Lifecycles(context.Context) (map[string]string, error) { return f, nil }

func TestRefreshEndToEndMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := createRecommendTestTenant(t)
	t.Cleanup(func() {
		for _, m := range []any{&models.CachedProduct{}, &models.RecSKUVector{}, &models.CustomerPurchase{}, &models.CustomerTasteProfile{}, &models.AppSetting{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	nowTS := time.Now()
	for _, r := range fixtureRows() {
		r.ID, r.TenantID, r.CreatedAt, r.UpdatedAt = pkg.NewUUID(), tenant, nowTS, nowTS
		if err := db.DB.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	vectors := fixtureVectors()
	vectors["GONE1"] = []float32{0, 1, 0} // left the catalog: vector kept
	runner := &Runner{
		History: fakeHistory{
			{CustomerCode: "kh1", OrderRef: "SO1", OrderDate: nowTS.AddDate(0, 0, -20), SKU: "E1", Quantity: 10, Amount: 4e6},
			{CustomerCode: "KH1", OrderRef: "SO2", OrderDate: nowTS.AddDate(0, 0, -50), SKU: "A1_DK", Quantity: 2, Amount: 2e6},
			{CustomerCode: "KH1", OrderRef: "SO3", OrderDate: nowTS.AddDate(0, 0, -400), SKU: "GONE1", Quantity: 3, Amount: 1e6},
			{CustomerCode: "KH2", OrderRef: "SO4", OrderDate: nowTS.AddDate(-3, 0, 0), SKU: "A1", Quantity: 1}, // outside 24 months
		},
		Lifecycle: fakeLifecycle{"C1": "Mới (1-6 tháng)"},
		Vectors: func(string) VectorFetcher {
			return func(_ context.Context, fn func(engine.ProductVector) error) error {
				for ma, v := range vectors {
					if err := fn(engine.ProductVector{MA: ma, LabelHash: "h", Vector: v}); err != nil {
						return err
					}
				}
				return nil
			}
		},
		Now: time.Now,
	}
	// Not linked to the sales warehouse: vectors only, history skipped.
	st, err := runner.Refresh(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if st.Purchases != 0 || st.Lifecycles != 0 || len(st.Warnings) == 0 {
		t.Fatalf("unlinked status = %+v", st)
	}
	allow := []string{"bbi"}
	runner.AllowList = func() string { return tenant + ":bbi" }
	if err := SaveSalesTenant(tenant, "bbi'; --", allow); err == nil {
		t.Fatal("bad sales tenant accepted")
	}
	if err := SaveSalesTenant(tenant, "other", allow); err == nil {
		t.Fatal("sales tenant outside the allow-list accepted")
	}
	if err := SaveSalesTenant(tenant, "bbi", allow); err != nil {
		t.Fatal(err)
	}
	st, err = runner.Refresh(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if st.SKUVectors != len(vectors) || st.Purchases != 3 || st.Profiles != 1 || st.Lifecycles != 1 {
		t.Fatalf("status = %+v", st)
	}
	if got := LoadStatus(tenant); !got.OK || got.Profiles != 1 {
		t.Errorf("stored status = %+v", got)
	}
	var dk models.RecSKUVector
	db.DB.Where("tenant_id = ? AND ma = ?", tenant, "A1_DK").First(&dk)
	if dk.LineKey != "Fullface A" {
		t.Errorf("DK copy line key = %q", dk.LineKey)
	}
	var c1 models.RecSKUVector
	db.DB.Where("tenant_id = ? AND ma = ?", tenant, "C1").First(&c1)
	if c1.Lifecycle == "" || c1.Groups != "Fullface" {
		t.Errorf("C1 row = %+v", c1)
	}

	// Later runs replace the window: the previous run is kept one more
	// refresh for readers mid-swap, older ones are deleted.
	for range 2 {
		if _, err := runner.Refresh(ctx, tenant); err != nil {
			t.Fatal(err)
		}
	}
	var n int64
	db.DB.Model(&models.CustomerPurchase{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 6 {
		t.Errorf("stored purchases after reruns = %d, want current + previous run (6)", n)
	}
	if got, _ := LoadPurchases(ctx, db.DB, tenant, []string{"KH1"}); len(got) != 3 {
		t.Errorf("readable purchases = %d", len(got))
	}
	var stale int64
	active, _ := LoadActiveRun(ctx, db.DB, tenant)
	db.DB.Model(&models.CustomerTasteProfile{}).Where("tenant_id = ? AND run_id <> ?", tenant, active.RunID).Count(&stale)
	if stale != 0 || active.PrevRunID == "" || active.SalesTenant != "bbi" {
		t.Errorf("active run = %+v, stale profiles = %d", active, stale)
	}

	// A commit from a refresh that started before another one published is
	// refused (fence on the active run).
	if err := CommitRefresh(ctx, db.DB, tenant, nil, ActiveRun{RunID: "late", SalesTenant: "bbi"}, ActiveRun{RunID: "stale"}, "bbi", time.Now()); !errors.Is(err, ErrRunMoved) {
		t.Errorf("stale commit err = %v", err)
	}
	if a, _ := LoadActiveRun(ctx, db.DB, tenant); a.RunID != active.RunID {
		t.Errorf("active run moved by a refused commit: %+v", a)
	}

	// A second refresh while one holds the lock is refused.
	hold, err := runner.begin(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if !hold.db.Held(ctx) {
		t.Error("lock not held after begin")
	}
	if _, err := runner.Refresh(ctx, tenant); !errors.Is(err, ErrRunning) {
		t.Errorf("concurrent refresh err = %v", err)
	}
	// Another server: same MySQL lock, different process mutex.
	other, ok, err := acquireDBLock(ctx, db.DB, "cqa_recommend:"+tenant)
	if err != nil || ok {
		t.Errorf("second session got the lock: ok=%v err=%v", ok, err)
		if other != nil {
			other.Release()
		}
	}
	hold.release()

	// A pull that comes back empty keeps the previous run and profiles.
	good := runner.History
	runner.History = fakeHistory{}
	if _, err := runner.Refresh(ctx, tenant); err == nil {
		t.Error("empty pull accepted")
	}
	runner.History = good
	if got, _ := LoadPurchases(ctx, db.DB, tenant, []string{"KH1"}); len(got) != 3 {
		t.Errorf("purchases after rejected pull = %d", len(got))
	}
	if st := LoadStatus(tenant); st.OK || st.Error == "" {
		t.Errorf("status after rejected pull = %+v", st)
	}
	db.DB.Model(&models.CustomerTasteProfile{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 1 {
		t.Errorf("profiles after rejected pull = %d", n)
	}

	profiles, err := LoadProfiles(ctx, db.DB, tenant, []string{"kh1"})
	if err != nil || len(profiles) != 1 {
		t.Fatalf("profiles = %v %v", profiles, err)
	}
	p := profiles[0]
	if p.Orders != 3 || len(p.Segments) == 0 || p.Segments[0].Group != "Half" {
		t.Errorf("profile = %+v", p)
	}

	cat, err := LoadCatalog(ctx, tenant, DefaultSettings().ExcludedGroups)
	if err != nil {
		t.Fatal(err)
	}
	if !cat.Line("Fullface C Lite").New || cat.VectorLines() == 0 {
		t.Error("catalog from MySQL lost lifecycle or vectors")
	}
	purchases, _ := LoadPurchases(ctx, db.DB, tenant, []string{"KH1"})
	res, err := Recommend(Request{Catalog: cat, Settings: LoadSettings(tenant), Profile: MergeProfiles(profiles, cat.Dims), Purchases: purchases, Basket: []string{"Fullface A"}, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "customer+basket" || !has(res.Upsell, "Fullface B Pro") {
		t.Errorf("result = %+v", res)
	}

	// The operator revokes the link: the next run reads no history.
	runner.AllowList = func() string { return "" }
	if st, err := runner.Refresh(ctx, tenant); err != nil || st.Purchases != 0 || st.SalesTenant != "" {
		t.Errorf("refresh after revocation = %+v %v", st, err)
	}
	if got, _ := LoadPurchases(ctx, db.DB, tenant, []string{"KH1"}); len(got) != 0 {
		t.Errorf("history still readable after revocation = %d", len(got))
	}
	runner.AllowList = func() string { return tenant + ":bbi" }
	if _, err := runner.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}

	// Switching the source hides the old company's data at once.
	if err := SaveSalesTenant(tenant, "", allow); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadPurchases(ctx, db.DB, tenant, []string{"KH1"}); len(got) != 0 {
		t.Errorf("purchases readable after unlinking = %d", len(got))
	}
	if got, _ := LoadProfiles(ctx, db.DB, tenant, []string{"KH1"}); len(got) != 0 {
		t.Errorf("profiles readable after unlinking = %d", len(got))
	}
	if _, err := runner.Refresh(ctx, tenant); err != nil {
		t.Fatal(err)
	}
	db.DB.Model(&models.CustomerPurchase{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 0 {
		t.Errorf("rows left after an unlinked refresh = %d", n)
	}

	// Settings round trip.
	s := DefaultSettings()
	s.HalfLifeDays = 30
	if err := SaveSettings(tenant, s); err != nil {
		t.Fatal(err)
	}
	if LoadSettings(tenant).HalfLifeDays != 30 {
		t.Error("settings not saved")
	}
	s.UserWeight = 2
	if SaveSettings(tenant, s) == nil {
		t.Error("invalid settings saved")
	}
}

// More stored vectors than one page of loadSKUVectors.
func TestLoadSKUVectorsPagesMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.RecSKUVector{}) })
	const total = vectorPageSize*2 + 37
	now := time.Now()
	rows := make([]models.RecSKUVector, 0, total)
	for i := range total {
		v := normalize([]float32{1, float32(i), 0})
		rows = append(rows, models.RecSKUVector{TenantID: tenant, MA: fmt.Sprintf("SKU%05d", i), Dims: 3, Vector: EncodeVector(v), LastSeenAt: now, UpdatedAt: now})
	}
	if err := db.DB.CreateInBatches(rows, 200).Error; err != nil {
		t.Fatal(err)
	}
	vectors, _, err := loadSKUVectors(ctx, db.DB, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != total {
		t.Fatalf("loaded %d vectors, want %d", len(vectors), total)
	}
}

func fixtureRows() []models.CachedProduct {
	return []models.CachedProduct{
		row("A1", "PA", "Fullface A", "Fullface", "LS2", 1_000_000),
		row("A2", "PA", "Fullface A", "Fullface", "LS2", 1_000_000),
		row("B1", "PB", "Fullface B Pro", "Fullface", "LS2", 1_500_000),
		row("C1", "PC", "Fullface C Lite", "Fullface", "LS2", 800_000),
		row("E1", "PE", "Half E", "Half", "EGO", 400_000),
		row("F1", "PF", "Half F", "Half", "EGO", 380_000),
		row("A1_DK", "PA_DK", "Fullface A", "", "", 0),
	}
}

func fixtureVectors() map[string][]float32 {
	return map[string][]float32{
		"A1": {1, 0, 0}, "A2": {1, 0.02, 0}, "B1": {0.97, 0.1, 0}, "C1": {0.95, 0.15, 0},
		"E1": {0, 1, 0}, "F1": {0.1, 0.95, 0}, "A1_DK": {1, 0, 0},
	}
}

func TestRefreshCyclesAndCobuyMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := createRecommendTestTenant(t)
	t.Cleanup(func() {
		for _, m := range append([]any{&models.CachedProduct{}, &models.RecSKUVector{}, &models.CustomerPurchase{}, &models.CustomerTasteProfile{}, &models.AppSetting{}}, runModels...) {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	nowTS := time.Now()
	for _, r := range fixtureRows() {
		r.ID, r.TenantID, r.CreatedAt, r.UpdatedAt = pkg.NewUUID(), tenant, nowTS, nowTS
		if err := db.DB.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	var hist fakeHistory
	add := func(code string, n, gap, last int, skus ...string) {
		for i := range n {
			for _, sku := range skus {
				hist = append(hist, Purchase{CustomerCode: code, OrderRef: fmt.Sprintf("%s-%d", code, i), OrderDate: nowTS.AddDate(0, 0, -(last + i*gap)), SKU: sku, Quantity: 4, Amount: 1e6})
			}
		}
	}
	add("KH1", 4, 14, 16, "A1", "E1") // A with E: 4 baskets, overdue cycle
	add("KH2", 3, 20, 5, "A2", "E1")
	add("KH3", 3, 30, 10, "A1")
	add("KH4", 3, 30, 10, "F1")
	vectors := fixtureVectors()
	runner := &Runner{
		History: hist,
		Vectors: func(string) VectorFetcher {
			return func(_ context.Context, fn func(engine.ProductVector) error) error {
				for ma, v := range vectors {
					if err := fn(engine.ProductVector{MA: ma, LabelHash: "h", Vector: v}); err != nil {
						return err
					}
				}
				return nil
			}
		},
		Now:       time.Now,
		AllowList: func() string { return tenant + ":bbi" },
	}
	if err := SaveSalesTenant(tenant, "bbi", []string{"bbi"}); err != nil {
		t.Fatal(err)
	}
	st, err := runner.Refresh(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	// 13 baskets: A in 10, E in 7, A+E in 7 → lift 7·13/70 = 1.3 both ways.
	if st.Baskets != 13 || st.CobuyRules != 2 || st.Cycles != 6 {
		t.Fatalf("status = %+v", st)
	}
	// KH1 is overdue on both lines; the others are mid-cycle.
	if st.Customers != 4 || st.DueCustomers != 1 || st.DueCycles != 2 || st.OverdueCycles != 2 {
		t.Errorf("due counts = customers %d due %d/%d overdue %d", st.Customers, st.DueCustomers, st.DueCycles, st.OverdueCycles)
	}
	if c := LoadCounts(ctx, tenant); c.DueCustomers != 1 || c.DueCycles != 2 {
		t.Errorf("stored due counts = %+v", c)
	}
	assoc, err := LoadAssoc(ctx, db.DB, tenant)
	if err != nil || assoc == nil {
		t.Fatalf("assoc %v err %v", assoc, err)
	}
	rules := assoc.Pairs["Fullface A"]
	if len(rules) != 1 || rules[0].Line != "Half E" || rules[0].Confidence != 0.7 || rules[0].AvgQty != 4 {
		t.Errorf("rules of Fullface A = %+v", rules)
	}
	if la := assoc.Lines["Half E"]; la.Baskets != 7 || la.Customers != 2 || la.MedianQty != 4 {
		t.Errorf("line stats Half E = %+v", la)
	}
	var cyc []models.CustomerRepurchase
	db.DB.Where("tenant_id = ? AND customer_code = ?", tenant, "KH1").Order("line_key").Find(&cyc)
	if len(cyc) != 2 || cyc[0].LineKey != "Fullface A" || cyc[0].IntervalDays != 14 || cyc[0].Status != CycleOverdue || cyc[0].AvgQty != 4 {
		t.Errorf("KH1 cycles = %+v", cyc)
	}
	var prof models.CustomerTasteProfile
	db.DB.Where("tenant_id = ? AND customer_code = ?", tenant, "KH1").First(&prof)
	if prof.RFM == "" || prof.RFMSegment == "" || prof.Frequency != 4 {
		t.Errorf("KH1 RFM = %q %q f=%d", prof.RFM, prof.RFMSegment, prof.Frequency)
	}

	// Reruns keep the current and previous run's rows; the cache follows.
	for range 2 {
		if _, err := runner.Refresh(ctx, tenant); err != nil {
			t.Fatal(err)
		}
	}
	var n int64
	db.DB.Model(&models.RecCobuy{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 4 {
		t.Errorf("stored rules after reruns = %d, want 2 runs × 2", n)
	}
	active, _ := LoadActiveRun(ctx, db.DB, tenant)
	again, _ := LoadAssoc(ctx, db.DB, tenant)
	if again == nil || again.RunID != active.RunID || again.RunID == assoc.RunID {
		t.Errorf("assoc cache run %v, active %s", again, active.RunID)
	}

	// Unlinking hides everything at once.
	if err := SaveSalesTenant(tenant, "", []string{"bbi"}); err != nil {
		t.Fatal(err)
	}
	if _, purchases, run, _ := LoadCustomerData(ctx, db.DB, tenant, []string{"KH1"}); run != "" || len(purchases) != 0 {
		t.Errorf("customer data after unlink: run %q, %d purchases", run, len(purchases))
	}
	if a, _ := LoadAssoc(ctx, db.DB, tenant); a != nil {
		t.Errorf("assoc after unlink = %+v", a)
	}
}

func TestRefreshJobRunsMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "rec-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenant, Name: "Gợi ý", JobType: JobType, InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]",
		OutputSchedule: "instant", ScheduleType: "cron", ScheduleCron: "30 1 * * *", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range append([]any{&models.Job{}, &models.JobRun{}, &models.ActivityLog{}, &models.AppSetting{}, &models.CustomerTasteProfile{}}, runModels...) {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	runner := &Runner{Vectors: func(string) VectorFetcher { return nil }, Now: time.Now}

	// A scheduled run records its numbers for the dashboard chart.
	run, err := runner.Run(ctx, job)
	if err != nil || run.Status != "success" {
		t.Fatalf("run = %+v, err %v", run, err)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(run.Summary), &summary); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"due_customers", "cycles", "cobuy_rules", "profiles", "purchases", "message"} {
		if _, ok := summary[k]; !ok {
			t.Errorf("summary misses %q: %v", k, summary)
		}
	}

	// "Chạy ngay" while a refresh holds the lock: 409-style error, no run.
	hold, err := runner.begin(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.StartJob(job); !errors.Is(err, ErrRunning) {
		t.Errorf("StartJob while running = %v", err)
	}
	hold.release()
	var n int64
	db.DB.Model(&models.JobRun{}).Where("job_id = ?", job.ID).Count(&n)
	if n != 1 {
		t.Errorf("job runs = %d, want 1", n)
	}

	// Otherwise it records a run that finishes in the background.
	if err := runner.StartJob(job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		var runs []models.JobRun
		db.DB.Where("job_id = ?", job.ID).Order("started_at DESC").Find(&runs)
		if len(runs) == 2 && runs[0].Status == "success" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background run did not finish: %+v", runs)
		}
		time.Sleep(100 * time.Millisecond)
	}
	for runner.Running(tenant) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
}
