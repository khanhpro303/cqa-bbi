package salesmissions

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestApprovedPrice(t *testing.T) {
	m := ff800() // open 1,700k, floor 1,500k
	cases := []struct {
		reply string
		asked float64
		want  float64
	}{
		{"đồng ý", 1_450_000, 1_450_000},
		{"Ok em", 1_450_000, 1_450_000},
		{"duyệt", 1_450_000, 1_450_000},
		{"được, chốt luôn", 1_450_000, 1_450_000},
		{"không, giữ giá", 1_450_000, 0},
		{"ko bán giá đó", 1_450_000, 0},
		{"chưa, để anh tính", 1_450_000, 0},
		// A price named in the answer wins over the asked one.
		{"cho xuống 1tr47 thôi", 1_450_000, 1_470_000},
		{"ok 1.480.000 nếu lấy hết", 1_450_000, 1_480_000},
		// A price at or above the floor needs no approval: an instruction.
		{"giữ 1tr6, tặng phí ship", 1_450_000, 0},
		// A yes to a question without a price approves nothing.
		{"đồng ý", 0, 0},
		// A yes to a price the bot may already offer approves nothing.
		{"đồng ý", 1_550_000, 0},
		{"không được bán dưới 1tr45", 1_400_000, 0},
		{"tặng thêm 2 cái mũ", 1_450_000, 0},
	}
	for _, c := range cases {
		if got := ApprovedPrice(c.reply, c.asked, m); got != c.want {
			t.Errorf("ApprovedPrice(%q, %v) = %v, want %v", c.reply, c.asked, got, c.want)
		}
	}
}

func TestRedactPriceHidesFloor(t *testing.T) {
	for _, text := range []string{"đừng xuống dưới 1tr5", "sàn 1.500.000 nhé", "thấp nhất 1500k", "1,5 triệu là hết cỡ"} {
		got := RedactPrice(text, 1_500_000)
		if MentionsPrice(got, 1_500_000) || !strings.Contains(got, "[giá nội bộ]") {
			t.Errorf("RedactPrice(%q) = %q", text, got)
		}
	}
	if got := RedactPrice("giữ 1tr6", 1_500_000); got != "giữ 1tr6" {
		t.Errorf("other prices must stay: %q", got)
	}
}

func TestManagerPriceOpensBelowFloor(t *testing.T) {
	m := ff800()
	if d := DecideOffer(m, 1_450_000, "t1", time.Now()); d.Allowed {
		t.Fatal("below floor without approval must be refused")
	}
	m.ManagerPrice = 1_450_000
	d := DecideOffer(m, 1_450_000, "t1", time.Now())
	if !d.Allowed || !d.Concession {
		t.Fatalf("approved price refused: %+v", d)
	}
	// Even straight from the opening price and twice in a turn: approved.
	m.LastConcessionTurn = "t1"
	if d := DecideOffer(m, 1_460_000, "t1", time.Now()); !d.Allowed {
		t.Fatalf("price above the approved one refused: %+v", d)
	}
	if d := DecideOffer(m, 1_440_000, "t2", time.Now()); d.Allowed {
		t.Fatal("below the approved price must be refused")
	}
	if d := DecideAgreement(m, 1_450_000, 100, "t3", time.Now()); !d.Allowed {
		t.Fatalf("close at the approved price refused: %+v", d)
	}
	// Above the floor the usual pacing applies.
	m.LastConcessionTurn = ""
	if d := DecideOffer(m, 1_550_000, "t4", time.Now()); d.Allowed {
		t.Fatalf("a 150k step above the floor must still be refused: %+v", d)
	}
}

func TestBriefShowsDirectionNotFloor(t *testing.T) {
	m := ff800()
	at := time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)
	m.ManagerPrice = 1_450_000
	m.LastInstruction = RedactPrice("ok 1tr45, nhưng không dưới 1tr5 cho khách khác", m.FloorPrice)
	m.InstructionAt = &at
	q := models.SalesMissionQuestion{Question: "Khách trả 1tr45 cả lô", AskedAt: at}
	brief := Brief(m, time.UTC, q)
	for _, want := range []string{"đã đồng ý bán giá 1.450.000", "Chỉ thị mới nhất", "Đang chờ người phụ trách trả lời", "Khách trả 1tr45 cả lô"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	if MentionsPrice(brief, m.FloorPrice) {
		t.Errorf("brief mentions the floor:\n%s", brief)
	}
}

func TestQuestionCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		c := questionCode()
		if !codeInText.MatchString("xx " + c + " ok") {
			t.Fatalf("code %q is not recognised in a reply", c)
		}
		seen[c] = true
	}
	if len(seen) < 45 {
		t.Fatalf("codes repeat too often: %d distinct of 50", len(seen))
	}
}
