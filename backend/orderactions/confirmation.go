package orderactions

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
)

const (
	ConfirmText = "XÁC NHẬN"
	DeclineText = "BỎ NHÁP"
)

// ConfirmationInstruction is shared by every new customer-facing draft.
const ConfirmationInstruction = "Nhắn " + ConfirmText + " để xác nhận hoặc " + DeclineText + " để bỏ bản nháp."

const ConfirmationUnavailableText = "Dạ em chưa xác minh được bản nháp đã được gửi. Anh/chị nhắn lại yêu cầu để em gửi bản xác nhận mới ạ."

func ConfirmationFooter(ttl time.Duration) string {
	return fmt.Sprintf("\n%s Hiệu lực %d phút.", ConfirmationInstruction, int(ttl.Minutes()))
}

// ParseShortReply accepts the two commands shown on new drafts. The OA
// parser still supports numeric and older replies for drafts sent before this
// instruction was introduced.
func ParseShortReply(text string) Reply {
	switch normalize(text) {
	case "xac nhan":
		return ReplyConfirm
	case "bo nhap":
		return ReplyDecline
	default:
		return ReplyNone
	}
}

func UsesShortConfirmation(summary string) bool {
	return strings.HasSuffix(summary, ConfirmationFooter(DraftTTL)) ||
		strings.HasSuffix(summary, ConfirmationFooter(CartDraftTTL))
}

func confirmationDeliveryKey(id string) string { return "order-confirmation:delivered:" + id }

// MarkConfirmationDelivered opens confirmation for this exact draft once the
// summary has been sent. A repeated acknowledgement keeps the original time.
func MarkConfirmationDelivered(ctx context.Context, id string, sentAt time.Time) error {
	if db.RedisClient == nil || id == "" || sentAt.IsZero() {
		return fmt.Errorf("order confirmation delivery state unavailable")
	}
	return db.RedisClient.SetNX(ctx, confirmationDeliveryKey(id), sentAt.UnixMilli(), CartDraftTTL).Err()
}

// ConfirmationDeliveredBefore ties a short reply to a summary sent before
// that inbound message. An older or retried event cannot confirm a newer draft.
func ConfirmationDeliveredBefore(ctx context.Context, id string, replyAt time.Time) bool {
	if db.RedisClient == nil || id == "" || replyAt.IsZero() {
		return false
	}
	sentAt, err := db.RedisClient.Get(ctx, confirmationDeliveryKey(id)).Result()
	if err != nil {
		return false
	}
	ms, err := strconv.ParseInt(sentAt, 10, 64)
	return err == nil && ms > 0 && replyAt.UnixMilli() >= ms
}
