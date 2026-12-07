// Package salesmissions lets a manager give the chatbot agents a sales
// negotiation task: sell a lot of one product to one customer (mã KH) between
// an opening price (the target) and a floor price. The agent negotiates in the
// customer's chat and decides when the mission is done.
//
// The floor price never reaches an AI. The agent sees the brief (product,
// lot, list price, opening price, the price it currently offers, the
// manager's notes) and asks the backend, through the sales_mission_offer MCP
// tool, whether a lower price is allowed. The backend answers yes or no, keeps
// concessions to one per customer message and to the manager's step, and
// refuses to close below the floor or short of the lot.
package salesmissions

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// Mission statuses.
const (
	// StatusActive: the agent negotiates.
	StatusActive = "active"
	// StatusPaused: a manager stopped it; the agent does not see it.
	StatusPaused = "paused"
	// StatusAwaitingConfirm: price agreed, the order confirmation was sent
	// and waits for the customer's XÁC NHẬN.
	StatusAwaitingConfirm = "awaiting_confirm"
	// StatusWon: the deal is closed (order written, or reported to staff
	// when the mission closes through a manager).
	StatusWon = "won"
	// StatusLost: the customer declined.
	StatusLost = "lost"
	// StatusNeedsManager: the agent handed the deal to a person.
	StatusNeedsManager = "needs_manager"
	// StatusScheduled: saved with a start time still ahead; the bot does
	// not sell yet.
	StatusScheduled = "scheduled"
	// StatusCancelled: a manager cancelled it.
	StatusCancelled = "cancelled"
	// StatusExpired: the deadline passed before a deal.
	StatusExpired = "expired"
)

// Close modes: what happens when the customer agrees.
const (
	// CloseCustomerConfirm: the system sends the order confirmation at the
	// agreed price; the order reaches Cloudify when the customer answers
	// XÁC NHẬN.
	CloseCustomerConfirm = "customer_confirm"
	// CloseManager: the system reports the deal and staff create the order.
	CloseManager = "manager"
)

// Close outcomes the agent may report.
const (
	OutcomeAgreed       = "agreed"
	OutcomeDeclined     = "declined"
	OutcomeNeedsManager = "needs_manager"
)

// Event kinds.
const (
	EventCreated        = "created"
	EventEdited         = "edited"
	EventStatus         = "status"
	EventOffer          = "offer"
	EventOfferRefused   = "offer_refused"
	EventCustomerBid    = "customer_bid"
	EventAgreed         = "agreed"
	EventCloseRefused   = "close_refused"
	EventDeclined       = "declined"
	EventNeedsManager   = "needs_manager"
	EventOrderDraft     = "order_draft"
	EventOrderWritten   = "order_written"
	EventOrderFailed    = "order_failed"
	EventConfirmExpired = "confirm_expired"
	EventExpired        = "expired"
	// EventStarted: a scheduled mission reached its start time.
	EventStarted = "started"
)

// Chat scopes: where the sales agent takes the customer's messages.
const (
	ScopeAll     = "all"
	ScopePrivate = "private"
	ScopeGroup   = "group"
)

// ScopeAllows reports whether a mission with scope works in a group chat
// (group) or a 1:1 chat.
func ScopeAllows(scope string, group bool) bool {
	switch scope {
	case ScopePrivate:
		return !group
	case ScopeGroup:
		return group
	}
	return true
}

// Actors of events.
const (
	ActorBot     = "bot"
	ActorManager = "manager"
	ActorSystem  = "system"
)

// Limits on manager input.
const (
	MaxBriefChars = 4000
	MaxTitleChars = 200
	MaxQuantity   = 1_000_000
	maxPrice      = 10_000_000_000
)

// Open reports whether the agent still works on a mission with this status.
func Open(status string) bool {
	return status == StatusActive || status == StatusAwaitingConfirm
}

// Closed reports whether the mission is finished and can no longer change.
func Closed(status string) bool {
	switch status {
	case StatusWon, StatusLost, StatusCancelled, StatusExpired:
		return true
	}
	return false
}

// FieldError is a field-level problem the page shows next to the field.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

func fieldErr(field, format string, args ...any) error {
	return &FieldError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Input is what a manager enters for a mission.
type Input struct {
	Title        string  `json:"title"`
	CustomerCode string  `json:"customer_code"`
	SKU          string  `json:"sku"`
	Quantity     int     `json:"quantity"`
	WholeLot     *bool   `json:"whole_lot"`
	ListPrice    float64 `json:"list_price"`
	OpeningPrice float64 `json:"opening_price"`
	FloorPrice   float64 `json:"floor_price"`
	MaxStep      float64 `json:"max_step"`
	Brief        string  `json:"brief"`
	AgentKey     string  `json:"agent_key"`
	CloseMode    string  `json:"close_mode"`
	AlertGroupID string  `json:"alert_group_id"`
	// OwnerUserID is the person in charge ("" = whoever saves it first).
	OwnerUserID string     `json:"owner_user_id"`
	Deadline    *time.Time `json:"deadline"`
	// ListPriceCustom keeps ListPrice as typed ("Dùng giá khác"); otherwise
	// the ERP selling price is used whatever ListPrice says.
	ListPriceCustom bool `json:"list_price_custom"`
	// LotMode "line" sells a product line (LineCode) narrowed by LotColors
	// and LotSizes, with LotItems' quantities (nil: all usable stock);
	// Quantity is then their total. "" or "sku" sells SKU. LotWarehouses
	// are the warehouses whose available stock the lot may use (none: the
	// main warehouse).
	LotMode       string    `json:"lot_mode"`
	LineCode      string    `json:"line_code"`
	LotColors     []string  `json:"lot_colors"`
	LotSizes      []string  `json:"lot_sizes"`
	LotWarehouses []string  `json:"lot_warehouses"`
	LotItems      []LotItem `json:"lot_items"`
	// OpenFirst: the bot writes to the customer first ("Bot nhắn chào hàng
	// trước"), in the chat OpeningContact (a Contact.Key; "" = the best).
	OpenFirst      bool   `json:"open_first"`
	OpeningContact string `json:"opening_contact"`
	// StartAt: the mission runs from then (nil = now). ChatScope: all,
	// private or group ("" = all).
	StartAt   *time.Time `json:"start_at"`
	ChatScope string     `json:"chat_scope"`
}

// Normalize trims and checks a manager's input.
func Normalize(in Input) (Input, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.CustomerCode = strings.ToUpper(strings.TrimSpace(in.CustomerCode))
	in.SKU = strings.TrimSpace(in.SKU)
	in.Brief = strings.TrimSpace(in.Brief)
	in.AgentKey = strings.TrimSpace(strings.ToLower(in.AgentKey))
	in.CloseMode = strings.TrimSpace(in.CloseMode)
	in.AlertGroupID = strings.TrimSpace(in.AlertGroupID)
	in.OwnerUserID = strings.TrimSpace(in.OwnerUserID)
	in.OpeningContact = strings.TrimSpace(in.OpeningContact)
	switch in.ChatScope = strings.TrimSpace(strings.ToLower(in.ChatScope)); in.ChatScope {
	case "":
		in.ChatScope = ScopeAll
	case ScopeAll, ScopePrivate, ScopeGroup:
	default:
		return in, fieldErr("chat_scope", "chỗ tư vấn không hợp lệ")
	}
	if in.StartAt != nil && in.Deadline != nil && !in.StartAt.Before(*in.Deadline) {
		return in, fieldErr("start_at", "giờ bắt đầu phải trước hạn chót")
	}
	if len(in.OpeningContact) > 80 {
		return in, fieldErr("opening_contact", "chat để bot nhắn trước không hợp lệ")
	}
	if in.WholeLot == nil {
		whole := true
		in.WholeLot = &whole
	}
	in.LotMode = strings.TrimSpace(strings.ToLower(in.LotMode))
	in.LineCode = strings.TrimSpace(in.LineCode)
	in.LotColors, in.LotSizes = cleanList(in.LotColors, maxLotFilters), cleanList(in.LotSizes, maxLotFilters)
	in.LotWarehouses = cleanList(in.LotWarehouses, maxLotFilters)
	if len([]rune(in.Title)) > MaxTitleChars {
		return in, fieldErr("title", "tên tối đa %d ký tự", MaxTitleChars)
	}
	if in.CustomerCode == "" {
		return in, fieldErr("customer_code", "cần mã khách hàng")
	}
	switch in.LotMode {
	case "", LotSKU:
		in.LotMode = LotSKU
		in.LineCode, in.LotColors, in.LotSizes, in.LotItems = "", nil, nil, nil
		if in.SKU == "" {
			return in, fieldErr("sku", "cần mã SKU sản phẩm")
		}
		if in.Quantity <= 0 || in.Quantity > MaxQuantity {
			return in, fieldErr("quantity", "số lượng từ 1 đến %d", MaxQuantity)
		}
	case LotLine:
		if in.LineCode == "" {
			return in, fieldErr("line_code", "chọn dòng sản phẩm")
		}
		items, err := cleanItems(in.LotItems)
		if err != nil {
			return in, err
		}
		in.LotItems = items
	default:
		return in, fieldErr("lot_mode", "cách chọn lô không hợp lệ")
	}
	for field, v := range map[string]float64{"list_price": in.ListPrice, "opening_price": in.OpeningPrice, "floor_price": in.FloorPrice, "max_step": in.MaxStep} {
		if v < 0 || v > maxPrice || math.IsNaN(v) {
			return in, fieldErr(field, "giá không hợp lệ")
		}
	}
	if in.FloorPrice <= 0 {
		return in, fieldErr("floor_price", "cần giá sàn")
	}
	if in.OpeningPrice <= 0 {
		return in, fieldErr("opening_price", "cần giá chào")
	}
	if in.OpeningPrice < in.FloorPrice {
		return in, fieldErr("opening_price", "giá chào phải từ giá sàn trở lên")
	}
	if in.MaxStep > 0 && in.MaxStep > in.OpeningPrice-in.FloorPrice && in.OpeningPrice > in.FloorPrice {
		in.MaxStep = in.OpeningPrice - in.FloorPrice
	}
	if len([]rune(in.Brief)) > MaxBriefChars {
		return in, fieldErr("brief", "ghi chú tối đa %d ký tự", MaxBriefChars)
	}
	// The brief goes to the AI as is: a floor price written there would undo
	// the point of keeping it out of the prompt.
	if MentionsPrice(in.Brief, in.FloorPrice) {
		return in, fieldErr("brief", "ghi chú cho bot đang có giá sàn; bỏ giá sàn ra khỏi ghi chú vì bot đọc được nội dung này")
	}
	if MentionsPrice(in.Title, in.FloorPrice) {
		return in, fieldErr("title", "tên nhiệm vụ đang có giá sàn; bot đọc được tên này")
	}
	switch in.CloseMode {
	case "":
		in.CloseMode = CloseCustomerConfirm
	case CloseCustomerConfirm, CloseManager:
	default:
		return in, fieldErr("close_mode", "cách chốt không hợp lệ")
	}
	return in, nil
}

// cleanItems keeps one entry per SKU of a line lot's quantities. nil stays
// nil (take all usable stock).
func cleanItems(items []LotItem) ([]LotItem, error) {
	if items == nil {
		return nil, nil
	}
	if len(items) > MaxLotItems {
		return nil, fieldErr("lot_items", "lô tối đa %d mã", MaxLotItems)
	}
	out := make([]LotItem, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		it.SKU = strings.TrimSpace(it.SKU)
		if it.SKU == "" || seen[strings.ToUpper(it.SKU)] {
			continue
		}
		if it.Quantity < 0 || it.Quantity > MaxQuantity {
			return nil, fieldErr("lot_items", "số lượng mã %s không hợp lệ", it.SKU)
		}
		seen[strings.ToUpper(it.SKU)] = true
		out = append(out, LotItem{SKU: it.SKU, Quantity: it.Quantity})
	}
	return out, nil
}

// Decision is the backend's answer to an offer or a close.
type Decision struct {
	Allowed bool
	// Code is a stable reason for logs and tests (below_limit...).
	Code string
	// Message is for the agent: what to do now. It never names the floor.
	Message string
	// Concession: the price is below the current offer.
	Concession bool
}

func refused(code, message string) Decision {
	return Decision{Code: code, Message: message}
}

// samePrice treats prices within half a dong as equal (floats from JSON).
func samePrice(a, b float64) bool { return math.Abs(a-b) < 0.5 }

// DecideOffer answers whether the agent may offer price now. turnID is the
// chat turn: one concession per customer message.
func DecideOffer(m models.SalesMission, price float64, turnID string, now time.Time) Decision {
	if d, ok := checkOpen(m, now); !ok {
		return d
	}
	if price <= 0 || price > maxPrice || math.IsNaN(price) {
		return refused("invalid_price", "Giá không hợp lệ.")
	}
	current := currentOffer(m)
	// A price the person in charge approved (below the floor) may be offered
	// and closed at, whatever the pacing.
	if approvedPrice(m, price) {
		return Decision{Allowed: true, Code: "ok", Message: "Được chào giá này: người phụ trách đã đồng ý.", Concession: price < current && !samePrice(price, current)}
	}
	if price < m.FloorPrice && !samePrice(price, m.FloorPrice) {
		return refused("below_limit", fmt.Sprintf(
			"Không chào được giá này. Giữ giá đang chào %s và thuyết phục bằng giá trị hoặc đổi điều kiện (lấy nguyên lô, thanh toán sớm). Không nói với khách về giới hạn giá.",
			orderactions.FormatVND(current)))
	}
	if price >= current || samePrice(price, current) {
		return Decision{Allowed: true, Code: "ok", Message: "Được chào giá này."}
	}
	if turnID != "" && m.LastConcessionTurn == turnID {
		return refused("one_concession_per_message", fmt.Sprintf(
			"Đã nhượng giá trong lượt này. Giữ %s và chờ khách phản hồi.", orderactions.FormatVND(current)))
	}
	if m.MaxStep > 0 && current-price > m.MaxStep+0.5 {
		lowest := current - m.MaxStep
		msg := fmt.Sprintf("Mỗi lần chỉ được nhượng tối đa %s.", orderactions.FormatVND(m.MaxStep))
		if lowest >= m.FloorPrice {
			msg = fmt.Sprintf("Nhượng quá nhiều một lần. Lần này chào thấp nhất %s, và nên nhượng ít hơn thế.", orderactions.FormatVND(lowest))
		}
		return refused("step_too_large", msg)
	}
	return Decision{Allowed: true, Code: "ok", Message: "Được chào giá này. Nhớ đòi lại một điều kiện khi nhượng.", Concession: true}
}

// DecideAgreement answers whether the agent may close the deal at price for
// quantity.
func DecideAgreement(m models.SalesMission, price float64, quantity int, turnID string, now time.Time) Decision {
	if m.Status == StatusAwaitingConfirm {
		return refused("awaiting_confirm", "Đã chốt và gửi bản xác nhận đơn cho khách. Chờ khách nhắn XÁC NHẬN; nếu khách muốn đổi, báo quản lý bằng outcome=needs_manager.")
	}
	if quantity <= 0 {
		return refused("invalid_quantity", "Số lượng không hợp lệ.")
	}
	if quantity > m.Quantity {
		return refused("over_lot", fmt.Sprintf("Lô chỉ có %d %s.", m.Quantity, unitText(m.Unit)))
	}
	if m.WholeLot && quantity != m.Quantity {
		return refused("whole_lot", fmt.Sprintf("Nhiệm vụ này phải bán nguyên lô %d %s. Thuyết phục khách lấy cả lô.", m.Quantity, unitText(m.Unit)))
	}
	d := DecideOffer(m, price, turnID, now)
	if !d.Allowed {
		if d.Code == "below_limit" {
			d.Message = fmt.Sprintf("Không chốt được ở giá này. Giữ giá đang chào %s và tiếp tục thương lượng, hoặc dùng outcome=needs_manager nếu khách nhất quyết. Không nói với khách về giới hạn giá.",
				orderactions.FormatVND(currentOffer(m)))
		}
		return d
	}
	return d
}

func checkOpen(m models.SalesMission, now time.Time) (Decision, bool) {
	if m.Deadline != nil && now.After(*m.Deadline) {
		return refused("expired", "Nhiệm vụ đã hết hạn. Không chào giá mới; nói khách sẽ có nhân viên liên hệ."), false
	}
	if m.Status != StatusActive {
		return refused("not_active", "Nhiệm vụ không còn đàm phán (đã chốt, tạm dừng hoặc chờ quản lý). Không chào giá mới."), false
	}
	return Decision{}, true
}

// approvedPrice reports whether price is at or above a price the person in
// charge approved below the floor.
func approvedPrice(m models.SalesMission, price float64) bool {
	if m.ManagerPrice <= 0 || m.ManagerPrice >= m.FloorPrice || price >= m.FloorPrice {
		return false
	}
	return price >= m.ManagerPrice || samePrice(price, m.ManagerPrice)
}

func currentOffer(m models.SalesMission) float64 {
	if m.CurrentOffer > 0 {
		return m.CurrentOffer
	}
	return m.OpeningPrice
}

func unitText(unit string) string {
	unit = strings.ToLower(strings.TrimSpace(unit))
	if unit == "" {
		return "cái"
	}
	return unit
}

// StatusLabel is the status in Vietnamese for the agent and alerts.
func StatusLabel(status string) string {
	switch status {
	case StatusActive:
		return "đang đàm phán"
	case StatusPaused:
		return "tạm dừng"
	case StatusScheduled:
		return "chờ tới giờ bắt đầu"
	case StatusAwaitingConfirm:
		return "đã chốt giá, chờ khách XÁC NHẬN đơn"
	case StatusWon:
		return "đã chốt"
	case StatusLost:
		return "khách từ chối"
	case StatusNeedsManager:
		return "chờ quản lý"
	case StatusCancelled:
		return "đã huỷ"
	case StatusExpired:
		return "hết hạn"
	}
	return status
}

// Brief renders a mission for the agent. It holds no floor price and no
// concession step: only what a sales trainee may know, the direction the
// person in charge gave, and the question still waiting for them (pending).
func Brief(m models.SalesMission, loc *time.Location, pending ...models.SalesMissionQuestion) string {
	if loc == nil {
		loc = time.Local
	}
	var b strings.Builder
	title := m.Title
	if title == "" {
		title = m.ProductName
	}
	fmt.Fprintf(&b, "<nhiem_vu mission_id=%q>\n", m.ID)
	fmt.Fprintf(&b, "Tên: %s\n", oneLine(title))
	fmt.Fprintf(&b, "Trạng thái: %s\n", StatusLabel(m.Status))
	fmt.Fprintf(&b, "Khách: %s\n", customerText(m.CustomerCode, m.CustomerName))
	product := oneLine(m.ProductName)
	if product == "" {
		product = m.SKU
	}
	line := IsLine(m)
	if line {
		fmt.Fprintf(&b, "Sản phẩm: %s (cả dòng, mã dòng %s)\n", product, m.LineCode)
	} else {
		fmt.Fprintf(&b, "Sản phẩm: %s (SKU %s)\n", product, m.SKU)
	}
	lot := fmt.Sprintf("%d %s", m.Quantity, unitText(m.Unit))
	if m.WholeLot {
		lot += ", phải bán nguyên lô"
	} else {
		lot += ", được bán một phần lô"
	}
	fmt.Fprintf(&b, "Lô: %s\n", lot)
	if line {
		writeLotItems(&b, m)
	}
	if low, high := listPriceRange(m); low > 0 && high > low {
		fmt.Fprintf(&b, "Giá sỉ thường: %s đến %s / %s tùy mã\n", orderactions.FormatVND(low), orderactions.FormatVND(high), unitText(m.Unit))
	} else if m.ListPrice > 0 {
		fmt.Fprintf(&b, "Giá sỉ thường: %s / %s\n", orderactions.FormatVND(m.ListPrice), unitText(m.Unit))
	}
	if m.CustomerLastPrice > 0 {
		what := "mã này"
		if line {
			what = "dòng này"
		}
		last := fmt.Sprintf("Khách mua %s lần gần nhất: %s / %s", what, orderactions.FormatVND(m.CustomerLastPrice), unitText(m.Unit))
		var extra []string
		if m.CustomerLastQuantity > 0 {
			extra = append(extra, fmt.Sprintf("%s %s", strconv.FormatFloat(m.CustomerLastQuantity, 'f', -1, 64), unitText(m.Unit)))
		}
		if m.CustomerLastAt != nil {
			extra = append(extra, "ngày "+m.CustomerLastAt.In(loc).Format("02/01/2006"))
		}
		if len(extra) > 0 {
			last += " (" + strings.Join(extra, ", ") + ")"
		}
		b.WriteString(last + "\n")
	}
	fmt.Fprintf(&b, "Giá chào (mục tiêu): %s / %s\n", orderactions.FormatVND(m.OpeningPrice), unitText(m.Unit))
	fmt.Fprintf(&b, "Giá đang chào khách: %s\n", orderactions.FormatVND(currentOffer(m)))
	if m.CustomerBid > 0 {
		fmt.Fprintf(&b, "Khách trả gần nhất: %s\n", orderactions.FormatVND(m.CustomerBid))
	}
	fmt.Fprintf(&b, "Số lần đã ra giá: %d\n", m.Offers)
	if m.Status == StatusAwaitingConfirm && m.AgreedPrice > 0 {
		fmt.Fprintf(&b, "Đã chốt: %d %s × %s\n", m.AgreedQuantity, unitText(m.Unit), orderactions.FormatVND(m.AgreedPrice))
		if line && len(m.AgreedItems) > 0 && !sameItems(m.AgreedItems, MissionItems(m)) {
			fmt.Fprintf(&b, "Gồm: %s\n", itemsText(m.AgreedItems, m.Unit, 20))
		}
	}
	if m.Deadline != nil {
		fmt.Fprintf(&b, "Hạn chót: %s\n", m.Deadline.In(loc).Format("15:04 02/01/2006"))
	}
	if m.CloseMode == CloseManager {
		b.WriteString("Khi khách đồng ý: hệ thống báo quản lý tạo đơn.\n")
	} else {
		b.WriteString("Khi khách đồng ý: hệ thống gửi bản xác nhận đơn đúng giá chốt, khách nhắn XÁC NHẬN để ghi đơn.\n")
	}
	if brief := strings.TrimSpace(m.Brief); brief != "" {
		fmt.Fprintf(&b, "Ghi chú của quản lý:\n%s\n", brief)
	}
	if m.ManagerPrice > 0 && m.ManagerPrice < m.FloorPrice {
		fmt.Fprintf(&b, "Người phụ trách đã đồng ý bán giá %s / %s: được chào và chốt giá này, không thấp hơn.\n", orderactions.FormatVND(m.ManagerPrice), unitText(m.Unit))
	}
	if instruction := strings.TrimSpace(m.LastInstruction); instruction != "" {
		at := ""
		if m.InstructionAt != nil {
			at = " (" + m.InstructionAt.In(loc).Format("15:04 02/01") + ")"
		}
		fmt.Fprintf(&b, "Chỉ thị mới nhất của người phụ trách%s:\n%s\n", at, instruction)
	}
	if m.OpeningStatus == OpeningSent && strings.TrimSpace(m.OpeningText) != "" {
		at := ""
		if m.OpeningAt != nil {
			at = " lúc " + m.OpeningAt.In(loc).Format("15:04 02/01")
		}
		fmt.Fprintf(&b, "Bot đã nhắn chào hàng trước%s (khách chưa nhắn gì lúc đó): %s\n", at, oneLine(m.OpeningText))
	}
	for _, q := range pending {
		fmt.Fprintf(&b, "Đang chờ người phụ trách trả lời (hỏi lúc %s): %s\nChưa có trả lời thì giữ giá đang chào, nói khách đang xin ý kiến và hỏi thêm nhu cầu; không hỏi lại câu này.\n",
			q.AskedAt.In(loc).Format("15:04"), oneLine(q.Question))
	}
	b.WriteString("</nhiem_vu>")
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func customerText(code, name string) string {
	if strings.TrimSpace(name) == "" {
		return code
	}
	return code + " - " + strings.TrimSpace(name)
}

// writeLotItems lists a line lot's SKUs for the agent: the code, colour and
// size, and the quantity, so it can answer "còn màu gì, size gì" and name
// what a partial deal takes.
func writeLotItems(b *strings.Builder, m models.SalesMission) {
	items := MissionItems(m)
	if len(m.LotColors) > 0 {
		fmt.Fprintf(b, "Màu trong lô: %s\n", strings.Join(m.LotColors, ", "))
	}
	if len(m.LotSizes) > 0 {
		fmt.Fprintf(b, "Size trong lô: %s\n", strings.Join(m.LotSizes, ", "))
	}
	b.WriteString("Các mã trong lô (mã: màu / size: số lượng):\n")
	for i, it := range items {
		if i == briefLotLines {
			rest := 0
			for _, r := range items[i:] {
				rest += r.Quantity
			}
			fmt.Fprintf(b, "- … và %d mã khác, %d %s\n", len(items)-i, rest, unitText(m.Unit))
			break
		}
		fmt.Fprintf(b, "- %s: %s: %d %s\n", it.SKU, itemAttrs(it), it.Quantity, unitText(m.Unit))
	}
	if !m.WholeLot {
		b.WriteString("Khách lấy một phần lô: khi chốt, ghi rõ từng mã và số lượng khách lấy (items).\n")
	}
}

func itemAttrs(it LotItem) string {
	attrs := strings.Trim(oneLine(it.Color)+" / "+oneLine(it.Size), " /")
	if attrs == "" {
		return oneLine(it.Name)
	}
	return attrs
}

// itemsText is a short list of SKUs and quantities for alerts and the brief.
func itemsText(items []LotItem, unit string, limit int) string {
	var parts []string
	for i, it := range items {
		if i == limit {
			parts = append(parts, fmt.Sprintf("và %d mã khác", len(items)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %s ×%d", it.SKU, itemAttrs(it), it.Quantity))
	}
	return strings.Join(parts, "; ")
}

// listPriceRange is the lowest and highest ERP price of a line lot's SKUs
// (0, 0 for a SKU lot or a list price the manager typed).
func listPriceRange(m models.SalesMission) (float64, float64) {
	if !IsLine(m) || m.ListPriceCustom {
		return 0, 0
	}
	var low, high float64
	for _, it := range MissionItems(m) {
		if it.Price <= 0 {
			continue
		}
		if low == 0 || it.Price < low {
			low = it.Price
		}
		high = math.Max(high, it.Price)
	}
	return low, high
}

func sameItems(a, b []LotItem) bool {
	if len(a) != len(b) {
		return false
	}
	want := map[string]int{}
	for _, it := range b {
		want[strings.ToUpper(it.SKU)] = it.Quantity
	}
	for _, it := range a {
		if want[strings.ToUpper(it.SKU)] != it.Quantity {
			return false
		}
	}
	return true
}

// ItemPick is one SKU of a deal as the agent names it: by SKU, or by colour
// and size.
type ItemPick struct {
	SKU      string `json:"sku"`
	Color    string `json:"color"`
	Size     string `json:"size"`
	Quantity int    `json:"quantity"`
}

// AgreedItems resolves what a line-lot deal takes. A whole lot (or picks
// left out with quantity equal to the lot) is all of it; otherwise every
// SKU must be in the lot and within its quantity. It returns the items and
// their total; ok=false comes with the refusal for the agent. A SKU lot
// returns quantity unchanged and no items.
func AgreedItems(m models.SalesMission, quantity int, picks []ItemPick) ([]LotItem, int, Decision, bool) {
	if !IsLine(m) {
		return nil, quantity, Decision{}, true
	}
	lot := MissionItems(m)
	if len(picks) == 0 {
		if m.WholeLot || quantity == m.Quantity {
			return lot, quantity, Decision{}, true
		}
		return nil, 0, refused("items_required", fmt.Sprintf(
			"Khách lấy một phần lô: gọi lại với items gồm sku và quantity của từng mã khách lấy (theo danh sách mã trong nhiệm vụ). Lô có %d %s.",
			m.Quantity, unitText(m.Unit))), false
	}
	index := map[string]int{}
	var out []LotItem
	total := 0
	for _, p := range picks {
		i := findLotItem(lot, p)
		if i < 0 {
			name := strings.TrimSpace(p.SKU)
			if name == "" {
				name = strings.Trim(p.Color+" / "+p.Size, " /")
			}
			return nil, 0, refused("item_not_in_lot", fmt.Sprintf("Mã %s không có trong lô. Chỉ chốt các mã trong danh sách của nhiệm vụ.", name)), false
		}
		if p.Quantity <= 0 {
			return nil, 0, refused("invalid_quantity", "Số lượng từng mã phải từ 1 trở lên."), false
		}
		if j, ok := index[lot[i].SKU]; ok {
			out[j].Quantity += p.Quantity
		} else {
			index[lot[i].SKU] = len(out)
			it := lot[i]
			it.Quantity = p.Quantity
			out = append(out, it)
		}
		total += p.Quantity
	}
	for _, it := range out {
		lotQty := lot[findLotItem(lot, ItemPick{SKU: it.SKU})].Quantity
		if it.Quantity > lotQty {
			return nil, 0, refused("item_over_lot", fmt.Sprintf("Lô chỉ có %d %s mã %s (%s).", lotQty, unitText(m.Unit), it.SKU, itemAttrs(it))), false
		}
	}
	if quantity > 0 && quantity != total {
		return nil, 0, refused("items_total_mismatch", fmt.Sprintf("Tổng số lượng các mã (%d) khác quantity (%d). Kiểm tra lại với khách.", total, quantity)), false
	}
	return out, total, Decision{}, true
}

// findLotItem finds a pick in the lot by SKU, else by colour and size.
func findLotItem(lot []LotItem, p ItemPick) int {
	if sku := strings.TrimSpace(p.SKU); sku != "" {
		for i, it := range lot {
			if strings.EqualFold(it.SKU, sku) {
				return i
			}
		}
		return -1
	}
	color, size := oneLine(p.Color), oneLine(p.Size)
	if color == "" && size == "" {
		return -1
	}
	match := -1
	for i, it := range lot {
		if (color == "" || strings.EqualFold(oneLine(it.Color), color)) && (size == "" || strings.EqualFold(oneLine(it.Size), size)) {
			if match >= 0 {
				return -1 // ambiguous
			}
			match = i
		}
	}
	return match
}
