package engine

import (
	"strings"
	"testing"
	"time"
)

func TestStaffHandoverIncludesWorkAttachmentNotice(t *testing.T) {
	const notice = "Xem ảnh/tệp gốc: https://crm.bbi.vn/tenant/chat-memory?attachment=exact&case=work&tab=internal-work"
	msg := BuildHandoverAlertMessage(HandoverAlert{WorkRef: "example", StaffAction: "Kiểm tra mẫu", WorkAttachmentNotice: notice}, time.Now())
	if !strings.HasSuffix(msg, "\n"+notice) || strings.Count(msg, notice) != 1 || !strings.Contains(msg, "Việc cần làm: Kiểm tra mẫu") {
		t.Fatalf("staff handover is missing the work context: %s", msg)
	}
}
