package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"sort"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	managedCatalogImageID       = "cqa-photo-v1:"
	catalogImageProfileRevision = "foreground-grid-v1"
)

type catalogImageSource struct {
	catalogImageSyncDocument
	imageURL string
}

type catalogImageSourceSnapshot struct {
	sources map[string]catalogImageSource
}

func loadCatalogImageSources(ctx context.Context, conn *gorm.DB, tenantID, parentCode string, checkComplete bool) (catalogImageSourceSnapshot, error) {
	var rows []models.CachedProduct
	err := conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if checkComplete {
			if err := checkCatalogImageSourceComplete(tx, tenantID); err != nil {
				return err
			}
		}
		query := tx.Model(&models.CachedProduct{}).
			Select("ma, ma_cha, ten_dong_bo_web, ten, thuoc_tinh_1, thuoc_tinh_2, link_anh, nhan_hieu_name, list_ten_nhom_vthh").
			Where("tenant_id = ? AND ma <> '' AND ma_cha <> '' AND link_anh <> ''", tenantID).
			Scopes(ExcludeDKCopies)
		if parentCode != "" {
			query = query.Where("ma_cha = ?", parentCode)
		}
		return query.Order("ma, id").Find(&rows).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return catalogImageSourceSnapshot{}, fmt.Errorf("read ERP catalog cache: %w", err)
	}
	return catalogImageSourceSnapshot{sources: catalogImageSources(tenantID, rows)}, nil
}

// The ERP job rebuilds the raw table, then the bot-facing cache, in separate
// batches. An empty or incomplete snapshot must never trigger bulk pruning.
func checkCatalogImageSourceComplete(tx *gorm.DB, tenantID string) error {
	var cached, expected int64
	if err := tx.Model(&models.CachedProduct{}).Where("tenant_id = ?", tenantID).Count(&cached).Error; err != nil {
		return err
	}
	excluded := tx.Table("erp_parent_sku_exclusions AS e").Select("1").
		Where("e.tenant_id = p.tenant_id AND BINARY TRIM(e.parent_sku) = BINARY TRIM(p.ma_cha)")
	err := tx.Table("erp_raw_products AS p").Where("p.tenant_id = ? AND NOT EXISTS (?)", tenantID, excluded).Count(&expected).Error
	if err != nil {
		return err
	}
	if cached == 0 || cached != expected {
		return fmt.Errorf("ERP catalog cache is empty or rebuilding (cached=%d expected=%d)", cached, expected)
	}
	return nil
}

func catalogImageSources(tenantID string, rows []models.CachedProduct) map[string]catalogImageSource {
	out := make(map[string]catalogImageSource, len(rows))
	for _, row := range rows {
		sku, parent := strings.TrimSpace(row.MA), strings.TrimSpace(row.MA_CHA)
		imageURL := strings.TrimSpace(row.LINK_ANH)
		if sku == "" || parent == "" || IsDKCopy(sku, parent) {
			continue
		}
		sourceURL, err := url.Parse(imageURL)
		if err != nil || sourceURL.Scheme != "https" || sourceURL.Hostname() == "" || sourceURL.User != nil || sourceURL.Fragment != "" {
			continue
		}
		name := catalogImageDisplayName(row)
		category := strings.TrimSpace(row.LIST_TEN_NHOM_VTHH)
		// Each colorway gets one representative photo per permission scope.
		// ERP image URLs can differ between sizes even when the photo is identical.
		imageID := catalogImageFingerprint(parent, normalizeCatalogImageName(name),
			normalizeCatalogImageName(strings.TrimSpace(row.NHAN_HIEU_NAME)), catalogImageScopeGroups(category))
		id := managedCatalogImageID + tenantID + ":" + imageID
		if found, ok := out[id]; ok && found.SKU <= sku {
			continue
		}
		out[id] = catalogImageSource{
			catalogImageSyncDocument: catalogImageSyncDocument{
				ID: id, TenantID: tenantID, ImageID: imageID, ParentCode: parent,
				SKU: sku, Name: name, Category: category,
				Fingerprint:     catalogImageFingerprint(imageID, name, category, sku, imageURL, CatalogImageEncoderRevision, catalogImageProfileRevision),
				EncoderRevision: CatalogImageEncoderRevision,
			},
			imageURL: imageURL,
		}
	}
	return out
}

func catalogImageDisplayName(row models.CachedProduct) string {
	name := strings.TrimSpace(row.TEN)
	size := strings.TrimSpace(row.THUOC_TINH_2)
	for _, separator := range []string{" - ", " – ", " — "} {
		if last := strings.LastIndex(name, separator); last >= 0 && size != "" &&
			strings.EqualFold(strings.TrimSpace(name[last+len(separator):]), size) {
			name = name[:last]
			break
		}
	}
	if name == "" {
		name = strings.TrimSpace(row.TEN_DONG_BO_WEB)
	}
	if color := strings.TrimSpace(row.THUOC_TINH_1); color != "" && !strings.EqualFold(color, "false") &&
		!strings.Contains(strings.ToLower(name), strings.ToLower(color)) {
		name = strings.Trim(strings.Join([]string{name, color}, " — "), " —")
	}
	if name == "" {
		return strings.TrimSpace(row.MA_CHA)
	}
	return name
}

func catalogImageScopeGroups(raw string) string {
	groups := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '|' || r == '\n' })
	for i := range groups {
		groups[i] = normalizeCatalogImageName(groups[i])
	}
	sort.Strings(groups)
	return strings.Join(groups, "\x00")
}

func catalogImageFingerprint(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func sameCatalogImageSources(a, b catalogImageSourceSnapshot) bool {
	return maps.Equal(a.sources, b.sources)
}
