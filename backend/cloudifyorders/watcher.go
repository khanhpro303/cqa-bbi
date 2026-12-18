package cloudifyorders

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

const (
	reconcileEvery    = 30 * time.Second
	tenantTick        = 3 * time.Second
	leaseFor          = 90 * time.Second
	pollTimeout       = 2 * time.Minute
	deliveryTimeout   = 40 * time.Second
	exportPollTimeout = 15 * time.Second
)

// Watcher runs one polling loop per tenant that turned the watcher on. A
// database lease keeps it to one replica per tenant.
type Watcher struct {
	DB                   *gorm.DB
	NewFetcher           func(tenantID string) (Fetcher, error)
	Sender               Sender
	Now                  func() time.Time
	InternbotDraftSender InternbotDraftSender
	// CarrierPickupEligible applies the shipping inbox's current phase rules.
	CarrierPickupEligible func(models.DropshipShipment) bool
	// OwnerSender sends the priced order privately to group owners.
	OwnerSender OwnerNoticeSender
	// OnDeliveryListCreated wakes the CRM runner after a list-level event commits.
	OnDeliveryListCreated func()

	owner   string
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

// NewWatcher builds a Watcher that reads Cloudify with the tenant's ERP
// settings and messages customers' Zalo groups.
func NewWatcher(database *gorm.DB, encryptionKey string) *Watcher {
	return &Watcher{
		DB: database,
		NewFetcher: func(tenantID string) (Fetcher, error) {
			return NewCloudifyFetcher(database, tenantID, encryptionKey)
		},
		Sender: ZaloGroupSender{DB: database},
		Now:    time.Now,
	}
}

// Run blocks until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	w.owner = pkg.NewUUID()
	w.running = map[string]context.CancelFunc{}
	ticker := time.NewTicker(reconcileEvery)
	defer ticker.Stop()
	for {
		w.reconcile(ctx)
		select {
		case <-ctx.Done():
			w.mu.Lock()
			for _, cancel := range w.running {
				cancel()
			}
			w.mu.Unlock()
			return
		case <-ticker.C:
		}
	}
}

func (w *Watcher) reconcile(ctx context.Context) {
	tenants, err := EnabledTenants(w.DB)
	if err != nil {
		log.Printf("[cloudify-orders] cannot list tenants: %v", err)
		return
	}
	wanted := map[string]bool{}
	for _, id := range tenants {
		wanted[id] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, cancel := range w.running {
		if !wanted[id] {
			cancel()
			delete(w.running, id)
		}
	}
	for id := range wanted {
		if _, ok := w.running[id]; ok {
			continue
		}
		tenantCtx, cancel := context.WithCancel(ctx)
		w.running[id] = cancel
		go w.runTenant(tenantCtx, id)
	}
}

func (w *Watcher) runTenant(ctx context.Context, tenantID string) {
	defer Release(w.DB, tenantID, w.owner)
	ticker := time.NewTicker(tenantTick)
	defer ticker.Stop()
	for {
		w.Tick(ctx, tenantID)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick polls when due (interval passed or a webhook nudged), then delivers
// pending events. Exported for tests and manual triggers.
func (w *Watcher) Tick(ctx context.Context, tenantID string) {
	now := w.Now()
	if !Claim(w.DB, tenantID, w.owner, now, leaseFor) {
		return
	}
	settings, err := LoadSettings(w.DB, tenantID)
	if err != nil || !settings.Watching() {
		return
	}
	watch, err := LoadWatch(w.DB, tenantID)
	if err != nil {
		return
	}
	if settings.WatchEnabled && pollDue(watch, settings, now) {
		w.poll(ctx, tenantID, watch, settings, now)
		// Polling can outlive the lease or a settings edit.
		now = w.Now()
		if !Claim(w.DB, tenantID, w.owner, now, leaseFor) {
			return
		}
		settings, err = LoadSettings(w.DB, tenantID)
		if err != nil || !settings.Watching() {
			return
		}
	}
	if settings.Delivery.WatchEnabled && deliveryPollDue(watch, settings, now) {
		w.pollDeliveries(ctx, tenantID, watch, settings, now)
		now = w.Now()
		if !Claim(w.DB, tenantID, w.owner, now, leaseFor) {
			return
		}
		settings, err = LoadSettings(w.DB, tenantID)
		if err != nil || !settings.Watching() {
			return
		}
	}
	// Finish the delivery batch within the remaining lease window.
	ctx = context.WithValue(ctx, carrierPickupGuardKey{}, carrierPickupGuard{
		eligible: w.CarrierPickupEligible, newFetcher: w.NewFetcher,
	})
	deliveryCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	if delivered, err := DeliverPending(deliveryCtx, w.DB, tenantID, settings, w.Sender, now); err != nil {
		log.Printf("[cloudify-orders] tenant %s delivery failed: %v", tenantID, err)
	} else if delivered > 0 {
		realtime.Publish(ctx, tenantID, realtime.EventCloudifyOrdersUpdated)
	}
	cancel()
	if w.InternbotDraftSender != nil && ctx.Err() == nil {
		now = w.Now()
		if !Claim(w.DB, tenantID, w.owner, now, leaseFor) {
			return
		}
		draftCtx, stopDraft := context.WithTimeout(ctx, deliveryTimeout)
		if err := deliverInternbotDrafts(draftCtx, w.DB, tenantID, settings, w.InternbotDraftSender, now); err != nil {
			log.Printf("[cloudify-orders] tenant %s personal Zalo receipt delivery failed: %v", tenantID, err)
		}
		stopDraft()
	}
	if w.OwnerSender == nil || ctx.Err() != nil {
		return
	}
	now = w.Now()
	if !Claim(w.DB, tenantID, w.owner, now, leaseFor) {
		return
	}
	ownerCtx, stopOwner := context.WithTimeout(ctx, deliveryTimeout)
	defer stopOwner()
	if err := deliverOwnerNotices(ownerCtx, w.DB, tenantID, settings, w.OwnerSender, now); err != nil {
		log.Printf("[cloudify-orders] tenant %s owner notice delivery failed: %v", tenantID, err)
	}
}

func pollDue(watch models.CloudifyOrderWatch, settings Settings, now time.Time) bool {
	if watch.LastPollAt == nil {
		return true
	}
	if watch.NudgedAt != nil && watch.NudgedAt.After(*watch.LastPollAt) {
		return true
	}
	return now.Sub(*watch.LastPollAt) >= settings.PollInterval
}

func deliveryPollDue(watch models.CloudifyOrderWatch, settings Settings, now time.Time) bool {
	if watch.DeliveryLastPollAt == nil {
		return true
	}
	if watch.NudgedAt != nil && watch.NudgedAt.After(*watch.DeliveryLastPollAt) {
		return true
	}
	return now.Sub(*watch.DeliveryLastPollAt) >= settings.PollInterval
}

// pollDeliveries reads recent delivery lists and turns new lines (goods
// leaving for delivery), completed lists and line status changes into outbox events.
func (w *Watcher) pollDeliveries(ctx context.Context, tenantID string, watch models.CloudifyOrderWatch, settings Settings, now time.Time) {
	w.DB.Model(&models.CloudifyOrderWatch{}).Where("tenant_id = ?", tenantID).Update("delivery_last_poll_at", now)
	fail := func(err error) {
		message := "Không đọc được bảng kê giao hàng từ Cloudify."
		if errors.Is(err, ErrNotConfigured) {
			message = "Chưa cấu hình tài khoản Cloudify (Cài đặt → ERP)."
		}
		log.Printf("[cloudify-deliveries] tenant %s poll failed: %v", tenantID, err)
		w.updatePollStatus(ctx, tenantID, map[string]any{"delivery_last_error": message})
	}
	fetcher, err := w.NewFetcher(tenantID)
	if err != nil {
		fail(err)
		return
	}
	if err := w.pollDeliveryListCreations(ctx, fetcher, tenantID, watch, now); err != nil {
		log.Printf("[cloudify-delivery-creations] tenant %s poll failed: %v", tenantID, err)
	}
	lists, ok := fetcher.(DeliveryFetcher)
	if !ok {
		fail(errors.New("fetcher cannot read delivery lists"))
		return
	}
	pollCtx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	rows, err := fetchWithContext(pollCtx, func() ([]map[string]any, error) {
		return lists.DeliveryLists(pollCtx, now.Add(-deliveryWindow), now, settings.Delivery.Endpoint)
	})
	if err != nil {
		fail(err)
		return
	}
	seeding := watch.DeliverySeededAt == nil
	opts := deliveryDiffOptions(watch, now)
	opts.notifyDeliveryCompleted = settings.Notifies(KindDeliveryCompleted)
	opts.followUpDeliveryStatus = HasActiveFollowUp(ctx, w.DB, tenantID, KindDeliveryStatus)
	opts.followUpDeliveryCompletion = HasActiveFollowUp(ctx, w.DB, tenantID, KindDeliveryCompleted)
	result, err := IngestDeliveries(ctx, w.DB, tenantID, rows, SourcePoll, opts, now)
	if err != nil {
		fail(err)
		return
	}
	updates := map[string]any{"delivery_last_ok_at": now, "delivery_last_error": "", "delivery_last_count": result.Fetched}
	if seeding {
		updates["delivery_seeded_at"] = now
		log.Printf("[cloudify-deliveries] tenant %s seeded with %d delivery list lines", tenantID, result.Fetched)
	}
	w.updatePollStatus(ctx, tenantID, updates)
	if len(result.Events) > 0 {
		log.Printf("[cloudify-deliveries] tenant %s: %d delivery change(s) detected", tenantID, len(result.Events))
	}
}

func (w *Watcher) poll(ctx context.Context, tenantID string, watch models.CloudifyOrderWatch, settings Settings, now time.Time) {
	// Record the attempt first so a failing Cloudify is retried at the poll
	// interval, not every tick.
	w.DB.Model(&models.CloudifyOrderWatch{}).Where("tenant_id = ?", tenantID).Update("last_poll_at", now)
	fetcher, err := w.NewFetcher(tenantID)
	if err != nil {
		w.fail(ctx, tenantID, err)
		return
	}
	pollCtx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	rows, err := fetchWithContext(pollCtx, func() ([]map[string]any, error) {
		return fetcher.ByWindow(now.AddDate(0, 0, -settings.WindowDays), now)
	})
	if err != nil {
		w.fail(ctx, tenantID, err)
		return
	}
	seeding := watch.SeededAt == nil
	opts := diffOptions(watch)
	opts.approvalObservedAt = w.Now()
	if settings.Notifies(KindOrderApproved) || HasActiveFollowUp(pollCtx, w.DB, tenantID, KindOrderApproved) {
		opts.approvalByID = readMissingApprovalStatuses(pollCtx, fetcher, tenantID, rows)
		opts.supplementalApprovalAt = w.Now()
	}
	result, err := Ingest(ctx, w.DB, tenantID, rows, SourcePoll, opts, now)
	if err != nil {
		w.fail(ctx, tenantID, err)
		return
	}
	updates := map[string]any{"last_ok_at": now, "last_error": "", "last_count": result.Fetched}
	if seeding {
		updates["seeded_at"] = now
		log.Printf("[cloudify-orders] tenant %s seeded with %d orders", tenantID, result.Fetched)
	}
	if cloudify, ok := fetcher.(*cloudifyFetcher); ok {
		baselineSaved, err := w.pollPackingProgress(pollCtx, cloudify, tenantID, watch.ExportSeededAt, rows, now)
		if err != nil {
			log.Printf("[cloudify-export-slips] tenant=%s poll failed: %v", tenantID, err)
		}
		if baselineSaved && watch.ExportSeededAt == nil {
			updates["export_seeded_at"] = now
		}
	}
	w.updatePollStatus(ctx, tenantID, updates)
	if len(result.Events) > 0 {
		log.Printf("[cloudify-orders] tenant %s: %d order change(s) detected", tenantID, len(result.Events))
	}
}

// diffOptions derives the diff behaviour from the watch state: no events until
// the first snapshot exists, and orders dated before seeding are backfill.
func diffOptions(watch models.CloudifyOrderWatch) DiffOptions {
	if watch.SeededAt == nil {
		return DiffOptions{Seeding: true}
	}
	return DiffOptions{CreatedCutoff: watch.SeededAt.AddDate(0, 0, -1)}
}

func (w *Watcher) fail(ctx context.Context, tenantID string, err error) {
	message := "Không đọc được đơn hàng từ Cloudify."
	if errors.Is(err, ErrNotConfigured) {
		message = "Chưa cấu hình tài khoản Cloudify (Cài đặt → ERP)."
	}
	log.Printf("[cloudify-orders] tenant %s poll failed: %v", tenantID, err)
	w.updatePollStatus(ctx, tenantID, map[string]any{"last_error": message})
}

func (w *Watcher) updatePollStatus(ctx context.Context, tenantID string, updates map[string]any) {
	if err := w.DB.Model(&models.CloudifyOrderWatch{}).Where("tenant_id = ?", tenantID).Updates(updates).Error; err != nil {
		log.Printf("[cloudify-orders] tenant %s could not persist poll status: %v", tenantID, err)
		return
	}
	realtime.Publish(ctx, tenantID, realtime.EventCloudifyOrdersUpdated)
}

// fetchWithContext stops waiting when ctx ends. The Cloudify client has its
// own HTTP timeout; this only bounds how long one poll can block the loop.
func fetchWithContext(ctx context.Context, fetch func() ([]map[string]any, error)) ([]map[string]any, error) {
	type out struct {
		rows []map[string]any
		err  error
	}
	done := make(chan out, 1)
	go func() {
		rows, err := fetch()
		done <- out{rows, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-done:
		return res.rows, res.err
	}
}

// IngestByCode fetches one order by code and ingests it right away. The
// webhook uses it so a change is noticed in about a second instead of at the
// next poll.
func IngestByCode(ctx context.Context, database *gorm.DB, fetcher Fetcher, tenantID, code string, clock func() time.Time) (IngestResult, error) {
	now := clock()
	watch, err := LoadWatch(database, tenantID)
	if err != nil {
		return IngestResult{}, err
	}
	rows, err := fetchWithContext(ctx, func() ([]map[string]any, error) { return fetcher.ByCode(code) })
	if err != nil {
		return IngestResult{}, err
	}
	opts := diffOptions(watch)
	opts.approvalObservedAt = clock()
	settings, settingsErr := LoadSettings(database.WithContext(ctx), tenantID)
	if (settingsErr == nil && settings.Notifies(KindOrderApproved)) || HasActiveFollowUp(ctx, database, tenantID, KindOrderApproved) {
		opts.approvalByID = readMissingApprovalStatuses(ctx, fetcher, tenantID, rows)
		opts.supplementalApprovalAt = clock()
	}
	return Ingest(ctx, database, tenantID, rows, SourceWebhook, opts, now)
}
