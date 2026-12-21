package dropship

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// The catalog describes every shipping source as data: how an administrator
// connects it, what its status codes mean, and which carrier brand moves the
// parcel. The webhook intake, the Zalo notices, the web UI and the AI tool all
// read this one table, so a new carrier, status code or payload field is a
// catalog entry, not a change to each screen.

// Phases put every carrier's own status into one journey. Step places a
// phase on the five-step tracker (booked → delivered); -1 is off the main
// track (returns, cancellations, incidents).
const (
	PhaseBooked     = "booked"
	PhasePickup     = "pickup"
	PhaseInTransit  = "in_transit"
	PhaseDelivering = "delivering"
	PhaseDelivered  = "delivered"
	PhaseFailed     = "delivery_failed"
	PhaseReturning  = "returning"
	PhaseReturned   = "returned"
	PhaseCancelled  = "cancelled"
	PhaseException  = "exception"
	PhaseUnknown    = "unknown"
)

type PhaseInfo struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	LabelEN  string `json:"label_en"`
	Icon     string `json:"icon"`
	Tone     string `json:"tone"`
	Step     int    `json:"step"`
	Terminal bool   `json:"terminal"`
	// Problem phases need a person: the UI and the AI surface them first.
	Problem bool `json:"problem"`
}

var phaseCatalog = []PhaseInfo{
	{Key: PhaseBooked, Label: "Đã tạo đơn", LabelEN: "Booked", Icon: "mdi-clipboard-check-outline", Tone: "info", Step: 0},
	{Key: PhasePickup, Label: "Đang lấy hàng", LabelEN: "Picking up", Icon: "mdi-store-clock-outline", Tone: "info", Step: 1},
	{Key: PhaseInTransit, Label: "Đang vận chuyển", LabelEN: "In transit", Icon: "mdi-truck-fast-outline", Tone: "info", Step: 2},
	{Key: PhaseDelivering, Label: "Đang giao", LabelEN: "Out for delivery", Icon: "mdi-moped-outline", Tone: "primary", Step: 3},
	{Key: PhaseDelivered, Label: "Đã giao", LabelEN: "Delivered", Icon: "mdi-check-decagram-outline", Tone: "success", Step: 4, Terminal: true},
	{Key: PhaseFailed, Label: "Giao chưa thành công", LabelEN: "Delivery failed", Icon: "mdi-alert-outline", Tone: "warning", Step: 3, Problem: true},
	{Key: PhaseReturning, Label: "Đang hoàn hàng", LabelEN: "Returning", Icon: "mdi-keyboard-return", Tone: "warning", Step: -1, Problem: true},
	{Key: PhaseReturned, Label: "Đã hoàn hàng", LabelEN: "Returned", Icon: "mdi-package-variant-closed-remove", Tone: "neutral", Step: -1, Terminal: true},
	{Key: PhaseCancelled, Label: "Đã hủy", LabelEN: "Cancelled", Icon: "mdi-close-circle-outline", Tone: "neutral", Step: -1, Terminal: true},
	{Key: PhaseException, Label: "Sự cố", LabelEN: "Exception", Icon: "mdi-alert-octagon-outline", Tone: "error", Step: -1, Problem: true},
	{Key: PhaseUnknown, Label: "Chưa rõ trạng thái", LabelEN: "Unknown status", Icon: "mdi-help-circle-outline", Tone: "neutral", Step: -1},
}

// Phases returns the phase catalog in tracker order.
func Phases() []PhaseInfo { return slices.Clone(phaseCatalog) }

func phaseInfo(key string) (PhaseInfo, bool) {
	for _, p := range phaseCatalog {
		if p.Key == key {
			return p, true
		}
	}
	return PhaseInfo{}, false
}

// StatusDef is one status code of a source. Milestone names the Zalo notice
// the status sends to the customer's group; only the codes that sent one
// before the catalog existed carry it, so no group gets a new kind of message.
type StatusDef struct {
	Code      string `json:"code"`
	Label     string `json:"label"`
	Phase     string `json:"phase"`
	Milestone string `json:"-"`
	// Void: the source says the booking did not go through (a carrier
	// refused it after the source accepted). Billing stops for review.
	Void bool `json:"-"`
}

// ConnectionField is one input of a source's connection form. Key is the
// ConnectionInput field it fills.
type ConnectionField struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	LabelEN   string `json:"label_en"`
	Help      string `json:"help,omitempty"`
	HelpEN    string `json:"help_en,omitempty"`
	Secret    bool   `json:"secret"`
	Required  bool   `json:"required"`
	MinLength int    `json:"min_length,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
}

// Connection actions an administrator can run on a saved connection.
const (
	ActionTest              = "test"
	ActionRegisterWebhook   = "register_webhook"
	ActionUnregisterWebhook = "unregister_webhook"
	ActionSimulateWebhook   = "simulate_webhook"
)

// SourceProfile is one shipping source: a carrier CQA calls directly, or an
// aggregator (Goship) that books and tracks many carriers through one API.
type SourceProfile struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // aggregator | direct
	Brand   string `json:"brand"`
	Summary string `json:"summary"`
	Docs    string `json:"docs,omitempty"`
	// Recommended sources are shown first and suggested to new tenants.
	Recommended bool `json:"recommended"`
	SandboxOnly bool `json:"sandbox_only"`
	// CanCreate: CQA books shipments through this source (the create tab).
	CanCreate bool `json:"can_create"`
	// CanRefresh: CQA can read a shipment back on demand.
	CanRefresh bool `json:"can_refresh"`
	// WebhookAuth: how a delivery proves it comes from the source.
	WebhookAuth string            `json:"webhook_auth"` // hmac | shared_secret | token
	Fields      []ConnectionField `json:"fields"`
	Actions     []string          `json:"actions"`
	Statuses    []StatusDef       `json:"statuses"`
	// webhookSecretRequired: a connection is not saved without the secret
	// its webhooks are verified with.
	webhookSecretRequired bool
	// Booking is what the booking form needs for this source.
	Booking Booking `json:"booking"`
	// readBackAfterCreate: right after booking, CQA reads the shipment back
	// for the fee and billing terms the booking reply does not carry.
	readBackAfterCreate bool
	// locations lists the source's provinces (parent "") or the wards of one
	// province, for sources whose bookings use the source's own codes.
	locations func(ctx context.Context, client *http.Client, base, token, parent string) ([]Location, error)
	// quotes prices every carrier the source offers on a route.
	quotes func(ctx context.Context, client *http.Client, base, token string, input QuoteInput) ([]Quote, error)
	// cancel cancels one shipment at the source (see abandon.go).
	cancel func(ctx context.Context, client *http.Client, base, token, code string) error
	// tokenFormat is the shape of the source's access tokens ("jwt"), so a
	// rejected paste of a client id or secret can be named as such.
	tokenFormat string
	// probe makes one read-only call with a token on an API base; it tells
	// which environment a rejected token belongs to.
	probe func(ctx context.Context, client *http.Client, base, token string) error
	// recent lists the shipments created at the source in [from, to], one
	// page at a time, so a lost webhook is caught (see carrier_sync.go).
	recent func(ctx context.Context, client *http.Client, base, token string, from, to time.Time, page int) ([]CarrierOrder, bool, error)
}

// Booking describes the booking form of a source, so the web form follows
// the catalog instead of naming sources.
type Booking struct {
	// Locations: the province and ward are picked from the source's own list
	// (their codes go in province_code and ward_code).
	Locations bool `json:"locations"`
	// Quotes: the source prices every carrier on the route; the booking
	// uses the quote the user picked.
	Quotes bool `json:"quotes"`
	// Sender: the booking needs the pickup address.
	Sender bool `json:"sender"`
}

// oneEnvironment: a source CQA books through books in one environment at a
// time. An aggregator keeps both on, as it also receives every shipment
// booked elsewhere.
func (p SourceProfile) oneEnvironment() bool { return p.CanCreate && p.Kind != "aggregator" }

// tokenShaped reports whether token looks like the source's access tokens;
// a source that declares no format accepts any shape.
func (p SourceProfile) tokenShaped(token string) bool {
	switch p.tokenFormat {
	case "jwt":
		parts := strings.Split(token, ".")
		return len(parts) == 3 && strings.HasPrefix(token, "eyJ") && parts[1] != ""
	}
	return true
}

func (p SourceProfile) status(code string) (StatusDef, bool) {
	for _, s := range p.Statuses {
		if s.Code == code {
			return s, true
		}
	}
	return StatusDef{}, false
}

func (p SourceProfile) hasAction(action string) bool { return slices.Contains(p.Actions, action) }

var (
	fieldToken = func(help, helpEN string) ConnectionField {
		return ConnectionField{Key: "token", Label: "Token API", LabelEN: "API token", Help: help, HelpEN: helpEN, Secret: true, Required: true, MaxLength: 2048}
	}
	fieldWebhookSecret = func(label, labelEN, help, helpEN string) ConnectionField {
		return ConnectionField{Key: "webhook_secret", Label: label, LabelEN: labelEN, Help: help, HelpEN: helpEN, Secret: true, MinLength: 24, MaxLength: 200}
	}
)

const tokenKeptHelp = "Bỏ trống để giữ token đã lưu."
const tokenKeptHelpEN = "Leave blank to keep the saved token."

// goshipStatuses are Goship's shipment status codes
// (doc.goship.io/api/shipment/shipment-status-code).
var goshipStatuses = []StatusDef{
	{Code: "900", Label: "Đơn mới", Phase: PhaseBooked},
	{Code: "901", Label: "Chờ lấy hàng", Phase: PhasePickup},
	{Code: "902", Label: "Đang lấy hàng", Phase: PhasePickup},
	{Code: "903", Label: "Đã lấy hàng", Phase: PhaseInTransit},
	{Code: "904", Label: "Đang giao hàng", Phase: PhaseDelivering, Milestone: "delivery_started"},
	{Code: "905", Label: "Giao thành công", Phase: PhaseDelivered, Milestone: "delivery_done"},
	{Code: "906", Label: "Giao thất bại", Phase: PhaseFailed},
	{Code: "907", Label: "Đang chuyển hoàn", Phase: PhaseReturning},
	{Code: "908", Label: "Đã chuyển hoàn", Phase: PhaseReturned, Milestone: "delivery_return"},
	{Code: "909", Label: "Đã đối soát với hãng", Phase: PhaseDelivered},
	{Code: "910", Label: "Đã đối soát khách", Phase: PhaseDelivered},
	{Code: "911", Label: "Đã trả COD", Phase: PhaseDelivered},
	{Code: "912", Label: "Chờ thanh toán COD", Phase: PhaseDelivered},
	{Code: "913", Label: "Hoàn thành", Phase: PhaseDelivered},
	{Code: "914", Label: "Đơn hủy", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "915", Label: "Chậm lấy/giao", Phase: PhaseException},
	{Code: "916", Label: "Giao hàng một phần", Phase: PhaseDelivered},
	{Code: "917", Label: "Thất lạc hàng", Phase: PhaseException},
	{Code: "918", Label: "Đang lưu kho", Phase: PhaseInTransit},
	{Code: "919", Label: "Đang vận chuyển", Phase: PhaseInTransit},
	{Code: "1000", Label: "Đơn lỗi", Phase: PhaseException, Void: true},
}

var ghnStatuses = []StatusDef{
	{Code: "ready_to_pick", Label: "Chờ lấy hàng", Phase: PhasePickup},
	{Code: "picking", Label: "Đang lấy hàng", Phase: PhasePickup},
	{Code: "money_collect_picking", Label: "Đang thu tiền người gửi", Phase: PhasePickup},
	{Code: "picked", Label: "Đã lấy hàng", Phase: PhaseInTransit},
	{Code: "storing", Label: "Nhập kho", Phase: PhaseInTransit},
	{Code: "transporting", Label: "Đang luân chuyển", Phase: PhaseInTransit},
	{Code: "sorting", Label: "Đang phân loại", Phase: PhaseInTransit},
	{Code: "delivering", Label: "Đang giao hàng", Phase: PhaseDelivering, Milestone: "delivery_started"},
	{Code: "money_collect_delivering", Label: "Đang thu tiền người nhận", Phase: PhaseDelivering},
	{Code: "delivered", Label: "Giao thành công", Phase: PhaseDelivered, Milestone: "delivery_done"},
	{Code: "delivery_fail", Label: "Giao thất bại", Phase: PhaseFailed},
	{Code: "waiting_to_return", Label: "Chờ trả hàng", Phase: PhaseReturning},
	{Code: "return", Label: "Trả hàng", Phase: PhaseReturning},
	{Code: "return_transporting", Label: "Đang luân chuyển hàng trả", Phase: PhaseReturning},
	{Code: "return_sorting", Label: "Đang phân loại hàng trả", Phase: PhaseReturning},
	{Code: "returning", Label: "Đang trả hàng", Phase: PhaseReturning},
	{Code: "return_fail", Label: "Trả hàng thất bại", Phase: PhaseException},
	{Code: "returned", Label: "Đã trả hàng", Phase: PhaseReturned, Milestone: "delivery_return"},
	{Code: "cancel", Label: "Hủy đơn", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "cancelled", Label: "Hủy đơn", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "exception", Label: "Đơn ngoại lệ", Phase: PhaseException},
	{Code: "damage", Label: "Hàng hư hỏng", Phase: PhaseException},
	{Code: "lost", Label: "Thất lạc", Phase: PhaseException},
}

var ghtkStatuses = []StatusDef{
	{Code: "-1", Label: "Hủy đơn", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "1", Label: "Chưa tiếp nhận", Phase: PhaseBooked},
	{Code: "2", Label: "Đã tiếp nhận", Phase: PhasePickup},
	{Code: "12", Label: "Đang lấy hàng", Phase: PhasePickup},
	{Code: "123", Label: "Shipper báo đã lấy hàng", Phase: PhasePickup},
	{Code: "127", Label: "Shipper báo không lấy được hàng", Phase: PhaseException},
	{Code: "128", Label: "Shipper báo hoãn lấy hàng", Phase: PhasePickup},
	{Code: "7", Label: "Không lấy được hàng", Phase: PhaseException},
	{Code: "8", Label: "Hoãn lấy hàng", Phase: PhasePickup},
	{Code: "3", Label: "Đã lấy hàng", Phase: PhaseInTransit},
	{Code: "4", Label: "Đang giao hàng", Phase: PhaseDelivering, Milestone: "delivery_started"},
	{Code: "10", Label: "Hoãn giao hàng", Phase: PhaseDelivering},
	{Code: "410", Label: "Shipper báo hoãn giao", Phase: PhaseDelivering},
	{Code: "45", Label: "Shipper báo đã giao", Phase: PhaseDelivering},
	{Code: "49", Label: "Shipper báo không giao được", Phase: PhaseFailed},
	{Code: "9", Label: "Không giao được hàng", Phase: PhaseFailed},
	{Code: "5", Label: "Đã giao hàng", Phase: PhaseDelivered, Milestone: "delivery_done"},
	{Code: "6", Label: "Đã đối soát", Phase: PhaseDelivered, Milestone: "delivery_done"},
	{Code: "13", Label: "Đơn bồi hoàn", Phase: PhaseException},
	{Code: "20", Label: "Đang trả hàng", Phase: PhaseReturning},
	{Code: "11", Label: "Đã đối soát trả hàng", Phase: PhaseReturned, Milestone: "delivery_return"},
	{Code: "21", Label: "Đã trả hàng", Phase: PhaseReturned, Milestone: "delivery_return"},
}

var viettelStatuses = []StatusDef{
	{Code: "-100", Label: "Đơn mới, chưa duyệt", Phase: PhaseBooked},
	{Code: "-108", Label: "Gửi tại bưu cục", Phase: PhasePickup},
	{Code: "100", Label: "Đã tiếp nhận", Phase: PhasePickup},
	{Code: "101", Label: "Viettel Post yêu cầu hủy", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "102", Label: "Đơn chờ xử lý", Phase: PhasePickup},
	{Code: "103", Label: "Giao cho bưu cục", Phase: PhasePickup},
	{Code: "104", Label: "Giao bưu tá đi nhận", Phase: PhasePickup},
	{Code: "105", Label: "Bưu tá đã nhận hàng", Phase: PhaseInTransit},
	{Code: "106", Label: "Đối tác yêu cầu lấy lại hàng", Phase: PhaseException},
	{Code: "107", Label: "Đối tác hủy qua API", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "200", Label: "Nhận từ bưu tá, bưu cục gốc", Phase: PhaseInTransit},
	{Code: "201", Label: "Hủy nhập phiếu gửi", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "202", Label: "Sửa phiếu gửi", Phase: PhaseInTransit},
	{Code: "300", Label: "Khai thác đi", Phase: PhaseInTransit},
	{Code: "301", Label: "Đóng bảng kê đi", Phase: PhaseInTransit},
	{Code: "302", Label: "Đóng chuyến thư", Phase: PhaseInTransit},
	{Code: "400", Label: "Khai thác đến", Phase: PhaseInTransit},
	{Code: "500", Label: "Giao bưu tá đi phát", Phase: PhaseDelivering, Milestone: "delivery_started"},
	{Code: "501", Label: "Phát thành công", Phase: PhaseDelivered, Milestone: "delivery_done"},
	{Code: "502", Label: "Chuyển hoàn bưu cục gốc", Phase: PhaseReturning},
	{Code: "503", Label: "Hủy theo yêu cầu khách", Phase: PhaseCancelled, Milestone: "delivery_cancel"},
	{Code: "504", Label: "Đã hoàn trả người gửi", Phase: PhaseReturned, Milestone: "delivery_return"},
	{Code: "505", Label: "Tồn, chờ chuyển hoàn", Phase: PhaseFailed},
	{Code: "506", Label: "Tồn, khách vắng nhà", Phase: PhaseFailed},
	{Code: "507", Label: "Tồn, khách đến bưu cục nhận", Phase: PhaseFailed},
	{Code: "508", Label: "Phát tiếp", Phase: PhaseDelivering},
	{Code: "509", Label: "Chuyển tiếp bưu cục khác", Phase: PhaseInTransit},
	{Code: "515", Label: "Bưu cục phát duyệt hoàn", Phase: PhaseReturning},
	{Code: "550", Label: "Đơn vị yêu cầu phát tiếp", Phase: PhaseDelivering},
}

var sourceCatalog = []SourceProfile{
	{
		Key: "goship", Name: "Goship", Kind: "aggregator", Brand: "goship", Recommended: true,
		Summary:   "Một kết nối cho mọi hãng (GHN, GHTK, Viettel Post, J&T, Best, SPX, Ninja Van...): tạo đơn từ CQA theo báo giá từng hãng, và vận đơn tạo ở đâu cũng tự về CQA qua webhook để AI đọc ngay.",
		Docs:      "https://doc.goship.io/api/shipment/shipment",
		CanCreate: true, CanRefresh: true, WebhookAuth: "hmac", webhookSecretRequired: true, tokenFormat: "jwt",
		Booking: Booking{Locations: true, Quotes: true, Sender: true}, readBackAfterCreate: true,
		locations: goshipLocations, quotes: goshipQuotes, cancel: goshipCancel, recent: goshipRecent,
		probe: func(ctx context.Context, client *http.Client, base, token string) error {
			_, err := listGoshipWebhooks(ctx, client, base, token, "")
			return err
		},
		Fields: []ConnectionField{
			fieldToken("Access token (bắt đầu bằng eyJ) lấy ở Goship: Cài đặt > Kết nối API > Lấy Access Token trực tiếp. Token của shop.goship.io dùng cho môi trường thật, của dev-shop.goship.io dùng cho môi trường thử nghiệm. "+tokenKeptHelp,
				"Access token (starts with eyJ) from Goship: Settings > API connection > Get access token directly. A shop.goship.io token is for live, a dev-shop.goship.io token for sandbox. "+tokenKeptHelpEN),
			fieldWebhookSecret("Client Secret (ký webhook)", "Client secret (webhook signing)",
				"Client Secret của Goship API Account. CQA dùng để kiểm chữ ký x-goship-hmac-sha256 của mỗi webhook.",
				"Goship API Account client secret. CQA checks each webhook's x-goship-hmac-sha256 signature with it."),
		},
		Actions:  []string{ActionTest, ActionRegisterWebhook, ActionUnregisterWebhook, ActionSimulateWebhook, ActionSyncShipments},
		Statuses: goshipStatuses,
	},
	{
		Key: "ghn", Name: "Giao Hàng Nhanh", Kind: "direct", Brand: "ghn", CanCreate: true, CanRefresh: true, WebhookAuth: "shared_secret", readBackAfterCreate: true,
		Summary: "Kết nối trực tiếp GHN: tạo đơn từ CQA và nhận callback.",
		Fields: []ConnectionField{
			{Key: "shop_id", Label: "Shop ID", LabelEN: "Shop ID", Required: true, MaxLength: 40},
			fieldToken(tokenKeptHelp, tokenKeptHelpEN),
			fieldWebhookSecret("Mã bí mật webhook", "Webhook secret", "CQA so mã này với header X-CQA-Webhook-Secret của callback (24-200 ký tự).", "CQA compares it with the callback's X-CQA-Webhook-Secret header (24-200 characters)."),
		},
		Statuses: ghnStatuses,
	},
	{
		Key: "ghtk", Name: "Giao Hàng Tiết Kiệm", Kind: "direct", Brand: "ghtk", CanCreate: true, CanRefresh: true, WebhookAuth: "shared_secret", readBackAfterCreate: true,
		Booking: Booking{Sender: true},
		Summary: "Kết nối trực tiếp GHTK: tạo đơn từ CQA và nhận callback.",
		Fields: []ConnectionField{
			fieldToken(tokenKeptHelp, tokenKeptHelpEN),
			{Key: "partner_code", Label: "Mã đối tác (X-Client-Source)", LabelEN: "Partner code (X-Client-Source)", Secret: true, MaxLength: 200},
			fieldWebhookSecret("Mã bí mật webhook", "Webhook secret", "CQA so mã này với header X-CQA-Webhook-Secret của callback (24-200 ký tự).", "CQA compares it with the callback's X-CQA-Webhook-Secret header (24-200 characters)."),
		},
		Statuses: ghtkStatuses,
	},
	{
		Key: "viettelpost", Name: "Viettel Post", Kind: "direct", Brand: "viettelpost", CanCreate: true, WebhookAuth: "token", webhookSecretRequired: true,
		Booking: Booking{Sender: true},
		Summary: "Kết nối trực tiếp Viettel Post: tạo đơn từ CQA, trạng thái theo webhook.",
		Fields: []ConnectionField{
			fieldToken("Token đối tác Viettel Post. "+tokenKeptHelp, "Viettel Post partner token. "+tokenKeptHelpEN),
			fieldWebhookSecret("TOKEN webhook Viettel Post", "Viettel Post webhook TOKEN", "Giá trị TOKEN Viettel Post gửi trong mỗi webhook (24-200 ký tự).", "The TOKEN value Viettel Post sends in every webhook (24-200 characters)."),
		},
		Statuses: viettelStatuses,
	},
	{
		Key: "vnpost", Name: "Vietnam Post", Kind: "direct", Brand: "vnpost", CanCreate: true, CanRefresh: true, WebhookAuth: "shared_secret", SandboxOnly: true,
		Booking: Booking{Sender: true},
		Summary: "Kết nối VNPost (chỉ môi trường UAT).",
		Fields: []ConnectionField{
			{Key: "shop_id", Label: "Mã khách hàng VNPost", LabelEN: "VNPost customer code", Required: true, MaxLength: 40},
			fieldToken(tokenKeptHelp, tokenKeptHelpEN),
			{Key: "partner_code", Label: "Số hợp đồng", LabelEN: "Contract number", Secret: true, MaxLength: 200},
			fieldWebhookSecret("Mã bí mật webhook", "Webhook secret", "CQA so mã này với header X-CQA-Webhook-Secret của callback (24-200 ký tự).", "CQA compares it with the callback's X-CQA-Webhook-Secret header (24-200 characters)."),
		},
	},
}

// Sources returns the source catalog, recommended sources first.
func Sources() []SourceProfile {
	out := make([]SourceProfile, len(sourceCatalog))
	for i, p := range sourceCatalog {
		p.Fields = slices.Clone(p.Fields)
		for j := range p.Fields {
			if p.Fields[j].Key == "webhook_secret" && p.webhookSecretRequired {
				p.Fields[j].Required = true
			}
		}
		// Empty lists stay lists in JSON, so clients can iterate them.
		p.Actions = append([]string{}, p.Actions...)
		p.Statuses = append([]StatusDef{}, p.Statuses...)
		out[i] = p
	}
	return out
}

func sourceProfile(key string) (SourceProfile, bool) {
	for _, p := range sourceCatalog {
		if p.Key == key {
			return p, true
		}
	}
	return SourceProfile{}, false
}

// CarrierBrand is a carrier that moves parcels. A source names it by one of
// Aliases (Goship's carrier_short_name or carrier_name); an alias the
// catalog does not know is shown as the source sent it.
type CarrierBrand struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Short   string   `json:"short"`
	Color   string   `json:"color"`
	Logo    string   `json:"logo,omitempty"`
	Aliases []string `json:"-"`
}

var brandCatalog = []CarrierBrand{
	{Key: "goship", Name: "Goship", Short: "GS", Color: "#ff6a00"},
	{Key: "ghn", Name: "Giao Hàng Nhanh", Short: "GHN", Color: "#f26522", Logo: "ghn.png", Aliases: []string{"ghn", "ghnv3", "ghn v3", "giao hang nhanh", "giao hang nhanh (v3)"}},
	{Key: "ghtk", Name: "Giao Hàng Tiết Kiệm", Short: "GHTK", Color: "#069255", Logo: "ghtk.png", Aliases: []string{"ghtk", "giao hang tiet kiem"}},
	{Key: "viettelpost", Name: "Viettel Post", Short: "VTP", Color: "#ee0033", Logo: "viettelpost.svg", Aliases: []string{"vtp", "vtpost", "viettelpost", "viettel post"}},
	{Key: "vnpost", Name: "Vietnam Post", Short: "VNP", Color: "#f7a600", Logo: "vnpost.png", Aliases: []string{"vnp", "vnpost", "vietnam post", "buu dien viet nam"}},
	{Key: "ems", Name: "EMS", Short: "EMS", Color: "#1f4e9d", Aliases: []string{"ems", "ems viet nam"}},
	{Key: "jnt", Name: "J&T Express", Short: "J&T", Color: "#d71920", Aliases: []string{"jnt", "jnt2", "j&t", "j&t express", "jt express"}},
	{Key: "best", Name: "BEST Express", Short: "BEST", Color: "#d4000f", Aliases: []string{"best", "best express", "bestexpress"}},
	{Key: "spx", Name: "SPX Express", Short: "SPX", Color: "#ee4d2d", Aliases: []string{"shopee", "spx", "shopee xpress", "spx express"}},
	{Key: "ninjavan", Name: "Ninja Van", Short: "NV", Color: "#c3002f", Aliases: []string{"ninjavan", "ninja van", "njv"}},
	{Key: "zto", Name: "ZTO Express", Short: "ZTO", Color: "#1652a1", Aliases: []string{"zto", "zto express"}},
	{Key: "tikinow", Name: "TikiNOW", Short: "TIKI", Color: "#1a94ff", Aliases: []string{"tikinow", "tiki now"}},
}

// Brands returns the carrier brand catalog.
func Brands() []CarrierBrand { return slices.Clone(brandCatalog) }

// ResolveBrand finds the brand a source names. It also accepts the brand's
// own key and its display name, with or without Vietnamese diacritics.
func ResolveBrand(name string) (CarrierBrand, bool) {
	needle := foldName(name)
	if needle == "" {
		return CarrierBrand{}, false
	}
	for _, b := range brandCatalog {
		if needle == b.Key || needle == foldName(b.Name) || slices.Contains(b.Aliases, needle) {
			return b, true
		}
	}
	return CarrierBrand{}, false
}

// brandKey is the key stored on a shipment: the catalog key, or the source's
// own short name (lower case, at most 32 bytes) for a brand it does not know.
func brandKey(shortName, displayName string) string {
	for _, candidate := range []string{shortName, displayName} {
		if b, ok := ResolveBrand(candidate); ok {
			return b.Key
		}
	}
	key := foldName(shortName)
	if key == "" {
		key = foldName(displayName)
	}
	if len(key) > 32 {
		key = key[:32]
	}
	return key
}

func brandName(key string) string {
	for _, b := range brandCatalog {
		if b.Key == key {
			return b.Name
		}
	}
	if p, ok := sourceProfile(key); ok {
		return p.Name
	}
	return strings.ToUpper(key)
}

func foldName(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return ""
	}
	// A transform.Chain keeps state, so each call builds its own: webhooks
	// and refreshes fold names at the same time.
	fold := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(fold, value)
	if err == nil {
		value = folded
	}
	value = strings.ReplaceAll(value, "đ", "d")
	return strings.Join(strings.Fields(value), " ")
}

// DetailField describes one key of a shipment's details: how the UI formats
// it and whether only staff may read it. Keys without an entry are shown
// under "Thông tin khác" with their raw name, so a new payload field
// appears without a release.
type DetailField struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	LabelEN string `json:"label_en"`
	Format  string `json:"format"` // text | money | grams | flag | url | datetime | payer
	Staff   bool   `json:"staff"`
	Group   string `json:"group"` // parcel | money | route | carrier
}

var detailCatalog = []DetailField{
	{Key: "tracking_code", Label: "Mã vận đơn hãng", LabelEN: "Carrier tracking code", Format: "text", Group: "carrier"},
	{Key: "source_code", Label: "Mã đơn nguồn (Goship)", LabelEN: "Source code (Goship)", Format: "text", Group: "carrier"},
	{Key: "service_name", Label: "Dịch vụ", LabelEN: "Service", Format: "text", Group: "carrier"},
	{Key: "expected", Label: "Dự kiến giao", LabelEN: "Expected delivery", Format: "text", Group: "carrier"},
	{Key: "sorting_code", Label: "Mã phân loại", LabelEN: "Sorting code", Format: "text", Group: "carrier", Staff: true},
	{Key: "return_sorting_code", Label: "Mã phân loại hoàn", LabelEN: "Return sorting code", Format: "text", Group: "carrier", Staff: true},
	{Key: "recipient_name", Label: "Người nhận", LabelEN: "Recipient", Format: "text", Group: "route"},
	{Key: "recipient_phone", Label: "SĐT người nhận", LabelEN: "Recipient phone", Format: "text", Group: "route"},
	{Key: "recipient_area", Label: "Giao tới", LabelEN: "Deliver to", Format: "text", Group: "route"},
	{Key: "sender_area", Label: "Gửi từ", LabelEN: "Ship from", Format: "text", Group: "route"},
	{Key: "weight", Label: "Khối lượng", LabelEN: "Weight", Format: "grams", Group: "parcel"},
	{Key: "parcel_name", Label: "Hàng hóa", LabelEN: "Goods", Format: "text", Group: "parcel"},
	{Key: "note", Label: "Ghi chú", LabelEN: "Note", Format: "text", Group: "parcel", Staff: true},
	{Key: "is_part_delivery", Label: "Giao một phần", LabelEN: "Partial delivery", Format: "flag", Group: "parcel"},
	{Key: "is_return", Label: "Hàng hoàn", LabelEN: "Returned goods", Format: "flag", Group: "parcel"},
	{Key: "is_lost", Label: "Thất lạc", LabelEN: "Lost", Format: "flag", Group: "parcel"},
	{Key: "payer", Label: "Người trả phí", LabelEN: "Fee payer", Format: "payer", Group: "money", Staff: true},
	{Key: "cod", Label: "Tiền thu hộ (COD)", LabelEN: "Cash on delivery", Format: "money", Group: "money", Staff: true},
	{Key: "delivery_fee", Label: "Phí giao hàng", LabelEN: "Delivery fee", Format: "money", Group: "money", Staff: true},
	{Key: "cod_fee", Label: "Phí thu hộ", LabelEN: "COD fee", Format: "money", Group: "money", Staff: true},
	{Key: "insurance_fee", Label: "Phí bảo hiểm", LabelEN: "Insurance fee", Format: "money", Group: "money", Staff: true},
	{Key: "return_fee", Label: "Phí hoàn", LabelEN: "Return fee", Format: "money", Group: "money", Staff: true},
	{Key: "re_delivery_fee", Label: "Phí giao lại", LabelEN: "Redelivery fee", Format: "money", Group: "money", Staff: true},
	{Key: "overweight_fee", Label: "Phí vượt cân", LabelEN: "Overweight fee", Format: "money", Group: "money", Staff: true},
	{Key: "amount_return_shop", Label: "Tiền shop nhận khi đối soát", LabelEN: "Settlement to shop", Format: "money", Group: "money", Staff: true},
	{Key: "message", Label: "Thông báo của hãng", LabelEN: "Carrier message", Format: "text", Group: "carrier"},
	{Key: "error", Label: "Lỗi tạo đơn", LabelEN: "Booking error", Format: "text", Group: "carrier", Staff: true},
	{Key: "carrier_error", Label: "Lỗi từ hãng", LabelEN: "Carrier error", Format: "text", Group: "carrier", Staff: true},
	{Key: "rejection_reason", Label: "Lý do hãng từ chối", LabelEN: "Why the carrier refused", Format: "text", Group: "carrier", Staff: true},
	{Key: "cancel_failed", Label: "Đơn lỗi chưa hủy được (kiểm tra trên nguồn)", LabelEN: "Refused attempts not cancelled (check at the source)", Format: "text", Group: "carrier", Staff: true},
	{Key: "new_location", Label: "Địa giới mới (2 cấp)", LabelEN: "New 2-level address", Format: "flag", Group: "route", Staff: true},
}

// DetailFields returns the detail field catalog.
func DetailFields() []DetailField { return slices.Clone(detailCatalog) }

func detailField(key string) (DetailField, bool) {
	for _, f := range detailCatalog {
		if f.Key == key {
			return f, true
		}
	}
	return DetailField{}, false
}

// CustomerDetails keeps the details a customer may read: catalog fields not
// marked for staff. Unknown keys stay with staff until the catalog says so.
func CustomerDetails(details map[string]any) map[string]any {
	out := make(map[string]any, len(details))
	for key, value := range details {
		if field, ok := detailField(key); ok && !field.Staff {
			out[key] = value
		}
	}
	return out
}

// statusOf describes a shipment's latest status code from its source.
func statusOf(provider, code string) (StatusDef, bool) {
	profile, ok := sourceProfile(provider)
	if !ok || code == "" {
		return StatusDef{}, false
	}
	return profile.status(code)
}

// carrierMilestone names the Zalo notice a status sends, "" for none.
func carrierMilestone(provider, status string) string {
	def, _ := statusOf(provider, status)
	return def.Milestone
}

func voidStatus(provider, status string) bool {
	def, _ := statusOf(provider, status)
	return def.Void
}

func available(provider string) bool {
	_, ok := sourceProfile(provider)
	return ok
}

func canCreate(provider string) bool {
	profile, ok := sourceProfile(provider)
	return ok && profile.CanCreate
}

// providers lists the catalog's sources in display order.
var providers = func() []string {
	keys := make([]string, 0, len(sourceCatalog))
	for _, p := range sourceCatalog {
		keys = append(keys, p.Key)
	}
	return keys
}()
