package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	orderDraftDeclinedMessage = "Đã huỷ đơn nháp. Chưa có thay đổi nào trên hệ thống."
	orderDraftERPDownMessage  = "Chưa kết nối được hệ thống ERP nên chưa ghi đơn được. Bạn thử lại sau ít phút giúp mình nhé."
)

// orderDraftReplyTime reads a signed, original user message. A collected turn
// or a fallback to the server clock cannot authorize an ERP write.
func orderDraftReplyTime(payload ZaloWebhookPayload, groupID string) time.Time {
	event := "user_send_text"
	if groupID != "" {
		event = "user_send_group_text"
	}
	if !payload.SignatureVerified || payload.CollectedTurn || payload.EventName != event || payload.Message.MsgID == "" ||
		payload.Sender.ID == "" || (groupID != "" && payload.Recipient.ID != groupID) {
		return time.Time{}
	}
	ms, err := strconv.ParseInt(payload.Timestamp, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}
	}
	at := time.UnixMilli(ms)
	if at.After(time.Now().Add(30 * time.Second)) {
		return time.Time{}
	}
	return at
}

// isPendingZaloOrderReply leaves eligible order replies on their existing
// route. It only reads state and cannot authorize a confirmation.
func isPendingZaloOrderReply(ctx context.Context, tenantID, workKey, groupID string, payload ZaloWebhookPayload, hasSession bool) bool {
	at := orderDraftReplyTime(payload, groupID)
	if at.IsZero() {
		return false
	}
	text := strings.TrimSpace(payload.Message.Text)
	short, legacy := orderactions.ParseShortReply(text), orderactions.ParseReply(text)
	if short == orderactions.ReplyNone && (!hasSession || legacy == orderactions.ReplyNone) {
		return false
	}
	draft, ok := orderactions.Pending(ctx, tenantID, workKey)
	if !ok || draft.ZaloUserID != payload.Sender.ID || draft.ZaloGroupID != groupID || at.Before(draft.CreatedAt) {
		return false
	}
	if orderactions.UsesShortConfirmation(draft.Summary) {
		return short != orderactions.ReplyNone
	}
	return legacy != orderactions.ReplyNone
}

// handleOrderDraftReply runs before the intent classifier. New drafts accept
// only the shared explicit commands once their summary was sent.
func handleOrderDraftReply(ctx context.Context, cfg *config.Config, adapter *channels.ZaloOAAdapter, tenantID, workKey, zaloGroupID string,
	payload ZaloWebhookPayload, mayConfirmNote func(context.Context, string) bool) (bool, error) {
	at := orderDraftReplyTime(payload, zaloGroupID)
	text, senderID := strings.TrimSpace(payload.Message.Text), payload.Sender.ID
	short, legacy := orderactions.ParseShortReply(text), orderactions.ParseReply(text)
	if at.IsZero() || (short == orderactions.ReplyNone && legacy == orderactions.ReplyNone) {
		return false, nil
	}
	draft, ok := orderactions.Pending(ctx, tenantID, workKey)
	if !ok || draft.ZaloUserID != senderID || draft.ZaloGroupID != zaloGroupID || at.Before(draft.CreatedAt) {
		return false, nil
	}
	send := func(message string) error {
		if err := sendChatReply(ctx, adapter, zaloGroupID, senderID, message); err != nil {
			// The draft may already be settled; a retry must not run this turn again.
			return fmt.Errorf("send order draft reply: %w: %w", err, asynq.SkipRetry)
		}
		return nil
	}

	reply := legacy
	if orderactions.UsesShortConfirmation(draft.Summary) {
		reply = short
		if reply != orderactions.ReplyNone && !orderactions.ConfirmationDeliveredBefore(ctx, draft.ID, at) {
			return true, send(orderactions.ConfirmationUnavailableText)
		}
	} else if db.RedisClient != nil {
		if n, err := db.RedisClient.Exists(ctx, workKey+engine.PendingOptionsSuffix).Result(); err == nil && n > 0 {
			return false, nil
		}
	}
	if reply == orderactions.ReplyNone {
		return false, nil
	}

	if reply == orderactions.ReplyDecline {
		if !orderactions.Decline(ctx, draft.ID, senderID) {
			return false, nil
		}
		log.Printf("[order_draft] draft %s declined by %s", draft.ID, senderID)
		if draft.CartID != "" {
			return true, send(orderCartDeclinedMessage)
		}
		return true, send(orderDraftDeclinedMessage)
	}

	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil || erpURL == "" || erpLogin == "" || erpPassword == "" {
		log.Printf("[order_draft] cannot commit draft %s: ERP credentials unavailable: %v", draft.ID, err)
		return true, send(orderDraftERPDownMessage)
	}
	client := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
	var protection struct {
		Revision string `json:"_cqa_oa_order_note_revision"`
	}
	if err := json.Unmarshal([]byte(draft.Payload), &protection); err != nil {
		return true, send(orderDraftERPDownMessage)
	}
	if draft.Kind == orderactions.KindUpdate || draft.Kind == orderactions.KindCancel {
		release, locked := orderactions.TryLockZaloOrderWrite(ctx, tenantID, draft.OrderCode)
		if !locked {
			return true, send(orderDraftERPDownMessage)
		}
		defer release()
	}
	if protection.Revision != "" {
		if mayConfirmNote == nil || !mayConfirmNote(ctx, draft.CustomerCode) {
			orderactions.Decline(ctx, draft.ID, senderID)
			return true, send("Dạ quyền sửa đơn đã thay đổi. Anh/chị liên hệ nhân viên để kiểm tra giúp em ạ.")
		}
		checkCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		rows, err := client.SearchCustomEndpointWithBodyContext(checkCtx, "saorders/search", map[string]any{"SO_DON_HANG": draft.OrderCode})
		if err != nil {
			return true, send(orderDraftERPDownMessage)
		}
		if len(rows) != 1 || orderactions.ZaloOrderNoteRevision(rows[0]) != protection.Revision {
			orderactions.Decline(ctx, draft.ID, senderID)
			return true, send("Dạ thông tin đơn đã thay đổi sau khi soạn bản nháp. Anh/chị gửi lại yêu cầu để em đối chiếu trước khi sửa ạ.")
		}
	}
	outcome, err := orderactions.Commit(ctx, draft.ID, senderID, client)
	switch {
	case errors.Is(err, orderactions.ErrNotClaimable):
		log.Printf("[order_draft] draft %s no longer pending when %s confirmed", draft.ID, senderID)
	case err != nil:
		log.Printf("[order_draft] commit draft %s failed before writing: %v", draft.ID, err)
		return true, send(orderDraftERPDownMessage)
	default:
		log.Printf("[order_draft] draft %s (%s) committed by %s: status=%s order=%s", draft.ID, draft.Kind, senderID, outcome.Status, outcome.OrderCode)
	}
	return true, send(outcome.Message)
}
