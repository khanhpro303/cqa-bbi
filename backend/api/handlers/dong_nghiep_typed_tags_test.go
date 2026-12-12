package handlers

import (
	"slices"
	"testing"
)

func TestDongNghiepTypedTagsMatchWholeNamesOrRequestClarification(t *testing.T) {
	directory := map[string]map[string]struct{}{
		"bbi mia mỹ anh":  {"mia": {}},
		"bbi - châu châu": {"chau": {}},
		"mia":             {"short": {}},
		"mia anh":         {"long": {}},
	}
	for _, tc := range []struct {
		name, text string
		want       []string
		rejected   bool
	}{
		{name: "two tags", text: "Chào @Bbi Mia Mỹ Anh và @Bbi - Châu Châu. Hạn 15:00.", want: []string{"bbi mia mỹ anh", "bbi - châu châu"}},
		{name: "exact name", text: "Bbi - Châu Châu", want: []string{"bbi - châu châu"}},
		{name: "name in unrelated text", text: "Nói với Mia về Châu."},
		{name: "partial tag", text: "@Miaa, thông báo khách", rejected: true},
		{name: "one unknown tag", text: "@Mia và @Người khác, thông báo khách", rejected: true},
		{name: "long tag", text: "@Mia Anh, thông báo khách", want: []string{"mia anh"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := exactDongNghiepTypedNames(tc.text, directory)
			if (err != nil) != tc.rejected || !slices.Equal(got, tc.want) {
				t.Fatalf("tags = %v, %v", got, err)
			}
		})
	}
}
