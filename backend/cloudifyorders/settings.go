package cloudifyorders

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Setting keys (app_settings, per tenant).
const (
	KeyWatchEnabled       = "cloudify_order_watch_enabled"
	KeyNotifyEnabled      = "cloudify_order_notify_enabled"
	KeyNotifyKinds        = "cloudify_order_notify_kinds"
	KeyWindowDays         = "cloudify_order_window_days"
	KeyPollSeconds        = "cloudify_order_poll_seconds"
	KeyTplCreated         = "cloudify_order_tpl_created"
	KeyTplStatus          = "cloudify_order_tpl_status_changed"
	KeyTplUpdated         = "cloudify_order_tpl_updated"
	KeyTplOrderApproved   = "cloudify_order_tpl_order_approved"
	KeyTplOrderPacked     = "cloudify_order_tpl_order_packed"
	KeyWebhookSecret      = "cloudify_order_webhook_secret"
	KeyPaymentBankBIN     = "cloudify_order_payment_bank_bin"
	KeyPaymentAccountNo   = "cloudify_order_payment_account_no"
	KeyPaymentAccountName = "cloudify_order_payment_account_name"
	KeyPaymentProfiles    = "cloudify_order_payment_profiles"
	KeyWorkCalendar       = "cloudify_order_work_calendar"

	// Groups with an owner (CRM › Nhóm › Chủ nhóm): the group gets the order
	// without prices, the owner gets it privately with prices and the QR.
	KeyOwnerNotifyEnabled = "cloudify_order_owner_notify_enabled"
	KeyTplOwnerCreated    = "cloudify_order_tpl_owner_created"
	KeyTplOwnerUpdated    = "cloudify_order_tpl_owner_updated"
	KeyTplGroupCreated    = "cloudify_order_tpl_group_created"
	KeyTplGroupUpdated    = "cloudify_order_tpl_group_updated"

	// Delivery lists (Bảng kê giao hàng).
	KeyDeliveryWatchEnabled  = "cloudify_delivery_watch_enabled"
	KeyDeliveryNotifyEnabled = "cloudify_delivery_notify_enabled"
	KeyDeliveryNotifyKinds   = "cloudify_delivery_notify_kinds"
	KeyDeliveryTplStarted    = "cloudify_delivery_tpl_started"
	KeyDeliveryTplCompleted  = "cloudify_delivery_tpl_completed"
	KeyDeliveryTplStatus     = "cloudify_delivery_tpl_status"
	// KeyDeliveryTplCarrier is TB3.2: a carrier picked up an order that is
	// on no delivery list.
	KeyDeliveryTplCarrier = "cloudify_delivery_tpl_carrier"
	// KeyDeliveryEndpoint is an optional Cloudify REST path (for example
	// bang_ke_giao_hang/search) for when the documented REST service is
	// enabled; empty reads the lists through JSON-RPC.
	KeyDeliveryEndpoint = "cloudify_delivery_endpoint"
)

// AllKeys lists every setting this package reads.
var AllKeys = []string{
	KeyWatchEnabled, KeyNotifyEnabled, KeyNotifyKinds, KeyWindowDays, KeyPollSeconds,
	KeyTplCreated, KeyTplStatus, KeyTplUpdated, KeyTplOrderApproved, KeyTplOrderPacked,
	KeyPaymentBankBIN, KeyPaymentAccountNo, KeyPaymentAccountName,
	KeyWorkCalendar, KeyDeliveryGeography, KeyPaymentProfiles, KeyDeliveryWatchEnabled, KeyDeliveryNotifyEnabled, KeyDeliveryNotifyKinds,
	KeyDeliveryTplStarted, KeyDeliveryTplCompleted, KeyDeliveryTplStatus, KeyDeliveryTplCarrier, KeyDeliveryEndpoint,
	KeyOwnerNotifyEnabled, KeyTplOwnerCreated, KeyTplOwnerUpdated, KeyTplGroupCreated, KeyTplGroupUpdated,
}

// Default templates. Placeholders: {ma_don} {khach_hang} {trang_thai}
// {trang_thai_cu} {tong_tien} {ngay} {phieu_xuat}.
const (
	DefaultTplCreated       = "Đơn hàng {ma_don} của quý khách đã được tạo ngày {ngay}, tổng tiền {tong_tien}. Cảm ơn quý khách đã đặt hàng!"
	DefaultTplStatus        = "Đơn hàng {ma_don} của quý khách đã chuyển sang trạng thái: {trang_thai}."
	DefaultTplUpdated       = "Đơn hàng {ma_don} của quý khách vừa được cập nhật. Tổng tiền hiện tại {tong_tien}, trạng thái: {trang_thai}."
	DefaultTplOrderApproved = "Dạ đơn hàng {ma_don} của anh/chị đã được duyệt và bắt đầu được soạn ạ."
	DefaultTplOrderPacked   = "Dạ đơn hàng {ma_don} của anh/chị đã hoàn thành đóng gói và sẵn sàng giao ạ."

	// Delivery list templates. Extra placeholders: {so_bang_ke} {phieu_xuat}
	// {nha_van_chuyen} {nguoi_giao} {dia_chi} {tien_thu} {trang_thai_giao}.
	DefaultTplDeliveryStarted   = "Dạ đơn hàng {ma_don} của anh/chị đang được giao ạ."
	DefaultTplDeliveryCompleted = "Dạ đơn hàng {ma_don} của anh/chị đã được giao ạ."
	DefaultTplDeliveryStatus    = "Dạ đơn hàng {ma_don} của anh/chị: {trang_thai_giao} ạ."
	// TB3.2 (an order on no delivery list, picked up by a carrier). Extra
	// placeholders: {ma_van_don} {link_theo_doi}; {nha_van_chuyen} is the
	// carrier's name.
	DefaultTplDeliveryCarrier = "GIAO HÀNG {ma_don}\nĐơn hàng {ma_don} của anh/chị đang trên đường vận chuyển.\nAnh/chị theo dõi Mã vận đơn: {ma_van_don} của ĐVVC: {nha_van_chuyen} để nắm thông tin ngày nhận hàng."

	// Groups with an owner. Extra placeholders: {chi_tiet} (lines without
	// prices), {chi_tiet_co_gia} (lines with unit price and amount, owner
	// templates only) and {nhom} (the group names, owner templates only).
	DefaultTplGroupCreated = "Đơn hàng {ma_don} của quý khách đã được tạo ngày {ngay}:\n{chi_tiet}\nCảm ơn quý khách đã đặt hàng!"
	DefaultTplGroupUpdated = "Đơn hàng {ma_don} của quý khách vừa được cập nhật, trạng thái: {trang_thai}.\n{chi_tiet}"
	DefaultTplOwnerCreated = OwnerNoticePrefix + " Đơn hàng {ma_don} của {khach_hang} ({nhom}) đã được tạo ngày {ngay}.\n{chi_tiet_co_gia}\nTổng tiền: {tong_tien}\n{giu_don_cong_no}\nTrong nhóm chỉ gửi đơn không có giá. Phiếu xác nhận có mã QR thanh toán gửi kèm (nếu có). Đây là tin nhắn tự động, anh/chị không cần trả lời."
	DefaultTplOwnerUpdated = OwnerNoticePrefix + " Đơn hàng {ma_don} của {khach_hang} ({nhom}) vừa được cập nhật, trạng thái: {trang_thai}.\n{chi_tiet_co_gia}\nTổng tiền: {tong_tien}\nĐây là tin nhắn tự động, anh/chị không cần trả lời."
)

// OwnerNoticePrefix opens every private notice to a group owner, whatever
// the template says, so the owner knows no one is waiting for a reply there.
const OwnerNoticePrefix = "[THÔNG BÁO TỰ ĐỘNG]"

// Limits.
const (
	DefaultWindowDays  = 7
	MaxWindowDays      = 60
	DefaultPollSeconds = 30
	MinPollSeconds     = 15
	MaxPollSeconds     = 3600
)

// Settings is the effective per-tenant configuration.
type Settings struct {
	WatchEnabled            bool
	NotifyEnabled           bool
	NotifyKinds             map[string]bool
	WindowDays              int
	PollInterval            time.Duration
	Templates               map[string]string
	WorkCalendar            WorkCalendar
	DeliveryGeography       DeliveryGeography
	PaymentAccount          PaymentAccount
	PaymentProfileConfig    PaymentProfileConfig
	PaymentProfilesRevision string
	Delivery                DeliverySettings
	// OwnerNotifyEnabled sends the priced order and the QR privately to the
	// owners of the customer's groups (default on: it only acts on groups
	// that have an owner). GroupTemplates are the priceless notices for
	// those groups; OwnerTemplates the private ones. Both keyed by kind.
	OwnerNotifyEnabled bool
	GroupTemplates     map[string]string
	OwnerTemplates     map[string]string
}

// DeliverySettings configure the delivery list (Bảng kê giao hàng) watch.
// It shares the poll interval with orders but has its own switches, so a
// tenant can tell customers about shipping without order notices.
type DeliverySettings struct {
	WatchEnabled  bool
	NotifyEnabled bool
	NotifyKinds   map[string]bool
	Endpoint      string
}

// Watching reports whether the polling loop has work for the tenant.
func (s Settings) Watching() bool { return s.WatchEnabled || s.Delivery.WatchEnabled }

// Notifies reports whether customers are told about events of kind.
func (s Settings) Notifies(kind string) bool {
	if IsDeliveryKind(kind) {
		return s.Delivery.NotifyEnabled && s.Delivery.NotifyKinds[kind]
	}
	return s.NotifyEnabled && s.NotifyKinds[kind]
}

// ParseSettings builds Settings from raw plain values, applying defaults and
// limits. Customers are messaged only when both switches are on.
func ParseSettings(values map[string]string) Settings {
	calendar := parseWorkCalendar(values[KeyWorkCalendar])
	approvedTemplate, _ := NormalizeNoticeTemplate(orDefault(values[KeyTplOrderApproved], DefaultTplOrderApproved), true)
	profiles, revision := parsePaymentProfiles(values)
	s := Settings{
		WatchEnabled:            isTrue(values[KeyWatchEnabled]),
		NotifyEnabled:           isTrue(values[KeyNotifyEnabled]),
		NotifyKinds:             map[string]bool{},
		WindowDays:              clampInt(values[KeyWindowDays], DefaultWindowDays, 1, MaxWindowDays),
		PollInterval:            time.Duration(clampInt(values[KeyPollSeconds], DefaultPollSeconds, MinPollSeconds, MaxPollSeconds)) * time.Second,
		WorkCalendar:            calendar,
		DeliveryGeography:       parseDeliveryGeography(values[KeyDeliveryGeography]),
		PaymentAccount:          profiles.ReceiptAccount(),
		PaymentProfileConfig:    profiles,
		PaymentProfilesRevision: revision,
		Templates: map[string]string{
			KindCreated:           orDefault(values[KeyTplCreated], DefaultTplCreated),
			KindStatusChanged:     orDefault(values[KeyTplStatus], DefaultTplStatus),
			KindUpdated:           orDefault(values[KeyTplUpdated], DefaultTplUpdated),
			KindOrderApproved:     approvedTemplate,
			KindOrderPacked:       orDefault(values[KeyTplOrderPacked], DefaultTplOrderPacked),
			KindDeliveryStarted:   orDefault(values[KeyDeliveryTplStarted], DefaultTplDeliveryStarted),
			KindDeliveryCompleted: orDefault(values[KeyDeliveryTplCompleted], DefaultTplDeliveryCompleted),
			KindDeliveryStatus:    orDefault(values[KeyDeliveryTplStatus], DefaultTplDeliveryStatus),
			KindDeliveryCarrier:   orDefault(values[KeyDeliveryTplCarrier], DefaultTplDeliveryCarrier),
		},
		OwnerNotifyEnabled: strings.TrimSpace(values[KeyOwnerNotifyEnabled]) == "" || isTrue(values[KeyOwnerNotifyEnabled]),
		GroupTemplates: map[string]string{
			KindCreated: orDefault(values[KeyTplGroupCreated], DefaultTplGroupCreated),
			KindUpdated: orDefault(values[KeyTplGroupUpdated], DefaultTplGroupUpdated),
		},
		OwnerTemplates: map[string]string{
			KindCreated: orDefault(values[KeyTplOwnerCreated], DefaultTplOwnerCreated),
			KindUpdated: orDefault(values[KeyTplOwnerUpdated], DefaultTplOwnerUpdated),
		},
		Delivery: DeliverySettings{
			WatchEnabled:  isTrue(values[KeyDeliveryWatchEnabled]),
			NotifyEnabled: isTrue(values[KeyDeliveryNotifyEnabled]),
			NotifyKinds:   map[string]bool{},
			Endpoint:      strings.Trim(strings.TrimSpace(values[KeyDeliveryEndpoint]), "/"),
		},
	}
	deliveryKinds := values[KeyDeliveryNotifyKinds]
	if strings.TrimSpace(deliveryKinds) == "" {
		deliveryKinds = KindDeliveryStarted
	}
	for _, kind := range strings.Split(deliveryKinds, ",") {
		if kind = strings.TrimSpace(kind); IsDeliveryKind(kind) {
			s.Delivery.NotifyKinds[kind] = true
		}
	}
	kinds := values[KeyNotifyKinds]
	if strings.TrimSpace(kinds) == "" {
		kinds = KindCreated + "," + KindStatusChanged
	}
	for _, kind := range strings.Split(kinds, ",") {
		switch kind = strings.TrimSpace(kind); kind {
		case KindCreated, KindStatusChanged, KindUpdated, KindOrderApproved, KindOrderPacked:
			s.NotifyKinds[kind] = true
		}
	}
	return s
}

// LoadSettings reads the tenant's settings.
func LoadSettings(database *gorm.DB, tenantID string) (Settings, error) {
	values, err := loadPlain(database, tenantID, AllKeys)
	if err != nil {
		return Settings{}, err
	}
	return ParseSettings(values), nil
}

// LoadWorkCalendar reads only the tenant calendar for the settings editor.
func LoadWorkCalendar(database *gorm.DB, tenantID string) (WorkCalendar, error) {
	values, err := loadPlain(database, tenantID, []string{KeyWorkCalendar})
	if err != nil {
		return WorkCalendar{}, err
	}
	return parseWorkCalendar(values[KeyWorkCalendar]), nil
}

// EnabledTenants lists tenants that turned the order or the delivery list
// watcher on.
func EnabledTenants(database *gorm.DB) ([]string, error) {
	var ids []string
	err := database.Model(&models.AppSetting{}).
		Where("setting_key IN ? AND LOWER(value_plain) IN ?", []string{KeyWatchEnabled, KeyDeliveryWatchEnabled}, []string{"true", "1", "yes", "on"}).
		Distinct().Pluck("tenant_id", &ids).Error
	return ids, err
}

func loadPlain(database *gorm.DB, tenantID string, keys []string) (map[string]string, error) {
	var rows []models.AppSetting
	if err := database.Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		out[row.SettingKey] = row.ValuePlain
	}
	return out, nil
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}

func clampInt(raw string, def, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func (s Settings) renderNotice(ctx context.Context, event models.CloudifyOrderEvent, now time.Time) (string, error) {
	return s.renderNoticeTemplate(ctx, s.Templates[event.Kind], event, now)
}

func (s Settings) renderNoticeTemplate(ctx context.Context, tpl string, event models.CloudifyOrderEvent, now time.Time) (string, error) {
	var approvedAt time.Time
	if event.Kind == KindOrderApproved {
		if tpl == DefaultTplOrderApproved && s.WorkCalendar.LTBBI != nil {
			tpl += " Dự kiến giao vào " + deliveryDateToken + "."
		}
		// Older approval events only stored their observation on CreatedAt.
		approvedAt = event.CreatedAt
		if event.ApprovalConfirmedAt != nil {
			approvedAt = *event.ApprovalConfirmedAt
		}
	}
	calendar := s.WorkCalendar
	calendar.extraDeliveryDays = s.DeliveryGeography.eventExtraDays(event)
	tpl, err := calendar.resolveDates(ctx, tpl, now, approvedAt)
	if err != nil {
		return "", err
	}
	return Render(tpl, event), nil
}

// Render fills a template for one event.
func Render(tpl string, event models.CloudifyOrderEvent) string {
	if IsDeliveryKind(event.Kind) {
		return renderDelivery(tpl, event)
	}
	replacer := strings.NewReplacer(
		"{ma_don}", event.OrderCode,
		"{khach_hang}", event.CustomerName,
		"{trang_thai}", StatusName(event.Status),
		"{trang_thai_cu}", StatusName(event.PrevStatus),
		"{tong_tien}", FormatVND(event.Total),
		"{ngay}", FormatDate(event.OrderDate),
		"{phieu_xuat}", event.ExportSlipCodes,
	)
	return strings.TrimSpace(replacer.Replace(tpl))
}

// FormatVND renders 1234567 as "1.234.567đ".
func FormatVND(amount float64) string {
	n := int64(amount)
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	out := b.String() + "đ"
	if neg {
		out = "-" + out
	}
	return out
}

// FormatDate turns Cloudify's "2006-01-02" into "02/01/2006".
func FormatDate(date string) string {
	date = strings.TrimSpace(date)
	if len(date) >= 10 {
		if t, err := time.Parse("2006-01-02", date[:10]); err == nil {
			return t.Format("02/01/2006")
		}
	}
	return date
}
