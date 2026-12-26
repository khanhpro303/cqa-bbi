package orderactions

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

const debtHoldAlertTimeout = 8 * time.Second
const orderDebtHoldAlertSource = "order_debt_hold"

type debtHoldAlertDestination struct {
	channel     models.Channel
	recipientID string
	zaloGroupID string
}

func debtHoldAlertGroupIsSafe(action models.OrderAction, group models.CRMGroup) bool {
	return strings.TrimSpace(group.ZaloGroupID) != "" &&
		(strings.TrimSpace(action.ZaloGroupID) == "" || strings.TrimSpace(action.ZaloGroupID) != strings.TrimSpace(group.ZaloGroupID))
}

var resolveDebtHoldAlertDestination = func(ctx context.Context, action models.OrderAction) (debtHoldAlertDestination, error) {
	if db.DB == nil || strings.TrimSpace(action.ChannelID) == "" {
		return debtHoldAlertDestination{}, errors.New("missing source channel")
	}
	if action.ChannelID == AppChannelID {
		return appDebtHoldAlertDestination(ctx, action)
	}
	var source models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", action.ChannelID, action.TenantID).Take(&source).Error; err != nil {
		return debtHoldAlertDestination{}, err
	}
	return debtHoldAlertDestinationOf(ctx, action, source)
}

// appDebtHoldAlertDestination is the staff group told about an order made in
// the app's own chat, which has no Zalo channel: the first of the company's
// channels whose alert group can be reached.
func appDebtHoldAlertDestination(ctx context.Context, action models.OrderAction) (debtHoldAlertDestination, error) {
	var sources []models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", action.TenantID, true, []string{"zalo_oa", "personal_zalo_import"}).
		Order("created_at, id").Find(&sources).Error; err != nil {
		return debtHoldAlertDestination{}, err
	}
	for _, source := range sources {
		if destination, err := debtHoldAlertDestinationOf(ctx, action, source); err == nil {
			return destination, nil
		}
	}
	return debtHoldAlertDestination{}, errors.New("staff alert group is not configured")
}

func debtHoldAlertDestinationOf(ctx context.Context, action models.OrderAction, source models.Channel) (debtHoldAlertDestination, error) {
	recipientID := engine.ParseHandoverAlertGroupID(source.Metadata)
	personalID := personalzaloalerts.HandoverGroup(source.Metadata)
	if recipientID == "" && personalID == "" {
		return debtHoldAlertDestination{}, errors.New("staff alert group is not configured")
	}
	target, group, err := engine.ResolveInternalAlertGroup(ctx, source, recipientID, personalID, action.ZaloGroupID, nil)
	if err != nil {
		return debtHoldAlertDestination{}, err
	}
	if !debtHoldAlertGroupIsSafe(action, models.CRMGroup{ZaloGroupID: group.ID}) {
		return debtHoldAlertDestination{}, errors.New("staff alert group is missing or is the customer chat")
	}
	if personalID != "" {
		recipientID = personalID
	}
	return debtHoldAlertDestination{channel: target, recipientID: recipientID, zaloGroupID: group.ID}, nil
}

var sendDebtHoldNotice = engine.SendStaffGroupNotice

var debtHoldAlertAlreadySent = func(ctx context.Context, action models.OrderAction, source string) (bool, error) {
	if db.DB == nil || action.ID == "" {
		return false, errors.New("staff alert state is unavailable")
	}
	var count int64
	err := db.DB.WithContext(ctx).Model(&models.NotificationLog{}).
		Where("tenant_id = ? AND job_id = ? AND source = ? AND status = ?", action.TenantID, action.ID, source, "sent").
		Count(&count).Error
	return count > 0, err
}

var recordDebtHoldAlert = func(ctx context.Context, action models.OrderAction, destination debtHoldAlertDestination, source, subject, body, status, errText string) {
	if db.DB == nil {
		return
	}
	now := time.Now()
	if err := db.DB.WithContext(ctx).Create(&models.NotificationLog{
		ID: uuid.NewString(), TenantID: action.TenantID, JobID: action.ID,
		ChannelType: destination.channel.ChannelType, Source: source, Recipient: destination.recipientID,
		Subject: subject, Body: body, Status: status,
		ErrorMessage: errText, SentAt: now, CreatedAt: now,
	}).Error; err != nil {
		log.Printf("[order-debt-hold] draft %s could not record staff alert: %v", action.ID, err)
	}
}

// notifyOrderDebtHold reports a successfully written held order to the staff
// alert group configured on the order's source channel. It is best-effort: the
// confirmed Cloudify write and the customer reply never depend on this alert.
// The message deliberately omits debt amounts because the destination group
// has no per-chat debt permission context.
func notifyOrderDebtHold(ctx context.Context, action models.OrderAction) {
	hold := debtHold(&action)
	if !hold.Blocked || (hold.Mode != customerdebt.HoldModeOn && hold.Mode != customerdebt.HoldModeStaffOnly) {
		return
	}
	body := strings.TrimSpace(RenderDebtHold(&action, engine.PromptOrderDebtHoldStaff, false))
	if body == "" {
		return
	}
	_ = sendOrderDebtAlert(ctx, action, orderDebtHoldAlertSource, "[CQA] Giữ đơn do công nợ quá hạn", body)
}

func sendOrderDebtAlert(ctx context.Context, action models.OrderAction, source, subject, body string) error {
	alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), debtHoldAlertTimeout)
	defer cancel()
	sent, err := debtHoldAlertAlreadySent(alertCtx, action, source)
	if err != nil || sent {
		return err
	}
	destination, err := resolveDebtHoldAlertDestination(alertCtx, action)
	if err != nil {
		log.Printf("[order-debt-hold] draft %s has no safe staff destination: %v", action.ID, err)
		return err
	}
	err = sendDebtHoldNotice(alertCtx, destination.channel, destination.zaloGroupID, source+":"+action.ID, body)
	status, errText := "sent", ""
	if err != nil {
		status, errText = "failed", err.Error()
		log.Printf("[order-debt-hold] draft %s staff alert failed: %v", action.ID, err)
	}
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancelRecord()
	recordDebtHoldAlert(recordCtx, action, destination, source, subject, body, status, errText)
	return err
}
