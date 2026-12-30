package engine

import (
	"strings"
	"testing"
)

func TestPromotionAdviceUsesSharedRulesAndSafeTierSuffix(t *testing.T) {
	for _, tier := range []string{"public", "private", "unexpected", ""} {
		got := PromotionAdvice("", tier)
		for _, want := range []string{
			"lookup_b2b_promotions",
			"source_states",
			"bỏ trống search",
			"tra lại một lần",
			"giá bán lẻ",
			"bỏ dòng quà 0đ",
			"Không cộng dồn ưu đãi",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("tier %q: advice lacks %q", tier, want)
			}
		}
		if tier == "private" {
			if !strings.Contains(got, DefaultToolText(PromptToolPromotionsStaff, nil)) || strings.Contains(got, DefaultToolText(PromptToolPromotionsPublic, nil)) {
				t.Errorf("private advice has wrong suffix: %q", got)
			}
		} else if !strings.Contains(got, DefaultToolText(PromptToolPromotionsPublic, nil)) || strings.Contains(got, DefaultToolText(PromptToolPromotionsStaff, nil)) {
			t.Errorf("tier %q must use only the public suffix: %q", tier, got)
		}
	}
}

func TestAddPromotionAdviceUsesActualPromptOrInput(t *testing.T) {
	guide := "promotion guide"

	input, prompt := AddPromotionAdvice("question", "system", guide)
	if input != "question" || prompt != "system\n\npromotion guide" {
		t.Fatalf("system prompt path = (%q, %q)", input, prompt)
	}

	input, prompt = AddPromotionAdvice("question", "  ", guide)
	if input != "question\n\npromotion guide" || prompt != "  " {
		t.Fatalf("Langflow default path = (%q, %q)", input, prompt)
	}
}

func TestAddPromotionAdviceIsIdempotentForExactGuide(t *testing.T) {
	guide := "promotion guide"
	for _, tc := range []struct {
		input  string
		prompt string
	}{
		{input: "question\n\npromotion guide", prompt: ""},
		{input: "question", prompt: "system\n\npromotion guide"},
		{input: "question", prompt: "system"},
	} {
		input, prompt := AddPromotionAdvice(tc.input, tc.prompt, guide)
		input, prompt = AddPromotionAdvice(input, prompt, guide)
		if strings.Count(input, guide)+strings.Count(prompt, guide) != 1 {
			t.Errorf("guide duplicated for (%q, %q): (%q, %q)", tc.input, tc.prompt, input, prompt)
		}
	}

	if input, prompt := AddPromotionAdvice("question", "system", "  "); input != "question" || prompt != "system" {
		t.Errorf("blank guide changed fields: (%q, %q)", input, prompt)
	}
}
