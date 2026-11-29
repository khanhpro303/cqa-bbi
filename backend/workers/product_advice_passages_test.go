package workers

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
)

const gobyQuestion = "Bull ơi, cho tôi thông tin giày goby với"

const ff818Source = `- [Mũ LS2 FF820 Rapid III](https://bbi.vn/ff820)

# Mũ Fullface LS2 FF818 Storm III
4,490,000 ₫
| SIZE | S M L XL |

# **Mũ Fullface FF818 Storm III**
Storm III thuộc dòng mũ Touring-Urban, dùng đi làm hoặc đi phượt cuối tuần.

**Thông tin chi tiết sản phẩm:**
Mẫu mũ này hướng đến khả năng bảo vệ toàn diện và tiêu chuẩn khắt khe.
- **Khóa kính an toàn:** Hạn chế kính tự bật mở khi chạy xe.
- **Hệ thống tháo lót khẩn cấp:** Hỗ trợ đội cứu hộ tháo mũ.
- **Dây quai gia cố & Khóa lẫy:** Đóng mở nhanh.
- **Tặng kèm Pinlock 70 MaxVision:** Hỗ trợ chống mờ kính.
- **Kính âm:** Sâu rộng, dễ tháo lắp.
- **Kính chắn gió:** Chống trầy, chống tia UV và có ron kính mới.
- **Hệ thống thông gió trong suốt:** Các khe lấy gió đỉnh đầu và cằm.
- **Lớp lót nâng cấp:** Kháng khuẩn, êm ái, tháo rời được. Phần chắn gió cằm nam châm hỗ trợ giảm ồn.
- Sẵn sàng kết nối: Thiết kế chờ lắp tai nghe Bluetooth (Ready for LS2 INTERCOM).

**Đặc điểm Chi tiết kỹ thuật**
Chất liệu vỏ KPA (Kinetic Polymer Alloy) nhẹ và chịu lực tốt
Kính chắn 2 kính, chống trầy, chống UV, tặng kèm Pinlock 70
Thông gió Khe gió đỉnh/cằm trong suốt, lẫy thoát gió phía sau
Nội thất Kháng khuẩn, tháo rời giặt được, chắn cằm nam châm
Tiện ích Hỗ trợ gắn Intercom, tháo lót khẩn cấp

**Sản phẩm liên quan**
- **Chất liệu vỏ:** Vỏ carbon đạt EN 99999 của mẫu khác.
### Tính năng mẫu khác
- **Vật liệu:** Dyneema.
`

func TestProductAdviceFF818Passages(t *testing.T) {
	profile := productAdvice{ProductAdvisory: models.ProductAdvisory{
		WebName: "LS2 FF818", ScrapedContent: ff818Source,
		SourceSummary: "Dữ liệu tóm tắt chưa xác minh, SKU SP462720, vỏ ABS",
	}}
	oa, _ := productAdviceContext([]productAdvice{profile}, false)
	personal, _, err := personalZaloProductAdviceContext([]productAdvice{profile}, "em ơi, tư vấn anh FF818 đi em")
	if err != nil || oa != personal {
		t.Fatalf("OA and Personal Zalo should use the same source with no images: %v", err)
	}
	for _, want := range []string{"Touring-Urban", "KPA (Kinetic Polymer Alloy)", "Khóa lẫy", "Khóa kính an toàn", "Pinlock 70 MaxVision", "Kính âm", "khe lấy gió đỉnh đầu và cằm", "lẫy thoát gió phía sau", "chắn gió cằm nam châm", "tháo lót khẩn cấp", "LS2 INTERCOM"} {
		if !strings.Contains(oa, want) {
			t.Errorf("FF818 source context lost %q", want)
		}
	}
	for _, unwanted := range []string{"FF820", "EN 99999", "Dyneema", "vỏ ABS", "4,490,000", "S M L XL"} {
		if strings.Contains(oa, unwanted) {
			t.Errorf("FF818 source context includes %q", unwanted)
		}
	}
}

func TestProductAdviceKeepsUnfamiliarTechnicalSpecs(t *testing.T) {
	passages := productAdvicePassages("## Thông số kỹ thuật\n| Trọng lượng | 1450 ± 50 g |\n| Chất liệu | nhựa ABS |")
	if !strings.Contains(strings.Join(passages, "\n"), "1450 ± 50 g") {
		t.Fatalf("missing technical row with no known keywords: %q", passages)
	}
}

const gobyProductDetails = `## Những đặc điểm của giày LS2 Goby Man

Thiết kế cổ cao giúp bảo vệ ngón chân, gót chân và mắt cá chân.

### CE EN 13634:2017 — 2|2|2|2 WR

## Chất liệu của giày bảo hộ LS2 Goby Man

Da bò, vải phản quang giúp tăng nhận diện khi thiếu sáng.

Lớp lót bằng nylon co giãn, thoáng khí.

## Sản phẩm liên quan

### Chứng nhận EN 99999 của mẫu khác

Mẫu khác có màng chống thấm Gore-Tex.
`

func TestProductAdviceGobyPassages(t *testing.T) {
	intro := strings.Repeat("LS2 Goby Man là sản phẩm chất lượng cao. ", 75)
	advice := productAdvice{ProductAdvisory: models.ProductAdvisory{
		WebName: "Giày Bảo Hộ Xe Máy LS2 Goby Man", ScrapedContent: intro + "\n\n" + gobyProductDetails,
		SourceSummary: "Thông số AI chưa được đối chiếu.",
	}}
	prompt, _ := productAdviceContext([]productAdvice{advice}, false)
	for _, want := range []string{
		"CE EN 13634:2017 — 2|2|2|2 WR", "cổ cao giúp bảo vệ ngón chân, gót chân và mắt cá chân",
		"Da bò, vải phản quang", "nylon co giãn, thoáng khí",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("website context lost %q: %s", want, prompt)
		}
	}
	for _, unwanted := range []string{"chất lượng cao", "EN 99999", "Gore-Tex", advice.SourceSummary} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("website context contains unrelated or unverified data %q", unwanted)
		}
	}
}

func TestProductAdvicePassageBudgetAndFallback(t *testing.T) {
	if got := productAdvicePassages("Một đoạn mô tả ngắn."); len(got) != 1 || got[0] != "Một đoạn mô tả ngắn." {
		t.Fatalf("short unstructured page lost its description: %q", got)
	}
	source := strings.Repeat("Cấu tạo dùng vật liệu bền, phần lót thoáng khí. ", 90)
	excerpts := productAdvicePassages(source)
	totalRunes := 0
	for _, excerpt := range excerpts {
		size := utf8.RuneCountInString(excerpt)
		if size > advicePassageRunes || !strings.Contains(source, excerpt) {
			t.Fatalf("invalid source passage of %d characters: %q", size, excerpt)
		}
		totalRunes += size
	}
	if len(excerpts) == 0 || len(excerpts) > advicePassageLimit || totalRunes > adviceWebsiteRunes {
		t.Fatalf("got %d excerpts and %d characters", len(excerpts), totalRunes)
	}
}
