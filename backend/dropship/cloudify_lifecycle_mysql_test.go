package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const fixtureBranch = "BBI fixture"
const fixtureBank = "19001234"

func TestCloudifyCashExpenseAndBankReceiptMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipShipment{}, &models.DropshipShipmentEvent{}, &models.DropshipVoucherJob{}, &models.DropshipDocument{}, &models.DropshipNotice{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}

	tenant, today := uuid.NewString(), pkg.ToVN(time.Now())
	if err := db.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: dropshipAccountingSettingKey,
		ValuePlain: `{"enabled":true,"branch_field":"branch_id","branch_id":7}`}).Error; err != nil {
		t.Fatal(err)
	}
	server := newCloudifyLedgerFixture(t)
	gateway := &cloudifyVoucherGateway{client: voucherTestClient(server.URL),
		scope: accountingScope{Branch: fixtureBranch, Fingerprint: "fixture", field: "branch_id", branchID: 7}}
	service := New(db, "")
	open := func(context.Context, models.DropshipShipment) (voucherGateway, error) { return gateway, nil }
	movement := func(ctx context.Context, row models.DropshipShipment, job models.DropshipVoucherJob, proof voucherProof) (int64, error) {
		date, err := time.Parse(voucherDateLayout, job.Date)
		if err != nil {
			return 0, err
		}
		return customerdebt.VerifyPostedExpense(ctx, gateway.client, row.AccountingBranch, customerdebt.ExpenseMovementQuery{
			CustomerCode: row.CustomerCode, ExpenseRef: proof.Number, ExpenseID: proof.ID, From: date,
		}, today)
	}

	for _, ref := range []string{"TX-001", "TX-002"} {
		row := models.DropshipShipment{
			ID: uuid.NewString(), TenantID: tenant, RequestID: uuid.NewString(), ConnectionID: uuid.NewString(),
			ClientRef: "DS" + uuid.NewString()[:20], OrderReference: "ORDER-" + ref, CarrierCode: "CARRIER-" + ref,
			Provider: "ghn", Origin: "cqa", State: "created", DebtState: "expense_queued", CustomerCode: "DL01",
			AccountingScope: "fixture", AccountingBranch: fixtureBranch,
		}
		account := cloudifyorders.PaymentAccount{AccountNo: fixtureBank, BankBIN: "970422"}
		expense := newVoucherJob(row, "expense", 4024, today, account, "")
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&expense).Error; err != nil {
			t.Fatal(err)
		}
		step := func(kind string) {
			t.Helper()
			var job models.DropshipVoucherJob
			if err := db.Where("shipment_id = ? AND kind = ?", row.ID, kind).Take(&job).Error; err != nil {
				t.Fatal(err)
			}
			if err := service.advanceAccounting(t.Context(), job, open, movement); err != nil {
				t.Fatal(err)
			}
		}
		current := func() models.DropshipShipment {
			t.Helper()
			got, err := service.shipment(t.Context(), tenant, row.ID)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		count := func(model any, kind string) int64 {
			t.Helper()
			var n int64
			if err := db.Model(model).Where("shipment_id = ? AND kind = ?", row.ID, kind).Count(&n).Error; err != nil {
				t.Fatal(err)
			}
			return n
		}

		payment := PaymentInput{Reference: ref, Amount: 4024, AccountSuffix: "1234", Date: today.Format(voucherDateLayout)}
		if err := service.MarkPaid(t.Context(), tenant, "test", row.ID, payment); !errors.Is(err, errState) {
			t.Fatalf("accepted payment before expense verification: %v", err)
		}
		for i := 0; i < 3; i++ {
			step("expense")
			if count(&models.DropshipNotice{}, "debt_text") != 0 || count(&models.DropshipVoucherJob{}, "receipt") != 0 {
				t.Fatal("queued a debt notice or receipt before reading the ledger")
			}
		}
		step("expense")
		if got := current(); got.DebtState != "qr_queued" || got.DebtAmount != 4024 || got.ExpenseRef == nil ||
			count(&models.DropshipNotice{}, "debt_text") != 1 || count(&models.DropshipVoucherJob{}, "receipt") != 0 {
			t.Fatalf("expected one notice for verified debt, got state=%s amount=%d", got.DebtState, got.DebtAmount)
		}
		for i := 0; i < 2; i++ {
			if err := service.MarkPaid(t.Context(), tenant, "test", row.ID, payment); err != nil {
				t.Fatal(err)
			}
		}
		if count(&models.DropshipVoucherJob{}, "receipt") != 1 {
			t.Fatal("duplicate confirmation queued multiple receipts")
		}
		for i := 0; i < 3; i++ {
			step("receipt")
		}
		if got := current(); got.DebtState != "paid" || got.ReceiptRef == nil {
			t.Fatalf("receipt %s needs posted proof, got %s", ref, got.DebtState)
		}
	}
}

type fixtureVoucher struct {
	id            int64
	number, memo  string
	date, kind    string
	debit, credit string
	posted        bool
}

func newCloudifyLedgerFixture(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	vouchers := make(map[int64]*fixtureVoucher)
	header := map[string]cloudifyField{
		"SO_CHUNG_TU": {Type: "char"}, "DIEN_GIAI": {Type: "char"}, "state": {Type: "selection"},
		"LOAI_CHUNG_TU": {Type: "selection"}, "NGAY_HACH_TOAN": {Type: "date"}, "NGAY_CHUNG_TU": {Type: "date"},
		"currency_id": {Type: "many2one"}, "TY_GIA": {Type: "float"}, "branch_id": {Type: "many2one", Relation: "fixture.branch"},
		"TAI_KHOAN_NOP_ID": {Type: "many2one"}, "DOI_TUONG_ID": {Type: "many2one", Relation: "res.partner"},
		"ACCOUNT_EX_PHIEU_THU_CHI_TIET_IDS": {Type: "one2many", Relation: "fixture.line"},
	}
	rpc := func(result any) any { return map[string]any{"result": result} }
	server := voucherTestServer(t, func(r *http.Request, body map[string]any) any {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.Path
		if strings.HasSuffix(path, "/create") {
			kind, key, debit, credit := "1020", "QUY_CHI_TIEN_CHI_TIET", "131", "11112"
			if strings.HasSuffix(path, "/phieuthunganhang/create") {
				kind, key, debit, credit = "1502", "NGAN_HANG_THU_TIEN_CHI_TIET", "1121", "131"
				if body["NOP_VAO_TAI_KHOAN"] != fixtureBank {
					t.Error("receipt uses the wrong account")
				}
			}
			number, memo, date := exactString(body["SO_CHUNG_TU"]), exactString(body["DIEN_GIAI"]), exactString(body["NGAY_HACH_TOAN"])
			for _, v := range vouchers {
				if v.number == number {
					t.Errorf("duplicate draft create for %s", number)
				}
			}
			lines, _ := body[key].([]any)
			if len(lines) != 1 {
				t.Errorf("create missing a single accounting line: %s", path)
				return nil
			}
			line, _ := lines[0].(map[string]any)
			if line["TK_NO"] != debit || line["TK_CO"] != credit || line["DOI_TUONG"] != "DL01" || line["SO_TIEN"] != float64(4024) ||
				body["TRANG_THAI_GHI_SO"] != "chua_ghi_so" || body["MA_DOI_TUONG"] != "DL01" || memo == "" || body["NGAY_CHUNG_TU"] != date {
				t.Errorf("incorrect cash/bank draft: %#v", body)
			}
			id := int64(len(vouchers) + 1)
			vouchers[id] = &fixtureVoucher{id: id, number: number, memo: memo, date: date, kind: kind, debit: debit, credit: credit}
			return map[string]any{"id": id}
		}
		params, _ := body["params"].(map[string]any)
		args, _ := params["args"].([]any)
		var id int64
		if len(args) == 1 {
			if ids, ok := args[0].([]any); ok && len(ids) == 1 {
				id = recordID(ids[0])
			}
		}
		switch {
		case strings.HasSuffix(path, "/ct_cong_no_phai_thu/search"):
			if r.Method != http.MethodGet || body["DS_KHACH_HANG"] != "DL01" || body["CHI_NHANH"] != fixtureBranch || body["SO_TAI_KHOAN"] != "131" {
				t.Errorf("incorrect receivables scope: %#v", body)
			}
			rows := make([]map[string]any, 0)
			for _, v := range vouchers {
				if v.kind == "1020" && v.posted {
					rows = append(rows, map[string]any{"DOI_TUONG_ID": 77, "MA_KHACH_HANG": "DL01", "NGAY_HACH_TOAN": v.date,
						"SO_CHUNG_TU": v.number, "TK_CO_ID": "131", "TK_DOI_UNG": "11112", "NO_SO_PHAT_SINH": 4024,
						"CO_SO_PHAT_SINH": 0, "ID_GOC": v.id, "MODEL_GOC": voucherModel})
				}
			}
			return map[string]any{"code": 200, "success": true, "count": len(rows), "data": rows}
		case strings.HasSuffix(path, "/"+voucherModel+"/fields_get"):
			return rpc(header)
		case strings.HasSuffix(path, "/"+voucherModel+"/default_get"):
			return rpc(map[string]any{"branch_id": 7})
		case strings.HasSuffix(path, "/fixture.branch/read"):
			return rpc([]map[string]any{{"id": 7, "display_name": fixtureBranch}})
		case strings.HasSuffix(path, "/"+voucherModel+"/search_read"):
			rows := make([]map[string]any, 0)
			domain, _ := json.Marshal(args)
			if strings.Contains(string(domain), "TAI_KHOAN_NOP_ID") {
				for _, v := range vouchers {
					if v.kind == "1502" && !strings.Contains(string(domain), "[\"id\",\"!=\","+jsonNumber(v.id)+"]") {
						rows = append(rows, map[string]any{"id": v.id, "TAI_KHOAN_NOP_ID": []any{2, "Fixture bank"}})
					}
				}
			} else {
				for _, v := range vouchers {
					if strings.Contains(string(domain), v.number) || strings.Contains(string(domain), v.memo) {
						rows = append(rows, map[string]any{"id": v.id, "SO_CHUNG_TU": v.number, "DIEN_GIAI": v.memo})
					}
				}
			}
			return rpc(rows)
		case strings.HasSuffix(path, "/"+voucherModel+"/read"):
			v := vouchers[id]
			if v == nil {
				return rpc([]any{})
			}
			state := "chua_ghi_so"
			if v.posted {
				state = "da_ghi_so"
			}
			return rpc([]map[string]any{{"id": id, "SO_CHUNG_TU": v.number, "DIEN_GIAI": v.memo, "state": state, "LOAI_CHUNG_TU": v.kind,
				"NGAY_HACH_TOAN": v.date, "NGAY_CHUNG_TU": v.date, "currency_id": []any{24, "VND"}, "TY_GIA": 1,
				"branch_id": []any{7, fixtureBranch}, "TAI_KHOAN_NOP_ID": []any{2, "Fixture bank"},
				"DOI_TUONG_ID": []any{77, "DL01"}, "ACCOUNT_EX_PHIEU_THU_CHI_TIET_IDS": []int64{id}}})
		case strings.HasSuffix(path, "/"+voucherModel+"/action_ghi_so"):
			v := vouchers[id]
			if v == nil || v.posted {
				t.Errorf("attempted to post a missing or already posted voucher %d", id)
				return rpc(false)
			}
			v.posted = true
			return rpc(true)
		case strings.HasSuffix(path, "/fixture.line/fields_get"):
			return rpc(map[string]cloudifyField{
				"TK_NO_ID": {Type: "many2one"}, "TK_CO_ID": {Type: "many2one"}, "TK_CO_PC_ID": {Type: "many2one"}, "SO_TIEN": {Type: "float"},
				"DOI_TUONG_ID": {Type: "many2one", Relation: "res.partner"}, "PHIEU_THU_CHI_ID": {Type: "many2one", Relation: voucherModel},
			})
		case strings.HasSuffix(path, "/fixture.line/read"):
			v := vouchers[id]
			line := map[string]any{"id": id, "TK_NO_ID": []any{1, v.debit}, "SO_TIEN": 4024, "DOI_TUONG_ID": []any{77, "DL01"},
				"PHIEU_THU_CHI_ID": []any{id, v.number}, "TK_CO_ID": false, "TK_CO_PC_ID": false}
			creditField := "TK_CO_ID"
			if v.kind == "1020" {
				creditField = "TK_CO_PC_ID"
			}
			line[creditField] = []any{2, v.credit}
			return rpc([]map[string]any{line})
		case strings.HasSuffix(path, "/res.partner/fields_get"):
			return rpc(map[string]cloudifyField{"MA": {Type: "char"}})
		case strings.HasSuffix(path, "/res.partner/read"):
			return rpc([]map[string]any{{"id": 77, "MA": "DL01"}})
		case strings.HasSuffix(path, "/danh.muc.tai.khoan.ngan.hang/read"):
			return rpc([]map[string]any{{"id": 2, "SO_TAI_KHOAN": fixtureBank}})
		default:
			t.Errorf("unexpected Cloudify request %s", path)
			return nil
		}
	})
	t.Cleanup(server.Close)
	return server
}
