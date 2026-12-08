package workers

import "testing"

func TestExactCloudifyOrderRows(t *testing.T) {
	match := map[string]any{"id": float64(1), "MA_HOA_DON": "DH-01"}
	unrelated := map[string]any{"id": float64(2), "MA_HOA_DON": "DH-010"}
	rows := exactCloudifyOrderRows([]map[string]any{unrelated, match}, " dh-01 ")
	if len(rows) != 1 || rows[0]["id"] != float64(1) {
		t.Fatalf("exact rows = %#v, want the single DH-01 row", rows)
	}
}

func TestExactCloudifyOrderRowsRejectsDuplicates(t *testing.T) {
	rows := exactCloudifyOrderRows([]map[string]any{
		{"id": float64(1), "MA_HOA_DON": "DH-01"},
		{"id": float64(2), "SO_DON_HANG": "dh-01"},
	}, "DH-01")
	if len(rows) != 2 {
		t.Fatalf("exact rows = %#v, want both duplicates so caller rejects ambiguity", rows)
	}
}

func TestCloudifyOrderCodeReadsManyToOne(t *testing.T) {
	row := map[string]any{"MA_HOA_DON": []any{float64(7), " DH-07 "}}
	if got := cloudifyOrderCode(row); got != "DH-07" {
		t.Fatalf("cloudifyOrderCode = %q, want DH-07", got)
	}
}
