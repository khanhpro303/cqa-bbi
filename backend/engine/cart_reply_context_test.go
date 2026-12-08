package engine

import "testing"

func TestCartReplyModelOnlyInheritsShortAnswers(t *testing.T) {
	for _, tt := range []struct {
		text, question, want string
	}{
		{"màu đen ạ", "10c E71 màu nào í?", "E71"},
		{"10 cái ạ", "Kính E71 bao nhiêu cái?", "E71"},
		{"tinted", "Kính FF901 màu nào?", "FF901"},
		{"màu đen ạ", "Kính E71 hay FF901, màu nào?", ""},
		{"màu đen ạ", "Chị mới gửi lại kính FF901 màu đỏ", ""},
		{"màu đen ạ\nthêm một kính", "10c E71 màu nào í?", ""},
		{"FF901 đen", "10c E71 màu nào í?", ""},
		{"màu đen, thêm một kính", "10c E71 màu nào í?", ""},
	} {
		if got := CartReplyModel(tt.text, nil, tt.question); got != tt.want {
			t.Errorf("%q after %q = %q, want %q", tt.text, tt.question, got, tt.want)
		}
	}
}
