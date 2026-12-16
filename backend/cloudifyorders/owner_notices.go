package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Two flows for groups with an owner (CRM › Nhóm › Chủ nhóm):
//
//   - The group gets the order without prices (GroupTemplates), so staff of
//     the customer who are in the group never see the purchase price.
//   - Each owner gets the priced order privately (OwnerTemplates), always
//     opening with OwnerNoticePrefix, with the confirmation receipt that
//     carries the VietQR payment code. Nobody talks in that private chat.
//
// Delivery of the private notice (Zalo OA, personal Zalo, an Internbot
// draft, or staff when the owner cannot be reached) is the sender's job.

// Owner notice routes, as the sender reports them.
const (
	OwnerRouteOA             = "oa"
	OwnerRoutePersonalZalo   = "personal_zalo"
	OwnerRouteInternbotDraft = "internbot_draft"
	OwnerRouteStaff          = "staff"
)

// ErrOwnerUnreachable means neither the owner nor staff could be messaged.
// The notice is not retried: nothing more can be done until someone fixes
// the configuration, and a late payment notice is worse than none.
var ErrOwnerUnreachable = errors.New("owner and staff fallback unreachable")

// OwnerGroup is a CRM group of the order's customer that the owner owns.
type OwnerGroup struct {
	ID, Name, ChannelID string
	Guest               models.GroupOwnerGuest
}

// OwnerTarget is one owner to notify about one order.
type OwnerTarget struct {
	CustomerID, CustomerName, ZaloUserID string
	Groups                               []OwnerGroup
	Guest                                bool
}

// GroupNames lists the target's groups for the notice text.
func (t OwnerTarget) GroupNames() string {
	names := make([]string, 0, len(t.Groups))
	for _, g := range t.Groups {
		names = append(names, firstNonEmptyString(g.Name, g.ID))
	}
	return strings.Join(names, ", ")
}

// OwnerNoticePage is one receipt image (the last carries the QR).
type OwnerNoticePage struct {
	Filename string
	PNG      []byte
}

// OwnerNotice is what one owner receives about one order.
type OwnerNotice struct {
	TenantID   string
	EventID    string
	OrderCode  string
	CustomerMA string
	// DeliveryID is stable for this event and owner, so a sender can skip
	// the parts it already delivered when the outbox retries.
	DeliveryID string
	Text       string
	StaffText  string // Same notice with overdue balance removed for staff routing.
	Pages      []OwnerNoticePage
}

func ownerNoticePeerKey(channel models.Channel, peerID string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{channel.TenantID, channel.ID, channel.ExternalID, peerID}, "\x00"))))
}

func RecordOwnerNoticeMessage(ctx context.Context, database *gorm.DB, channel models.Channel, peerID, deliveryID, messageID string, sentAt time.Time) error {
	peerKey := ownerNoticePeerKey(channel, peerID)
	if engine.ValidZaloReplyID(messageID) {
		deliveryID = fmt.Sprintf("%x", sha256.Sum256([]byte(peerKey+"\x00"+messageID)))
	} else {
		messageID = ""
	}
	row := models.CloudifyOwnerNoticeMessage{ID: deliveryID, PeerKey: peerKey, MessageID: messageID, SentAt: sentAt.UTC()}
	return database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

// IsOwnerNoticeReply matches a native quote against an actual direct delivery.
func IsOwnerNoticeReply(ctx context.Context, database *gorm.DB, channel models.Channel, peerID, quoteID string, at time.Time) (bool, error) {
	if peerID == "" || at.IsZero() || !engine.ValidZaloReplyID(quoteID) {
		return false, nil
	}
	var count int64
	err := database.WithContext(ctx).Model(&models.CloudifyOwnerNoticeMessage{}).
		Where("peer_key = ? AND message_id = ? AND BINARY message_id = ? AND sent_at <= ?",
			ownerNoticePeerKey(channel, peerID), quoteID, quoteID, at.Add(3*time.Second).UTC()).Count(&count).Error
	return count > 0, err
}

const OwnerNoticeReplyWindow = 15 * time.Minute

// RecentOwnerNotice finds the latest recorded notice for this exact chat.
func RecentOwnerNotice(ctx context.Context, database *gorm.DB, channel models.Channel, peerID string, at time.Time) (models.CloudifyOwnerNoticeMessage, error) {
	var notice models.CloudifyOwnerNoticeMessage
	err := database.WithContext(ctx).
		Where("peer_key = ? AND sent_at BETWEEN ? AND ?", ownerNoticePeerKey(channel, peerID), at.Add(-OwnerNoticeReplyWindow).UTC(), at.UTC()).
		Order("sent_at DESC, id DESC").Take(&notice).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return notice, nil
	}
	return notice, err
}

// OwnerNoticeSender delivers one private owner notice and reports the route
// it took. ErrOwnerUnreachable stops retries for that owner.
type OwnerNoticeSender interface {
	SendOwnerNotice(ctx context.Context, target OwnerTarget, notice OwnerNotice) (string, error)
}

type ownerNoticeTarget struct {
	CustomerID string
	Route      string
	Stopped    string
}

type ownerNoticeProgress struct {
	Targets []ownerNoticeTarget
}

// ownerNoticeKind: order notices that carry prices.
func ownerNoticeKind(kind string) bool { return kind == KindCreated || kind == KindUpdated }

// RenderForPricelessGroup is the notice a group with an owner gets instead
// of the usual one: no unit price, amount, total or amount to collect.
func RenderForPricelessGroup(ctx context.Context, settings Settings, event models.CloudifyOrderEvent, now time.Time) (string, error) {
	if ownerNoticeKind(event.Kind) {
		tpl, err := settings.WorkCalendar.resolveDates(ctx, settings.GroupTemplates[event.Kind], now, time.Time{})
		if err != nil {
			return "", err
		}
		return renderOrderNotice(tpl, event, "", true), nil
	}
	if IsDeliveryKind(event.Kind) || IsOrderProgressKind(event.Kind) || event.Kind == KindStatusChanged {
		// Hide the order total and the amount the shipper collects.
		priceless := event
		priceless.Total = 0
		tpl := strings.NewReplacer("{tien_thu}", "", "{tong_tien}", "").Replace(settings.Templates[event.Kind])
		return settings.renderNoticeTemplate(ctx, tpl, priceless, now)
	}
	return settings.renderNotice(ctx, event, now)
}

// RenderOwnerNotice fills an owner template and makes sure the text opens
// with OwnerNoticePrefix.
func RenderOwnerNotice(tpl string, event models.CloudifyOrderEvent, groupNames string) string {
	text := renderOrderNotice(tpl, event, groupNames, false)
	if text == "" {
		return ""
	}
	if !strings.HasPrefix(text, OwnerNoticePrefix) {
		text = OwnerNoticePrefix + " " + text
	}
	return text
}

// PreviewOwnerNotices uses saved templates with an example order and no delivery calls.
func PreviewOwnerNotices(ctx context.Context, settings Settings, groupName string, now time.Time) (map[string]string, error) {
	event := models.CloudifyOrderEvent{
		OrderCode: "DH-MAU-001", CustomerName: "Khách hàng mẫu", Status: "1",
		OrderDate: now.Format(time.DateOnly), Total: 250000,
		ReceiptData: `{"Lines":[{"SKU":"SP-MAU","Name":"Sản phẩm mẫu","Quantity":2,"UnitPrice":125000}]}`,
	}
	preview := make(map[string]string, 2)
	for _, kind := range []string{KindCreated, KindUpdated} {
		template, err := settings.WorkCalendar.resolveDates(ctx, settings.OwnerTemplates[kind], now, time.Time{})
		if err != nil {
			return nil, err
		}
		preview[kind] = RenderOwnerNotice(template, event, groupName)
	}
	return preview, nil
}

// renderOrderNotice fills the order placeholders plus {chi_tiet},
// {chi_tiet_co_gia} and {nhom}. priceless also empties {tong_tien} and
// {chi_tiet_co_gia}, so an edited group template cannot bring a price back.
func renderOrderNotice(tpl string, event models.CloudifyOrderEvent, groupNames string, priceless bool) string {
	lines := receiptLinesOf(event)
	total, priced := FormatVND(event.Total), orderLinesText(lines, true)
	if priceless {
		total, priced = "", orderLinesText(lines, false)
	}
	replacer := strings.NewReplacer(
		"{ma_don}", event.OrderCode,
		"{khach_hang}", event.CustomerName,
		"{trang_thai}", StatusName(event.Status),
		"{trang_thai_cu}", StatusName(event.PrevStatus),
		"{tong_tien}", total,
		"{ngay}", FormatDate(event.OrderDate),
		"{chi_tiet}", orderLinesText(lines, false),
		"{chi_tiet_co_gia}", priced,
		"{nhom}", groupNames,
		"{giu_don_cong_no}", "",
	)
	return strings.TrimSpace(replacer.Replace(tpl))
}

// ownerDebtHoldText returns the private hold explanation only when the
// confirmed chatbot action belongs to this exact tenant/order/customer. The
// hold is deliberately absent from group notices and staff-only holds.
func ownerDebtHoldText(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, ma string, account PaymentAccount) (private, staff string) {
	if event.Kind != KindCreated || database == nil || strings.TrimSpace(ma) == "" {
		return "", ""
	}
	var action models.OrderAction
	if err := database.WithContext(ctx).Where("tenant_id = ? AND kind = ? AND status = ? AND order_code = ?", event.TenantID, "create", "done", event.OrderCode).Order("updated_at DESC").First(&action).Error; err != nil {
		return "", ""
	}
	if action.TenantID != event.TenantID || action.OrderCode != event.OrderCode ||
		action.AgentType != "public" || action.CustomerERPMA != ma || action.DebtHold == nil {
		return "", ""
	}
	var hold customerdebt.Hold
	if err := json.Unmarshal([]byte(*action.DebtHold), &hold); err != nil || hold.Mode != customerdebt.HoldModeOn || !hold.Blocked {
		return "", ""
	}
	return engine.RenderOrderDebtHold(event.TenantID, engine.PromptOrderDebtHoldClosing, event.OrderCode, ma, hold, true, account.AccountNo),
		engine.RenderOrderDebtHold(event.TenantID, engine.PromptOrderDebtHoldClosing, event.OrderCode, ma, hold, false, account.AccountNo)
}

func receiptLinesOf(event models.CloudifyOrderEvent) []ReceiptLine {
	var details receiptDetails
	if json.Unmarshal([]byte(event.ReceiptData), &details) != nil {
		return nil
	}
	return details.Lines
}

// orderLinesText lists order lines, one per line, with or without prices.
func orderLinesText(lines []ReceiptLine, withPrices bool) string {
	var b strings.Builder
	for i, line := range lines {
		name := firstNonEmptyString(line.Name, line.SKU)
		if line.SKU != "" && name != line.SKU {
			name += " (" + line.SKU + ")"
		}
		unit := strings.ToLower(firstNonEmptyString(line.Unit, "cái"))
		fmt.Fprintf(&b, "%d. %s: %s %s", i+1, name, strconv.FormatFloat(line.Quantity, 'f', -1, 64), unit)
		if withPrices {
			fmt.Fprintf(&b, " × %s = %s", FormatVND(line.UnitPrice), FormatVND(line.Quantity*line.UnitPrice))
		}
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// GroupsWithOwners reports which of the given CRM groups have an owner.
func GroupsWithOwners(ctx context.Context, database *gorm.DB, tenantID string, groupIDs []string) (map[string]bool, error) {
	counts, err := crmowners.Counts(ctx, database, tenantID, groupIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(counts))
	for id, n := range counts {
		out[id] = n > 0
	}
	return out, nil
}

// ownerTargets lists the owners of every active CRM group serving the
// customer code, one target per owner with all of their groups.
func ownerTargets(ctx context.Context, database *gorm.DB, tenantID, ma string) ([]OwnerTarget, error) {
	var groups []models.CRMGroup
	if err := OrderCustomerGroups(database.WithContext(ctx), tenantID, ma).
		Select("id", "name", "channel_id").Order("id").Find(&groups).Error; err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(groups))
	byID := make(map[string]models.CRMGroup, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
		byID[g.ID] = g
	}
	owners, err := crmowners.ByGroup(ctx, database, tenantID, ids)
	if err != nil {
		return nil, err
	}
	var targets []OwnerTarget
	index := map[string]int{}
	for _, id := range ids {
		for _, owner := range owners[id] {
			at, ok := index[owner.CustomerID]
			if !ok {
				at = len(targets)
				index[owner.CustomerID] = at
				targets = append(targets, OwnerTarget{CustomerID: owner.CustomerID, CustomerName: owner.Name, ZaloUserID: owner.ZaloUserID,
					Guest: owner.Guest.SenderID != ""})
			}
			g := byID[id]
			targets[at].Groups = append(targets[at].Groups, OwnerGroup{ID: g.ID, Name: g.Name, ChannelID: g.ChannelID, Guest: owner.Guest})
		}
	}
	return targets, nil
}

// deliverOwnerNotices sends the pending owner notices of a tenant.
func deliverOwnerNotices(ctx context.Context, database *gorm.DB, tenantID string, settings Settings, sender OwnerNoticeSender, now time.Time) error {
	var events []models.CloudifyOrderEvent
	err := database.WithContext(ctx).Where("tenant_id = ? AND owner_notice_status = ?", tenantID, DeliveryPending).
		Where("owner_notice_next_attempt_at IS NULL OR owner_notice_next_attempt_at <= ?", now).
		Order("created_at ASC").Limit(deliveryBatch).Find(&events).Error
	if err != nil {
		return err
	}
	for _, event := range events {
		if ctx.Err() != nil {
			break
		}
		status, note, advanced, err := deliverOwnerNotice(ctx, database, settings, sender, event, now)
		attempts := event.OwnerNoticeAttempts
		var nextAttempt *time.Time
		if err != nil {
			if advanced {
				attempts = 0
			} else {
				attempts++
			}
			note = err.Error()
			if attempts >= maxAttempts {
				status = DeliveryFailed
			} else {
				status = DeliveryPending
				next := now.Add(retryDelay(attempts))
				nextAttempt = &next
			}
			log.Printf("[cloudify-orders] owner notice %s: %s: %v", event.ID, status, err)
		}
		if err := updateOwnerNotice(ctx, database, event, map[string]any{
			"owner_notice_status": status, "owner_notice_attempts": attempts,
			"owner_notice_next_attempt_at": nextAttempt, "owner_notice_note": truncate(note, 250),
		}); err != nil {
			return err
		}
	}
	return nil
}

// deliverOwnerNotice returns the final status (or an error to retry), a note,
// and whether any owner was reached during this attempt.
func deliverOwnerNotice(ctx context.Context, database *gorm.DB, settings Settings, sender OwnerNoticeSender, event models.CloudifyOrderEvent, now time.Time) (string, string, bool, error) {
	switch {
	case !settings.WatchEnabled:
		return DeliverySkipped, "watch_off", false, nil
	case !settings.OwnerNotifyEnabled:
		return DeliverySkipped, "owner_notify_off", false, nil
	case !ownerNoticeKind(event.Kind):
		return DeliverySkipped, "kind_off", false, nil
	// An edit reaches the owner when edits reach customers at all. A new
	// order always does: chat orders skip the group notice, not this one.
	case event.Kind == KindUpdated && !settings.Notifies(KindUpdated):
		return DeliverySkipped, "kind_off", false, nil
	case event.Kind == KindCreated && NormalizeStatus(event.Status) == "3":
		return DeliverySkipped, "order_cancelled", false, nil
	case now.Sub(event.CreatedAt) > staleAfter:
		return DeliverySkipped, "stale", false, nil
	}
	ma, err := exactOrderCustomerMA(ctx, database, event)
	if err != nil {
		return "", "", false, fmt.Errorf("customer MA: %w", err)
	}
	if ma == "" {
		return DeliverySkipped, "missing_exact_customer_ma", false, nil
	}
	var progress ownerNoticeProgress
	if event.OwnerNoticeProgress != "" {
		if err := json.Unmarshal([]byte(event.OwnerNoticeProgress), &progress); err != nil {
			return "", "", false, fmt.Errorf("read owner notice progress: %w", err)
		}
	}
	targets, err := ownerTargets(ctx, database, event.TenantID, ma)
	if err != nil {
		return "", "", false, fmt.Errorf("owners: %w", err)
	}
	if len(targets) == 0 && len(progress.Targets) == 0 {
		return DeliverySkipped, "no_owner", false, nil
	}
	var pages []OwnerNoticePage
	if event.ReceiptData != "" && receiptIsPayable(event) && !settings.PaymentAccount.IsEmpty() {
		rendered, err := prepareReceipt(ctx, database, event.TenantID, event, ma, settings.PaymentAccount)
		if err != nil {
			return "", "", false, fmt.Errorf("receipt image: %w", err)
		}
		for _, page := range rendered {
			pages = append(pages, OwnerNoticePage{Filename: page.filename, PNG: page.png})
		}
	}
	done := map[string]*ownerNoticeTarget{}
	for i := range progress.Targets {
		done[progress.Targets[i].CustomerID] = &progress.Targets[i]
	}
	var advanced bool
	var routes []string
	var ownerTemplate, staffTemplate string
	for _, target := range targets {
		if state := done[target.CustomerID]; state != nil {
			routes = append(routes, firstNonEmptyString(state.Route, state.Stopped))
			continue
		}
		if ownerTemplate == "" {
			ownerTemplate, err = settings.WorkCalendar.resolveDates(ctx, settings.OwnerTemplates[event.Kind], now, time.Time{})
			if err != nil {
				return "", "", advanced, err
			}
			staffTemplate = ownerTemplate
			if event.Kind == KindCreated && strings.Contains(ownerTemplate, "{giu_don_cong_no}") {
				private, staff := ownerDebtHoldText(ctx, database, event, ma, settings.PaymentAccount)
				ownerTemplate = strings.ReplaceAll(ownerTemplate, "{giu_don_cong_no}", private)
				staffTemplate = strings.ReplaceAll(staffTemplate, "{giu_don_cong_no}", staff)
			}
		}
		directTemplate := ownerTemplate
		if target.Guest {
			directTemplate = staffTemplate
		}
		text := RenderOwnerNotice(directTemplate, event, target.GroupNames())
		if text == "" {
			return DeliverySkipped, "empty_template", advanced, nil
		}
		deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(event.ID+":owner:"+target.CustomerID)))
		route, err := sender.SendOwnerNotice(ctx, target, OwnerNotice{
			TenantID: event.TenantID, EventID: event.ID, OrderCode: event.OrderCode, CustomerMA: ma,
			DeliveryID: deliveryID, Text: text,
			StaffText: RenderOwnerNotice(staffTemplate, event, target.GroupNames()), Pages: pages,
		})
		state := ownerNoticeTarget{CustomerID: target.CustomerID, Route: route}
		switch {
		case errors.Is(err, ErrOwnerUnreachable):
			state.Route, state.Stopped = "", DeliveryFailed
		case err != nil:
			return "", "", advanced, err
		}
		progress.Targets = append(progress.Targets, state)
		advanced = true
		routes = append(routes, firstNonEmptyString(state.Route, state.Stopped))
		if err := saveOwnerNoticeProgress(ctx, database, event, progress); err != nil {
			return "", "", advanced, err
		}
	}
	failed := 0
	for _, state := range progress.Targets {
		if state.Stopped != "" {
			failed++
		}
	}
	note := "owners: " + strings.Join(routes, ",")
	if failed == len(progress.Targets) {
		return DeliveryFailed, note, advanced, nil
	}
	return DeliverySent, note, advanced, nil
}

func saveOwnerNoticeProgress(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, progress ownerNoticeProgress) error {
	encoded, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	return updateOwnerNotice(ctx, database, event, map[string]any{"owner_notice_progress": string(encoded)})
}

func updateOwnerNotice(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, fields map[string]any) error {
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return database.WithContext(updateCtx).Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND id = ? AND owner_notice_status = ?", event.TenantID, event.ID, DeliveryPending).
		Updates(fields).Error
}
