package casework

import "testing"

func TestFormatWorkEventTextAvoidsDuplication(t *testing.T) {
	if got := formatWorkEventText("opened", "Thêm 1 quần vào đơn", "Chi tiết xử lý"); got != "Thêm 1 quần vào đơn" {
		t.Fatalf("opened event repeated detail: %q", got)
	}
	if got := formatWorkEventText("followup", "Thêm 1 quần vào đơn", "Thêm 1 quần vào đơn\nKhách chọn size L"); got != "Thêm 1 quần vào đơn\nKhách chọn size L" {
		t.Fatalf("followup event duplicated leading title: %q", got)
	}
	if got := formatWorkEventText("followup", "Cập nhật đơn", "Khách đổi sang màu đen"); got != "Cập nhật đơn\nKhách đổi sang màu đen" {
		t.Fatalf("followup event lost context: %q", got)
	}
}
