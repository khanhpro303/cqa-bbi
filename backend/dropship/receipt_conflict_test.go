package dropship

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestReceiptConflictChecksManualReceiptsWithoutTransferReference(t *testing.T) {
	const bankNumber = "19001234"
	for _, tc := range []struct {
		name string
		rows []map[string]any
		bank any
		want bool
		fail bool
	}{
		{"matching manual receipt", []map[string]any{{"id": 92, "TAI_KHOAN_NOP_ID": []any{17, "Bank"}}}, bankNumber, true, false},
		{"different account", []map[string]any{{"id": 92, "TAI_KHOAN_NOP_ID": []any{17, "Bank"}}}, "80005678", false, false},
		{"no external receipt", []map[string]any{}, nil, false, false},
		{"unreadable response", nil, nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := voucherTestServer(t, func(r *http.Request, body map[string]any) any {
				switch {
				case strings.HasSuffix(r.URL.Path, "/fields_get"):
					return map[string]any{"result": map[string]any{
						"DOI_TUONG_ID":     map[string]any{"type": "many2one"},
						"TAI_KHOAN_NOP_ID": map[string]any{"type": "many2one"},
						"NGAY_HACH_TOAN":   map[string]any{"type": "date"},
						"x_fixture_branch": map[string]any{"type": "many2one"},
					}}
				case strings.HasSuffix(r.URL.Path, "/search_read"):
					payload, _ := json.Marshal(body["params"])
					for _, required := range []string{`["DOI_TUONG_ID","=",11]`, `["id","!=",91]`, `["x_fixture_branch","=",7]`, `["NGAY_HACH_TOAN","\u003e=","2026-12-13"]`} {
						if !strings.Contains(string(payload), required) {
							t.Errorf("receipt search missing %s in %s", required, payload)
						}
					}
					return map[string]any{"result": tc.rows}
				case strings.HasSuffix(r.URL.Path, "/danh.muc.tai.khoan.ngan.hang/read"):
					return map[string]any{"result": []map[string]any{{"id": 17, "SO_TAI_KHOAN": tc.bank}}}
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					return map[string]any{"result": nil}
				}
			})
			defer server.Close()
			g := &cloudifyVoucherGateway{client: voucherTestClient(server.URL), scope: accountingScope{field: "x_fixture_branch", branchID: 7}}
			input := voucherInput{Kind: "receipt", Number: "NTDS-91", Memo: "CQA receipt", Date: "2026-12-13", CustomerCode: "DL01", BankAccount: bankNumber, Amount: 48500}
			expense := voucherProof{ID: 90, PartnerID: 11, Posted: true, verifiedBy: g}
			got, err := g.ReceiptConflict(t.Context(), input, expense, 91, nil)
			if got != tc.want || (err != nil) != tc.fail {
				t.Fatalf("conflict=%v, err=%v, want conflict=%v, failure=%v", got, err, tc.want, tc.fail)
			}
		})
	}
}
