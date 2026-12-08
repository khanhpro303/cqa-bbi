package engine

import (
	"strconv"
	"strings"

	"github.com/vietbui/chat-quality-agent/customerdebt"
)

const (
	PromptOrderDebtHoldConfirm = "order_debt_hold_confirm"
	PromptOrderDebtHoldClosing = "order_debt_hold_closing"
	PromptOrderDebtHoldStaff   = "order_debt_hold_staff"
	PromptOrderClosing         = "order_cart_closing"
)

var orderDebtHoldPlaceholders = []TaskPlaceholder{
	{Name: "co_ma_don", Description: "Dòng chỉ hiện khi có mã đơn Cloudify", Line: true},
	{Name: "ma_don", Description: "Mã đơn Cloudify sau khi tạo đơn", Example: "ĐH000123"},
	{Name: "ma_kh", Description: "Mã khách của đơn", Example: "S001"},
	{Name: "co_so_tien_qua_han", Description: "Dòng chỉ hiện khi người nhận được phép xem chi tiết công nợ", Line: true},
	{Name: "so_tien_qua_han", Description: "Số dư quá hạn của mã khách, chỉ hiện khi được phép", Example: "1.250.000 VND"},
	{Name: "so_ngay_qua_han", Description: "Số ngày quá hạn lâu nhất", Example: "7"},
	{Name: "han_cu_nhat", Description: "Hạn thanh toán cũ nhất còn quá hạn", Example: "2026-12-01"},
	{Name: "co_tai_khoan_ck", Description: "Dòng chỉ hiện khi đã cấu hình tài khoản VietQR", Line: true},
	{Name: "tai_khoan_ck", Description: "Tài khoản VietQR của phiếu xác nhận đơn", Example: "12345678 (BBI, BIN 970436)"},
}

var orderDebtHoldTaskPrompts = []TaskPrompt{
	{
		Key: PromptOrderDebtHoldConfirm, Group: "chatbot", Kind: TaskKindMessage,
		Title:       "Cảnh báo công nợ trong bản xác nhận đơn",
		Description: "Dòng chèn trước lựa chọn xác nhận khi khách có công nợ quá hạn đạt ngưỡng giữ đơn.",
		Instructions: `Đơn sẽ được ghi nhận, nhưng cần thanh toán công nợ quá hạn trước khi bot có thể duyệt để soạn.
{co_so_tien_qua_han}Công nợ quá hạn: {so_tien_qua_han}.`,
		Placeholders: orderDebtHoldPlaceholders,
	},
	{
		Key: PromptOrderDebtHoldClosing, Group: "chatbot", Kind: TaskKindMessage,
		Title:       "Câu chốt khi giữ đơn do công nợ",
		Description: "Tin gửi khách sau khi Cloudify ghi đơn chờ duyệt. Dùng số tiền công nợ qua biến để hệ thống áp dụng quyền xem.",
		Instructions: `Anh/chị đang có công nợ quá hạn, đơn hàng chưa được duyệt để soạn. Vui lòng thanh toán.
{co_so_tien_qua_han}Công nợ quá hạn: {so_tien_qua_han}.
{co_tai_khoan_ck}Tài khoản chuyển khoản: {tai_khoan_ck}.`,
		Placeholders: orderDebtHoldPlaceholders,
	},
	{
		Key: PromptOrderDebtHoldStaff, Group: "alerts", Kind: TaskKindMessage,
		Title:       "Thông báo công nợ quá hạn cho nhân viên",
		Description: "Báo người phụ trách khi đơn đạt ngưỡng cảnh báo. Ở chế độ chạy thử, cảnh báo chỉ xuất hiện ở luồng nhân viên.",
		Instructions: `Có công nợ quá hạn khi lên đơn cho khách {ma_kh}. Vui lòng đối chiếu khoản thanh toán.
{co_ma_don}Mã đơn: {ma_don}.
{co_so_tien_qua_han}Công nợ quá hạn: {so_tien_qua_han} (tối đa {so_ngay_qua_han} ngày, hạn cũ nhất {han_cu_nhat}).`,
		Placeholders: orderDebtHoldPlaceholders,
	},
	{
		Key: PromptOrderClosing, Group: "chatbot", Kind: TaskKindMessage,
		Title:        "Câu chốt khi lên đơn từ giỏ hàng",
		Description:  "Tin gửi khách sau khi Cloudify ghi đơn từ giỏ hàng.",
		Instructions: "Đơn đã vào hệ thống, bên em sẽ xử lý và báo anh/chị khi đơn đổi trạng thái. Cảm ơn anh/chị đã đặt hàng!",
	},
}

// FillOrderDebtHoldTemplate hides the whole financial detail line even when an
// edited template omits the optional line guard.
func FillOrderDebtHoldTemplate(template, orderCode, customerCode string, hold customerdebt.Hold, allowAmount bool, paymentAccount string) string {
	show := map[string]bool{
		"co_ma_don":          orderCode != "",
		"co_so_tien_qua_han": allowAmount,
		"co_tai_khoan_ck":    paymentAccount != "",
	}
	if !allowAmount {
		for _, name := range []string{"so_tien_qua_han", "so_ngay_qua_han", "han_cu_nhat"} {
			show[name] = false
		}
	}
	if paymentAccount == "" {
		show["tai_khoan_ck"] = false
	}
	amount := FormatVNDPrice(hold.OverdueAmount.Float64())
	if hold.Currency != "" && hold.Currency != "VND" {
		amount = strconv.FormatFloat(hold.OverdueAmount.Float64(), 'f', 2, 64) + " " + hold.Currency
	}
	return strings.TrimSpace(FillMessageTemplate(template, map[string]string{
		"ma_don":          orderCode,
		"ma_kh":           customerCode,
		"so_tien_qua_han": amount,
		"so_ngay_qua_han": strconv.Itoa(hold.MaxOverdueDays),
		"han_cu_nhat":     hold.OldestDueDate,
		"tai_khoan_ck":    paymentAccount,
	}, show))
}

// RenderOrderDebtHold uses the default when a tenant template renders entirely
// empty after protected lines are removed.
func RenderOrderDebtHold(tenantID, key, orderCode, customerCode string, hold customerdebt.Hold, allowAmount bool, paymentAccount string) string {
	text := FillOrderDebtHoldTemplate(TaskPromptText(tenantID, key), orderCode, customerCode, hold, allowAmount, paymentAccount)
	if text == "" {
		if prompt, ok := LookupTaskPrompt(key); ok {
			text = FillOrderDebtHoldTemplate(prompt.Instructions, orderCode, customerCode, hold, allowAmount, paymentAccount)
		}
	}
	return text
}
