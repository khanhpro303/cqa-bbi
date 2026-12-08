package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const debtHoldAlertTimeout = 8 * time.Second
const orderDebtHoldAlertSource = "order_debt_hold"

type debtHoldAlertSender interface {
	SendGroupMessage(ctx context.Context, groupID, text string) error
}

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
	var source models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", action.ChannelID, action.TenantID).Take(&source).Error; err != nil {
		return debtHoldAlertDestination{}, err
	}
	recipientID := engine.ParseHandoverAlertGroupID(source.Metadata)
	if recipientID == "" {
		return debtHoldAlertDestination{}, errors.New("staff alert group is not configured")
	}
	var group models.CRMGroup
	if err := db.DB.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND COALESCE(TRIM(channel_id), '') <> ''", recipientID, action.TenantID).
		Where("COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(customer_code), '') = ''").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
		Take(&group).Error; err != nil {
		return debtHoldAlertDestination{}, err
	}
	if !debtHoldAlertGroupIsSafe(action, group) {
		return debtHoldAlertDestination{}, errors.New("staff alert group is missing or is the customer chat")
	}
	var oa models.Channel
	if err := db.DB.WithContext(ctx).Where(
		"id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?",
		group.ChannelID, action.TenantID, "zalo_oa", true,
	).Take(&oa).Error; err != nil {
		return debtHoldAlertDestination{}, err
	}
	return debtHoldAlertDestination{channel: oa, recipientID: group.ID, zaloGroupID: group.ZaloGroupID}, nil
}

var newDebtHoldAlertSender = func(oa models.Channel) (debtHoldAlertSender, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	raw, err := pkg.Decrypt(oa.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, errors.New("cannot decrypt Zalo OA credentials")
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return nil, errors.New("invalid Zalo OA credentials")
	}
	adapter := zalotoken.NewAdapter(oa.ID, creds, cfg.EncryptionKey)
	adapter.SetSentObserver(nil)
	return adapter, nil
}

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
		ChannelType: "zalo_oa", Source: source, Recipient: destination.recipientID,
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
	sender, err := newDebtHoldAlertSender(destination.channel)
	if err == nil {
		err = sender.SendGroupMessage(alertCtx, destination.zaloGroupID, body)
	}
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
