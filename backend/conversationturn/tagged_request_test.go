package conversationturn

import "testing"

func TestTaggedHumanRequested(t *testing.T) {
	for _, test := range []struct {
		text string
		want bool
	}{
		{"Cho em gặp @Lan", true},
		{"Bibi ơi, cho em gặp chị [@12345]", true},
		{"Bibi ơi em muốn nói chuyện với anh @Hậu", true},
		{"Gặp @Lan được không?", true},
		{"Bibi ơi, cho em gặp nhân viên @Lan", true},
		{"Chuyển cho @Lan giúp em", true},
		{"Em đã gặp @Lan sáng nay", false},
		{"@Lan kiểm tra giúp em", false},
		{"@Lan", false},
		{"Cho em gặp Lan", false},
		{"Mai @Lan gửi hàng, em đã gặp @Hậu", false},
	} {
		if got := TaggedHumanRequested(test.text); got != test.want {
			t.Errorf("TaggedHumanRequested(%q) = %t, want %t", test.text, got, test.want)
		}
	}
}
