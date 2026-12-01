package conversationturn

import "testing"

func TestWait(t *testing.T) {
	for _, c := range []struct {
		text       string
		continuing bool
		want       int64
	}{
		{"Bên mình còn mẫu này không?", false, ShortWait.Milliseconds()},
		{"Em gửi danh sách như sau:", false, ContinuationWait.Milliseconds()},
		{"Tất cả còn nguyên hộp", true, ContinuationWait.Milliseconds()},
		{"Cho em nói chuyện với nhân viên", true, 0},
		{"Nhân viên đã báo em rồi", false, ShortWait.Milliseconds()},
	} {
		if got := Wait(c.text, c.continuing).Milliseconds(); got != c.want {
			t.Errorf("Wait(%q, %v) = %dms, want %dms", c.text, c.continuing, got, c.want)
		}
	}
}
