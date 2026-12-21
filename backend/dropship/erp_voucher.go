package dropship

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const voucherModel = "account.ex.phieu.thu.chi"

var (
	errVoucherWriteNotSent      = errors.New("voucher write was not sent")
	errVoucherPostingUnverified = errors.New("cloudify voucher posting method is unverified")
	errVoucherUnverified        = errors.New("cloudify voucher could not be verified")
	voucherNumberPattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,79}$`)
	digitsPattern               = regexp.MustCompile(`\d+`)
)

type voucherInput struct {
	Kind, Number, Memo, Date, CustomerCode, BankAccount string
	Amount                                              int64
}

type voucherProof struct {
	ID            int64
	Number        string
	PartnerID     int64
	Posted        bool
	verifiedInput voucherInput
	verifiedBy    *cloudifyVoucherGateway
}

type voucherGateway interface {
	FindVoucher(ctx context.Context, input voucherInput, id int64) (voucherProof, bool, error)
	CreateVoucher(ctx context.Context, input voucherInput) (int64, error)
	PostVoucher(ctx context.Context, input voucherInput, draft voucherProof) error
	ReceiptConflict(ctx context.Context, input voucherInput, expense voucherProof, ownReceiptID int64, knownReceipt func(int64) (bool, error)) (bool, error)
}

type cloudifyVoucherGateway struct {
	client *pkg.CloudifyClient
	scope  accountingScope
}

type accountingScope struct {
	Branch      string
	Fingerprint string
	field       string
	branchID    int64
}

var branchFieldPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,79}$`)

// The bookings and assignments that bill a customer check the ERP setup
// through these; tests, which have no Cloudify ERP, replace them.
var (
	prepareAccounting    = prepareDropshipAccounting
	checkAccountingScope = checkDropshipAccountingScope
)

func prepareDropshipAccounting(ctx context.Context, database *gorm.DB, tenant, key string) (accountingScope, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	gateway, err := loadVoucherGateway(ctx, database, tenant, key)
	if err != nil {
		return accountingScope{}, err
	}
	for _, kind := range []string{"expense", "receipt"} {
		if err := gateway.verifyBranchDefault(ctx, kind); err != nil {
			return accountingScope{}, err
		}
	}
	return gateway.scope, nil
}

func checkDropshipAccountingScope(ctx context.Context, database *gorm.DB, tenant, key string, expected accountingScope) error {
	gateway, err := loadVoucherGateway(ctx, database, tenant, key)
	if err != nil {
		return err
	}
	if gateway.scope != expected || expected.Fingerprint == "" {
		return fmt.Errorf("%w: accounting setup changed", errVoucherUnverified)
	}
	return nil
}

func loadVoucherGateway(ctx context.Context, database *gorm.DB, tenant, key string) (*cloudifyVoucherGateway, error) {
	if database == nil || strings.TrimSpace(tenant) == "" {
		return nil, errors.New("missing voucher tenant")
	}
	settings, err := loadAccountingSettings(ctx, database, tenant)
	if err != nil {
		return nil, err
	}
	if !settings.Enabled {
		return nil, errors.New("dropship accounting is disabled for this tenant")
	}
	keys := []string{"erp_api_url", "erp_api_db", "erp_api_username", "erp_api_password", "erp_branch_name"}
	var rows []models.AppSetting
	if err := database.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenant, keys).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load Cloudify voucher settings: %w", err)
	}
	values := make(map[string]models.AppSetting, len(rows))
	for _, row := range rows {
		values[row.SettingKey] = row
	}
	password := values["erp_api_password"]
	plainPassword := password.ValuePlain
	if len(password.ValueEncrypted) > 0 {
		cleartext, err := pkg.Decrypt(password.ValueEncrypted, key)
		if err != nil {
			return nil, errors.New("cannot decrypt ERP password")
		}
		plainPassword = string(cleartext)
	}
	client := &pkg.CloudifyClient{
		BaseURL:      strings.TrimSpace(values["erp_api_url"].ValuePlain),
		DB:           strings.TrimSpace(values["erp_api_db"].ValuePlain),
		Login:        strings.TrimSpace(values["erp_api_username"].ValuePlain),
		Password:     plainPassword,
		SessionScope: "dropship:" + tenant,
	}
	if client.BaseURL == "" || client.DB == "" || client.Login == "" || client.Password == "" {
		return nil, errors.New("Cloudify voucher connection is not configured")
	}
	if !isTrustedCloudifyHost(client.BaseURL) {
		return nil, errors.New("Cloudify voucher accounting requires a trusted Cloudify host")
	}
	branch := strings.TrimSpace(values["erp_branch_name"].ValuePlain)
	field := settings.BranchField
	branchID := settings.BranchID
	if branch == "" || len(branch) > 160 || strings.ContainsAny(branch, "\x00\r\n") ||
		!branchFieldPattern.MatchString(field) || branchID <= 0 {
		return nil, errors.New("verified Cloudify voucher branch is not configured")
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimRight(client.BaseURL, "/"), client.DB, client.Login, branch, field, strconv.FormatInt(branchID, 10),
	}, "\x00"))))
	return &cloudifyVoucherGateway{client: client, scope: accountingScope{Branch: branch, Fingerprint: fingerprint, field: field, branchID: branchID}}, nil
}

func isTrustedCloudifyHost(baseURL string) bool {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	return host != "cloudify.vn" && strings.HasSuffix(host, ".cloudify.vn")
}

func (g *cloudifyVoucherGateway) CreateVoucher(ctx context.Context, input voucherInput) (int64, error) {
	if err := validateVoucherInput(input); err != nil {
		return 0, fmt.Errorf("%w: %w", errVoucherWriteNotSent, err)
	}
	if g.scope.branchID > 0 {
		if err := g.verifyBranchDefault(ctx, input.Kind); err != nil {
			return 0, fmt.Errorf("%w: %w", errVoucherWriteNotSent, err)
		}
	}
	body := map[string]any{
		// Create a draft first. Posting is a separate, UI-confirmed ORM action
		// after FindVoucher has verified the immutable accounting attributes.
		"TRANG_THAI_GHI_SO": "chua_ghi_so",
		"NGAY_HACH_TOAN":    input.Date,
		"NGAY_CHUNG_TU":     input.Date,
		"SO_CHUNG_TU":       input.Number,
		"MA_DOI_TUONG":      input.CustomerCode,
		"DIEN_GIAI":         input.Memo,
		"LOAI_TIEN":         "VND",
		"DIA_CHI":           "",
		"TY_GIA":            1,
	}
	endpoint := "phieuchiquy/create"
	if input.Kind == "expense" {
		body["LY_DO_CHI"] = "CHI_KHAC"
		body["NGUOI_NHAN"] = ""
		body["NHAN_VIEN"] = ""
		body["QUY_CHI_TIEN_CHI_TIET"] = []map[string]any{{
			"DIEN_GIAI": input.Memo, "TK_NO": "131", "TK_CO": "11112",
			"SO_TIEN": input.Amount, "DON_VI": "", "DOI_TUONG": input.CustomerCode,
		}}
	} else {
		endpoint = "phieuthunganhang/create"
		body["LY_DO_THU"] = "35"
		body["NGUOI_NOP"] = ""
		body["NHAN_VIEN_THU"] = ""
		body["NOP_VAO_TAI_KHOAN"] = input.BankAccount
		body["NGAN_HANG_THU_TIEN_CHI_TIET"] = []map[string]any{{
			"DIEN_GIAI": input.Memo, "TK_NO": "1121", "TK_CO": "131",
			"SO_TIEN": input.Amount, "DON_VI": "", "DOI_TUONG": input.CustomerCode,
		}}
	}
	raw, err := g.client.WriteJSONOnce(ctx, http.MethodPost, endpoint, body)
	if errors.Is(err, pkg.ErrCloudifyWriteNotSent) {
		return 0, fmt.Errorf("%w: %w", errVoucherWriteNotSent, err)
	}
	if err != nil {
		return 0, err
	}
	id := responseID(raw)
	if id <= 0 {
		return 0, fmt.Errorf("%w: create response has no record ID", errVoucherUnverified)
	}
	return id, nil
}

// PostVoucher uses a proof from FindVoucher and submits one state transition.
// The caller reconciles the new state by reading the same document afterward.
func (g *cloudifyVoucherGateway) PostVoucher(ctx context.Context, input voucherInput, draft voucherProof) error {
	if draft.ID <= 0 || draft.Posted || draft.verifiedInput != input || draft.verifiedBy != g {
		return fmt.Errorf("%w: missing verified draft", errVoucherWriteNotSent)
	}
	formContext := voucherFormContext(input.Kind)
	if g.scope.branchID > 0 {
		if err := g.verifyBranchDefault(ctx, input.Kind); err != nil {
			return fmt.Errorf("%w: %w", errVoucherWriteNotSent, err)
		}
	}
	_, err := g.client.CallKWOnce(ctx, voucherModel, "action_ghi_so", []any{[]int64{draft.ID}}, map[string]any{"context": formContext})
	switch {
	case errors.Is(err, pkg.ErrCloudifyWriteNotSent):
		return fmt.Errorf("%w: %w", errVoucherWriteNotSent, err)
	case err != nil:
		return fmt.Errorf("%w: %w", errVoucherPostingUnverified, err)
	default:
		return nil
	}
}

func (g *cloudifyVoucherGateway) FindVoucher(ctx context.Context, input voucherInput, id int64) (voucherProof, bool, error) {
	if err := validateVoucherInput(input); err != nil || id < 0 {
		return voucherProof{}, false, fmt.Errorf("%w: invalid lookup", errVoucherUnverified)
	}
	headerMeta, err := g.modelFields(ctx, voucherModel)
	if err != nil {
		return voucherProof{}, false, err
	}
	numberField := chooseField(headerMeta, "SO_CHUNG_TU", "name")
	memoField := chooseField(headerMeta, "DIEN_GIAI", "DIEN_GIAI_LY_DO_CHI", "DIEN_GIAI_LY_DO_THU")
	stateField := chooseField(headerMeta, "state", "TRANG_THAI_GHI_SO")
	typeField := chooseField(headerMeta, "LOAI_CHUNG_TU")
	partnerField := chooseField(headerMeta, "DOI_TUONG_ID", "MA_DOI_TUONG")
	accountingDateField := chooseField(headerMeta, "NGAY_HACH_TOAN", "date")
	documentDateField := chooseField(headerMeta, "NGAY_CHUNG_TU")
	currencyField := chooseField(headerMeta, "currency_id")
	exchangeRateField := chooseField(headerMeta, "TY_GIA")
	lineField := chooseField(headerMeta, "ACCOUNT_EX_PHIEU_THU_CHI_TIET_IDS")
	lineModel := ""
	if lineField != "" {
		lineModel = headerMeta[lineField].Relation
	}
	bankField := ""
	if input.Kind == "receipt" {
		bankField = chooseField(headerMeta, "TAI_KHOAN_NOP_ID")
	}
	if numberField == "" || memoField == "" || stateField == "" || typeField == "" || partnerField == "" || accountingDateField == "" ||
		documentDateField == "" || currencyField == "" || exchangeRateField == "" || (input.Kind == "receipt" && bankField == "") || lineField == "" || lineModel == "" {
		return voucherProof{}, false, fmt.Errorf("%w: required voucher fields are unavailable", errVoucherUnverified)
	}
	resolvedID := id
	if id == 0 {
		domain := []any{"|", []any{numberField, "=", input.Number}, []any{memoField, "=", input.Memo}}
		raw, err := g.client.CallKW(ctx, voucherModel, "search_read", []any{domain}, map[string]any{"fields": []string{"id", numberField, memoField}, "limit": 3})
		if err != nil {
			return voucherProof{}, false, err
		}
		var rows []map[string]any
		if json.Unmarshal(raw, &rows) != nil {
			return voucherProof{}, false, fmt.Errorf("%w: unreadable voucher search", errVoucherUnverified)
		}
		for _, row := range rows {
			if exactString(row[numberField]) == input.Number || exactString(row[memoField]) == input.Memo {
				if resolvedID != 0 {
					return voucherProof{}, false, fmt.Errorf("%w: ambiguous voucher match", errVoucherUnverified)
				}
				resolvedID = recordID(row["id"])
			}
		}
		if resolvedID == 0 {
			return voucherProof{}, false, nil
		}
	}
	fields := []string{"id", numberField, memoField, stateField, typeField, partnerField, accountingDateField, documentDateField, currencyField, exchangeRateField, lineField}
	if bankField != "" {
		fields = append(fields, bankField)
	}
	if g.scope.branchID > 0 {
		if field := headerMeta[g.scope.field]; field.Type != "many2one" || field.Relation == "" {
			return voucherProof{}, false, fmt.Errorf("%w: voucher branch field unavailable", errVoucherUnverified)
		}
		fields = append(fields, g.scope.field)
	}
	raw, err := g.client.CallKW(ctx, voucherModel, "read", []any{[]int64{resolvedID}}, map[string]any{"fields": fields})
	if err != nil {
		return voucherProof{}, false, err
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil {
		return voucherProof{}, false, fmt.Errorf("%w: unreadable voucher header", errVoucherUnverified)
	}
	if len(rows) == 0 {
		return voucherProof{}, false, nil
	}
	if len(rows) != 1 || recordID(rows[0]["id"]) != resolvedID {
		return voucherProof{}, false, fmt.Errorf("%w: ambiguous voucher header", errVoucherUnverified)
	}
	header := rows[0]
	if g.scope.branchID > 0 && relationID(header[g.scope.field]) != g.scope.branchID {
		return voucherProof{}, false, fmt.Errorf("%w: voucher belongs to another branch", errVoucherUnverified)
	}
	headerID := recordID(header["id"])
	number := exactString(header[numberField])
	state := exactString(header[stateField])
	if headerID <= 0 || number == "" || exactString(header[memoField]) != input.Memo ||
		!validVoucherType(input.Kind, header[typeField]) || (state != "chua_ghi_so" && state != "da_ghi_so") ||
		cloudifyDateValue(header[accountingDateField]) != input.Date || cloudifyDateValue(header[documentDateField]) != input.Date ||
		relationText(header[currencyField]) != "VND" || !isOne(header[exchangeRateField]) {
		return voucherProof{}, false, fmt.Errorf("%w: voucher header does not match", errVoucherUnverified)
	}
	if input.Kind == "receipt" {
		account, err := g.bankAccount(ctx, relationID(header[bankField]))
		if err != nil || account != input.BankAccount {
			return voucherProof{}, false, fmt.Errorf("%w: receipt bank account does not match", errVoucherUnverified)
		}
	}
	partnerID := relationID(header[partnerField])
	if partnerID <= 0 {
		return voucherProof{}, false, fmt.Errorf("%w: voucher has no dealer", errVoucherUnverified)
	}
	dealer, err := g.partnerCode(ctx, partnerID)
	if err != nil || dealer != input.CustomerCode {
		return voucherProof{}, false, fmt.Errorf("%w: voucher dealer does not match", errVoucherUnverified)
	}
	lineIDs := relationIDs(header[lineField])
	if len(lineIDs) == 0 {
		return voucherProof{}, false, fmt.Errorf("%w: voucher has no accounting lines", errVoucherUnverified)
	}
	if err := g.verifyLines(ctx, lineModel, lineIDs, headerID, partnerID, input); err != nil {
		return voucherProof{}, false, err
	}
	return voucherProof{ID: headerID, Number: number, PartnerID: partnerID, Posted: state == "da_ghi_so", verifiedInput: input, verifiedBy: g}, true, nil
}

func (g *cloudifyVoucherGateway) bankAccount(ctx context.Context, id int64) (string, error) {
	if id <= 0 {
		return "", errVoucherUnverified
	}
	raw, err := g.client.CallKW(ctx, "danh.muc.tai.khoan.ngan.hang", "read", []any{[]int64{id}}, map[string]any{"fields": []string{"id", "SO_TAI_KHOAN"}})
	if err != nil {
		return "", err
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || recordID(rows[0]["id"]) != id {
		return "", errVoucherUnverified
	}
	account := exactString(rows[0]["SO_TAI_KHOAN"])
	if account == "" {
		return "", errVoucherUnverified
	}
	return account, nil
}

type cloudifyField struct {
	Type     string `json:"type"`
	Relation string `json:"relation"`
}

func (g *cloudifyVoucherGateway) modelFields(ctx context.Context, model string) (map[string]cloudifyField, error) {
	raw, err := g.client.CallKW(ctx, model, "fields_get", nil, map[string]any{"attributes": []string{"type", "relation"}})
	if err != nil {
		return nil, err
	}
	var fields map[string]cloudifyField
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return nil, fmt.Errorf("%w: cannot inspect %s", errVoucherUnverified, model)
	}
	return fields, nil
}

func (g *cloudifyVoucherGateway) partnerCode(ctx context.Context, id int64) (string, error) {
	meta, err := g.modelFields(ctx, "res.partner")
	if err != nil {
		return "", err
	}
	codeFields := make([]string, 0, 2)
	for _, field := range []string{"MA", "MA_KHACH_HANG"} {
		if _, ok := meta[field]; ok {
			codeFields = append(codeFields, field)
		}
	}
	if len(codeFields) == 0 {
		return "", errVoucherUnverified
	}
	raw, err := g.client.CallKW(ctx, "res.partner", "read", []any{[]int64{id}}, map[string]any{"fields": codeFields})
	if err != nil {
		return "", err
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || recordID(rows[0]["id"]) != id {
		return "", errVoucherUnverified
	}
	for _, field := range codeFields {
		if code := dealerCodeValue(exactString(rows[0][field])); code != "" {
			return code, nil
		}
	}
	return "", errVoucherUnverified
}

func (g *cloudifyVoucherGateway) verifyLines(ctx context.Context, model string, ids []int64, headerID, partnerID int64, input voucherInput) error {
	meta, err := g.modelFields(ctx, model)
	if err != nil {
		return err
	}
	debitField := chooseField(meta, "TK_NO_ID", "TK_NO")
	creditFields := make([]string, 0, 3)
	creditCandidates := []string{"TK_CO_ID", "TK_CO_PC_ID", "TK_CO"}
	if input.Kind == "expense" {
		creditCandidates = []string{"TK_CO_PC_ID", "TK_CO_ID", "TK_CO"}
	}
	for _, field := range creditCandidates {
		if _, ok := meta[field]; ok {
			creditFields = append(creditFields, field)
		}
	}
	amountField := chooseField(meta, "SO_TIEN", "SO_TIEN_QUY_DOI")
	partnerField := chooseField(meta, "DOI_TUONG_ID", "DOI_TUONG")
	headerField := chooseField(meta, "PHIEU_THU_CHI_ID")
	if debitField == "" || len(creditFields) == 0 || amountField == "" || partnerField == "" || headerField == "" {
		return fmt.Errorf("%w: required accounting line fields are unavailable", errVoucherUnverified)
	}
	fields := []string{"id", debitField, amountField, partnerField, headerField}
	fields = append(fields, creditFields...)
	raw, err := g.client.CallKW(ctx, model, "read", []any{ids}, map[string]any{"fields": fields})
	if err != nil {
		return err
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil || len(rows) != len(ids) {
		return fmt.Errorf("%w: accounting lines are incomplete", errVoucherUnverified)
	}
	wantDebit, wantCredit := "131", "11112"
	if input.Kind == "receipt" {
		wantDebit, wantCredit = "1121", "131"
	}
	var total int64
	for _, row := range rows {
		amount, ok := wholeAmount(row[amountField])
		credit := ""
		for _, field := range creditFields {
			if code := accountCode(row[field]); code != "" {
				credit = code
				break
			}
		}
		if !ok || relationID(row[headerField]) != headerID || relationID(row[partnerField]) != partnerID ||
			accountCode(row[debitField]) != wantDebit || credit != wantCredit {
			return fmt.Errorf("%w: accounting line does not match", errVoucherUnverified)
		}
		if amount > math.MaxInt64-total {
			return errVoucherUnverified
		}
		total += amount
	}
	if total != input.Amount {
		return fmt.Errorf("%w: accounting amount does not match", errVoucherUnverified)
	}
	return nil
}

func validateVoucherInput(input voucherInput) error {
	if input.Kind != "expense" && input.Kind != "receipt" {
		return errors.New("invalid voucher kind")
	}
	if !voucherNumberPattern.MatchString(input.Number) || strings.TrimSpace(input.Memo) == "" || len(input.Memo) > 500 || strings.ContainsRune(input.Memo, 0) ||
		strings.TrimSpace(input.CustomerCode) == "" || len(input.CustomerCode) > 80 || strings.ContainsAny(input.CustomerCode, ",\r\n") || input.Amount <= 0 {
		return errors.New("invalid voucher input")
	}
	if parsed, err := time.Parse("2006-01-02", input.Date); err != nil || parsed.Format("2006-01-02") != input.Date {
		return errors.New("invalid voucher date")
	}
	if input.Kind == "receipt" && (strings.TrimSpace(input.BankAccount) == "" || len(input.BankAccount) > 80 || strings.ContainsAny(input.BankAccount, "\r\n")) {
		return errors.New("invalid receipt bank account")
	}
	return nil
}

func responseID(raw json.RawMessage) int64 {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil {
		return 0
	}
	if id := recordID(body["id"]); id > 0 {
		return id
	}
	if data, ok := body["data"].(map[string]any); ok {
		return recordID(data["id"])
	}
	return 0
}

func chooseField(fields map[string]cloudifyField, candidates ...string) string {
	for _, candidate := range candidates {
		if _, ok := fields[candidate]; ok {
			return candidate
		}
	}
	return ""
}

func exactString(value any) string {
	s, _ := value.(string)
	return strings.TrimSpace(s)
}

func relationText(value any) string {
	if values, ok := value.([]any); ok && len(values) > 1 {
		return exactString(values[1])
	}
	return exactString(value)
}

func cloudifyDateValue(value any) string {
	date := exactString(value)
	if len(date) >= len("2006-01-02") {
		return date[:len("2006-01-02")]
	}
	return date
}

func isOne(value any) bool {
	switch typed := value.(type) {
	case float64:
		return typed == 1
	case int:
		return typed == 1
	case int64:
		return typed == 1
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return err == nil && parsed == 1
	}
	return false
}

func dealerCodeValue(value string) string {
	code, _, _ := strings.Cut(strings.TrimSpace(value), " - ")
	return code
}

func validVoucherType(kind string, value any) bool {
	code := accountCode(value)
	if kind == "expense" {
		return code == "1020"
	}
	return code == "1500" || code == "1502"
}

func accountCode(value any) string {
	if values, ok := value.([]any); ok && len(values) > 1 {
		value = values[1]
	}
	s := exactString(value)
	if s == "" {
		if id := recordID(value); id > 0 {
			return strconv.FormatInt(id, 10)
		}
	}
	return digitsPattern.FindString(s)
}

func relationID(value any) int64 {
	if values, ok := value.([]any); ok && len(values) > 0 {
		return recordID(values[0])
	}
	return recordID(value)
}

func relationIDs(value any) []int64 {
	values, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if id := recordID(value); id > 0 {
			result = append(result, id)
		}
	}
	return result
}

func recordID(value any) int64 {
	switch typed := value.(type) {
	case float64:
		if typed > 0 && typed < 1<<53 && typed == math.Trunc(typed) {
			return int64(typed)
		}
	case json.Number:
		id, _ := typed.Int64()
		return id
	case int64:
		return typed
	case int:
		return int64(typed)
	case string:
		part := strings.TrimSpace(typed)
		if comma := strings.LastIndexByte(part, ','); comma >= 0 {
			part = part[comma+1:]
		}
		id, _ := strconv.ParseInt(part, 10, 64)
		return id
	}
	return 0
}

func wholeAmount(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed > 0 && typed <= math.MaxInt64 && typed == math.Trunc(typed) {
			return int64(typed), true
		}
	case string:
		amount, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return amount, err == nil && amount > 0
	case int64:
		return typed, typed > 0
	case int:
		return int64(typed), typed > 0
	}
	return 0, false
}
