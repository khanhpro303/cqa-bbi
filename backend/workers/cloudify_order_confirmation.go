package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

type groupMessageHistory interface {
	GroupMessageFollows(context.Context, string, string, string) (bool, error)
}

type orderConfirmationAdapter interface {
	groupMessageHistory
	SendGroupMessage(context.Context, string, string) error
}

type orderApprovalClassifier func(context.Context, string, string) (bool, error)

func captureOrderConfirmation(ctx context.Context, cfg *config.Config, payload ZaloWebhookPayload, channel *models.Channel, group *models.CRMGroup, creds channels.ZaloOACredentials, adapter orderConfirmationAdapter) (bool, error) {
	message := strings.TrimSpace(payload.Message.Text)
	if !eligibleOrderReply(payload, channel, group, creds) || message == "" || len(payload.Message.Text) > 8000 {
		return false, nil
	}
	ms, err := strconv.ParseInt(payload.Timestamp, 10, 64)
	if err != nil || ms <= 0 {
		return false, nil
	}
	// Keep replies explicitly quoting an existing Cloudify notice here.
	// A plain short reply belongs to a delivered chatbot draft when there is one.
	if channel.AutoReplyEnabled && payload.Message.QuoteMsgID == "" && orderactions.ParseShortReply(message) != orderactions.ReplyNone {
		key := engine.BuildSessionKey(channel.ID, payload.Sender.ID, group.ZaloGroupID)
		if draft, ok := orderactions.Pending(ctx, channel.TenantID, key); ok &&
			draft.ZaloUserID == payload.Sender.ID && draft.ZaloGroupID == group.ZaloGroupID &&
			orderactions.UsesShortConfirmation(draft.Summary) &&
			orderactions.ConfirmationDeliveredBefore(ctx, draft.ID, orderDraftReplyTime(payload, group.ZaloGroupID)) {
			return false, nil
		}
	}
	classify := func(ctx context.Context, orderCode, text string) (bool, error) {
		return classifyOrderApproval(ctx, cfg, channel.TenantID, orderCode, text)
	}
	handled, confirmed, err := saveOrderApproval(ctx, db.DB, payload, *channel, *group, time.UnixMilli(ms).UTC(), adapter, classify)
	if confirmed != nil {
		realtime.Publish(ctx, channel.TenantID, realtime.EventCloudifyOrdersUpdated)
		if err := remindDebtAfterOrderConfirmation(ctx, cfg, payload.Sender.ID, *channel, *group, *confirmed, adapter); err != nil {
			log.Printf("[cloudify-orders] debt reminder for confirmation %s failed: %v", confirmed.ID, err)
		}
	}
	return handled, err
}

func eligibleOrderReply(payload ZaloWebhookPayload, channel *models.Channel, group *models.CRMGroup, creds channels.ZaloOACredentials) bool {
	if channel == nil || group == nil {
		return false
	}
	oaID := creds.OAId
	if oaID == "" {
		oaID = channel.ExternalID
	}
	return payload.SignatureVerified && payload.EventName == "user_send_group_text" &&
		payload.Message.MsgID != "" && len(payload.Message.MsgID) <= 255 && len(payload.Message.QuoteMsgID) <= 255 &&
		payload.Sender.ID != "" && len(payload.Sender.ID) <= 255 && payload.Sender.ID != payload.OAID &&
		group.TenantID == channel.TenantID && group.ChannelID == channel.ID &&
		group.ZaloGroupID != "" && group.ZaloGroupID == payload.Recipient.ID &&
		oaID != "" && payload.OAID == oaID &&
		(creds.AppID == "" || creds.AppID == payload.AppID)
}

func saveOrderApproval(ctx context.Context, database *gorm.DB, payload ZaloWebhookPayload, channel models.Channel, group models.CRMGroup, at time.Time, history groupMessageHistory, classify orderApprovalClassifier) (bool, *models.CloudifyOrderConfirmation, error) {
	tx := database.WithContext(ctx)
	replyID := payload.Message.MsgID
	keySum := sha256.Sum256([]byte(channel.TenantID + "\x00" + channel.ID + "\x00" + group.ZaloGroupID + "\x00" + replyID))
	key := hex.EncodeToString(keySum[:])
	var previous int64
	if err := tx.Model(&models.CloudifyOrderConfirmation{}).Where("reply_key = ?", key).Count(&previous).Error; err != nil || previous > 0 {
		return previous > 0, nil, err
	}

	var notices []models.CloudifyOrderConfirmation
	query := tx.Model(&models.CloudifyOrderConfirmation{}).
		Select("id", "tenant_id", "channel_id", "zalo_group_id", "order_id", "order_code", "customer_code", "customer_ma", "customer_erp_id", "outbound_message_id", "receipt_delivery", "confirmed_at").
		Where("tenant_id = ? AND group_id = ? AND channel_id = ? AND zalo_group_id = ?", channel.TenantID, group.ID, channel.ID, group.ZaloGroupID).
		Where("delivered_at <= ?", at.Add(2*time.Second))
	if quote := payload.Message.QuoteMsgID; quote != "" {
		query = query.Where("(outbound_message_id = ? OR JSON_CONTAINS(receipt_delivery, JSON_QUOTE(?), '$.message_ids'))", quote, quote).Limit(2)
	} else {
		query = query.Order("delivered_at DESC, id DESC").Limit(50)
	}
	if err := query.Find(&notices).Error; err != nil || len(notices) == 0 {
		return false, nil, err
	}
	text := strings.TrimSpace(payload.Message.Text)
	notice, needsHistory := orderNoticeForReply(notices, text, payload.Message.QuoteMsgID)
	if notice == nil || notice.ConfirmedAt != nil {
		return false, nil, nil
	}

	ma := notice.CustomerMA
	if ma == "" {
		ma = notice.CustomerCode
	}
	customer, err := confirmingCustomer(tx, channel, group, payload.Sender.ID, ma, notice.CustomerMA != "")
	if err != nil || customer == nil {
		return false, nil, err
	}
	if matches, err := orderApprovalSnapshotMatches(tx, channel.TenantID, *notice); err != nil || !matches {
		return false, nil, err
	}

	if needsHistory {
		historyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		follows, err := history.GroupMessageFollows(historyCtx, group.ZaloGroupID, replyID, notice.OutboundMessageID)
		cancel()
		if err != nil || !follows {
			return false, nil, err
		}
	}
	approved, err := classify(ctx, notice.OrderCode, text)
	if err != nil || !approved {
		return false, nil, err
	}

	// Recheck mutable CRM links after network calls before accepting consent.
	customer, err = confirmingCustomer(tx, channel, group, payload.Sender.ID, ma, notice.CustomerMA != "")
	if err != nil || customer == nil {
		return false, nil, err
	}
	if matches, err := orderApprovalSnapshotMatches(tx, channel.TenantID, *notice); err != nil || !matches {
		return false, nil, err
	}
	result := tx.Model(&models.CloudifyOrderConfirmation{}).
		Where("tenant_id = ? AND id = ? AND confirmed_at IS NULL", channel.TenantID, notice.ID).
		Updates(map[string]any{
			"confirmed_at": at, "sender_id": payload.Sender.ID, "sender_name": customer.Name,
			"message_id": replyID, "quote_message_id": payload.Message.QuoteMsgID, "reply_key": key,
			"text": payload.Message.Text,
		})
	if result.Error != nil || result.RowsAffected != 1 {
		return false, nil, result.Error
	}
	return true, notice, nil
}

func orderApprovalSnapshotMatches(database *gorm.DB, tenantID string, notice models.CloudifyOrderConfirmation) (bool, error) {
	var snapshot models.CloudifyOrderSnapshot
	err := database.Where("tenant_id = ? AND order_id = ?", tenantID, notice.OrderID).Take(&snapshot).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return notice.CustomerMA == "", nil
	}
	if err != nil {
		return false, err
	}
	return strings.EqualFold(snapshot.OrderCode, notice.OrderCode) &&
		cloudifyorders.MatchesConfirmationCustomer(notice, snapshot.CustomerCode, snapshot.CustomerERPLabel, snapshot.CustomerERPID) &&
		cloudifyorders.NormalizeStatus(snapshot.Status) != "3", nil
}

// A reply anchors to the exact quote, to a single mentioned order, or to the
// last sent notice with additional verification from Zalo's group history.
func orderNoticeForReply(notices []models.CloudifyOrderConfirmation, text, quote string) (*models.CloudifyOrderConfirmation, bool) {
	if len(notices) == 0 {
		return nil, false
	}
	if quote != "" {
		var match *models.CloudifyOrderConfirmation
		for i := range notices {
			receipt := notices[i].ReceiptDelivery
			if notices[i].OutboundMessageID == quote || receipt != nil && slices.Contains(receipt.MessageIDs, quote) {
				if match != nil {
					return nil, false
				}
				match = &notices[i]
			}
		}
		return match, false
	}

	var match *models.CloudifyOrderConfirmation
	for i := range notices {
		if !mentionsOrderCode(text, notices[i].OrderCode) {
			continue
		}
		if match != nil {
			return nil, false
		}
		match = &notices[i]
	}
	if match != nil {
		return match, false
	}
	if notices[0].OutboundMessageID == "" {
		return nil, false
	}
	return &notices[0], true
}

func mentionsOrderCode(text, code string) bool {
	if code == "" {
		return false
	}
	// Do not match a shorter, older order inside a different order code.
	pattern := `(?i)(^|[^\p{L}\p{N}_/-])` + regexp.QuoteMeta(code) + `($|[^\p{L}\p{N}_/-])`
	return regexp.MustCompile(pattern).MatchString(text)
}

func confirmingCustomer(tx *gorm.DB, channel models.Channel, group models.CRMGroup, senderID, orderCustomerCode string, exactMA bool) (*models.ZaloCustomer, error) {
	var activeGroup models.CRMGroup
	if err := tx.Select("id", "customer_code").
		Where("tenant_id = ? AND id = ? AND channel_id = ? AND zalo_group_id = ?", channel.TenantID, group.ID, channel.ID, group.ZaloGroupID).
		Take(&activeGroup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var groupCodes []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", channel.TenantID, group.ID).
		Pluck("customer_code", &groupCodes).Error; err != nil {
		return nil, err
	}
	if !includesCustomerCode(groupCodes, activeGroup.CustomerCode, orderCustomerCode, exactMA) {
		return nil, nil
	}
	var staff int64
	if err := tx.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ? AND status = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL)", channel.TenantID, senderID, "active", channel.ID).
		Count(&staff).Error; err != nil || staff > 0 {
		return nil, err
	}

	var customers []models.ZaloCustomer
	members := tx.Model(&models.CRMGroupCustomer{}).Select("zalo_customer_id").Where("group_id = ?", group.ID)
	if err := tx.Where("tenant_id = ? AND zalo_user_id = ? AND status = ? AND id IN (?)", channel.TenantID, senderID, "approved", members).
		Limit(2).Find(&customers).Error; err != nil || len(customers) != 1 {
		return nil, err
	}
	customer := &customers[0]
	var customerCodes []string
	if err := tx.Model(&models.ZaloCustomerCode{}).Where("tenant_id = ? AND zalo_customer_id = ?", channel.TenantID, customer.ID).
		Pluck("customer_code", &customerCodes).Error; err != nil {
		return nil, err
	}
	if !includesCustomerCode(customerCodes, customer.CustomerCode, orderCustomerCode, exactMA) {
		return nil, nil
	}
	return customer, nil
}

func includesCustomerCode(codes []string, primary, want string, exactMA bool) bool {
	if want == "" {
		return false
	}
	match := func(code string) bool {
		code = strings.TrimSpace(code)
		return code == want || (!exactMA && strings.EqualFold(code, want))
	}
	if (exactMA || len(codes) == 0) && match(primary) {
		return true
	}
	return slices.ContainsFunc(codes, match)
}

func classifyOrderApproval(ctx context.Context, cfg *config.Config, tenantID, code, text string) (bool, error) {
	text = channels.NormalizeGMFMessageText(text)
	if isDirectOrderApproval(text, code) {
		return true, nil
	}
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.AITaskOrderApproval)
	if err != nil || resolved.Client == nil {
		return false, err
	}
	payload, err := json.Marshal(map[string]string{"order_code": code, "customer_message": text})
	if err != nil {
		return false, err
	}
	// Editable in AI Engine; a stored edit without CONFIRMED falls back to
	// the default, so the answer below stays readable.
	prompt := engine.TaskPromptText(tenantID, engine.PromptOrderApproval)
	classifyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result, err := resolved.Client.AnalyzeChat(classifyCtx, prompt, string(payload))
	engine.RecordAITask(ctx, tenantID, engine.AITaskOrderApproval, resolved, result, err)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(result.Content) == "CONFIRMED", nil
}

func isDirectOrderApproval(text, code string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.TrimRight(text, ".!")
	text = strings.TrimSpace(text)
	// Exact short forms also work when the tenant has no available LLM.
	if code != "" {
		text = strings.TrimSpace(strings.TrimSuffix(text, " "+strings.ToLower(code)))
	}
	switch text {
	case "ok", "okay", "oke", "ok ạ", "ok em", "ok nha", "duyệt", "duyệt đơn", "đồng ý", "chốt đơn":
		return true
	}
	return false
}
