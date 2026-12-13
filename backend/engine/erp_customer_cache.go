package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// defaultCustomerEndpoint is Cloudify's canonical customer-list endpoint.
const defaultCustomerEndpoint = "khach_hang/search"

// runERPCustomerCacheJob connects to Cloudify ERP, pulls the customer list
// (khach_hang/search), and caches it to local MySQL (cached_customers) for fast
// lookup. It does NOT push anything to Astra DB.
func (a *Analyzer) runERPCustomerCacheJob(ctx context.Context, job models.Job) (*models.JobRun, error) {
	now := time.Now()
	run := models.JobRun{
		ID:        pkg.NewUUID(),
		JobID:     job.ID,
		TenantID:  job.TenantID,
		StartedAt: now,
		Status:    "running",
		Summary:   "{}",
		CreatedAt: now,
	}
	if err := db.DB.Create(&run).Error; err != nil {
		return nil, fmt.Errorf("failed to create job run: %w", err)
	}

	db.LogActivity(job.TenantID, "", "system", "job.run.started", "job", job.ID,
		fmt.Sprintf("Job '%s': started ERP customer cache sync", job.Name), "", "")

	// 1. Load Cloudify ERP credentials
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(job.TenantID, a.cfg)
	if err != nil {
		return a.failRun(&run, fmt.Errorf("load ERP credentials: %w", err))
	}
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		return a.failRun(&run, fmt.Errorf("ERP integration is not configured or incomplete for this tenant"))
	}

	// 2. Initialize Cloudify client
	client := &pkg.CloudifyClient{
		BaseURL:  erpURL,
		DB:       erpDB,
		Login:    erpLogin,
		Password: erpPassword,
	}

	// 3. Fetch from Cloudify's canonical customer endpoint.
	endpointPath := defaultCustomerEndpoint

	data, err := client.SearchCustomEndpoint(endpointPath, map[string]string{
		"limit": "50000",
	})
	if err != nil {
		return a.failRun(&run, fmt.Errorf("pull ERP customers from %s: %w", endpointPath, err))
	}

	// 4. Deduplicate by MA, skipping any customer code on the exclusion list.
	excludedSet := loadCustomerExclusionSet(job.TenantID)
	seenCodes := make(map[string]bool)
	customers := make([]models.CachedCustomer, 0, len(data))
	insertedNow := time.Now()
	for _, c := range data {
		ma := getStringVal(c, "MA")
		if ma == "" {
			ma = getStringVal(c, "ma")
		}
		if _, skip := excludedSet[strings.TrimSpace(ma)]; skip {
			continue
		}
		if ma != "" {
			if seenCodes[ma] {
				continue
			}
			seenCodes[ma] = true
		}

		erpIDFloat, _ := getFloatVal(c, "id")
		if erpIDFloat == 0 {
			erpIDFloat, _ = getFloatVal(c, "ID")
		}

		customers = append(customers, models.CachedCustomer{
			ID:              pkg.NewUUID(),
			TenantID:        job.TenantID,
			ERP_ID:          int64(erpIDFloat),
			MA:              ma,
			HO_VA_TEN:       coalesceFalse(firstNonEmpty(getStringVal(c, "HO_VA_TEN"), getStringVal(c, "ho_va_ten"))),
			EMAIL:           coalesceFalse(firstNonEmpty(getStringVal(c, "EMAIL"), getStringVal(c, "email"))),
			DIA_CHI:         coalesceFalse(firstNonEmpty(getStringVal(c, "DIA_CHI"), getStringVal(c, "dia_chi"))),
			DIEN_THOAI:      coalesceFalse(firstNonEmpty(getStringVal(c, "DIEN_THOAI"), getStringVal(c, "dien_thoai"))),
			ERP_CREATE_DATE: coalesceFalse(firstNonEmpty(getStringVal(c, "create_date"), getStringVal(c, "CREATE_DATE"))),
			CreatedAt:       insertedNow,
			UpdatedAt:       insertedNow,
		})
	}

	log.Printf("[customer_cache] job %s: fetched %d khách hàng from Cloudify ERP", job.Name, len(customers))

	// 5. Classify ERP addresses before opening the cache transaction.
	locationErr := a.enrichCustomerCacheLocations(ctx, job.TenantID, customers)
	if locationErr != nil {
		log.Printf("[customer_cache] job %s: address enrichment incomplete: %v", job.Name, locationErr)
	}
	stats := summarizeCustomerLocations(customers)

	// 6. Replace the tenant cache atomically so a failed insert preserves the old rows.
	if err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ?", job.TenantID).Delete(&models.CachedCustomer{}).Error; err != nil {
			return fmt.Errorf("clear cached_customers: %w", err)
		}
		if len(customers) > 0 {
			if err := tx.CreateInBatches(customers, 100).Error; err != nil {
				return fmt.Errorf("insert cached_customers: %w", err)
			}
		}
		return nil
	}); err != nil {
		failedRun, runErr := a.failRun(&run, fmt.Errorf("replace customer cache: %w", err))
		if statusErr := db.DB.Model(&job).Updates(map[string]interface{}{
			"last_run_at":     failedRun.FinishedAt,
			"last_run_status": failedRun.Status,
		}).Error; statusErr != nil {
			log.Printf("[customer_cache] failed to update job last run status: %v", statusErr)
		}
		return failedRun, runErr
	}

	finishedAt := time.Now()
	runStatus := "success"
	summaryMsg := stats.message(len(customers))
	summaryFields := map[string]interface{}{
		"message":                summaryMsg,
		"conversations_analyzed": len(customers),
		"conversations_found":    len(customers),
		"conversations_passed":   len(customers),
		"customers_with_address": stats.withAddress,
		"regions_enriched":       stats.provinces,
		"coordinates_enriched":   stats.coordinates,
		"coordinates_by_level":   stats.byPrecision,
		"provinces_unknown":      stats.unknown,
		"locations_pending":      stats.pending,
	}
	if locationErr != nil {
		summaryFields["location_enrichment_error"] = locationErr.Error()
	}
	summaryJSON, _ := json.Marshal(summaryFields)

	if err := db.DB.Model(&run).Updates(map[string]interface{}{
		"status":      runStatus,
		"finished_at": &finishedAt,
		"summary":     string(summaryJSON),
	}).Error; err != nil {
		log.Printf("[customer_cache] failed to update job run status: %v", err)
	}

	db.DB.Model(&job).Updates(map[string]interface{}{
		"last_run_at":     &finishedAt,
		"last_run_status": runStatus,
		"updated_at":      finishedAt,
	})

	db.LogActivity(job.TenantID, "", "system", "job.run.completed", "job", job.ID,
		fmt.Sprintf("Job '%s': completed, %s", job.Name, summaryMsg), "", "")

	return &run, nil
}

type customerLocationStats struct {
	withAddress, provinces, coordinates, unknown, pending int
	byPrecision                                           map[string]int
}

func summarizeCustomerLocations(customers []models.CachedCustomer) customerLocationStats {
	stats := customerLocationStats{byPrecision: map[string]int{}}
	for _, customer := range customers {
		if UntrustedText(customer.DIA_CHI) == "" {
			continue
		}
		stats.withAddress++
		switch {
		case customer.Province == nil:
			stats.pending++
		case *customer.Province == "":
			stats.unknown++
		default:
			stats.provinces++
		}
		if customer.Lat != nil && customer.Long != nil {
			stats.coordinates++
			stats.byPrecision[customer.LocationPrecision]++
		}
	}
	return stats
}

func (s customerLocationStats) message(total int) string {
	msg := fmt.Sprintf("Đã đồng bộ %d khách hàng từ ERP. %d khách có địa chỉ: xác định được tỉnh/thành và miền cho %d khách, có tọa độ cho %d khách", total, s.withAddress, s.provinces, s.coordinates)
	if s.coordinates > 0 {
		var levels []string
		for _, level := range []struct{ key, label string }{
			{LocationPrecisionStreet, "theo số nhà/đường"}, {LocationPrecisionWard, "theo phường/xã"},
			{LocationPrecisionDistrict, "theo quận/huyện"}, {LocationPrecisionProvince, "lấy điểm đại diện của tỉnh"},
			{"", "ước tính cũ chưa rõ mức chính xác"},
		} {
			if n := s.byPrecision[level.key]; n > 0 {
				levels = append(levels, fmt.Sprintf("%d %s", n, level.label))
			}
		}
		msg += " (" + strings.Join(levels, ", ") + ")"
	}
	if s.unknown > 0 {
		msg += fmt.Sprintf(". %d địa chỉ AI không đủ căn cứ để xác định tỉnh", s.unknown)
	}
	if s.pending > 0 {
		msg += fmt.Sprintf(". Còn %d khách chờ AI xử lý địa chỉ ở lần chạy sau", s.pending)
	}
	return msg
}

// coalesceFalse normalizes Cloudify's "empty" sentinels to "". Empty fields can
// come back as the boolean false (rendered "false") or the literal string
// "false"/"False".
func coalesceFalse(s string) string {
	t := strings.TrimSpace(s)
	if strings.EqualFold(t, "false") {
		return ""
	}
	return t
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// loadCustomerExclusionSet returns the set of customer codes (MA, trimmed) that
// the tenant has marked as excluded from the customer cache. On error it returns
// an empty set so a transient DB issue never silently caches excluded customers
// by widening the result — it just fails open to "nothing excluded".
func loadCustomerExclusionSet(tenantID string) map[string]struct{} {
	var exclusions []models.ERPCustomerCodeExclusion
	set := make(map[string]struct{})
	if err := db.DB.Where("tenant_id = ?", tenantID).Find(&exclusions).Error; err != nil {
		log.Printf("[customer_cache] warn: failed to load customer exclusions: %v", err)
		return set
	}
	for _, e := range exclusions {
		set[strings.TrimSpace(e.CustomerCode)] = struct{}{}
	}
	return set
}

// ApplyCustomerCodeExclusions removes every cached_customers row whose MA is on
// the tenant's exclusion list and returns the number of cached_customers rows
// that remain. It is the immediate-effect counterpart to RebuildCachedProductsFromRaw:
// admins call it after editing the exclusion list so removals take effect without
// waiting for the next ERP sync. (Un-excluding a code only restores the customer
// on the next sync, since there is no raw customer table to rebuild from.)
func ApplyCustomerCodeExclusions(tenantID string) (int, error) {
	excludedSet := loadCustomerExclusionSet(tenantID)
	if len(excludedSet) > 0 {
		codes := make([]string, 0, len(excludedSet))
		for code := range excludedSet {
			if code != "" {
				codes = append(codes, code)
			}
		}
		if len(codes) > 0 {
			if err := db.DB.Where("tenant_id = ? AND ma IN ?", tenantID, codes).
				Delete(&models.CachedCustomer{}).Error; err != nil {
				return 0, fmt.Errorf("prune excluded customers: %w", err)
			}
		}
	}

	var remaining int64
	if err := db.DB.Model(&models.CachedCustomer{}).
		Where("tenant_id = ?", tenantID).Count(&remaining).Error; err != nil {
		return 0, fmt.Errorf("count cached customers: %w", err)
	}
	return int(remaining), nil
}
