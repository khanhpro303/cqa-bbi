package customercode

import (
	"slices"
	"testing"
)

func TestMatchText(t *testing.T) {
	codes := []string{"S052", "S052 - Đen Helmets", "S0520", "S062_1 - Tài Đạt", "S062_2 - Tài Đạt", "KH-001", "12345"}
	for text, want := range map[string][]int{
		"s052 tra tien": {0, 1},
		"S0520":         {2},
		"S062":          {3, 4},
		"S062_1":        {3},
		"kh 001":        {5},
		"KH001":         {5},
		"12345":         nil,
		"":              nil,
	} {
		if got := MatchText(text, codes); !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}
