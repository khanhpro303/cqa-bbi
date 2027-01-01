package engine

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

// A long message is agreed to by its start and its end: both are the
// message's own words, and what is left out is counted.
func TestCustomerMessageLongText(t *testing.T) {
	text := "Dạ em gửi anh 😀 tiêu chuẩn mũ. " + strings.Repeat("Mũ đạt chuẩn va đập 😀. ", 90) + "Anh cần gì cứ nhắn em ạ."
	runes := []rune(text)
	for _, room := range []int{500, 900, 1500} {
		got := CustomerMessageLongText("", text, room)
		if size := len(utf16.Encode([]rune(got))); size > room || size < room-150 {
			t.Errorf("%d units in a room of %d", size, room)
		}
		head, rest, _ := strings.Cut(got, "\n\n[… lược ")
		left, end, _ := strings.Cut(rest, " ký tự …]\n\n")
		_, start, _ := strings.Cut(head, "\n\n")
		n, err := strconv.Atoi(left)
		if err != nil || !strings.HasPrefix(text, start+" ") || !strings.HasSuffix(text, " "+end) || !strings.HasPrefix(head, "📄 Tin dài "+strconv.Itoa(len(runes))+" ký tự") {
			t.Fatalf("room %d: %s", room, got)
		}
		if shown := len([]rune(start)) + len([]rune(end)); shown+n > len(runes) || shown+n < len(runes)-4 {
			t.Errorf("room %d: %d shown and %d left out of %d", room, shown, n, len(runes))
		}
		if len([]rune(start)) < 200 {
			t.Errorf("room %d: the start is only %q", room, start)
		}
	}
	if got := CustomerMessageLongText("", text, 300); got != "" {
		t.Errorf("too little of it shows: %s", got)
	}
}
