package agentmemory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// The ERP and the CRM often write the customer's name behind the code.
	if got := NormalizeCodes([]string{"S084 - Chợ Bảo Hộ", "s062_1 - Tài Đạt", "S084"}); strings.Join(got, ",") != "S084,S062_1" {
		t.Errorf("labelled codes = %v", got)
	}
}

// A memory about customers is never saved as a general one because its codes
// were dropped, and what was dropped is told.
func TestNoteCodes(t *testing.T) {
	if _, ignored, err := noteCodes([]string{"chị Thuần"}); !errors.Is(err, ErrInvalidCodes) || len(ignored) != 1 {
		t.Errorf("no valid code: ignored %v, err %v", ignored, err)
	}
	if kept, ignored, err := noteCodes([]string{"S084 - Chợ Bảo Hộ", "chị Thuần"}); err != nil || strings.Join(kept, ",") != "S084" || strings.Join(ignored, ",") != "chị Thuần" {
		t.Errorf("kept %v, ignored %v, err %v", kept, ignored, err)
	}
	if kept, ignored, err := noteCodes(nil); err != nil || kept != nil || ignored != nil {
		t.Errorf("no codes: kept %v, ignored %v, err %v", kept, ignored, err)
	}
	var many []string
	for i := range MaxCustomerCodes + 2 {
		many = append(many, fmt.Sprintf("S%03d", i))
	}
	if kept, ignored, err := noteCodes(many); err != nil || len(kept) != MaxCustomerCodes || len(ignored) != 2 {
		t.Errorf("too many: kept %d, ignored %v, err %v", len(kept), ignored, err)
	}
}

// "Sửa quy định X thành Y" keeps who the rule applies to, its customers and
// guides, and that it limits automatic messages, unless the person says so.
func TestInheritFrom(t *testing.T) {
	old := []models.AgentMemory{{Scope: models.AgentMemoryCompany, CustomerCodes: []string{"S084"}, Topics: []string{"cong-no"}, GuardsActions: true}}
	got := Note{GuardsUnsaid: true}.inheritFrom(old)
	if got.Scope != models.AgentMemoryCompany || !slices.Equal(got.CustomerCodes, []string{"S084"}) || !slices.Equal(got.Topics, []string{"cong-no"}) || !got.GuardsActions {
		t.Errorf("nothing said: %+v", got)
	}
	got = Note{Scope: models.AgentMemoryPersonal, CustomerCodes: []string{}, Topics: []string{"bao-gia"}}.inheritFrom(old)
	if got.Scope != models.AgentMemoryPersonal || len(got.CustomerCodes) != 0 || !slices.Equal(got.Topics, []string{"bao-gia"}) || got.GuardsActions {
		t.Errorf("everything said: %+v", got)
	}
	if !DropsCompanyRule(got.Scope, old) || DropsCompanyRule(models.AgentMemoryCompany, old) || DropsCompanyRule(models.AgentMemoryPersonal, nil) {
		t.Error("a personal memory in place of a company one takes it from everybody else")
	}
	if len(old[0].CustomerCodes) != 1 || len(old[0].Topics) != 1 {
		t.Errorf("the replaced memory changed: %+v", old[0])
	}
}

// A personal memory follows the person: a Zalo record given to somebody else
// does not hand it over, and a second record of the same person shows it.
func TestOwns(t *testing.T) {
	personal := func(user, staff string) models.AgentMemory {
		return models.AgentMemory{Scope: models.AgentMemoryPersonal, OwnerUserID: user, OwnerStaffID: staff}
	}
	for name, c := range map[string]struct {
		v    Viewer
		m    models.AgentMemory
		want bool
	}{
		"the user who taught it, on another record":     {Viewer{UserID: "lan", StaffIDs: []string{"z2"}}, personal("lan", "z1"), true},
		"the record's next user":                        {Viewer{UserID: "hoa", StaffIDs: []string{"z1"}}, personal("lan", "z1"), false},
		"no account on either side, same record":        {Viewer{StaffIDs: []string{"z1"}}, personal("", "z1"), true},
		"taught without an account, account linked now": {Viewer{UserID: "lan", StaffIDs: []string{"z2", "z1"}}, personal("", "z1"), true},
		"another record without an account":             {Viewer{StaffIDs: []string{"z2"}}, personal("", "z1"), false},
		"the record without an account now":             {Viewer{StaffIDs: []string{"z1"}}, personal("lan", "z1"), false},
		"a company memory":                              {Viewer{UserID: "lan"}, models.AgentMemory{Scope: models.AgentMemoryCompany, OwnerUserID: "lan"}, false},
	} {
		if got := c.v.Owns(c.m); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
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
	for _, q := range []Query{{CustomerCodes: []string{"S084 - Chợ Bảo Hộ"}}, {Text: "nhac no"}, {Text: "khách này có nhắc nợ không"}} {
		if !q.Matches(m) {
			t.Errorf("%+v should match", q)
		}
	}
	for _, q := range []Query{{CustomerCodes: []string{"S085"}}, {CustomerCodes: []string{"chị Thuần"}}, {Topic: "san-pham"}, {Text: "bảo hành"}, {Scope: "company"}, {Origin: "manual"}} {
		if q.Matches(m) {
			t.Errorf("%+v should not match", q)
		}
	}
}

// Recall puts the memory that answers a whole question first, typed with or
// without Vietnamese marks.
func TestScore(t *testing.T) {
	right := models.AgentMemory{Content: "Chị Thuần không thích bị nhắc nợ lúc 9h sáng"}
	other := models.AgentMemory{Content: "Báo giá cho khách thì gửi kèm link catalog"}
	for _, text := range []string{"khách Thuần có thích nhắc nợ buổi sáng không", "khach Thuan co thich nhac no buoi sang khong"} {
		q := Query{Text: text}
		if a, b := q.score(right), q.score(other); a <= b {
			t.Errorf("%q: right memory %d, other %d", text, a, b)
		}
	}
	marked, bare := Query{Text: "nợ"}.score(right), Query{Text: "no"}.score(right)
	if bare == 0 || marked <= bare {
		t.Errorf("with marks %d, without %d", marked, bare)
	}
	if n := (Query{Text: "bảo hành"}).score(right); n != 0 {
		t.Errorf("a word it does not have scores %d", n)
	}
}

// Company rules come first but never push the person's own memories out.
func TestFitBlockKeepsOwnMemories(t *testing.T) {
	var list []models.AgentMemory
	for i := range promptMaxItems + 5 {
		list = append(list, models.AgentMemory{ID: fmt.Sprintf("company%02d", i), Scope: models.AgentMemoryCompany, Content: "quy định"})
	}
	own := models.AgentMemory{ID: "own-0001", Scope: models.AgentMemoryPersonal, Content: "Báo cáo cho tôi thật ngắn"}
	shown, left := fitBlock(append(list, own))
	if len(shown) != promptMaxItems || shown[len(shown)-1].ID != own.ID || len(left) != 6 {
		t.Errorf("shown %d (last %s), left %d", len(shown), shown[len(shown)-1].ID, len(left))
	}
	// Five long company rules fill the budget alone.
	long := make([]models.AgentMemory, 0, 6)
	for i := range 5 {
		long = append(long, models.AgentMemory{ID: fmt.Sprintf("company%02d", i), Scope: models.AgentMemoryCompany, Content: strings.Repeat("ă", MaxContentRunes)})
	}
	shown, _ = fitBlock(append(long, own))
	if !slices.ContainsFunc(shown, func(m models.AgentMemory) bool { return m.ID == own.ID }) {
		t.Error("the person's own memory lost its place to company rules")
	}
	if shown, left = fitBlock([]models.AgentMemory{list[0], own}); len(shown) != 2 || len(left) != 0 {
		t.Errorf("all fit: shown %d, left %d", len(shown), len(left))
	}
}

// A topic memory goes in the prompt when its guide cannot come this turn.
func TestTurnScopeInPrompt(t *testing.T) {
	m := models.AgentMemory{Topics: []string{"quy-trinh-rieng"}}
	for name, c := range map[string]struct {
		scope TurnScope
		want  bool
	}{
		"guides in the prompt":          {TurnScope{}, true},
		"guides on demand":              {TurnScope{GuidesOnDemand: true}, false},
		"on demand, not this one":       {TurnScope{GuidesOnDemand: true, GuideTopics: []string{"cong-no"}}, true},
		"on demand, this one among all": {TurnScope{GuidesOnDemand: true, GuideTopics: []string{"cong-no", "quy-trinh-rieng"}}, false},
	} {
		if got := c.scope.inPrompt(m); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestToolAddendumSaysWhatIsLeft(t *testing.T) {
	list := []models.AgentMemory{{ID: "a1b2c3d4", Content: "Chị Thuần không nhận nhắc nợ trước 9h", CustomerCodes: []string{"S084"}}}
	if text := ToolAddendum(list, 0); !HasAddendum(text) || strings.Contains(text, "Còn ") {
		t.Errorf("addendum = %s", text)
	}
	if text := ToolAddendum(list, 3); !strings.Contains(text, "Còn 3 ghi nhớ khác về khách này") {
		t.Errorf("addendum = %s", text)
	}
	if ToolAddendum(nil, 0) != "" {
		t.Error("no memory, no block")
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
	// 5 general ones that no tool brings, 3 that come with a customer or topic.
	if !strings.Contains(block, "Còn 5 ghi nhớ chung chưa đủ chỗ") || !strings.Contains(block, "Còn 3 ghi nhớ khác về khách hàng") || !strings.Contains(block, "Người đang chat: Anh Nam.") {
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
