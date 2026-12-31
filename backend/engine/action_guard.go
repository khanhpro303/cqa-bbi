package engine

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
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
	// Within is how long the flow can wait for the answer; 0 for as long as the
	// guard takes. An answer that comes too late holds.
	Within time.Duration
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

// actionKinds is what the app knows about each kind. A flow that starts to ask
// the guard adds its kind here, and its name for the screen in the app's words
// (amem_guard_kind_*).
var actionKinds = map[string]struct {
	// staff is what the warning calls it, ai what the guard's AI reads.
	staff, ai string
	// ofCampaign: RefID is a campaign, which can be deleted meanwhile.
	ofCampaign bool
}{
	ActionCampaignDebt:      {"Nhắc công nợ tự động", "tự động gửi tin nhắc công nợ cho khách", true},
	ActionCampaignOffer:     {"Chào hàng tự động", "tự động gửi tin chào hàng cho khách", true},
	ActionCampaignBroadcast: {"Gửi tin chiến dịch", "tự động gửi tin chiến dịch vào nhóm Zalo của khách", true},
	ActionFollowUp:          {"Gửi tin chăm sóc sau đơn", "tự động gửi tin chăm sóc khách sau đơn hàng", true},
	ActionSalesOpening:      {"Nhắn chào hàng trước", "bot bán hàng tự nhắn chào hàng khách trước", false},
	ActionReconciliation:    {"Gửi đối soát định kỳ", "tự động gửi file đối soát công nợ cho khách", false},
	ActionDropshipFee:       {"Nhắc phí vận chuyển dropship", "tự động nhắc khách trả phí vận chuyển dropship kèm mã QR", false},
	ActionOrderDebt:         {"Nhắc nợ sau khi khách xác nhận đơn", "tự động nhắc công nợ quá hạn ngay sau khi khách xác nhận đơn", false},
}

// StaffLabel names the action in the staff warning.
func (a ActionCheck) StaffLabel() string {
	return a.named(actionKinds[a.Kind].staff, strings.TrimSpace(a.Label))
}

// AILabel names the action for the guard's AI.
func (a ActionCheck) AILabel() string {
	return a.named(actionKinds[a.Kind].ai, UntrustedText(strings.TrimSpace(a.Label)))
}

func (a ActionCheck) named(kind, label string) string {
	kind = cmp.Or(kind, a.Kind)
	if label == "" {
		return kind
	}
	return fmt.Sprintf("%s (%s)", kind, label)
}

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
// when no guard is registered. The end of the caller's ctx does not end the
// check: that would read as "could not check", which holds.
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
	ctx = context.WithoutCancel(ctx)
	if a.Within > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.Within)
		defer cancel()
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
	// actionGuardAlertTimeout bounds one warning.
	actionGuardAlertTimeout = 30 * time.Second
)

// handoverAlertGroups are the Zalo groups the channel's handover alerts can go
// to (sendChannelHandoverAlert).
func handoverAlertGroups(channel models.Channel) []string {
	return []string{personalzaloalerts.HandoverGroup(channel.Metadata), ParseHandoverAlertGroupID(channel.Metadata)}
}

// NotifyActionsHeld warns staff on Zalo, through the handover alert destination
// of the channel the actions go out on (as the AI failure alert does), that the
// AI held actions. One message carries every action held in one run, as many as
// a message can hold. It takes its own time, whatever is left of ctx, and
// reports whether the warning was sent.
func NotifyActionsHeld(ctx context.Context, held []HeldAction) bool {
	if len(held) == 0 || held[0].Check.ChannelID == "" || db.DB == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actionGuardAlertTimeout)
	defer cancel()
	first := held[0].Check
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", first.ChannelID, first.TenantID).Take(&channel).Error; err != nil {
		log.Printf("[action-guard] channel %s: staff not warned: %v", first.ChannelID, err)
		return false
	}
	sourceGroup := ""
	for _, h := range held {
		// The warning names every customer: when one of the chats is where it
		// would go, it goes nowhere.
		if group := h.Check.ZaloGroupID; sourceGroup == "" || (group != "" && slices.Contains(handoverAlertGroups(channel), group)) {
			sourceGroup = group
		}
	}
	location, err := time.LoadLocation(tenantTimezone(channel.TenantID))
	if err != nil {
		location = time.Local
	}
	body := heldWarning(channel.TenantID, location, held)
	recipient, sendErr := sendActionGuardAlert(ctx, channel, sourceGroup, "agent-guard:"+uuid.NewString(), body)
	if recipient == "" {
		log.Printf("[action-guard] channel %s: no Zalo warning destination: %v", channel.ID, sendErr)
		return false
	}
	// Kept also when sending used up the time.
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelRecord()
	recordActionGuardLog(recordCtx, first, recipient, body, sendErr)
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
		db.DB.WithContext(recordCtx).Model(&models.AgentGuardDecision{}).
			Where("tenant_id = ? AND id IN ?", channel.TenantID, ids).Update("notified", true)
	}
	return true
}

// heldWarning is the text of one warning, in the company's words
// (PromptAgentMemoryGuardAlert). What does not fit in one message is counted.
func heldWarning(tenantID string, location *time.Location, held []HeldAction) string {
	template, moreTemplate := TaskPromptText(tenantID, PromptAgentMemoryGuardAlert), TaskPromptText(tenantID, PromptAgentMemoryGuardAlertMore)
	more := func(n int) string {
		return FillMessageTemplate(moreTemplate, map[string]string{"so_con_lai": strconv.Itoa(n)}, nil)
	}
	const between = "\n\n"
	room := personalzaloalerts.MaxNoticeRunes - utf8.RuneCountInString(between+more(len(held)))
	var body strings.Builder
	for i, h := range held {
		part := FillMessageTemplate(template, map[string]string{
			"tac_vu":  h.Check.StaffLabel(),
			"khach":   strings.Join(h.Check.CustomerCodes, ", "),
			"ly_do":   strings.TrimSpace(h.Decision.Reason),
			"ghi_nho": strings.Join(h.Decision.Memories, " | "),
			"goi_y":   strings.TrimSpace(h.Decision.Advice),
			"gio":     h.Check.At.In(location).Format("15:04 02/01/2006"),
		}, map[string]bool{
			"neu_goi_y":   strings.TrimSpace(h.Decision.Advice) != "",
			"neu_ghi_nho": len(h.Decision.Memories) > 0,
		})
		if i > 0 {
			part = between + part
		}
		if room -= utf8.RuneCountInString(part); i > 0 && room < 0 {
			body.WriteString(between + more(len(held)-i))
			break
		}
		body.WriteString(part)
	}
	return body.String()
}

func recordActionGuardLog(ctx context.Context, a ActionCheck, recipient, body string, sendErr error) {
	now := time.Now()
	entry := models.NotificationLog{
		ID: uuid.NewString(), TenantID: a.TenantID, JobID: a.RefID, ChannelType: "zalo", Source: actionGuardSource,
		Recipient: recipient, Subject: actionGuardSubject, Body: body, Status: "sent", SentAt: now, CreatedAt: now,
	}
	if sendErr != nil {
		entry.Status, entry.ErrorMessage = "failed", sendErr.Error()
	}
	var err error
	if actionKinds[a.Kind].ofCampaign {
		err = createCampaignRow(db.DB.WithContext(ctx), a.RefID, &entry)
	} else {
		err = db.DB.WithContext(ctx).Create(&entry).Error
	}
	if err != nil {
		log.Printf("[action-guard] log warning: %v", err)
	}
}
