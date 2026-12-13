package cloudifyorders

import (
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"unicode"

	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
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

func isDeliveryProvince(code string) bool {
	return slices.ContainsFunc(deliveryProvinces, func(province DeliveryProvince) bool { return province.Code == code })
}

// Legacy ERP addresses can still use the names of the pre-2025 provinces.
var provinceAliases = func() map[string]string {
	aliases := map[string]string{
		"hcm": "79", "tphcm": "79", "sai gon": "79", "sg": "79",
		"binh duong": "79", "ba ria vung tau": "79", "vung tau": "79",
		"ha giang": "08", "yen bai": "15", "bac kan": "19", "bac giang": "24",
		"vinh phuc": "25", "hoa binh": "25", "hai duong": "31", "thai binh": "33",
		"ha nam": "37", "nam dinh": "37", "quang binh": "44", "thua thien hue": "46",
		"quang nam": "48", "kon tum": "51", "binh dinh": "52", "ninh thuan": "56",
		"phu yen": "66", "dak nong": "68", "binh thuan": "68", "binh phuoc": "75",
		"long an": "80", "tien giang": "82", "ben tre": "86", "tra vinh": "86",
		"kien giang": "91", "hau giang": "92", "soc trang": "92", "bac lieu": "96",
	}
	for _, province := range deliveryProvinces {
		aliases[normalizeProvinceName(province.Name)] = province.Code
	}
	return aliases
}()

func normalizeProvinceName(value string) string {
	folded := strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == 'đ':
			return 'd'
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return r
		default:
			return ' '
		}
	}, norm.NFD.String(strings.ToLower(value)))
	name := strings.Join(strings.Fields(folded), " ")
	for _, prefix := range []string{"thanh pho ", "tinh ", "tp "} {
		if rest, found := strings.CutPrefix(name, prefix); found {
			return rest
		}
	}
	return name
}

func provinceFromAddress(address string) string {
	parts := strings.FieldsFunc(strings.ReplaceAll(address, " - ", ","), func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
	for i := len(parts) - 1; i >= 0; i-- {
		part := normalizeProvinceName(parts[i])
		switch part {
		case "", "viet nam", "vietnam", "vn":
			continue
		}
		if code := provinceAliases[part]; code != "" {
			return code
		}
		// Accept a marked province at the end of an address without commas.
		for _, marker := range []string{" thanh pho ", " tinh ", " tp "} {
			if pos := strings.LastIndex(part, marker); pos >= 0 {
				return provinceAliases[part[pos+len(marker):]]
			}
		}
		return ""
	}
	return ""
}

// Capture a province code only. Shipping addresses can contain personal data.
func resolveDeliveryProvince(database *gorm.DB, event models.CloudifyOrderEvent, orderRow map[string]any) string {
	province, _ := customerERPReference(orderRow["TINH_THANH_GIAO_HANG"])
	address := firstString(orderRow, "DIA_CHI_GIAO_HANG", "DIA_CHI_NHAN_HANG")
	if province != "" || address != "" {
		if code := provinceAliases[normalizeProvinceName(province)]; code != "" {
			return code
		}
		return provinceFromAddress(address)
	}

	query := database.Model(&models.CachedCustomer{}).Where("tenant_id = ? AND (TRIM(dia_chi) <> '' OR TRIM(province) <> '')", event.TenantID)
	switch {
	case event.CustomerERPID > 0:
		query = query.Where("erp_id = ?", event.CustomerERPID)
	case event.CustomerERPLabel != "":
		query = query.Where("CAST(TRIM(ma) AS BINARY) = CAST(TRIM(?) AS BINARY)", event.CustomerERPLabel)
	default:
		return ""
	}
	var locations []models.CachedCustomer
	if err := query.Distinct("dia_chi", "province", "province_code").Limit(2).Find(&locations).Error; err != nil {
		log.Printf("[cloudify-orders] could not read cached customer geography for tenant %s: %v", event.TenantID, err)
		return ""
	}
	if len(locations) != 1 {
		return ""
	}
	// The customer cache job's AI decision wins; reading the address text is
	// only a stopgap while that address still waits for AI.
	location := locations[0]
	if isDeliveryProvince(location.ProvinceCode) {
		return location.ProvinceCode
	}
	if location.Province != nil && *location.Province != "" {
		if code := provinceAliases[normalizeProvinceName(*location.Province)]; code != "" {
			return code
		}
	}
	return provinceFromAddress(location.DIA_CHI)
}
