package pkg

import (
	"encoding/json"
	"testing"
)

func TestPurchaseProgressCountsOnlyActiveUnreceivedLines(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		want      bool
	}{
		{"documented unstarted", `{"TRANG_THAI":"Chưa thực hiện","SL_DAT":2,"CON_LAI":null,"SO_LUONG_NHAP":null,"DA_GIAO":null}`, true},
		{"documented received", `{"TRANG_THAI":"Chưa thực hiện","SL_DAT":2,"CON_LAI":0,"SO_LUONG_NHAP":2}`, false},
		{"partial", `{"TRANG_THAI":"Đang thực hiện","SL_DAT":2,"SO_LUONG_NHAP":1,"CON_LAI":1}`, true},
		{"no remaining quantity", `{"TRANG_THAI":"Đang thực hiện","SL_DAT":2,"SO_LUONG_NHAP":1}`, false},
		{"fully received despite remainder", `{"TRANG_THAI":"Đang thực hiện","SL_DAT":2,"SO_LUONG_NHAP":2,"CON_LAI":1}`, false},
		{"cancelled", `{"TRANG_THAI":"Đã hủy","SL_DAT":2,"CON_LAI":2}`, false},
		{"completed", `{"TRANG_THAI":"Đã thực hiện","SL_DAT":2,"CON_LAI":2}`, false},
		{"unknown", `{"TRANG_THAI":"Lạ","SL_DAT":2,"CON_LAI":2}`, false},
		{"missing order quantity", `{"TRANG_THAI":"Chưa thực hiện","CON_LAI":2}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var row cloudifyPurchaseProgressLine
			if err := json.Unmarshal([]byte(tc.row), &row); err != nil || row.hasIncomingPlan() != tc.want {
				t.Errorf("hasIncomingPlan = %t, want %t, error %v", row.hasIncomingPlan(), tc.want, err)
			}
		})
	}
}
