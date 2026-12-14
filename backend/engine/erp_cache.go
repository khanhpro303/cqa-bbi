package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// runERPProductCacheJob connects to Cloudify ERP, pulls danhmucvattuhanghoa/search data,
// and caches it to Astra DB keyspace cache_product and collection erp_product_bbi.
func (a *Analyzer) runERPProductCacheJob(ctx context.Context, job models.Job) (*models.JobRun, error) {
	release, err := claimProductCatalogSync(ctx, job)
	if err != nil {
		log.Printf("[erp_cache] job %s: %v", job.Name, err)
		return nil, err
	}
	defer release()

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
		fmt.Sprintf("Job '%s': started ERP product cache sync", job.Name), "", "")

	// 1. Load Cloudify ERP Credentials
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(job.TenantID, a.cfg)
	if err != nil {
		return a.failRun(&run, fmt.Errorf("load ERP credentials: %w", err))
	}
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		return a.failRun(&run, fmt.Errorf("ERP integration is not configured or incomplete for this tenant"))
	}

	// 2. Initialize Cloudify Client
	client := &pkg.CloudifyClient{
		BaseURL:  erpURL,
		DB:       erpDB,
		Login:    erpLogin,
		Password: erpPassword,
	}

	// 3. Fetch products from Cloudify's canonical catalogue endpoint.
	endpointPath := "danhmucvattuhanghoa/search"

	data, err := client.SearchCustomEndpoint(endpointPath, map[string]string{
		"limit": "50000",
	})
	if err != nil {
		return a.failRun(&run, fmt.Errorf("pull ERP products from %s: %w", endpointPath, err))
	}

	// Deduplicate by MA / ma_hang to be safe
	var allProducts []map[string]interface{}
	seenCodes := make(map[string]bool)
	for _, p := range data {
		ma := firstStringVal(p, "MA", "ma", "MA_HANG", "ma_hang")
		if ma != "" {
			if !seenCodes[ma] {
				seenCodes[ma] = true
				allProducts = append(allProducts, p)
			}
		} else {
			allProducts = append(allProducts, p)
		}
	}

	log.Printf("[erp_cache] job %s: fetched %d products from Cloudify ERP", job.Name, len(allProducts))

	// 4. Map products to the cache structure
	cachedProducts := make([]map[string]interface{}, 0, len(allProducts))
	// purchasePrices[i] is cachedProducts[i]'s latest purchase price. It goes
	// to erp_raw_products only, never into the cache document.
	purchasePrices := make([]float64, 0, len(allProducts))
	createdAtUnix := time.Now().Unix()
	for _, p := range allProducts {
		cachedProducts = append(cachedProducts, buildERPProductCacheDoc(p, erpURL, createdAtUnix))
		purchasePrices = append(purchasePrices, firstFloatVal(p, "DON_GIA_MUA_GAN_NHAT", "don_gia_mua_gan_nhat"))
	}

	// Extract unique product groups and save to app_settings table
	var uniqueGroups []string
	groupMap := make(map[string]bool)
	for _, p := range allProducts {
		listTenNhomVthh := getStringVal(p, "LIST_TEN_NHOM_VTHH")
		if listTenNhomVthh == "" {
			listTenNhomVthh = getStringVal(p, "list_ten_nhom_vthh")
		}
		if listTenNhomVthh != "" {
			parts := strings.Split(listTenNhomVthh, ",")
			for _, part := range parts {
				trimmed := strings.TrimSpace(part)
				if trimmed != "" && !groupMap[trimmed] {
					groupMap[trimmed] = true
					uniqueGroups = append(uniqueGroups, trimmed)
				}
			}
		}
	}

	if len(uniqueGroups) > 0 {
		groupJSON, err := json.Marshal(uniqueGroups)
		if err == nil {
			var s models.AppSetting
			errFind := db.DB.Where("tenant_id = ? AND setting_key = 'list_ten_nhom_vthh'", job.TenantID).First(&s).Error
			if errFind == nil {
				db.DB.Model(&s).Updates(map[string]interface{}{
					"value_plain": string(groupJSON),
					"updated_at":  time.Now(),
				})
			} else {
				db.DB.Create(&models.AppSetting{
					ID:         pkg.NewUUID(),
					TenantID:   job.TenantID,
					SettingKey: "list_ten_nhom_vthh",
					ValuePlain: string(groupJSON),
					CreatedAt:  time.Now(),
					UpdatedAt:  time.Now(),
				})
			}
		}
	}

	// 5. Clear local MySQL erp_raw_products for this tenant (full crawl table)
	if errDel := db.DB.Where("tenant_id = ?", job.TenantID).Delete(&models.ERPRawProduct{}).Error; errDel != nil {
		log.Printf("[erp_cache] warn: failed to clear erp_raw_products: %v", errDel)
	}

	// 5.1 Batch insert raw crawl rows to erp_raw_products
	rawProducts := make([]models.ERPRawProduct, 0, len(cachedProducts))
	for i, p := range cachedProducts {
		var price float64
		if val, ok := p["DON_GIA_BAN"].(float64); ok {
			price = val
		}

		now := time.Now()
		rawProducts = append(rawProducts, models.ERPRawProduct{
			ID:                 pkg.NewUUID(),
			TenantID:           job.TenantID,
			MA:                 getStringVal(p, "MA"),
			TEN_DONG_BO_WEB:    getStringVal(p, "TEN_DONG_BO_WEB"),
			TEN:                getStringVal(p, "TEN"),
			THUOC_TINH_1:       getStringVal(p, "THUOC_TINH_1"),
			THUOC_TINH_2:       getStringVal(p, "THUOC_TINH_2"),
			DON_GIA_BAN:        price,
			LINK_ANH:           getStringVal(p, "LINK_ANH"),
			NHAN_HIEU_NAME:     getStringVal(p, "NHAN_HIEU_NAME"),
			LIST_TEN_NHOM_VTHH: getStringVal(p, "LIST_TEN_NHOM_VTHH"),
			KHO:                getStringVal(p, "KHO"),
			MA_CHA:             getStringVal(p, "MA_CHA"),
			DVT:                getStringVal(p, "DVT"),
			CreatedAt:          now,
			UpdatedAt:          now,

			DON_GIA_MUA_GAN_NHAT: purchasePrices[i],
		})
	}

	const chunkSQLSize = 100
	for i := 0; i < len(rawProducts); i += chunkSQLSize {
		end := i + chunkSQLSize
		if end > len(rawProducts) {
			end = len(rawProducts)
		}
		if errCreate := db.DB.Create(rawProducts[i:end]).Error; errCreate != nil {
			log.Printf("[erp_cache] warn: failed to batch insert to erp_raw_products: %v", errCreate)
		}
	}

	// 5.2 Rebuild AI-facing cached_products from raw, applying exclusion filter
	cachedCount, errRebuild := RebuildCachedProductsFromRaw(job.TenantID)
	if errRebuild != nil {
		log.Printf("[erp_cache] warn: failed to rebuild cached_products from raw: %v", errRebuild)
	}

	// 5.3 Sync product embeddings to Astra DB (feature-flagged). Runs async so
	//     it does not block the job-run status write below. Idempotent.
	if errRebuild == nil && os.Getenv("ERP_EMBEDDING_FUZZY_ENABLED") == "true" {
		appCfg, cfgErr := config.Load()
		if cfgErr != nil {
			log.Printf("[erp_cache] embedding sync skipped (config load error): %v", cfgErr)
		} else {
			embedCfg := ProductEmbeddingConfig{
				AstraEndpoint:   appCfg.AstraDBAPIEndpoint,
				AstraToken:      appCfg.AstraDBToken,
				AstraKeyspace:   appCfg.AstraDBKeyspace,
				AstraCollection: appCfg.AstraDBProductCollection,
			}
			go func(tenantID string, embedCfg ProductEmbeddingConfig) {
				syncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				if _, _, _, err := SyncProductEmbeddingsToAstraDB(syncCtx, embedCfg, tenantID); err != nil {
					log.Printf("[erp_cache] embedding sync tenant=%s error: %v", tenantID, err)
				}
			}(job.TenantID, embedCfg)
		}
	}

	finishedAt := time.Now()
	runStatus := "success"
	summaryMsg := fmt.Sprintf("Đã đồng bộ %d sản phẩm từ ERP (cache AI: %d)", len(cachedProducts), cachedCount)
	summaryJSON, _ := json.Marshal(map[string]interface{}{
		"message":                summaryMsg,
		"conversations_analyzed": len(cachedProducts),
		"conversations_found":    len(cachedProducts),
		"conversations_passed":   cachedCount,
	})

	if err := db.DB.Model(&run).Updates(map[string]interface{}{
		"status":      runStatus,
		"finished_at": &finishedAt,
		"summary":     string(summaryJSON),
	}).Error; err != nil {
		log.Printf("[erp_cache] failed to update job run status: %v", err)
	}

	// Update job last run status
	db.DB.Model(&job).Updates(map[string]interface{}{
		"last_run_at":     &finishedAt,
		"last_run_status": runStatus,
		"updated_at":      finishedAt,
	})

	db.LogActivity(job.TenantID, "", "system", "job.run.completed", "job", job.ID,
		fmt.Sprintf("Job '%s': completed, %s", job.Name, summaryMsg), "", "")

	return &run, nil
}

// The product catalogue (danhmucvattuhanghoa/search) changes rarely and one
// pull returns every product, so it is pulled at most once per
// ProductCatalogSyncMinInterval by the schedule, and at most once per
// ProductCatalogManualMinInterval when someone presses "Chạy ngay". Chat
// turns, carts, sales missions and recommendations read the local cache; only
// stock goes to Cloudify live.
var (
	ProductCatalogSyncMinInterval   = envDuration("ERP_PRODUCT_SYNC_MIN_INTERVAL", time.Hour)
	ProductCatalogManualMinInterval = envDuration("ERP_PRODUCT_SYNC_MANUAL_MIN_INTERVAL", 10*time.Minute)
)

// ErrProductCatalogSyncSkipped means the catalogue was pulled recently or is
// being pulled now, so this run did not call Cloudify.
var ErrProductCatalogSyncSkipped = errors.New("product catalogue sync skipped")

func envDuration(key string, fallback time.Duration) time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(key))); err == nil && d >= 0 {
		return d
	}
	return fallback
}

type manualJobRunKey struct{}

// WithManualJobRun marks a run that a person started from the Jobs page.
func WithManualJobRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, manualJobRunKey{}, true)
}

func isManualJobRun(ctx context.Context) bool {
	manual, _ := ctx.Value(manualJobRunKey{}).(bool)
	return manual
}

var productCatalogSyncs = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

// claimProductCatalogSync lets one catalogue pull per tenant run at a time and
// refuses a pull that comes too soon after the last one.
func claimProductCatalogSync(ctx context.Context, job models.Job) (func(), error) {
	productCatalogSyncs.Lock()
	if productCatalogSyncs.running[job.TenantID] {
		productCatalogSyncs.Unlock()
		return nil, fmt.Errorf("%w: another catalogue pull is running", ErrProductCatalogSyncSkipped)
	}
	productCatalogSyncs.running[job.TenantID] = true
	productCatalogSyncs.Unlock()
	release := func() {
		productCatalogSyncs.Lock()
		delete(productCatalogSyncs.running, job.TenantID)
		productCatalogSyncs.Unlock()
	}

	minInterval := ProductCatalogSyncMinInterval
	if isManualJobRun(ctx) {
		minInterval = ProductCatalogManualMinInterval
	}
	if minInterval > 0 && db.DB != nil {
		var last models.JobRun
		err := db.DB.WithContext(ctx).
			Joins("JOIN jobs ON jobs.id = job_runs.job_id").
			Where("job_runs.tenant_id = ? AND jobs.job_type = ? AND job_runs.status IN ?", job.TenantID, "erp_product_cache", []string{"success", "running"}).
			Order("job_runs.started_at DESC").
			First(&last).Error
		if err == nil {
			if since := time.Since(last.StartedAt); since < minInterval {
				release()
				return nil, fmt.Errorf("%w: last pull started %s ago (minimum %s)", ErrProductCatalogSyncSkipped, since.Round(time.Second), minInterval)
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			release()
			return nil, fmt.Errorf("check last catalogue pull: %w", err)
		}
	}
	return release, nil
}

// loadCloudifyCredentials load ERP credentials from settings
func loadCloudifyCredentials(tenantID string, cfg *config.Config) (erpURL, erpDB, erpLogin, erpPassword string, err error) {
	settings := map[string]*string{
		"erp_api_url":      &erpURL,
		"erp_api_db":       &erpDB,
		"erp_api_username": &erpLogin,
	}
	for key, dst := range settings {
		var s models.AppSetting
		if e := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&s).Error; e == nil {
			*dst = strings.TrimSpace(s.ValuePlain)
		}
	}

	// Password is encrypted
	var pwSetting models.AppSetting
	if e := db.DB.Where("tenant_id = ? AND setting_key = 'erp_api_password'", tenantID).First(&pwSetting).Error; e == nil {
		if len(pwSetting.ValueEncrypted) > 0 {
			decrypted, decErr := pkg.Decrypt(pwSetting.ValueEncrypted, cfg.EncryptionKey)
			if decErr != nil {
				err = fmt.Errorf("decrypt ERP password: %w", decErr)
				return
			}
			erpPassword = string(decrypted)
		} else {
			erpPassword = pwSetting.ValuePlain
		}
	}

	return
}

const maxProductImageURLLen = 1024

// buildERPProductCacheDoc maps one Cloudify product payload into the normalized
// document stored in erp_raw_products and cached_products.
func buildERPProductCacheDoc(p map[string]interface{}, erpURL string, createdAt int64) map[string]interface{} {
	ma := firstStringVal(p, "MA", "ma", "MA_HANG", "ma_hang")
	tenDongBoWeb := firstStringVal(p, "TEN_DONG_BO_WEB", "ten_dong_bo_web")
	ten := firstStringVal(p, "TEN", "ten", "TEN_HANG", "ten_hang")
	thuocTinh1 := firstStringVal(p, "THUOC_TINH_1", "thuoc_tinh_1")
	thuocTinh2 := firstStringVal(p, "THUOC_TINH_2", "thuoc_tinh_2")
	donGiaBanVal := firstFloatVal(p, "DON_GIA_BAN", "don_gia_ban", "DON_GIA", "don_gia")
	linkAnh := resolveProductImageURL(p, erpURL)
	nhanHieuName := firstStringVal(p, "NHAN_HIEU", "nhan_hieu", "NHAN_HIEU_NAME", "nhan_hieu_name")
	kho := firstStringVal(p, "KHO_NGAM_DINH_ID", "kho_ngam_dinh_id", "KHO", "kho", "KHOSP", "khosp")
	maCha := firstStringVal(p, "MA_CHA", "ma_cha")
	dvt := firstStringVal(p, "DVT_CHINH_ID", "dvt_chinh_id", "DVT", "dvt")
	listTenNhomVthh := firstStringVal(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh")

	vectorizeFields := []struct {
		label string
		value string
	}{
		{"Mã", ma},
		{"Tên", ten},
		{"Đồng bộ web", tenDongBoWeb},
		{"Nhãn hiệu", nhanHieuName},
		{"Nhóm", listTenNhomVthh},
		{"Đơn vị tính", dvt},
		{"Kho", kho},
		{"Màu sắc", thuocTinh1},
		{"Kích thước", thuocTinh2},
	}
	vectorizeParts := make([]string, 0, len(vectorizeFields))
	for _, f := range vectorizeFields {
		if f.value != "" {
			vectorizeParts = append(vectorizeParts, fmt.Sprintf("%s: %s", f.label, f.value))
		}
	}

	return map[string]interface{}{
		"MA":                 ma,
		"TEN_DONG_BO_WEB":    tenDongBoWeb,
		"TEN":                ten,
		"THUOC_TINH_1":       thuocTinh1,
		"THUOC_TINH_2":       thuocTinh2,
		"DON_GIA_BAN":        donGiaBanVal,
		"LINK_ANH":           linkAnh,
		"NHAN_HIEU_NAME":     nhanHieuName,
		"LIST_TEN_NHOM_VTHH": listTenNhomVthh,
		"KHO":                kho,
		"MA_CHA":             maCha,
		"DVT":                dvt,
		"$vectorize":         strings.Join(vectorizeParts, ". ") + ".",
		"created_at":         createdAt,
	}
}

func firstStringVal(m map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if v := getStringVal(m, key); v != "" {
			return v
		}
	}
	return ""
}

func firstFloatVal(m map[string]interface{}, keys ...string) float64 {
	for _, key := range keys {
		if v, ok := getFloatVal(m, key); ok && v != 0 {
			return v
		}
	}
	return 0
}

// resolveProductImageURL extracts a valid product image URL, preferring an
// explicit LINK_ANH URL and falling back to Cloudify's uploaded binary image URL
// (image/image_url) when LINK_ANH is empty or Odoo's false sentinel.
func resolveProductImageURL(p map[string]interface{}, erpURL string) string {
	for _, key := range []string{"LINK_ANH", "link_anh", "image", "IMAGE", "image_url", "IMAGE_URL"} {
		raw := coalesceFalse(getStringVal(p, key))
		if raw == "" {
			continue
		}
		if normalized := normalizeProductImageURL(raw, erpURL); normalized != "" {
			return normalized
		}
	}
	return ""
}

func cloudifyWebBaseURL(erpURL string) string {
	base := strings.TrimRight(strings.TrimSpace(erpURL), "/")
	if strings.Contains(base, "bbiapi.cloudify.vn") {
		return strings.Replace(base, "bbiapi.cloudify.vn", "bbi.cloudify.vn", 1)
	}
	return base
}

func normalizeProductImageURL(raw, erpURL string) string {
	candidate := strings.TrimSpace(raw)
	if strings.HasPrefix(candidate, "/web/") {
		if base := cloudifyWebBaseURL(erpURL); base != "" {
			candidate = base + candidate
		}
	}
	if len(candidate) > maxProductImageURLLen {
		return ""
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Host == "" {
		return ""
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return ""
	}
	return candidate
}

func getStringVal(m map[string]interface{}, key string) string {
	if val, ok := m[key]; ok && val != nil {
		switch v := val.(type) {
		case string:
			return v
		case bool:
			if !v {
				return ""
			}
			return "true"
		case []interface{}:
			if len(v) > 1 {
				if s, ok := v[1].(string); ok && !strings.EqualFold(strings.TrimSpace(s), "false") {
					return s
				}
			}
			if len(v) > 0 {
				if v[0] == nil {
					return ""
				}
				if b, ok := v[0].(bool); ok && !b {
					return ""
				}
				return fmt.Sprintf("%v", v[0])
			}
		default:
			return fmt.Sprintf("%v", val)
		}
	}
	return ""
}

// RebuildCachedProductsFromRaw rewrites the AI-facing cached_products table
// for a tenant by streaming erp_raw_products and skipping rows whose MA_CHA
// appears in erp_parent_sku_exclusions. Returns the number of cached rows
// written.
func RebuildCachedProductsFromRaw(tenantID string) (int, error) {
	// Load exclusion set
	var exclusions []models.ERPParentSKUExclusion
	if err := db.DB.Where("tenant_id = ?", tenantID).Find(&exclusions).Error; err != nil {
		return 0, fmt.Errorf("load exclusions: %w", err)
	}
	excludedSet := make(map[string]struct{}, len(exclusions))
	for _, e := range exclusions {
		excludedSet[strings.TrimSpace(e.ParentSKU)] = struct{}{}
	}

	// Clear existing cache for this tenant
	if err := db.DB.Where("tenant_id = ?", tenantID).Delete(&models.CachedProduct{}).Error; err != nil {
		return 0, fmt.Errorf("clear cached_products: %w", err)
	}

	const insertChunk = 100
	buffer := make([]models.CachedProduct, 0, insertChunk)
	inserted := 0

	flush := func() error {
		if len(buffer) == 0 {
			return nil
		}
		if err := db.DB.Create(buffer).Error; err != nil {
			return fmt.Errorf("bulk insert cached_products: %w", err)
		}
		inserted += len(buffer)
		buffer = buffer[:0]
		return nil
	}

	var rawBatch []models.ERPRawProduct
	err := db.DB.Where("tenant_id = ?", tenantID).
		FindInBatches(&rawBatch, 500, func(_ *gorm.DB, _ int) error {
			now := time.Now()
			for _, r := range rawBatch {
				if _, skip := excludedSet[strings.TrimSpace(r.MA_CHA)]; skip {
					continue
				}
				buffer = append(buffer, models.CachedProduct{
					ID:                 pkg.NewUUID(),
					TenantID:           r.TenantID,
					MA:                 r.MA,
					TEN_DONG_BO_WEB:    r.TEN_DONG_BO_WEB,
					TEN:                r.TEN,
					THUOC_TINH_1:       r.THUOC_TINH_1,
					THUOC_TINH_2:       r.THUOC_TINH_2,
					DON_GIA_BAN:        r.DON_GIA_BAN,
					LINK_ANH:           r.LINK_ANH,
					NHAN_HIEU_NAME:     r.NHAN_HIEU_NAME,
					LIST_TEN_NHOM_VTHH: r.LIST_TEN_NHOM_VTHH,
					KHO:                r.KHO,
					MA_CHA:             r.MA_CHA,
					DVT:                r.DVT,
					CreatedAt:          now,
					UpdatedAt:          now,
				})
				if len(buffer) >= insertChunk {
					if err := flush(); err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
	if err != nil {
		return inserted, fmt.Errorf("stream raw products: %w", err)
	}
	if err := flush(); err != nil {
		return inserted, err
	}
	return inserted, nil
}

func getFloatVal(m map[string]interface{}, key string) (float64, bool) {
	if val, ok := m[key]; ok && val != nil {
		switch v := val.(type) {
		case float64:
			return v, true
		case float32:
			return float64(v), true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f, true
			}
		}
	}
	return 0, false
}
