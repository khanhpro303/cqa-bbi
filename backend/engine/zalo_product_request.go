package engine

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const ZaloProductRequestPrefix = "Nhu cầu hàng hóa:"

const ZaloProductRequestFallback = "Đề nghị admin kiểm tra khả năng đáp ứng đúng vật tư, sản phẩm hoặc phụ kiện khách cần."
const ZaloProductRequestUnconfirmed = "Dạ, em chưa xác nhận được mẫu phù hợp ạ."

// ZaloProductRequestAction extracts only the internal line from a handover.
func ZaloProductRequestAction(line string) (string, bool) {
	action, ok := strings.CutPrefix(strings.TrimSpace(line), ZaloProductRequestPrefix)
	if !ok {
		return "", false
	}
	action = zaloHandoverPhrase(strings.Join(strings.Fields(action), " "), 240)
	if action == "" {
		action = ZaloProductRequestFallback
	}
	return action, true
}

// ZaloProductRequestReply uses the immutable receipt from the saved work.
func ZaloProductRequestReply(reply string, saved models.CustomerCase) string {
	if strings.TrimSpace(reply) == "" || saved.ID == "" || saved.ReceiptCode == nil || *saved.ReceiptCode == "" {
		return reply
	}
	return reply + "\nMã tiếp nhận #" + *saved.ReceiptCode + "."
}

func zaloProductLookupMissKey(p *GroupPermissionContext) string {
	if p == nil || p.DryRun || p.TenantID == "" || p.ChannelID == "" || p.ZaloUserID == "" || p.TurnID == "" || p.UnansweredLookupID == "" ||
		(p.AgentType != "public" && (!p.PersonalZalo || p.AgentType != "private")) || (p.Simulate && !p.PersonalZalo) {
		return ""
	}
	return "zalo_product_lookup_miss:" + p.TenantID + ":" + p.ChannelID + ":" + p.UnansweredLookupID
}

// RecordZaloProductLookupMiss records a catalog result from a scoped tool call.
func RecordZaloProductLookupMiss(ctx context.Context, p *GroupPermissionContext) {
	if key := zaloProductLookupMissKey(p); key != "" && db.RedisClient != nil {
		db.RedisClient.Set(ctx, key, "1", 5*time.Minute)
	}
}

func HasZaloProductLookupMiss(ctx context.Context, p *GroupPermissionContext) bool {
	if key := zaloProductLookupMissKey(p); key != "" && db.RedisClient != nil {
		return db.RedisClient.Get(ctx, key).Val() == "1"
	}
	return false
}
