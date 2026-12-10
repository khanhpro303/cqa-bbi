package customercases

import "testing"

func TestStripRefs(t *testing.T) {
	cases := map[string]string{
		"Dạ em đã lưu. Mã tiếp nhận #KH072448809499.":        "Dạ em đã lưu.",
		"Nhờ nhân viên xem #T775509286412 ạ":                 "Nhờ nhân viên xem ạ",
		"Dạ em đã ghi nhận. Mã ticket: #66656.":              "Dạ em đã ghi nhận.",
		"Dạ em đã ghi nhận (ticket #123) và chuyển bộ phận.": "Dạ em đã ghi nhận và chuyển bộ phận.",
		"Case số 4567 đang được xử lý":                       "đang được xử lý",
		"Số phiếu: 889 ạ":                                    "ạ",
		"Bên em sẽ đổi hàng, mã hồ sơ #A-12":                 "Bên em sẽ đổi hàng,",
		"Cảm ơn anh.\nTicket #66656\nEm sẽ báo lại.":         "Cảm ơn anh.\n\nEm sẽ báo lại.",
		"Dạ, bên em đang xử lý #66656 ạ":                     "Dạ, bên em đang xử lý ạ",
		"Mã ticket ABC-123 đã chuyển kỹ thuật":               "đã chuyển kỹ thuật",
		"Ticket số TK2024-9 ạ":                               "ạ",
		"Mã ticket: #66656":                                  "",
		"case 4567":                                          "",
		"Case ID: ABC-123 đã ghi":                            "đã ghi",
		"case no. XY9":                                       "",
		"**Case ID:** ABC-123 đang xử lý":                    "đang xử lý",
		"Dạ **Case No.** ABC-123 ạ":                          "Dạ ạ",
		"Dạ __Case ID: ABC-123__ ạ":                          "Dạ ạ",
		"Dạ **Case:** #ABC-123 ạ":                            "Dạ ạ",
	}
	for in, want := range cases {
		if got := StripRefs(in); got != want {
			t.Errorf("StripRefs(%q) = %q, want %q", in, got, want)
		}
	}
	keep := []string{
		"Đơn DH0565913-3 giao ngày 22/11, tổng 1.250.000đ",
		"Kính LS2 FF800 size XL còn 12 cái",
		"Phiếu xuất kho XK0565913-3.1 đã có",
		"Mã KH KH0123",
		"Case FF800 bị nứt",
		"Số phiếu xuất kho XK0565913-3.1",
		"Mã yêu cầu của anh là đổi size",
	}
	for _, s := range keep {
		if got := StripRefs(s); got != s {
			t.Errorf("StripRefs(%q) = %q, want unchanged", s, got)
		}
	}
}
