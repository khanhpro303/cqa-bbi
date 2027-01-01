package channels

import "testing"

func TestZaloPlainTextTakesTheMarksOut(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"bold":                           {"Dạ mẫu **FF901** còn hàng ạ.", "Dạ mẫu FF901 còn hàng ạ."},
		"bold against words":             {"**Size:**L, (**còn hàng**), -**XL**: 5", "Size:L, (còn hàng), -XL: 5"},
		"bold with a mask in it":         {"**SĐT 09**123** ạ", "SĐT 09**123 ạ"},
		"bold that starts with an emoji": {"**🔥 Khuyến mãi**", "🔥 Khuyến mãi"},
		"bold label in a bullet":         {"- **Kính âm:** Sâu rộng\n- **Size:** L, XL", "- Kính âm: Sâu rộng\n- Size: L, XL"},
		"space before the end":           {"**Giá: **500k", "Giá: 500k"},
		"bold over a line break":         {"**Khuyến mãi\ntháng 1** ạ", "Khuyến mãi\ntháng 1 ạ"},
		"bold and italic":                {"***Lưu ý*** *chưa gồm VAT*, _áp dụng đến 30/1_.", "Lưu ý chưa gồm VAT, áp dụng đến 30/1."},
		"underscored bold":               {"__Tổng cộng__: 5", "Tổng cộng: 5"},
		"italic in bold":                 {"**_Còn hàng_**", "Còn hàng"},
		"italic at the end of bold":      {"**Còn hàng *tại kho*** ạ", "Còn hàng tại kho ạ"},
		"heading":                        {"## Thông tin sản phẩm\n### 1. **Vỏ**\nABS", "Thông tin sản phẩm\n1. Vỏ\nABS"},
		"star bullets":                   {"* Đen bóng\n  * Size L", "- Đen bóng\n  - Size L"},
		"code":                           {"Mã `SP458496` ạ\n```text\nL: 5\n```", "Mã SP458496 ạ\nL: 5"},
		"rule":                           {"Phần 1\n\n---\n\nPhần 2\n***\nPhần 3", "Phần 1\n\nPhần 2\n\nPhần 3"},
		"link":                           {"Xem [tại đây](https://bbi.vn/a_b_c) nhé", "Xem tại đây: https://bbi.vn/a_b_c nhé"},
		"link that names itself":         {"[https://bbi.vn](https://bbi.vn)", "https://bbi.vn"},
		"bold link and picture":          {"**[Bảng giá:](https://bbi.vn/x_(1))** ![Mũ](https://bbi.vn/m.png)", "Bảng giá: https://bbi.vn/x_(1) Mũ: https://bbi.vn/m.png"},
		"table": {
			"Tồn kho:\n| Size | **Tồn** |\n|:---|---:|\n| L | 5 |\n| XL | 0 |\nDạ hết ạ",
			"Tồn kho:\nSize | Tồn\nL | 5\nXL | 0\nDạ hết ạ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ZaloPlainText(tc.in); got != tc.want {
				t.Fatalf("ZaloPlainText(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		})
	}
}

// What only looks like a mark is part of the answer: a size, a price, a code or
// a masked number must reach the customer as it was written.
func TestZaloPlainTextLeavesTheRestAlone(t *testing.T) {
	for _, text := range []string{
		"",
		"Dạ còn hàng ạ 😊\n\n- Size L: 5\n- Size XL: 0\n1. Đen bóng\n+ 2 cái\n",
		"Thùng 30*40*50cm, 2 * 3 * 4 = 24, 2**3 và 4**5",
		"STK ****1234 và ****5678, SĐT 09****123, 09**123 và 08**456",
		"Khách Nguyễn V** A**, Ng**n V**n A, số cuối **34 và **56",
		"Mail ng***@gmail.com và tr***@gmail.com, xe 51F-***12 và 51G-***34, thẻ ***34 và ***56",
		"Khách S001_1, file bao_gia_2027.pdf, mã SP_01_",
		"https://bbi.vn/_a_/b*c*d?x=__y__",
		"Giá 500k* (*) chưa VAT (*)\n*Áp dụng cho đại lý",
		"Việc #123, đơn #SO-9",
		"> 5 triệu giảm 10%, ~~500k~~ 450k",
		"Họ tên: ____ SĐT: ___ ngày ___",
		"Đen | Trắng | Đỏ",
		"[@123456] anh ơi [ảnh] (xem sau)",
		"^_^ T_T *_* -_-",
		"---",
	} {
		if got := ZaloPlainText(text); got != text {
			t.Errorf("ZaloPlainText(%q) changed it to %q", text, got)
		}
	}
}
