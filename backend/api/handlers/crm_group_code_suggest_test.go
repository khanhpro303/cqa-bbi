package handlers

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var suggestTestCustomers = []groupCodeCustomer{
	{Code: "S062", Name: "Cửa hàng Minh Phát", Address: "12 Nguyễn Văn Linh, Quận 7", Region: "Miền Nam"},
	{Code: "S063", Name: "Đại lý Hoàng Long", Address: "5 Lê Lợi, Quận 1", Region: "Miền Nam"},
	{Code: "KH-001", Name: "Shop Nón Xanh", Address: "Đà Nẵng", Region: "Miền Trung"},
	{Code: "12", Name: "Mã ngắn"},
	{Code: "S070", Name: "Nón Bảo Hiểm Thành Công", Address: "Biên Hòa, Đồng Nai", Region: "Miền Nam"},
}

func codesOf(s *groupCodeSuggestion) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, c := range s.Customers {
		out = append(out, c.Code)
	}
	return out
}

func TestGroupCodeRuleMatch(t *testing.T) {
	idx := newGroupCodeIndex(suggestTestCustomers)
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"S062 - LS22 Q7", groupCodeSourceCode, []string{"S062"}},
		{"s062 & S063 chung chủ", groupCodeSourceCode, []string{"S062", "S063"}},
		{"KH 001 chăm sóc", groupCodeSourceCode, []string{"KH-001"}},
		{"kh001", groupCodeSourceCode, []string{"KH-001"}},
		{"CSKH Minh Phát - Q7", groupCodeSourceName, []string{"S062"}},
		{"Nhóm 12 người", "", nil},                                   // short codes never match by chance
		{"S0620 Hoàng", "", nil},                                     // a longer code is another code
		{"Hoàng Long Quận 1", groupCodeSourceName, []string{"S063"}}, // "Đại lý" dropped
		{"Long Quận 1", "", nil},                                     // part of a name: left to the AI
	} {
		got := idx.ruleMatch(tc.name)
		if !reflect.DeepEqual(codesOf(got), tc.want) || (got != nil && got.Source != tc.source) {
			t.Errorf("%q: got %+v, want %v from %s", tc.name, got, tc.want, tc.source)
		}
	}
}

func TestGroupCodeLookalikes(t *testing.T) {
	idx := newGroupCodeIndex(suggestTestCustomers)
	got := idx.lookalikes("Hoàng Long Q1 CSKH", 3)
	if len(got) == 0 || idx.customers[got[0]].Code != "S063" {
		t.Fatalf("lookalikes = %v", got)
	}
	if got := idx.lookalikes("Nhóm Zalo chăm sóc khách hàng", 3); len(got) != 0 {
		t.Fatalf("stopwords matched customers: %v", got)
	}
}

func stubGroupCodeModel(t *testing.T, answer func(input string) (string, error)) *[]string {
	t.Helper()
	var mu sync.Mutex
	var inputs []string
	saved := askGroupCodeModel
	askGroupCodeModel = func(_ context.Context, _, system, input string) (string, error) {
		if !strings.Contains(system, "mã KH") || !strings.Contains(system, `"groups"`) {
			t.Errorf("system prompt lacks the task prompt: %q", system)
		}
		mu.Lock()
		inputs = append(inputs, input)
		mu.Unlock()
		return answer(input)
	}
	t.Cleanup(func() { askGroupCodeModel = saved })
	return &inputs
}

// The model picks only among each group's own look-alikes; groups with none
// are not sent; groups go several per call.
func TestGroupCodeAISuggest(t *testing.T) {
	withoutTenantPrompts(t)
	idx := newGroupCodeIndex(suggestTestCustomers)
	inputs := stubGroupCodeModel(t, func(input string) (string, error) {
		var parts []string
		for n := 1; strings.Contains(input, fmt.Sprintf(`<nhom so="%d">`, n)); n++ {
			parts = append(parts, fmt.Sprintf(`{"so":%d,"codes":["S063","S999"],"confidence":"high","reason":"Hoàng Long khớp tên đại lý"}`, n))
		}
		return "```json\n{\"groups\":[" + strings.Join(parts, ",") + "]}\n```", nil
	})
	var groups []groupCodeAIRequest
	for i := range 10 {
		groups = append(groups, groupCodeAIRequest{Key: fmt.Sprintf("g%d", i), Name: fmt.Sprintf("Hoàng Long chi nhánh %d", i)})
	}
	groups = append(groups, groupCodeAIRequest{Key: "none", Name: "Nhóm Zalo chăm sóc"})
	got, failed, err := idx.aiSuggest(context.Background(), "tenant", groups)
	if err != nil || failed != 0 {
		t.Fatal(failed, err)
	}
	if len(*inputs) != 2 {
		t.Fatalf("AI calls = %d, want 2 (8 groups per call)", len(*inputs))
	}
	for _, in := range *inputs {
		if strings.Contains(in, "Nhóm Zalo chăm sóc") || !strings.Contains(in, "S063 | Đại lý Hoàng Long") {
			t.Errorf("input:\n%s", in)
		}
	}
	for i := range 10 {
		s := got[fmt.Sprintf("g%d", i)]
		if !reflect.DeepEqual(codesOf(&s), []string{"S063"}) || s.Source != groupCodeSourceAI || s.Confidence != groupCodeConfidenceHigh {
			t.Errorf("g%d = %+v, want S063 only (S999 is not a candidate)", i, s)
		}
	}
	if s := got["none"]; len(s.Customers) != 0 || s.Reason == "" {
		t.Errorf("group without look-alikes = %+v", s)
	}
}

func TestGroupCodeAISuggestFailure(t *testing.T) {
	withoutTenantPrompts(t)
	idx := newGroupCodeIndex(suggestTestCustomers)
	stubGroupCodeModel(t, func(string) (string, error) { return "", errors.New("quota") })
	got, failed, err := idx.aiSuggest(context.Background(), "tenant", []groupCodeAIRequest{{Key: "a", Name: "Hoàng Long"}})
	if failed != 1 || err == nil || len(got) != 0 {
		t.Fatalf("got %v, failed %d, err %v", got, failed, err)
	}
	stubGroupCodeModel(t, func(string) (string, error) { return `{"groups":[{"so":1,"codes":["S063"],"confidence":"sure"}]}`, nil })
	got, _, _ = idx.aiSuggest(context.Background(), "tenant", []groupCodeAIRequest{{Key: "a", Name: "Hoàng Long"}})
	if got["a"].Confidence != groupCodeConfidenceLow {
		t.Fatalf("unknown confidence kept: %+v", got["a"])
	}
}

func TestParsePersonalZaloLinkKey(t *testing.T) {
	for key, want := range map[string][4]any{
		"c:chat-1":      {"chat-1", "", "", true},
		"r:ch-1:123456": {"", "ch-1", "123456", true},
		"r:ch-1:12ab":   {"", "", "", false},
		"r:ch-1":        {"", "", "", false},
		"x:1":           {"", "", "", false},
		"c:":            {"", "", "", false},
	} {
		a, b, c, ok := parsePersonalZaloLinkKey(key)
		if got := [4]any{a, b, c, ok}; got != want {
			t.Errorf("%q = %v, want %v", key, got, want)
		}
	}
}
