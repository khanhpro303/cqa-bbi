package cloudifyorders

import (
	"errors"
	"testing"
)

func TestSplitOrderCode(t *testing.T) {
	for _, tc := range []struct {
		code, parent string
		suffix       uint64
	}{
		{" DH0001 ", "DH0001", 0},
		{"dh0001-2", "DH0001", 2},
		{"ĐHWS1234-10", "ĐHWS1234", 10},
		{code: "CQA-261210-D0AABC"},
		{code: "DH0001-0"},
		{code: "DH0001-2-3"},
	} {
		parent, suffix, ok := SplitOrderCode(tc.code)
		if ok != (tc.parent != "") || (ok && (parent != tc.parent || suffix != tc.suffix)) {
			t.Errorf("SplitOrderCode(%q) = %q, %d, %v", tc.code, parent, suffix, ok)
		}
	}
}

func TestNextSupplementOrderCode(t *testing.T) {
	row := func(code string, id int64, status, approval string) map[string]any {
		return map[string]any{"SO_DON_HANG": code, "KHACH_HANG_ID": []any{id, "Customer"}, "TRANG_THAI": status, "TRANG_THAI_DUYET": approval}
	}
	base := row("DH0001", 62, "1", "2")
	approved := row("DH0001-2", 62, "1", "Đã duyệt")
	pending := row("DH0001-3", 62, "1", "1")
	for _, tc := range []struct {
		name    string
		rows    []map[string]any
		managed bool
		want    string
		wantErr error
	}{
		{name: "first daily order", managed: true, want: "DH0001"},
		{name: "missing explicit family", wantErr: ErrOrderFamilyNotFound},
		{name: "second after the approved base", rows: []map[string]any{base}, want: "DH0001-2"},
		{name: "older orders still pending approval", rows: []map[string]any{base, pending, approved}, want: "DH0001-4"},
		{name: "order without a status", rows: []map[string]any{row("DH0001", 62, "", "")}, managed: true, want: "DH0001-2"},
		{name: "named order was cancelled", rows: []map[string]any{row("DH0001", 62, "3", "1")}, want: "DH0001-2"},
		{name: "cancelled child reserves its suffix", rows: []map[string]any{base, approved, row("DH0001-10", 62, "3", "")}, want: "DH0001-11"},
		{name: "same leading customer with different ERP ID", rows: []map[string]any{approved, row("DH0001-3", 63, "1", "2")}, wantErr: ErrOrderFamilyNotFound},
		{name: "another order family is excluded", rows: []map[string]any{base, row("DH00010-8", 84, "1", "1")}, want: "DH0001-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := nextSupplementOrderCode(tc.rows, 62, "DH0001", tc.managed)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %q, %v; want %q, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
	if _, err := nextSupplementOrderCode([]map[string]any{approved, approved}, 62, "DH0001", true); err == nil {
		t.Fatal("two orders with one code allowed another child")
	}
}
