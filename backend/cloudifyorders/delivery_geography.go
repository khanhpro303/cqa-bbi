package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/geo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const KeyDeliveryGeography = "cloudify_order_delivery_geography"

type DeliveryZone struct {
	ID            string   `json:"id"`
	ExtraDays     int      `json:"extra_days"`
	ProvinceCodes []string `json:"province_codes"`
}

type DeliveryGeography struct {
	Zones []DeliveryZone `json:"zones"`
}

type DeliveryProvince struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

func DeliveryProvinces() []DeliveryProvince { return slices.Clone(deliveryProvinces) }

var deliveryProvinces = []DeliveryProvince{
	{"01", "Hà Nội"}, {"04", "Cao Bằng"}, {"08", "Tuyên Quang"}, {"11", "Điện Biên"},
	{"12", "Lai Châu"}, {"14", "Sơn La"}, {"15", "Lào Cai"}, {"19", "Thái Nguyên"},
	{"20", "Lạng Sơn"}, {"22", "Quảng Ninh"}, {"24", "Bắc Ninh"}, {"25", "Phú Thọ"},
	{"31", "Hải Phòng"}, {"33", "Hưng Yên"}, {"37", "Ninh Bình"}, {"38", "Thanh Hóa"},
	{"40", "Nghệ An"}, {"42", "Hà Tĩnh"}, {"44", "Quảng Trị"}, {"46", "Huế"},
	{"48", "Đà Nẵng"}, {"51", "Quảng Ngãi"}, {"52", "Gia Lai"}, {"56", "Khánh Hòa"},
	{"66", "Đắk Lắk"}, {"68", "Lâm Đồng"}, {"75", "Đồng Nai"}, {"79", "TP. Hồ Chí Minh"},
	{"80", "Tây Ninh"}, {"82", "Đồng Tháp"}, {"86", "Vĩnh Long"}, {"91", "An Giang"},
	{"92", "Cần Thơ"}, {"96", "Cà Mau"},
}

func DefaultDeliveryGeography() DeliveryGeography {
	return DeliveryGeography{Zones: []DeliveryZone{
		{ID: "north", ExtraDays: 7, ProvinceCodes: []string{
			"01", "04", "08", "11", "12", "14", "15", "19", "20", "22", "24", "25", "31", "33", "37", "38", "40", "42", "44", "46",
		}},
		{ID: "central", ExtraDays: 5, ProvinceCodes: []string{"48", "51", "52", "66"}},
		{ID: "south", ExtraDays: 3, ProvinceCodes: []string{"56", "68", "75", "80", "82", "86", "91", "92", "96"}},
		{ID: "hcm", ExtraDays: 0, ProvinceCodes: []string{"79"}},
	}}
}

func (g DeliveryGeography) Normalize() (DeliveryGeography, error) {
	defaults := DefaultDeliveryGeography()
	if len(g.Zones) != len(defaults.Zones) {
		return DeliveryGeography{}, fmt.Errorf("cần cấu hình đủ bốn vùng giao hàng")
	}
	zonesByID := make(map[string]DeliveryZone, len(g.Zones))
	seenProvinces := make(map[string]bool, len(deliveryProvinces))
	for _, zone := range g.Zones {
		if _, duplicate := zonesByID[zone.ID]; duplicate || zone.ExtraDays < 0 || zone.ExtraDays > 365 {
			return DeliveryGeography{}, fmt.Errorf("vùng trùng hoặc số ngày cộng thêm nằm ngoài khoảng 0–365")
		}
		if zone.ID == "hcm" && (zone.ExtraDays != 0 || !slices.Equal(zone.ProvinceCodes, []string{"79"})) {
			return DeliveryGeography{}, fmt.Errorf("TP. Hồ Chí Minh luôn dùng ngày giao dự kiến gốc (+0 ngày)")
		}
		for _, code := range zone.ProvinceCodes {
			if !isDeliveryProvince(code) || seenProvinces[code] {
				return DeliveryGeography{}, fmt.Errorf("mã tỉnh/thành không hợp lệ hoặc có mặt ở nhiều vùng")
			}
			seenProvinces[code] = true
		}
		zone.ProvinceCodes = slices.Clone(zone.ProvinceCodes)
		if zone.ProvinceCodes == nil {
			zone.ProvinceCodes = []string{}
		}
		slices.Sort(zone.ProvinceCodes)
		zonesByID[zone.ID] = zone
	}
	if len(seenProvinces) != len(deliveryProvinces) {
		return DeliveryGeography{}, fmt.Errorf("mỗi tỉnh/thành cần thuộc một vùng giao hàng")
	}
	for i, zone := range defaults.Zones {
		saved, ok := zonesByID[zone.ID]
		if !ok {
			return DeliveryGeography{}, fmt.Errorf("mã vùng giao hàng không hợp lệ")
		}
		defaults.Zones[i] = saved
	}
	return defaults, nil
}

func parseDeliveryGeography(raw string) DeliveryGeography {
	var geography DeliveryGeography
	if json.Unmarshal([]byte(raw), &geography) == nil {
		if normalized, err := geography.Normalize(); err == nil {
			return normalized
		}
	}
	return DefaultDeliveryGeography()
}

func LoadDeliveryGeography(database *gorm.DB, tenantID string) (DeliveryGeography, error) {
	values, err := loadPlain(database, tenantID, []string{KeyDeliveryGeography})
	if err != nil {
		return DeliveryGeography{}, err
	}
	return parseDeliveryGeography(values[KeyDeliveryGeography]), nil
}

func (g DeliveryGeography) extraDays(provinceCode string) int {
	for _, zone := range g.Zones {
		if slices.Contains(zone.ProvinceCodes, provinceCode) {
			return zone.ExtraDays
		}
	}
	return 0
}

// MaxExtraDays is the longest zone allowance, used when the province of an
// approved order is unknown so the promised date is not too early.
func (g DeliveryGeography) MaxExtraDays() int {
	most := 0
	for _, zone := range g.Zones {
		most = max(most, zone.ExtraDays)
	}
	return most
}

// eventExtraDays is the allowance added to an approval's delivery date.
func (g DeliveryGeography) eventExtraDays(event models.CloudifyOrderEvent) int {
	if event.DeliveryProvinceSource == DeliveryProvinceUnknown {
		return g.MaxExtraDays()
	}
	return g.extraDays(event.DeliveryProvinceCode)
}

func isDeliveryProvince(code string) bool {
	return slices.ContainsFunc(deliveryProvinces, func(province DeliveryProvince) bool { return province.Code == code })
}

// Where an approval's delivery province came from.
const (
	DeliveryProvinceFromOrder    = "order"
	DeliveryProvinceFromCustomer = "customer"
	DeliveryProvinceUnknown      = "unknown"
)

// orderDeliveryText is what AI reads for an order's province: the ERP's
// shipping province field and the shipping address, as written.
func orderDeliveryText(orderRow map[string]any) string {
	province, _ := customerERPReference(orderRow["TINH_THANH_GIAO_HANG"])
	address := firstString(orderRow, "DIA_CHI_GIAO_HANG", "DIA_CHI_NHAN_HANG")
	var parts []string
	if province = strings.TrimSpace(province); province != "" {
		parts = append(parts, "Tỉnh/thành giao hàng: "+province)
	}
	if address = strings.TrimSpace(address); address != "" {
		parts = append(parts, "Địa chỉ giao hàng: "+address)
	}
	return strings.Join(parts, ". ")
}

func deliveryTextHash(text string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(text), " "))))
	return hex.EncodeToString(sum[:])
}

// AddressLocator reads provinces from free text; engine.AddressLocator in
// production, a stub in tests.
type AddressLocator interface {
	Resolve(ctx context.Context, addresses []string) ([]engine.AddressProvince, error)
}

// NewAddressLocator returns the tenant's locator and the version of its
// prompt and model. Tests replace it.
var NewAddressLocator = func(tenantID string) (AddressLocator, string, error) {
	locator, err := engine.NewAddressLocator(tenantID)
	if err != nil {
		return nil, "", err
	}
	return locator, locator.Version, nil
}

// orderProvinceTimeout bounds the AI call made while ingesting orders, so a
// slow model delays a webhook by seconds, not minutes. Addresses it misses
// fall back to the customer's province and are asked again next time.
const orderProvinceTimeout = 30 * time.Second

// readOrderProvinces asks AI for the province of every newly approved
// order's shipping text that is not cached yet, before the ingest
// transaction opens. It returns hash -> province code ("" = AI found none)
// for every text with a decision.
func readOrderProvinces(ctx context.Context, database *gorm.DB, tenantID string, orders []Order, rawByFingerprint map[string]map[string]any) map[string]string {
	textByHash := map[string]string{}
	var ids []int64
	for _, order := range orders {
		if order.ApprovalStatus != approvalApproved {
			continue
		}
		if text := orderDeliveryText(rawByFingerprint[order.Fingerprint]); text != "" {
			textByHash[deliveryTextHash(text)] = text
			ids = append(ids, order.ID)
		}
	}
	decided := map[string]string{}
	if len(textByHash) == 0 {
		return decided
	}
	// Orders already approved before this poll create no approval event.
	var known []int64
	if err := database.WithContext(ctx).Model(&models.CloudifyOrderSnapshot{}).
		Where("tenant_id = ? AND order_id IN ? AND approval_status = ?", tenantID, ids, approvalApproved).
		Pluck("order_id", &known).Error; err == nil && len(known) > 0 {
		textByHash = map[string]string{}
		for _, order := range orders {
			if order.ApprovalStatus == approvalApproved && !slices.Contains(known, order.ID) {
				if text := orderDeliveryText(rawByFingerprint[order.Fingerprint]); text != "" {
					textByHash[deliveryTextHash(text)] = text
				}
			}
		}
		if len(textByHash) == 0 {
			return decided
		}
	}
	hashes := make([]string, 0, len(textByHash))
	for hash := range textByHash {
		hashes = append(hashes, hash)
	}
	var cached []models.DeliveryAddressProvince
	if err := database.WithContext(ctx).Where("tenant_id = ? AND address_hash IN ?", tenantID, hashes).Find(&cached).Error; err != nil {
		log.Printf("[cloudify-orders] tenant %s: read cached shipping provinces: %v", tenantID, err)
	}
	locator, version, locatorErr := NewAddressLocator(tenantID)
	for _, row := range cached {
		// An "unknown" answer from another prompt or model is asked again.
		if row.ProvinceCode != "" || locatorErr != nil || row.Version == version {
			decided[row.AddressHash] = row.ProvinceCode
		}
	}
	var missing []string
	for _, hash := range hashes {
		if _, ok := decided[hash]; !ok {
			missing = append(missing, hash)
		}
	}
	if len(missing) == 0 {
		return decided
	}
	if locatorErr != nil {
		log.Printf("[cloudify-orders] tenant %s: shipping province AI unavailable, using customer provinces: %v", tenantID, locatorErr)
		return decided
	}
	texts := make([]string, len(missing))
	for i, hash := range missing {
		texts[i] = textByHash[hash]
	}
	aiCtx, cancel := context.WithTimeout(ctx, orderProvinceTimeout)
	defer cancel()
	answers, err := locator.Resolve(aiCtx, texts)
	if err != nil {
		log.Printf("[cloudify-orders] tenant %s: %v", tenantID, err)
	}
	now := time.Now()
	var rows []models.DeliveryAddressProvince
	for i, answer := range answers {
		if !answer.Decided || (answer.Code != "" && !isDeliveryProvince(answer.Code)) {
			continue
		}
		decided[missing[i]] = answer.Code
		rows = append(rows, models.DeliveryAddressProvince{TenantID: tenantID, AddressHash: missing[i], ProvinceCode: answer.Code, Version: version, CreatedAt: now})
	}
	if len(rows) > 0 {
		if err := database.WithContext(ctx).Clauses(clause.OnConflict{
			DoUpdates: clause.AssignmentColumns([]string{"province_code", "version", "created_at"}),
		}).Create(&rows).Error; err != nil {
			log.Printf("[cloudify-orders] tenant %s: cache shipping provinces: %v", tenantID, err)
		}
	}
	return decided
}

// resolveDeliveryProvince picks an approval's province: the province AI read
// from the order's shipping text, else the customer's AI-located province
// (the most recently shipped-to province when the customer has several),
// else unknown. Only a province code is kept: addresses are personal data.
func resolveDeliveryProvince(database *gorm.DB, event models.CloudifyOrderEvent, orderRow map[string]any, orderProvinces map[string]string) (string, string) {
	if text := orderDeliveryText(orderRow); text != "" {
		if code := orderProvinces[deliveryTextHash(text)]; code != "" {
			return code, DeliveryProvinceFromOrder
		}
	}
	if code := customerDeliveryProvince(database, event); code != "" {
		return code, DeliveryProvinceFromCustomer
	}
	return "", DeliveryProvinceUnknown
}

func customerDeliveryProvince(database *gorm.DB, event models.CloudifyOrderEvent) string {
	if database == nil {
		return ""
	}
	query := database.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND province IS NOT NULL AND province <> ''", event.TenantID)
	switch {
	case event.CustomerERPID > 0:
		query = query.Where("erp_id = ?", event.CustomerERPID)
	case event.CustomerERPLabel != "":
		query = query.Where("CAST(TRIM(ma) AS BINARY) = CAST(TRIM(?) AS BINARY)", event.CustomerERPLabel)
	default:
		return ""
	}
	var rows []models.CachedCustomer
	if err := query.Select("province", "province_code", "updated_at").Order("updated_at DESC").Find(&rows).Error; err != nil {
		log.Printf("[cloudify-orders] could not read cached customer geography for tenant %s: %v", event.TenantID, err)
		return ""
	}
	var codes []string
	for _, row := range rows {
		code := row.ProvinceCode
		if !isDeliveryProvince(code) {
			// Rows cached before province codes existed carry the name only.
			code = ""
			if province, ok := geo.ProvinceByName(*row.Province); ok {
				code = province.CodeString()
			}
		}
		if code != "" && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	if len(codes) <= 1 {
		if len(codes) == 1 {
			return codes[0]
		}
		return ""
	}
	// Several addresses in different provinces: use the province of the
	// customer's latest order whose own shipping text named one.
	var latest models.CloudifyOrderEvent
	recent := database.Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND kind = ? AND delivery_province_source = ? AND delivery_province_code IN ?",
			event.TenantID, KindOrderApproved, DeliveryProvinceFromOrder, codes)
	if event.CustomerERPID > 0 {
		recent = recent.Where("customer_erp_id = ?", event.CustomerERPID)
	} else {
		recent = recent.Where("CAST(TRIM(customer_erp_label) AS BINARY) = CAST(TRIM(?) AS BINARY)", event.CustomerERPLabel)
	}
	if err := recent.Order("created_at DESC").Limit(1).Find(&latest).Error; err == nil && latest.ID != "" {
		return latest.DeliveryProvinceCode
	}
	return codes[0] // the most recently updated cache row
}
