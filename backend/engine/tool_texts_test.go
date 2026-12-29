package engine

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func toolTextPrompts() []TaskPrompt {
	return slices.DeleteFunc(TaskPrompts(), func(p TaskPrompt) bool { return p.Kind != TaskKindTool })
}

// Every part the code owns has its place in the default wording and is
// explained on the AI Engine page, and saving an edit without it is refused.
func TestToolTextsKeepTheCodesParts(t *testing.T) {
	placeholder := regexp.MustCompile(`\{[a-z_]+\}`)
	seen := map[string]bool{}
	for _, p := range toolTextPrompts() {
		if seen[p.Key] {
			t.Errorf("%s: two texts with this key", p.Key)
		}
		seen[p.Key] = true
		if !strings.HasPrefix(p.Key, toolPromptPrefix) || p.Group != GroupBotTools || p.Title == "" || p.Description == "" || p.Format != "" {
			t.Errorf("%s: group %q, title %q, description %q, format %q", p.Key, p.Group, p.Title, p.Description, p.Format)
		}
		if p.Instructions != strings.TrimSpace(p.Instructions) {
			t.Errorf("%s: the default changes when it is saved, which trims it", p.Key)
		}
		var own []string
		for _, h := range p.Placeholders {
			own = append(own, h.token())
			if h.Description == "" || h.Example == "" || h.Example != strings.TrimSpace(h.Example) || strings.Count(p.Instructions, h.token()) != 1 {
				t.Errorf("%s: part %+v stands %d times in the text", p.Key, h, strings.Count(p.Instructions, h.token()))
			}
		}
		if used := placeholder.FindAllString(p.Instructions, -1); len(used) != len(own) || !slices.Equal(p.Required, own) {
			t.Errorf("%s: uses %v, declares %v, requires %v", p.Key, used, own, p.Required)
		}
		if p.AllowsCustomRules() {
			t.Errorf("%s: a tool text is edited as a whole", p.Key)
		}
	}
	if len(seen) < 100 {
		t.Errorf("only %d tool texts", len(seen))
	}
}

// What a company edits is wording. An argument, a value, a result field or a
// marker the code reads belongs to a part the code owns, so that no edit makes
// a description say something the tool does not do.
func TestToolTextsLeaveNoTechnicalWordToEdit(t *testing.T) {
	var tools []string
	for _, p := range TaskPrompts() {
		tools = append(tools, p.DescribesTools...)
	}
	placeholder := regexp.MustCompile(`\{[a-z_]+\}`)
	technical := regexp.MustCompile(`[A-Za-z0-9]+(?:_[A-Za-z0-9]+)+|[a-z]+=|\[[A-Z_]+\]|\b(?:true|false)\b`)
	for _, p := range toolTextPrompts() {
		for _, word := range technical.FindAllString(placeholder.ReplaceAllString(p.Instructions, ""), -1) {
			if !slices.Contains(tools, word) {
				t.Errorf("%s: %q is for the code to say", p.Key, word)
			}
		}
	}
}

func TestToolTextsText(t *testing.T) {
	const key = PromptToolInventoryLine
	p, _ := LookupTaskPrompt(key)
	standard := DefaultToolText(key, nil)
	if strings.ContainsAny(standard, "{}") || !strings.Contains(standard, toolStockWarehouse) {
		t.Fatalf("default = %q", standard)
	}
	if got := (ToolTexts{PromptToolLookupOrder: "khác"}).Text(key, nil); got != standard {
		t.Errorf("another tool's edit changed it: %q", got)
	}
	if got := (ToolTexts{key: "Kho {kho}: tra dòng {ten_dong}."}).Text(key, map[string]string{"kho": "K1 {ten_dong}"}); got != "Kho K1 {ten_dong}: tra dòng "+p.Placeholders[1].Example+"." {
		t.Errorf("edit = %q", got)
	}
	// The code gained a part after the edit was saved: the bot still reads it.
	if got := (ToolTexts{key: "Chỉ tra {ten_dong}."}).Text(key, nil); got != "Chỉ tra "+p.Placeholders[1].Example+".\nKho hệ thống đang đọc: "+toolStockWarehouse {
		t.Errorf("edit without a part = %q", got)
	}
	if got := DefaultToolText("tool_unknown", nil); got != "" {
		t.Errorf("unknown key = %q", got)
	}
}

// A description sends the reader to another prompt by its title.
func TestToolTextsNameRealPrompts(t *testing.T) {
	var titles []string
	for _, p := range TaskPrompts() {
		titles = append(titles, p.Title)
	}
	named := regexp.MustCompile(`(?:prompt|theo mục) ([^.,]+)[.,]`)
	for _, p := range toolTextPrompts() {
		for _, m := range named.FindAllStringSubmatch(p.Description, -1) {
			if m[1][:1] == strings.ToUpper(m[1][:1]) && !slices.Contains(titles, m[1]) {
				t.Errorf("%s sends the reader to %q", p.Key, m[1])
			}
		}
	}
}

// A rule that stands in the fixed part of another prompt is a tool text of its
// own, and what a company writes there is never read as a template.
func TestToolRulesStandInTheFixedPart(t *testing.T) {
	found := 0
	for _, p := range TaskPrompts() {
		for _, key := range p.ToolRules() {
			found++
			if _, ok := toolPrompts[key]; !ok {
				t.Errorf("%s holds %s, which is no tool text", p.Key, key)
			}
		}
		if text := TaskPromptText("", p.Key); p.Kind != TaskKindTool && strings.Contains(text, "{{"+toolPromptPrefix) {
			t.Errorf("%s reads %s", p.Key, text)
		}
	}
	if found == 0 {
		t.Error("no prompt holds a tool rule")
	}
	p, _ := LookupTaskPrompt(PromptOrderCart)
	vars := withToolRules(t.Context(), "", p, map[string]string{"cart": "2 nón FF800"})
	vars[PromptToolCartRules] = "Chốt giỏ {{cart}} khi khách nói xong."
	if got := ComposeTaskPrompt("Lên đơn.", p.Format, vars); got != "Lên đơn.\n\nChốt giỏ {{cart}} khi khách nói xong.\n\nGIỎ HÀNG CỦA CUỘC CHAT NÀY:\n2 nón FF800" {
		t.Errorf("cart prompt = %q", got)
	}
}
