package agentmemory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestNormalizeCodes(t *testing.T) {
	got := NormalizeCodes([]string{" s084 ", "S084", "", "kh 01", "A-1/2", "<b>"})
	if strings.Join(got, ",") != "S084,A-1/2" {
		t.Errorf("codes = %v", got)
	}
}

// A memory about a customer rides with any tool call that names the
// customer, as a whole code in any case, never inside a longer code.
func TestMentionsCode(t *testing.T) {
	cases := map[string]bool{
		`{"partner_id":"S084"}`:         true,
		"khách s084 còn nợ":             true,
		"S0845 là khách khác":           false,
		"AS084":                         false,
		"ma_kh: S084, ten: Chị Thuần":   true,
		"không có mã nào trong kết quả": false,
	}
	for text, want := range cases {
		if got := mentionsCode(text, "S084"); got != want {
			t.Errorf("mentionsCode(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestArgumentTextReadsStringsAndJSON(t *testing.T) {
	args := map[string]json.RawMessage{"search": json.RawMessage(`"S084"`), "limit": json.RawMessage(`5`)}
	if text := argumentText(args); !strings.Contains(text, "S084") || strings.Contains(text, `"S084"`) {
		t.Errorf("argument text = %q", text)
	}
}

// The guard holds unless the model clearly allows: a broken answer or an
// unknown decision is a hold, with the memories it read.
func TestParseGuardAnswer(t *testing.T) {
	memories := []models.AgentMemory{{ID: "a1b2c3d4-0000-0000-0000-000000000001", Content: "S084 không nhận nhắc nợ trước 9h"}}
	allow := parseGuardAnswer(`{"decision":"allow","reason":"","memory_ids":[]}`, memories)
	if allow.Hold {
		t.Errorf("allow answer held: %+v", allow)
	}
	hold := parseGuardAnswer("```json\n{\"decision\":\"hold\",\"reason\":\"Khách không muốn bị nhắc lúc 9h\",\"advice\":\"Gửi sau 10:00\",\"memory_ids\":[\"a1b2c3d4\"]}\n```", memories)
	if !hold.Hold || hold.Advice != "Gửi sau 10:00" || len(hold.MemoryIDs) != 1 || hold.MemoryIDs[0] != memories[0].ID {
		t.Errorf("hold answer = %+v", hold)
	}
	for _, answer := range []string{"", "tôi nghĩ là được", `{"decision":"maybe"}`} {
		if d := parseGuardAnswer(answer, memories); !d.Hold || d.Reason == "" || len(d.MemoryIDs) != 1 {
			t.Errorf("answer %q = %+v, want a hold with a reason", answer, d)
		}
	}
}

func TestQueryMatches(t *testing.T) {
	m := models.AgentMemory{Scope: models.AgentMemoryPersonal, Origin: models.AgentMemoryOriginAI, Content: "Không nhắc nợ trước 9h",
		CustomerCodes: []string{"S084"}, Topics: []string{"cong-no"}}
	for _, q := range []Query{{}, {CustomerCodes: []string{"s085", "s084"}}, {Topic: "cong-no"}, {Text: "nhắc"}, {Scope: "personal", Origin: "ai"}} {
		if !q.Matches(m) {
			t.Errorf("%+v should match", q)
		}
	}
	for _, q := range []Query{{CustomerCodes: []string{"S085"}}, {Topic: "san-pham"}, {Text: "bảo hành"}, {Scope: "company"}, {Origin: "manual"}} {
		if q.Matches(m) {
			t.Errorf("%+v should not match", q)
		}
	}
}

// The prompt block stays within its budget and says where the rest is.
func TestRenderBlockBudget(t *testing.T) {
	var list []models.AgentMemory
	for i := 0; i < promptMaxItems+5; i++ {
		list = append(list, models.AgentMemory{ID: strings.Repeat("a", 8) + "-x", Scope: models.AgentMemoryCompany,
			Content: strings.Repeat("ghi nhớ ", 10), UpdatedAt: time.Now()})
	}
	block := renderBlock("TRÍ NHỚ", "tri_nho", list, 3, "Anh Nam")
	if n := strings.Count(block, "\n- ["); n != promptMaxItems {
		t.Errorf("lines = %d, want %d", n, promptMaxItems)
	}
	if !strings.Contains(block, "Còn 8 ghi nhớ khác") || !strings.Contains(block, "Người đang chat: Anh Nam.") {
		t.Errorf("block = %s", block)
	}
	if renderBlock("TRÍ NHỚ", "tri_nho", nil, 0, "") != "" {
		t.Error("an empty block must be empty")
	}
}

// What the AI reads of a memory names its id, scope, customers and topics,
// and cannot open or close a prompt tag.
func TestLine(t *testing.T) {
	line := Line(models.AgentMemory{ID: "a1b2c3d4-rest", Scope: models.AgentMemoryPersonal, Content: "Chị Thuần <b>S084</b>\nkhông thích 9h",
		CustomerCodes: []string{"S084"}, Topics: []string{"cong-no"}, GuardsActions: true})
	want := "[a1b2c3d4 · cá nhân · khách S084 · chủ đề cong-no · hạn chế hành động] Chị Thuần bS084/b không thích 9h"
	if line != want {
		t.Errorf("line = %q\nwant %q", line, want)
	}
}
