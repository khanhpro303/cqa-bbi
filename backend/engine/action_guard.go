package engine

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ActionCheck is an action the system is about to take on its own (a
// campaign message, a debt reminder...). Every automated job that reaches a
// customer asks CheckAction first, so what the AI was taught (package
// agentmemory) can stop it: "chị Thuần S084 không muốn bị nhắc nợ trước 9h".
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
)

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
}

// sendActionGuardAlert sends the warning where the channel's handover
// alerts go (a variable for tests).
var sendActionGuardAlert = sendChannelHandoverAlert

const (
	actionGuardSource  = "agent_memory_guard"
	actionGuardSubject = "[CQA] AI đã dừng một tác vụ tự động"
)

// NotifyActionsHeld warns staff on Zalo, through the channel's handover alert
// destination (as the "AI đang lỗi" alert does), that the AI held actions.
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
		if sourceGroup == "" {
			sourceGroup = h.Check.ZaloGroupID
		}
		parts = append(parts, FillMessageTemplate(template, map[string]string{
			"tac_vu":  actionGuardLabel(h.Check),
			"khach":   strings.Join(h.Check.CustomerCodes, ", "),
			"ly_do":   strings.TrimSpace(h.Decision.Reason),
			"ghi_nho": strings.Join(h.Decision.Memories, " | "),
			"goi_y":   strings.TrimSpace(h.Decision.Advice),
			"gio":     h.Check.At.In(location).Format("15:04 02/01/2006"),
		}, map[string]bool{
			"neu_goi_y":   strings.TrimSpace(h.Decision.Advice) != "",
			"neu_ghi_nho": len(h.Decision.Memories) > 0,
		}))
	}
	body := strings.Join(parts, "\n\n")
	recipient, sendErr := sendActionGuardAlert(ctx, channel, sourceGroup, "agent-guard:"+uuid.NewString(), body)
	if recipient == "" {
		log.Printf("[action-guard] channel %s: no Zalo warning destination: %v", channel.ID, sendErr)
		return false
	}
	recordActionGuardLog(ctx, channel.TenantID, held[0].Check.RefID, recipient, body, sendErr)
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
	}[a.Kind]
	if kind == "" {
		kind = a.Kind
	}
	if label := strings.TrimSpace(a.Label); label != "" {
		return fmt.Sprintf("%s (%s)", kind, label)
	}
	return kind
}

func recordActionGuardLog(ctx context.Context, tenantID, campaignID, recipient, body string, sendErr error) {
	now := time.Now()
	entry := models.NotificationLog{
		ID: uuid.NewString(), TenantID: tenantID, JobID: campaignID, ChannelType: "zalo", Source: actionGuardSource,
		Recipient: recipient, Subject: actionGuardSubject, Body: body, Status: "sent", SentAt: now, CreatedAt: now,
	}
	if sendErr != nil {
		entry.Status, entry.ErrorMessage = "failed", sendErr.Error()
	}
	if err := createCampaignRow(db.DB.WithContext(ctx), campaignID, &entry); err != nil {
		log.Printf("[action-guard] log warning: %v", err)
	}
}
