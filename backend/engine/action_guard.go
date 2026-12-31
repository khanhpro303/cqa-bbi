package engine

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

// ActionCheck is an action the system is about to take on its own (a
// campaign message, a debt reminder...). Every automated message a customer
// did not ask for asks CheckAction first, so what the AI was taught (package
// agentmemory) can stop it: "chị Thuần S084 không muốn bị nhắc nợ trước 9h".
// Notices about the customer's own order (confirmation, delivery, tracking)
// do not ask, nor does a message a person chose to send.
type ActionCheck struct {
	TenantID string
	// Kind names the action for the guard and the logs (ActionCampaign...).
	Kind string
	// Label is what people call it: the campaign's name.
	Label string
	// RefID is what runs it (a campaign), for the decision log.
	RefID     string
	ChannelID string
	// CRMGroupID is the customer's CRM group: the personal memories of the
	// staff who look after it count too.
	CRMGroupID string
	// ZaloGroupID is the chat the action writes to; a warning never goes there.
	ZaloGroupID   string
	CustomerCodes []string
	// At is when the action happens (now for a run that fires).
	At time.Time
	// Text is the message the action would send.
	Text string
}

// Action kinds of ActionCheck.
const (
	ActionCampaignDebt      = "campaign_debt"
	ActionCampaignOffer     = "campaign_offer"
	ActionCampaignBroadcast = "campaign_broadcast"
	// ActionFollowUp is a campaign message after an order or a delivery.
	ActionFollowUp = "order_follow_up"
	// ActionSalesOpening is the first message of a sales mission.
	ActionSalesOpening = "sales_opening"
	// ActionReconciliation is the monthly reconciliation file.
	ActionReconciliation = "reconciliation"
	// ActionDropshipFee asks for a shipping fee BBI paid for the customer.
	ActionDropshipFee = "dropship_fee"
	// ActionOrderDebt is the debt text after a customer confirmed an order.
	ActionOrderDebt = "order_debt"
)

// HeldReasonCode marks what the guard held in the records of a flow that
// keeps its own (a reconciliation row, a follow-up message).
const HeldReasonCode = "held_by_memory"

// ActionDecision is the guard's answer. The zero value lets the action go.
type ActionDecision struct {
	// Hold: do not take the action now.
	Hold bool
	// Reason says why (in Vietnamese, for staff); Advice what to do instead.
	Reason string
	Advice string
	// MemoryIDs are the memories the decision rests on.
	MemoryIDs []string
	// Memories are their texts, for the staff warning.
	Memories []string
	// DecisionID is the logged decision (models.AgentGuardDecision).
	DecisionID string
}

// HeldText says, for the screen of the flow that asked, that the AI held the
// action and why.
func (d ActionDecision) HeldText() string {
	text := "AI giữ lại theo điều đã được dạy."
	if reason := strings.TrimRight(strings.TrimSpace(d.Reason), ". "); reason != "" {
		text = "AI giữ lại: " + reason + "."
	}
	if advice := strings.TrimSpace(d.Advice); advice != "" {
		text += " Gợi ý: " + advice
	}
	return text
}

var actionGuard struct {
	sync.RWMutex
	check func(context.Context, ActionCheck) ActionDecision
}

// RegisterActionGuard sets the guard every automated action asks (main
// wires package agentmemory). Without one every action goes ahead.
func RegisterActionGuard(check func(context.Context, ActionCheck) ActionDecision) {
	actionGuard.Lock()
	defer actionGuard.Unlock()
	actionGuard.check = check
}

// CheckAction asks the registered guard about a. It never blocks an action
// when no guard is registered.
func CheckAction(ctx context.Context, a ActionCheck) ActionDecision {
	actionGuard.RLock()
	check := actionGuard.check
	actionGuard.RUnlock()
	if check == nil || a.TenantID == "" {
		return ActionDecision{}
	}
	if a.At.IsZero() {
		a.At = time.Now()
	}
	return check(ctx, a)
}

// HeldAction is an action the guard held, for the staff warning.
type HeldAction struct {
	Check    ActionCheck
	Decision ActionDecision
	// segmentID is the campaign segment it is a send of.
	segmentID string
}

// sendActionGuardAlert sends the warning where the channel's handover
// alerts go (a variable for tests).
var sendActionGuardAlert = sendChannelHandoverAlert

const (
	actionGuardSource  = "agent_memory_guard"
	actionGuardSubject = "[CQA] AI đã dừng một tác vụ tự động"
	// actionGuardAlertItems and actionGuardAlertRunes bound the held actions
	// one warning tells in full: a personal Zalo account sends no message over
	// 4000 characters.
	actionGuardAlertItems = 8
	actionGuardAlertRunes = 3600
)

// handoverAlertGroups are the Zalo groups the channel's handover alerts can go
// to (sendChannelHandoverAlert).
func handoverAlertGroups(channel models.Channel) []string {
	return []string{personalzaloalerts.HandoverGroup(channel.Metadata), ParseHandoverAlertGroupID(channel.Metadata)}
}

// NotifyActionsHeld warns staff on Zalo, through the channel's handover alert
// destination (as the AI failure alert does), that the AI held actions.
// One message carries every action held in one run of a campaign (RefID). It
// reports whether the warning was sent.
func NotifyActionsHeld(ctx context.Context, channel models.Channel, held []HeldAction) bool {
	if len(held) == 0 || db.DB == nil {
		return false
	}
	location, err := time.LoadLocation(tenantTimezone(channel.TenantID))
	if err != nil || location == nil {
		location = time.Local
	}
	template := TaskPromptText(channel.TenantID, PromptAgentMemoryGuardAlert)
	parts := make([]string, 0, len(held))
	sourceGroup := ""
	for _, h := range held {
		// The warning names every customer: when one of the chats is where it
		// would go, it goes nowhere.
		if group := h.Check.ZaloGroupID; sourceGroup == "" || (group != "" && slices.Contains(handoverAlertGroups(channel), group)) {
			sourceGroup = group
		}
	}
	length := 0
	for i, h := range held {
		part := FillMessageTemplate(template, map[string]string{
			"tac_vu":  actionGuardLabel(h.Check),
			"khach":   strings.Join(h.Check.CustomerCodes, ", "),
			"ly_do":   strings.TrimSpace(h.Decision.Reason),
			"ghi_nho": strings.Join(h.Decision.Memories, " | "),
			"goi_y":   strings.TrimSpace(h.Decision.Advice),
			"gio":     h.Check.At.In(location).Format("15:04 02/01/2006"),
		}, map[string]bool{
			"neu_goi_y":   strings.TrimSpace(h.Decision.Advice) != "",
			"neu_ghi_nho": len(h.Decision.Memories) > 0,
		})
		length += utf8.RuneCountInString(part) + 2
		if i > 0 && (i == actionGuardAlertItems || length > actionGuardAlertRunes) {
			parts = append(parts, fmt.Sprintf("Và %d tin khác cũng bị dừng. Xem đủ ở trang Trí nhớ AI, tab AI đã chặn.", len(held)-i))
			break
		}
		parts = append(parts, part)
	}
	body := strings.Join(parts, "\n\n")
	recipient, sendErr := sendActionGuardAlert(ctx, channel, sourceGroup, "agent-guard:"+uuid.NewString(), body)
	if recipient == "" {
		log.Printf("[action-guard] channel %s: no Zalo warning destination: %v", channel.ID, sendErr)
		return false
	}
	// Kept also when sending used up the time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	recordActionGuardLog(ctx, channel.TenantID, held[0].Check, recipient, body, sendErr)
	if sendErr != nil {
		log.Printf("[action-guard] channel %s: Zalo warning failed: %v", channel.ID, sendErr)
		return false
	}
	ids := make([]string, 0, len(held))
	for _, h := range held {
		if h.Decision.DecisionID != "" {
			ids = append(ids, h.Decision.DecisionID)
		}
	}
	if len(ids) > 0 {
		db.DB.WithContext(ctx).Model(&models.AgentGuardDecision{}).
			Where("tenant_id = ? AND id IN ?", channel.TenantID, ids).Update("notified", true)
	}
	return true
}

func actionGuardLabel(a ActionCheck) string {
	kind := map[string]string{
		ActionCampaignDebt:      "Nhắc công nợ tự động",
		ActionCampaignOffer:     "Chào hàng tự động",
		ActionCampaignBroadcast: "Gửi tin chiến dịch",
		ActionFollowUp:          "Gửi tin chăm sóc sau đơn",
		ActionSalesOpening:      "Nhắn chào hàng trước",
		ActionReconciliation:    "Gửi đối soát định kỳ",
		ActionDropshipFee:       "Nhắc phí vận chuyển dropship",
		ActionOrderDebt:         "Nhắc nợ sau khi khách xác nhận đơn",
	}[a.Kind]
	if kind == "" {
		kind = a.Kind
	}
	if label := strings.TrimSpace(a.Label); label != "" {
		return fmt.Sprintf("%s (%s)", kind, label)
	}
	return kind
}

func recordActionGuardLog(ctx context.Context, tenantID string, a ActionCheck, recipient, body string, sendErr error) {
	now := time.Now()
	entry := models.NotificationLog{
		ID: uuid.NewString(), TenantID: tenantID, JobID: a.RefID, ChannelType: "zalo", Source: actionGuardSource,
		Recipient: recipient, Subject: actionGuardSubject, Body: body, Status: "sent", SentAt: now, CreatedAt: now,
	}
	if sendErr != nil {
		entry.Status, entry.ErrorMessage = "failed", sendErr.Error()
	}
	var err error
	switch a.Kind {
	case ActionCampaignDebt, ActionCampaignOffer, ActionCampaignBroadcast, ActionFollowUp:
		err = createCampaignRow(db.DB.WithContext(ctx), a.RefID, &entry)
	default: // a job, a shipment
		err = db.DB.WithContext(ctx).Create(&entry).Error
	}
	if err != nil {
		log.Printf("[action-guard] log warning: %v", err)
	}
}
