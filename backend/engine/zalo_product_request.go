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

const zaloProductRequestPolicy = `TIẾP NHẬN NHU CẦU HÀNG HÓA TRÊN ZALO
- Với vật tư, hàng hóa, sản phẩm hoặc phụ kiện, nếu còn thiếu một chi tiết giúp xác định đúng món hoặc ERP có lựa chọn phù hợp, hỏi đúng chi tiết đó hoặc để khách chọn. Nếu nhu cầu đã rõ và nguồn được phép đã tra không xác minh được mã hoặc mẫu phù hợp, dừng tra mục đó và chuyển admin theo định dạng của kênh. Áp dụng cả khi khách muốn mua, đặt thêm hoặc tìm hàng qua ảnh. Không gửi link tự đặt cho món đã tra không ra, hỏi lại dữ kiện đã có, hay tự kết luận BBI không bán hoặc đã hết hàng.
- Dòng việc nội bộ bắt đầu bằng ` + ZaloProductRequestPrefix + `, sau đó ghi ngắn gọn đúng món, công dụng hoặc mã mẫu, số lượng/thuộc tính đã biết và một hoặc hai phương án phù hợp để admin xác minh. Ví dụ xin tạo mã bán riêng, kiểm tra khả năng tách phụ kiện từ bộ, đề nghị thu mua hoặc nhập phụ kiện, hoặc tìm hàng tương đương đúng công dụng. Đây là đề xuất để admin duyệt. Không tự tạo SKU, tháo hàng, đặt mua, cam kết giá hay thời gian. Khi chỉ có lỗi tạm thời, thiếu quyền hoặc chưa tra được nguồn, dùng luồng tương ứng thay vì coi đó là kết quả tra không có hàng.
- Hệ thống lưu việc và sinh mã tiếp nhận. Không tự viết mã, đưa đề xuất nội bộ vào lời nhắn cho khách hay báo đã chuyển trước khi hệ thống xác nhận.`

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
