package salesmissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// ErrNotFound means no mission of the tenant has the id.
var ErrNotFound = errors.New("sales mission not found")

// ErrClosed means the mission is finished and cannot be edited.
var ErrClosed = errors.New("sales mission is closed")

// now is replaced in tests.
var now = time.Now

func conn(ctx context.Context) *gorm.DB { return db.DB.WithContext(ctx) }

// OnCreated runs, in the background, after a mission (or a test console
// mission) is saved: it gets the customer's data ready for the sales agent
// (AI summary, stock report). Set by package handlers.
var OnCreated func(m models.SalesMission)

func notifyCreated(m models.SalesMission) {
	if OnCreated != nil {
		go OnCreated(m)
	}
}

// Create saves a new mission. The product and customer must exist in the
// ERP cache; their names, the unit and (when left empty) the list price come
// from there.
func Create(ctx context.Context, tenantID, userID string, in Input) (*models.SalesMission, error) {
	return createMission(ctx, tenantID, userID, in, nil)
}

// CreateFromAssignment saves the same mission as Create, then consumes the
// chat draft in the same transaction. A stale draft cannot create a mission.
func CreateFromAssignment(ctx context.Context, tenantID, userID string, in Input,
	consume func(*gorm.DB) error) (*models.SalesMission, error) {
	return createMission(ctx, tenantID, userID, in, consume)
}

func createMission(ctx context.Context, tenantID, userID string, in Input, consume func(*gorm.DB) error) (*models.SalesMission, error) {
	in, err := Normalize(in)
	if err != nil {
		return nil, err
	}
	facts, err := prepareLot(ctx, tenantID, &in, "")
	if err != nil {
		return nil, err
	}
	m := &models.SalesMission{ID: uuid.NewString(), TenantID: tenantID, Status: StatusActive, CreatedBy: userID, UpdatedBy: userID, OwnerUserID: userID}
	if err := apply(ctx, tenantID, m, in, facts); err != nil {
		return nil, err
	}
	m.CurrentOffer = m.OpeningPrice
	if m.StartAt != nil && m.StartAt.After(now()) {
		m.Status = StatusScheduled
	}
	err = conn(ctx).Transaction(func(tx *gorm.DB) error {
		if consume != nil {
			if err := consume(tx); err != nil {
				return err
			}
		}
		whole := m.WholeLot
		if err := tx.Create(m).Error; err != nil {
			return err
		}
		if err := keepPartialLot(tx, m, whole); err != nil {
			return err
		}
		return addEvent(tx, m, models.SalesMissionEvent{Kind: EventCreated, Actor: ActorManager, UserID: userID, Price: m.OpeningPrice, Quantity: m.Quantity})
	})
	if err != nil {
		return nil, fmt.Errorf("create sales mission: %w", err)
	}
	notifyCreated(*m)
	return m, nil
}

// keepPartialLot writes whole_lot=false after a Create: on insert GORM
// replaces a false bool by the column's default (true), in the row and in
// m, which made every new mission "phải bán nguyên lô".
func keepPartialLot(tx *gorm.DB, m *models.SalesMission, whole bool) error {
	if whole {
		return nil
	}
	m.WholeLot = false
	return tx.Model(&models.SalesMission{}).Where("id = ?", m.ID).Update("whole_lot", false).Error
}

// Update changes a mission that is not finished.
func Update(ctx context.Context, tenantID, id, userID string, in Input) (*models.SalesMission, error) {
	in, err := Normalize(in)
	if err != nil {
		return nil, err
	}
	// Cloudify is read before the row is locked: the live read may take
	// seconds.
	facts, err := prepareLot(ctx, tenantID, &in, id)
	if err != nil {
		return nil, err
	}
	var out models.SalesMission
	err = conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lock(tx, tenantID, id)
		if err != nil {
			return err
		}
		if m.Sandbox {
			return ErrNotFound
		}
		if Closed(m.Status) {
			return ErrClosed
		}
		started := m.Status != StatusScheduled && (m.Offers > 0 || m.OpeningStatus == OpeningSent || m.OpeningStatus == OpeningSending)
		before := m.StartAt
		if err := apply(ctx, tenantID, &m, in, facts); err != nil {
			return err
		}
		if !sameTime(before, m.StartAt) {
			future := m.StartAt != nil && m.StartAt.After(now())
			switch {
			case future && started:
				return fieldErr("start_at", "bot đã bắt đầu bán, không dời giờ bắt đầu được nữa")
			case future && m.Status == StatusActive:
				m.Status = StatusScheduled
			case !future && m.Status == StatusScheduled:
				m.Status = StatusActive
			}
		}
		if m.Offers == 0 || m.CurrentOffer <= 0 {
			m.CurrentOffer = m.OpeningPrice
		}
		if m.CurrentOffer < m.FloorPrice {
			m.CurrentOffer = m.FloorPrice
		}
		if m.CurrentOffer > m.OpeningPrice {
			m.CurrentOffer = m.OpeningPrice
		}
		m.UpdatedBy = userID
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		out = m
		return addEvent(tx, &m, models.SalesMissionEvent{Kind: EventEdited, Actor: ActorManager, UserID: userID, Price: m.OpeningPrice, Quantity: m.Quantity})
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// prepareLot reads from the ERP what saving a lot needs: the facts of a SKU
// lot, or the checked SKUs of a line lot (whose quantities then fill
// in.LotItems and in.Quantity). It refuses a lot the allowed warehouses'
// available stock cannot cover, when that stock could be read.
func prepareLot(ctx context.Context, tenantID string, in *Input, missionID string) (ProductFacts, error) {
	if in.LotMode != LotLine {
		facts, err := LookupProductIn(ctx, tenantID, in.SKU, in.CustomerCode, true, in.LotWarehouses)
		if err != nil {
			return facts, err
		}
		if facts.Stock != nil && float64(in.Quantity) > *facts.Stock+1e-9 {
			unit := unitText(facts.Unit)
			return facts, fieldErr("quantity", "lô %d %s nhưng kho được dùng chỉ còn %s %s khả dụng", in.Quantity, unit, formatQty(*facts.Stock), unit)
		}
		return facts, nil
	}
	check, err := CheckLot(ctx, tenantID, LotQuery{Mode: LotLine, LineCode: in.LineCode, Colors: in.LotColors, Sizes: in.LotSizes,
		Warehouses: in.LotWarehouses, Items: in.LotItems, CustomerCode: in.CustomerCode, MissionID: missionID})
	if err != nil {
		return ProductFacts{}, err
	}
	if msg := check.FirstError(); msg != "" {
		return ProductFacts{}, fieldErr("lot", "%s", msg)
	}
	items := check.Items()
	total := 0
	for _, it := range items {
		total += it.Quantity
	}
	if total <= 0 || total > MaxQuantity {
		return ProductFacts{}, fieldErr("quantity", "số lượng lô từ 1 đến %d", MaxQuantity)
	}
	if len(items) > MaxLotItems {
		return ProductFacts{}, fieldErr("lot_items", "lô tối đa %d mã; lọc thêm theo màu hoặc size", MaxLotItems)
	}
	in.LineCode, in.LotItems, in.Quantity = check.LineCode, items, total
	usable := check.Usable
	return ProductFacts{SKU: check.LineCode, Name: check.Name, Unit: check.Unit, ListPrice: check.ListPrice,
		PurchasePrice: check.PurchasePrice, SyncedAt: check.CheckedAt, Live: check.StockKnown, Stock: &usable, CustomerLast: check.CustomerLast}, nil
}

// apply copies the manager's input and fills product and customer details
// from the ERP (facts, see LookupProduct). The list price is the ERP selling
// price unless the manager chose another, and the floor may not go below the
// company's latest purchase price.
func apply(ctx context.Context, tenantID string, m *models.SalesMission, in Input, facts ProductFacts) error {
	if in.ListPriceCustom && in.ListPrice <= 0 {
		return fieldErr("list_price", "nhập giá niêm yết khác, hoặc tắt \"Dùng giá khác\" để lấy giá ERP")
	}
	if p := facts.PurchasePrice; p > 0 {
		if in.FloorPrice < p && !samePrice(in.FloorPrice, p) {
			return fieldErr("floor_price", "giá sàn thấp hơn giá mua gần nhất của công ty (%s); đặt giá sàn từ mức này trở lên", orderactions.FormatVND(p))
		}
		// Like the floor, the purchase price must not reach the bot.
		if MentionsPrice(in.Brief, p) {
			return fieldErr("brief", "ghi chú cho bot đang có giá mua gần nhất của công ty; bỏ giá này ra vì bot đọc được nội dung này")
		}
		if MentionsPrice(in.Title, p) {
			return fieldErr("title", "tên nhiệm vụ đang có giá mua gần nhất của công ty; bot đọc được tên này")
		}
	}
	name, ok := customerName(ctx, tenantID, in.CustomerCode)
	if !ok {
		return fieldErr("customer_code", "không tìm thấy khách hàng có mã %s", in.CustomerCode)
	}
	if in.AgentKey != "" {
		var agent models.AIAgent
		err := conn(ctx).Select("id", "kind").Where("tenant_id = ? AND `key` = ?", tenantID, in.AgentKey).Take(&agent).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fieldErr("agent_key", "không có agent %s", in.AgentKey)
		}
		if err != nil {
			return err
		}
		if agent.Kind != agents.KindSales {
			return fieldErr("agent_key", "agent %s không phải Sales agent", in.AgentKey)
		}
	}
	if in.OwnerUserID != "" {
		var n int64
		if err := conn(ctx).Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenantID, in.OwnerUserID).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return fieldErr("owner_user_id", "người phụ trách không thuộc công ty này")
		}
		m.OwnerUserID = in.OwnerUserID
	}
	if in.AlertGroupID != "" {
		if _, _, _, err := engine.ResolveZaloStaffRecipientChannel(ctx, tenantID, engine.ZaloStaffRecipient{Kind: "group", ID: in.AlertGroupID}); err != nil {
			return fieldErr("alert_group_id", "Chọn nhóm nội bộ đã xác nhận trên kênh Zalo đang hoạt động")
		}
	}
	m.Title = in.Title
	m.CustomerCode = in.CustomerCode
	m.CustomerName = name
	m.SKU = facts.SKU
	m.ProductName = facts.Name
	m.Unit = facts.Unit
	m.Quantity = in.Quantity
	m.WholeLot = *in.WholeLot
	m.LotMode, m.LineCode, m.LotWarehouses = in.LotMode, in.LineCode, in.LotWarehouses
	m.LotColors, m.LotSizes, m.LotItems = in.LotColors, in.LotSizes, in.LotItems
	if m.LotMode == "" {
		m.LotMode = LotSKU
	}
	m.ListPriceCustom = in.ListPriceCustom
	m.ListPrice = facts.ListPrice
	if in.ListPriceCustom {
		m.ListPrice = in.ListPrice
	}
	m.CustomerLastPrice, m.CustomerLastQuantity, m.CustomerLastAt = 0, 0, nil
	if last := facts.CustomerLast; last != nil && last.Price > 0 {
		at := last.Date
		m.CustomerLastPrice, m.CustomerLastQuantity, m.CustomerLastAt = math.Round(last.Price), last.Quantity, &at
	}
	m.OpeningPrice = in.OpeningPrice
	m.FloorPrice = in.FloorPrice
	m.MaxStep = in.MaxStep
	m.Brief = in.Brief
	m.AgentKey = in.AgentKey
	m.CloseMode = in.CloseMode
	m.AlertGroupID = in.AlertGroupID
	m.Deadline = in.Deadline
	m.OpenFirst, m.OpeningContact = in.OpenFirst, in.OpeningContact
	m.ChatScope, m.StartAt = in.ChatScope, in.StartAt
	if m.Title == "" {
		m.Title = fmt.Sprintf("Bán %d %s cho %s", m.Quantity, oneLine(m.ProductName), m.CustomerCode)
		if len([]rune(m.Title)) > MaxTitleChars {
			m.Title = string([]rune(m.Title)[:MaxTitleChars])
		}
	}
	return nil
}

// customerName finds the customer in the ERP cache by code. Cached codes may
// carry the name after the code ("S062 - Minh Anh").
func customerName(ctx context.Context, tenantID, code string) (string, bool) {
	var rows []models.CachedCustomer
	conn(ctx).Where("tenant_id = ? AND (ma = ? OR ma LIKE ?)", tenantID, code, code+" - %").Limit(5).Find(&rows)
	for _, row := range rows {
		ma := strings.TrimSpace(row.MA)
		if i := strings.Index(ma, " - "); i > 0 {
			ma = ma[:i]
		}
		if strings.EqualFold(strings.TrimSpace(ma), code) {
			return strings.TrimSpace(row.HO_VA_TEN), true
		}
	}
	return "", false
}

// SetStatus is a manager's change: pause, resume, cancel, or close by hand
// (won, lost).
func SetStatus(ctx context.Context, tenantID, id, userID, status, note string) (*models.SalesMission, error) {
	switch status {
	case StatusActive, StatusPaused, StatusCancelled, StatusWon, StatusLost:
	default:
		return nil, fieldErr("status", "trạng thái không hợp lệ")
	}
	var out models.SalesMission
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lock(tx, tenantID, id)
		if err != nil {
			return err
		}
		if m.Sandbox {
			return ErrNotFound
		}
		if Closed(m.Status) && status != StatusActive {
			return ErrClosed
		}
		if m.Status == StatusAwaitingConfirm && status == StatusActive {
			return fieldErr("status", "khách đang có bản xác nhận đơn chờ XÁC NHẬN")
		}
		if status == StatusActive && m.Deadline != nil && now().After(*m.Deadline) {
			return fieldErr("deadline", "hạn chót đã qua; sửa hạn chót trước khi chạy lại")
		}
		switch {
		case status == StatusActive && m.Status == StatusScheduled:
			// "Bắt đầu ngay": the mission runs from now.
			t := now()
			m.StartAt = &t
		case status == StatusActive && m.StartAt != nil && m.StartAt.After(now()) && m.Offers == 0 && m.OpeningStatus != OpeningSent:
			status = StatusScheduled
		}
		m.Status = status
		m.UpdatedBy = userID
		if Closed(status) {
			t := now()
			m.ClosedAt = &t
		} else {
			m.ClosedAt = nil
		}
		if note = strings.TrimSpace(note); note != "" {
			m.Outcome = note
		}
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		out = m
		return addEvent(tx, &m, models.SalesMissionEvent{Kind: EventStatus, Actor: ActorManager, UserID: userID, Text: status + trimNote(note)})
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func trimNote(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

// Get returns a mission and its events, newest first.
func Get(ctx context.Context, tenantID, id string) (*models.SalesMission, []models.SalesMissionEvent, error) {
	var m models.SalesMission
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND sandbox = ?", id, tenantID, false).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	Refresh(ctx, &m)
	var events []models.SalesMissionEvent
	if err := conn(ctx).Where("mission_id = ? AND tenant_id = ?", id, tenantID).Order("created_at DESC, id").Limit(500).Find(&events).Error; err != nil {
		return nil, nil, err
	}
	return &m, events, nil
}

// List returns the tenant's missions, newest first. status "" lists all,
// "open" lists active, awaiting confirmation and needs-manager ones.
func List(ctx context.Context, tenantID, status string) ([]models.SalesMission, error) {
	q := conn(ctx).Where("tenant_id = ? AND sandbox = ?", tenantID, false)
	switch status {
	case "":
	case "open":
		q = q.Where("status IN ?", []string{StatusActive, StatusAwaitingConfirm, StatusNeedsManager, StatusPaused})
	default:
		q = q.Where("status = ?", status)
	}
	var out []models.SalesMission
	if err := q.Order("created_at DESC").Limit(500).Find(&out).Error; err != nil {
		return nil, err
	}
	for i := range out {
		Refresh(ctx, &out[i])
	}
	return out, nil
}

// ForChat returns the missions the answering agent works on for a chat whose
// verified customer codes are codes: active, awaiting confirmation, or
// waiting for a manager (so the agent does not reopen the price). A mission
// tied to another agent is left out. A database error is returned as such:
// unread missions are not "no missions".
func ForChat(ctx context.Context, tenantID string, codes []string, agentKey string) ([]models.SalesMission, error) {
	if tenantID == "" || len(codes) == 0 {
		return nil, nil
	}
	if db.DB == nil {
		return nil, errors.New("sales missions: no database")
	}
	upper := make([]string, 0, len(codes))
	for _, c := range codes {
		if c = strings.ToUpper(strings.TrimSpace(c)); c != "" {
			upper = append(upper, c)
		}
	}
	if len(upper) == 0 {
		return nil, nil
	}
	var rows []models.SalesMission
	err := conn(ctx).Where("tenant_id = ? AND customer_code IN ? AND status IN ? AND sandbox = ?", tenantID, upper,
		[]string{StatusActive, StatusAwaitingConfirm, StatusNeedsManager}, false).
		Order("created_at").Limit(10).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("load missions for chat: %w", err)
	}
	out := rows[:0]
	for i := range rows {
		m := rows[i]
		if m.AgentKey != "" && m.AgentKey != agentKey {
			continue
		}
		Refresh(ctx, &m)
		if m.Status == StatusActive || m.Status == StatusAwaitingConfirm || m.Status == StatusNeedsManager {
			out = append(out, m)
		}
	}
	return out, nil
}

// Refresh brings a mission up to date: it expires after its deadline, and a
// mission waiting for the customer's XÁC NHẬN follows its order draft. The
// change is written only if nobody changed the mission meanwhile.
func Refresh(ctx context.Context, m *models.SalesMission) {
	if db.DB == nil {
		return
	}
	switch {
	case (m.Status == StatusActive || m.Status == StatusPaused || m.Status == StatusScheduled) && m.Deadline != nil && now().After(*m.Deadline):
		t := now()
		if transition(ctx, m, map[string]any{"status": StatusExpired, "closed_at": t}, models.SalesMissionEvent{Kind: EventExpired, Actor: ActorSystem}) {
			m.Status, m.ClosedAt = StatusExpired, &t
		}
	case m.Status == StatusAwaitingConfirm && m.OrderActionID != "":
		var action models.OrderAction
		if err := conn(ctx).Where("id = ? AND tenant_id = ?", m.OrderActionID, m.TenantID).First(&action).Error; err != nil {
			return
		}
		switch {
		case action.Status == orderactions.StatusDone:
			t := now()
			if transition(ctx, m, map[string]any{"status": StatusWon, "closed_at": t, "order_code": action.OrderCode},
				models.SalesMissionEvent{Kind: EventOrderWritten, Actor: ActorSystem, Text: action.OrderCode, Price: m.AgreedPrice, Quantity: m.AgreedQuantity}) {
				m.Status, m.ClosedAt, m.OrderCode = StatusWon, &t, action.OrderCode
				notify(ctx, *m, "Đã lên đơn trên Cloudify", "")
			}
		case action.Status == orderactions.StatusFailed || action.Status == orderactions.StatusUnknown ||
			action.Status == orderactions.StatusFamilyChanged || action.Status == orderactions.StatusFamilyPending:
			note := "Cloudify chưa ghi được đơn (" + action.Status + "). Cần nhân viên kiểm tra và lên đơn."
			if transition(ctx, m, map[string]any{"status": StatusNeedsManager, "outcome": note},
				models.SalesMissionEvent{Kind: EventOrderFailed, Actor: ActorSystem, Text: note}) {
				m.Status, m.Outcome = StatusNeedsManager, note
				notify(ctx, *m, "Lên đơn lỗi, cần nhân viên", note)
			}
		case action.Status == orderactions.StatusDeclined || action.Status == orderactions.StatusSuperseded ||
			(action.Status == orderactions.StatusPending && now().After(action.ExpiresAt)):
			if transition(ctx, m, map[string]any{"status": StatusActive, "order_action_id": ""},
				models.SalesMissionEvent{Kind: EventConfirmExpired, Actor: ActorSystem, Text: action.Status}) {
				m.Status, m.OrderActionID = StatusActive, ""
			}
		}
	}
}

// transition writes updates when the mission still has the status it was
// read with, and logs the event. It reports whether it wrote.
func transition(ctx context.Context, m *models.SalesMission, updates map[string]any, event models.SalesMissionEvent) bool {
	ok := false
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.SalesMission{}).Where("id = ? AND tenant_id = ? AND status = ?", m.ID, m.TenantID, m.Status).Updates(updates)
		if res.Error != nil || res.RowsAffected != 1 {
			return res.Error
		}
		ok = true
		return addEvent(tx, m, event)
	})
	if err != nil {
		log.Printf("[sales-missions] refresh mission %s: %v", m.ID, err)
		return false
	}
	return ok
}

// Turn is the chat turn a tool call comes from.
type Turn struct {
	TurnID    string
	AgentKey  string
	ChannelID string
	// Simulate: an Internbot draft or a test run. Decisions are made the
	// same way but nothing is written and nobody is alerted.
	Simulate bool
}

// Offer records the customer's counter (customerPrice) and/or asks whether
// the agent may offer price. Either may be 0.
func Offer(ctx context.Context, tenantID, id string, price, customerPrice float64, note string, turn Turn) (Decision, models.SalesMission, error) {
	var d Decision
	var out models.SalesMission
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lock(tx, tenantID, id)
		if err != nil {
			return err
		}
		if customerPrice > 0 && customerPrice <= maxPrice && !turn.Simulate && Open(m.Status) {
			m.CustomerBid = customerPrice
			if err := tx.Model(&m).Update("customer_bid", customerPrice).Error; err != nil {
				return err
			}
			if err := addEvent(tx, &m, botEvent(turn, EventCustomerBid, customerPrice, 0, note)); err != nil {
				return err
			}
		}
		if price <= 0 {
			d = Decision{Allowed: true, Code: "recorded", Message: "Đã ghi giá khách trả."}
			if customerPrice <= 0 {
				d = refused("invalid_price", "Cần price (giá bạn định chào) hoặc customer_price (giá khách trả).")
			}
			out = m
			return nil
		}
		d = DecideOffer(m, price, turn.TurnID, now())
		if turn.Simulate {
			out = m
			return nil
		}
		if !d.Allowed {
			out = m
			return addEvent(tx, &m, botEvent(turn, EventOfferRefused, price, 0, d.Code))
		}
		updates := map[string]any{"offers": gorm.Expr("offers + 1")}
		if d.Concession {
			updates["current_offer"] = price
			updates["last_concession_turn"] = turn.TurnID
			m.CurrentOffer, m.LastConcessionTurn = price, turn.TurnID
		}
		if err := tx.Model(&m).Updates(updates).Error; err != nil {
			return err
		}
		m.Offers++
		out = m
		return addEvent(tx, &m, botEvent(turn, EventOffer, price, 0, note))
	})
	if err == nil && d.Allowed && d.Concession && !turn.Simulate {
		notifyOffer(ctx, out, note)
	}
	return d, out, err
}

// Agree closes the deal at price for quantity (and, for a line lot, the
// SKUs in picks) when the rules allow it. With CloseCustomerConfirm the
// mission waits for the order draft (AttachOrder or OrderNotPossible); with
// CloseManager it is won and staff are alerted. A simulated turn changes
// nothing but returns the mission as agreed.
func Agree(ctx context.Context, tenantID, id string, price float64, quantity int, picks []ItemPick, note string, turn Turn) (Decision, models.SalesMission, error) {
	var d Decision
	var out models.SalesMission
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lock(tx, tenantID, id)
		if err != nil {
			return err
		}
		out = m
		items, total, refusal, ok := AgreedItems(m, quantity, picks)
		if ok {
			quantity = total
			d = DecideAgreement(m, price, quantity, turn.TurnID, now())
		} else {
			d = refusal
		}
		if turn.Simulate {
			if d.Allowed {
				out.AgreedPrice, out.AgreedQuantity, out.AgreedItems = price, quantity, items
			}
			return nil
		}
		if !d.Allowed {
			return addEvent(tx, &m, botEvent(turn, EventCloseRefused, price, quantity, d.Code))
		}
		updates := map[string]any{"agreed_price": price, "agreed_quantity": quantity, "outcome": note, "channel_id": turn.ChannelID}
		if items != nil {
			raw, err := json.Marshal(items)
			if err != nil {
				return err
			}
			updates["agreed_items"] = string(raw)
		}
		if d.Concession {
			updates["current_offer"] = price
			updates["last_concession_turn"] = turn.TurnID
		}
		status := StatusAwaitingConfirm
		if m.CloseMode == CloseManager {
			status = StatusWon
			updates["closed_at"] = now()
		}
		updates["status"] = status
		if err := tx.Model(&m).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", m.ID).First(&out).Error; err != nil {
			return err
		}
		return addEvent(tx, &out, botEvent(turn, EventAgreed, price, quantity, note))
	})
	if err == nil && d.Allowed && !turn.Simulate && out.Status == StatusWon {
		notify(ctx, out, "Chốt được, cần nhân viên tạo đơn", out.Outcome)
	}
	return d, out, err
}

// AttachOrder links the order draft sent to the customer for an agreed
// mission and alerts staff.
func AttachOrder(ctx context.Context, m models.SalesMission, actionID, orderCode string) {
	res := conn(ctx).Model(&models.SalesMission{}).Where("id = ? AND tenant_id = ? AND status = ?", m.ID, m.TenantID, StatusAwaitingConfirm).
		Updates(map[string]any{"order_action_id": actionID})
	if res.Error != nil {
		log.Printf("[sales-missions] attach order %s to mission %s: %v", actionID, m.ID, res.Error)
		return
	}
	_ = addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventOrderDraft, Actor: ActorSystem, Text: orderCode, Price: m.AgreedPrice, Quantity: m.AgreedQuantity})
	m.OrderActionID = actionID
	notify(ctx, m, "Chốt được, chờ khách XÁC NHẬN đơn", m.Outcome)
}

// OrderNotPossible hands an agreed mission to staff when the confirmation
// could not be sent (no order permission on this chat, stock, ERP down).
func OrderNotPossible(ctx context.Context, m models.SalesMission, reason string) models.SalesMission {
	note := "Đã chốt giá nhưng chưa gửi được bản xác nhận đơn: " + reason + ". Cần nhân viên lên đơn."
	res := conn(ctx).Model(&models.SalesMission{}).Where("id = ? AND tenant_id = ? AND status = ?", m.ID, m.TenantID, StatusAwaitingConfirm).
		Updates(map[string]any{"status": StatusNeedsManager, "outcome": note})
	if res.Error == nil && res.RowsAffected == 1 {
		m.Status, m.Outcome = StatusNeedsManager, note
		_ = addEvent(conn(ctx), &m, models.SalesMissionEvent{Kind: EventOrderFailed, Actor: ActorSystem, Text: note})
		notify(ctx, m, "Chốt được, cần nhân viên lên đơn", note)
	}
	return m
}

// Finish records the agent's decision that the mission ended without a deal
// (declined) or needs a person (needs_manager).
func Finish(ctx context.Context, tenantID, id, outcome, note string, turn Turn) (models.SalesMission, error) {
	status, kind, label := StatusLost, EventDeclined, "Khách từ chối"
	if outcome == OutcomeNeedsManager {
		status, kind, label = StatusNeedsManager, EventNeedsManager, "Cần quản lý vào"
	}
	var out models.SalesMission
	changed := false
	err := conn(ctx).Transaction(func(tx *gorm.DB) error {
		m, err := lock(tx, tenantID, id)
		if err != nil {
			return err
		}
		out = m
		if turn.Simulate || Closed(m.Status) || m.Status == status {
			return nil
		}
		updates := map[string]any{"status": status, "outcome": note, "channel_id": turn.ChannelID}
		if status == StatusLost {
			updates["closed_at"] = now()
		}
		if err := tx.Model(&m).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", m.ID).First(&out).Error; err != nil {
			return err
		}
		changed = true
		return addEvent(tx, &out, botEvent(turn, kind, 0, 0, note))
	})
	if err == nil && changed {
		notify(ctx, out, label, note)
	}
	return out, err
}

func lock(tx *gorm.DB, tenantID, id string) (models.SalesMission, error) {
	var m models.SalesMission
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", id, tenantID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, ErrNotFound
	}
	return m, err
}

func botEvent(turn Turn, kind string, price float64, quantity int, text string) models.SalesMissionEvent {
	return models.SalesMissionEvent{Kind: kind, Actor: ActorBot, Price: price, Quantity: quantity, Text: text,
		AgentKey: turn.AgentKey, ChannelID: turn.ChannelID, TurnID: turn.TurnID}
}

func addEvent(tx *gorm.DB, m *models.SalesMission, e models.SalesMissionEvent) error {
	e.ID = uuid.NewString()
	e.TenantID = m.TenantID
	e.MissionID = m.ID
	if r := []rune(e.Text); len(r) > 2000 {
		e.Text = string(r[:2000])
	}
	return tx.Create(&e).Error
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
