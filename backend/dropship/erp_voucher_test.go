package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestCreateVoucherUsesVerifiedBBIAccounting(t *testing.T) {
	tests := []struct {
		name, kind, endpoint, detailKey, debit, credit, bank string
	}{
		{"cash expense", "expense", "/rest_api/private/phieuchiquy/create", "QUY_CHI_TIEN_CHI_TIET", "131", "11112", ""},
		{"bank receipt", "receipt", "/rest_api/private/phieuthunganhang/create", "NGAN_HANG_THU_TIEN_CHI_TIET", "1121", "131", "19001234"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			var got map[string]any
			server := voucherTestServer(t, func(r *http.Request, body map[string]any) any {
				gotPath, got = r.URL.Path, body
				return map[string]any{"id": "account.ex.phieu.thu.chi,15905"}
			})
			defer server.Close()
			gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
			input := voucherInput{Kind: tc.kind, Number: "CQA-DS-17", Memo: "CQA dropship REF-17", Date: "2026-12-13", CustomerCode: "DL01", BankAccount: tc.bank, Amount: 48500}
			id, err := gateway.CreateVoucher(t.Context(), input)
			if err != nil || id != 15905 {
				t.Fatalf("CreateVoucher() = %d, %v", id, err)
			}
			if gotPath != tc.endpoint || got["TRANG_THAI_GHI_SO"] != "chua_ghi_so" || got["MA_DOI_TUONG"] != "DL01" || got["SO_CHUNG_TU"] != "CQA-DS-17" {
				t.Fatalf("unexpected create request %s: %#v", gotPath, got)
			}
			if tc.kind == "expense" && got["LY_DO_CHI"] != "CHI_KHAC" {
				t.Fatalf("wrong expense reason: %#v", got)
			}
			if tc.kind == "receipt" && (got["LY_DO_THU"] != "35" || got["NOP_VAO_TAI_KHOAN"] != tc.bank) {
				t.Fatalf("wrong receipt header: %#v", got)
			}
			lines, ok := got[tc.detailKey].([]any)
			if !ok || len(lines) != 1 {
				t.Fatalf("missing detail line: %#v", got[tc.detailKey])
			}
			line := lines[0].(map[string]any)
			if line["TK_NO"] != tc.debit || line["TK_CO"] != tc.credit || line["DOI_TUONG"] != "DL01" || line["SO_TIEN"] != float64(48500) {
				t.Fatalf("wrong accounting line: %#v", line)
			}
		})
	}
}

func TestFindVoucherVerifiesHeaderDealerAndAccountingLines(t *testing.T) {
	tests := []struct {
		name, kind, number, actualNumber, memo, state string
		lookupID, recordID                            int64
		voucherType                                   any
		debit, credit                                 string
		posted                                        bool
	}{
		{"expense by id", "expense", "PC03757", "PC03757", "CQA dropship REF-1", "da_ghi_so", 15905, 15905, "1020", "131", "11112", true},
		{"receipt by exact memo when ERP replaces number", "receipt", "CQA-NT-2", "NTTK09999", "CQA dropship REF-2", "chua_ghi_so", 0, 16001, []any{float64(199), "1502 - Thu ngân hàng"}, "1121", "131", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := voucherORMServer(t, tc.recordID, tc.actualNumber, tc.memo, tc.state, tc.voucherType, tc.debit, tc.credit, false)
			defer server.Close()
			gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
			proof, found, err := gateway.FindVoucher(t.Context(), voucherInput{
				Kind: tc.kind, Number: tc.number, Memo: tc.memo, Date: "2026-12-13", CustomerCode: "DL01", BankAccount: "19001234", Amount: 48500,
			}, tc.lookupID)
			if err != nil || !found {
				t.Fatalf("FindVoucher() found=%v error=%v", found, err)
			}
			if proof.ID != tc.recordID || proof.Number != tc.actualNumber || proof.Posted != tc.posted {
				t.Fatalf("FindVoucher() proof=%+v", proof)
			}
		})
	}
}

func TestFindVoucherRejectsWrongAccountingAndDealer(t *testing.T) {
	input := voucherInput{Kind: "expense", Number: "PC03757", Memo: "CQA dropship REF-1", Date: "2026-12-13", CustomerCode: "DL01", Amount: 48500}
	for _, tc := range []struct {
		name         string
		credit       string
		wrongPartner bool
	}{
		{"wrong credit account", "1111", false},
		{"wrong dealer", "11112", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := voucherORMServer(t, 15905, input.Number, input.Memo, "da_ghi_so", "1020", "131", tc.credit, tc.wrongPartner)
			defer server.Close()
			gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
			if _, found, err := gateway.FindVoucher(t.Context(), input, 15905); found || !errors.Is(err, errVoucherUnverified) {
				t.Fatalf("mismatch accepted: found=%v error=%v", found, err)
			}
		})
	}
}

func TestPostVoucherSubmitsVerifiedDraftOnce(t *testing.T) {
	server := voucherORMServer(t, 15905, "PC03757", "CQA dropship REF-1", "chua_ghi_so", "1020", "131", "11112", false)
	defer server.Close()
	gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
	input := sampleExpenseInput()
	draft, found, err := gateway.FindVoucher(t.Context(), input, 15905)
	if err != nil || !found || draft.Posted {
		t.Fatalf("FindVoucher() draft = %+v, found = %v, error = %v", draft, found, err)
	}
	if err := gateway.PostVoucher(t.Context(), input, draft); err != nil {
		t.Fatalf("PostVoucher() error = %v", err)
	}
	posted, found, err := gateway.FindVoucher(t.Context(), input, draft.ID)
	if err != nil || !found || !posted.Posted {
		t.Fatalf("FindVoucher() posted = %+v, found = %v, error = %v", posted, found, err)
	}
}

func TestPostVoucherRejectsUnverifiedDraft(t *testing.T) {
	gateway := &cloudifyVoucherGateway{}
	input := sampleExpenseInput()
	tests := map[string]voucherProof{
		"unverified":       {ID: 15905},
		"wrong input":      {ID: 15905, verifiedInput: voucherInput{Kind: "receipt"}, verifiedBy: gateway},
		"wrong connection": {ID: 15905, verifiedInput: input, verifiedBy: &cloudifyVoucherGateway{}},
		"already posted":   {ID: 15905, Posted: true, verifiedInput: input, verifiedBy: gateway},
	}
	for name, draft := range tests {
		t.Run(name, func(t *testing.T) {
			if err := gateway.PostVoucher(t.Context(), input, draft); !errors.Is(err, errVoucherWriteNotSent) {
				t.Fatalf("PostVoucher() error = %v", err)
			}
		})
	}
}

func TestVoucherWritesDoNotReplayRedirects(t *testing.T) {
	for _, kind := range []string{"create", "post"} {
		t.Run(kind, func(t *testing.T) {
			var writes, redirects atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/web/session/authenticate":
					writeRPC(w, map[string]any{"uid": 1, "session_id": "fixture"})
				case "/rest_api/private/phieuchiquy/create", "/web/dataset/call_kw/" + voucherModel + "/action_ghi_so":
					writes.Add(1)
					http.Redirect(w, r, "/unexpected-redirect", http.StatusTemporaryRedirect)
				default:
					redirects.Add(1)
					http.Error(w, "unexpected request", http.StatusNotFound)
				}
			}))
			defer server.Close()
			gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
			input := sampleExpenseInput()
			var err error
			if kind == "create" {
				_, err = gateway.CreateVoucher(t.Context(), input)
			} else {
				err = gateway.PostVoucher(t.Context(), input, voucherProof{ID: 15905, verifiedInput: input, verifiedBy: gateway})
			}
			if err == nil || errors.Is(err, errVoucherWriteNotSent) || writes.Load() != 1 || redirects.Load() != 0 {
				t.Fatalf("writes = %d, redirected = %d, error = %v", writes.Load(), redirects.Load(), err)
			}
		})
	}
}

func TestVoucherWritesRecognizeCancelledContextBeforeSend(t *testing.T) {
	gateway := &cloudifyVoucherGateway{client: voucherTestClient("http://unused.invalid")}
	input := sampleExpenseInput()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := gateway.CreateVoucher(ctx, input); !errors.Is(err, errVoucherWriteNotSent) {
		t.Fatalf("CreateVoucher() error = %v", err)
	}
	draft := voucherProof{ID: 15905, verifiedInput: input, verifiedBy: gateway}
	if err := gateway.PostVoucher(ctx, input, draft); !errors.Is(err, errVoucherWriteNotSent) {
		t.Fatalf("PostVoucher() error = %v", err)
	}
}

func TestVoucherSessionsAreIsolatedByScopeAndCredentials(t *testing.T) {
	var authentications atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/session/authenticate" {
			session := jsonNumber(int64(authentications.Add(1)))
			writeRPC(w, map[string]any{"uid": 1, "session_id": session})
			return
		}
		writeRPC(w, true)
	}))
	defer server.Close()
	for _, step := range []struct {
		scope, credential string
		wantAuth          int32
	}{
		{"", "fixture", 1},
		{"dropship:tenant-a", "fixture", 2},
		{"dropship:tenant-a", "fixture", 2},
		{"dropship:tenant-b", "fixture", 3},
		{"dropship:tenant-a", "replacement", 4},
	} {
		client := voucherTestClient(server.URL)
		client.SessionScope = step.scope
		client.Password = step.credential
		if _, err := client.CallKW(t.Context(), voucherModel, "read", nil, nil); err != nil {
			t.Fatalf("Cloudify read: %v", err)
		}
		if got := authentications.Load(); got != step.wantAuth {
			t.Fatalf("authentications = %d, want %d", got, step.wantAuth)
		}
	}
}

func sampleExpenseInput() voucherInput {
	return voucherInput{Kind: "expense", Number: "PC03757", Memo: "CQA dropship REF-1", Date: "2026-12-13", CustomerCode: "DL01", Amount: 48500}
}

func TestFindReceiptRequiresExactBankAccount(t *testing.T) {
	server := voucherORMServer(t, 16001, "NTTK09999", "CQA dropship REF-2", "chua_ghi_so", "1502", "1121", "131", false)
	defer server.Close()
	gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
	input := voucherInput{Kind: "receipt", Number: "NTTK09999", Memo: "CQA dropship REF-2", Date: "2026-12-13", CustomerCode: "DL01", BankAccount: "another-account", Amount: 48500}
	if _, found, err := gateway.FindVoucher(t.Context(), input, 16001); found || !errors.Is(err, errVoucherUnverified) {
		t.Fatalf("wrong bank accepted: found=%v error=%v", found, err)
	}
}

func TestTrustedCloudifyHostGate(t *testing.T) {
	for host, want := range map[string]bool{
		"https://bbiapi.cloudify.vn": true, "https://bbi.cloudify.vn/": true,
		"http://bbiapi.cloudify.vn": false, "https://bbiapi.cloudify.vn.evil.test": false,
		"https://other.cloudify.vn": true, "https://cloudify.vn": false,
		"https://bbiapi.cloudify.vn:8443": false, "https://user@bbiapi.cloudify.vn": false,
		"https://bbiapi.cloudify.vn/path": false, "https://bbiapi.cloudify.vn/?next=evil": false,
	} {
		if got := isTrustedCloudifyHost(host); got != want {
			t.Errorf("isTrustedCloudifyHost(%q)=%v want %v", host, got, want)
		}
	}
}

func voucherTestClient(baseURL string) *pkg.CloudifyClient {
	return &pkg.CloudifyClient{BaseURL: baseURL, DB: "fixture", Login: "fixture", Password: "fixture"}
}

func voucherTestServer(t *testing.T, create func(*http.Request, map[string]any) any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/web/session/authenticate" {
			w.Header().Add("Set-Cookie", "session_id=fixture")
			writeRPC(w, map[string]any{"uid": 1, "session_id": "fixture"})
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(create(r, body))
	}))
}

func voucherORMServer(t *testing.T, id int64, number, memo, state string, voucherType any, debit, credit string, wrongPartner bool) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	currentState := state
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/web/session/authenticate" {
			w.Header().Add("Set-Cookie", "session_id=fixture")
			writeRPC(w, map[string]any{"uid": 1, "session_id": "fixture"})
			return
		}
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi/fields_get"):
			writeRPC(w, map[string]any{
				"SO_CHUNG_TU": map[string]any{"type": "char"}, "DIEN_GIAI": map[string]any{"type": "char"},
				"state": map[string]any{"type": "selection"}, "LOAI_CHUNG_TU": map[string]any{"type": "selection"},
				"NGAY_HACH_TOAN": map[string]any{"type": "date"}, "NGAY_CHUNG_TU": map[string]any{"type": "date"},
				"currency_id": map[string]any{"type": "many2one", "relation": "res.currency"}, "TY_GIA": map[string]any{"type": "float"},
				"TAI_KHOAN_NOP_ID":                  map[string]any{"type": "many2one", "relation": "danh.muc.tai.khoan.ngan.hang"},
				"DOI_TUONG_ID":                      map[string]any{"type": "many2one", "relation": "res.partner"},
				"ACCOUNT_EX_PHIEU_THU_CHI_TIET_IDS": map[string]any{"type": "one2many", "relation": "account.ex.phieu.thu.chi.detail"},
			})
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi/search_read"):
			writeRPC(w, []map[string]any{{"id": "account.ex.phieu.thu.chi," + jsonNumber(id), "SO_CHUNG_TU": number, "DIEN_GIAI": memo}})
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi/read"):
			writeRPC(w, []map[string]any{{
				"id": "account.ex.phieu.thu.chi," + jsonNumber(id), "SO_CHUNG_TU": number, "DIEN_GIAI": memo,
				"state": currentState, "LOAI_CHUNG_TU": voucherType, "NGAY_HACH_TOAN": "2026-12-13 00:00:00", "NGAY_CHUNG_TU": "2026-12-13",
				"currency_id": []any{float64(24), "VND"}, "TY_GIA": float64(1), "TAI_KHOAN_NOP_ID": []any{float64(2), "BBI VCB"},
				"DOI_TUONG_ID": []any{float64(77), "DL01 - Đại lý"}, "ACCOUNT_EX_PHIEU_THU_CHI_TIET_IDS": []any{float64(501)},
			}})
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi/action_ghi_so"):
			var request struct {
				Params struct {
					Args [][]int64 `json:"args"`
				} `json:"params"`
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Params.Args) != 1 || len(request.Params.Args[0]) != 1 || request.Params.Args[0][0] != id {
				t.Fatalf("invalid action_ghi_so request")
			}
			currentState = "da_ghi_so"
			writeRPC(w, true)
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi.detail/fields_get"):
			writeRPC(w, map[string]any{
				"TK_NO_ID": map[string]any{"type": "many2one"}, "TK_CO_ID": map[string]any{"type": "many2one"}, "TK_CO_PC_ID": map[string]any{"type": "many2one"},
				"SO_TIEN": map[string]any{"type": "float"}, "DOI_TUONG_ID": map[string]any{"type": "many2one", "relation": "res.partner"},
				"PHIEU_THU_CHI_ID": map[string]any{"type": "many2one", "relation": voucherModel},
			})
		case strings.HasSuffix(path, "/account.ex.phieu.thu.chi.detail/read"):
			partner := float64(77)
			if wrongPartner {
				partner = 78
			}
			line := map[string]any{"id": 501, "TK_NO_ID": []any{1, debit}, "SO_TIEN": 48500, "DOI_TUONG_ID": []any{partner, "DL01"}, "PHIEU_THU_CHI_ID": []any{float64(id), number}}
			if debit == "131" {
				line["TK_CO_PC_ID"], line["TK_CO_ID"] = []any{2, credit}, false
			} else {
				line["TK_CO_ID"], line["TK_CO_PC_ID"] = []any{2, credit}, false
			}
			writeRPC(w, []map[string]any{line})
		case strings.HasSuffix(path, "/danh.muc.tai.khoan.ngan.hang/read"):
			writeRPC(w, []map[string]any{{"id": 2, "SO_TAI_KHOAN": "19001234"}})
		case strings.HasSuffix(path, "/res.partner/fields_get"):
			writeRPC(w, map[string]any{"MA": map[string]any{"type": "char"}, "MA_KHACH_HANG": map[string]any{"type": "char"}})
		case strings.HasSuffix(path, "/res.partner/read"):
			writeRPC(w, []map[string]any{{"id": 77, "MA": "DL01", "MA_KHACH_HANG": "DL01"}})
		default:
			http.Error(w, "unexpected "+path, http.StatusNotFound)
		}
	}))
}

func writeRPC(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
}

func jsonNumber(value int64) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestSameVoucherNumberCannotClaimAnUnrelatedMemo(t *testing.T) {
	input := sampleExpenseInput()
	server := voucherORMServer(t, 15905, input.Number, "A different entry", "chua_ghi_so", "1020", "131", "11112", false)
	defer server.Close()
	gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL)}
	for _, id := range []int64{0, 15905} {
		if _, found, err := gateway.FindVoucher(t.Context(), input, id); found || !errors.Is(err, errVoucherUnverified) {
			t.Fatalf("lookup %d accepted a different memo: found=%v error=%v", id, found, err)
		}
	}
}
