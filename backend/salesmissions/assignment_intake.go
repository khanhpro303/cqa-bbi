package salesmissions

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type AssignmentIntakeStatus string
type AssignmentIntakeAction string
type AssignmentIntakeIntent string

const (
	AssignmentIntakeCollecting      AssignmentIntakeStatus = "collecting"
	AssignmentIntakeAwaitingConfirm AssignmentIntakeStatus = "awaiting_confirm"
	AssignmentIntakeEnded           AssignmentIntakeStatus = "ended"

	AssignmentIntakeAsk     AssignmentIntakeAction = "ask"
	AssignmentIntakeConfirm AssignmentIntakeAction = "confirm"
	AssignmentIntakeCreate  AssignmentIntakeAction = "create"
	AssignmentIntakeEnd     AssignmentIntakeAction = "end"
	AssignmentIntakeNoop    AssignmentIntakeAction = "noop"

	AssignmentIntentAssignment AssignmentIntakeIntent = "assignment"
	AssignmentIntentAnswer     AssignmentIntakeIntent = "answer"
	AssignmentIntentUnrelated  AssignmentIntakeIntent = "unrelated"
	AssignmentIntentCancel     AssignmentIntakeIntent = "cancel"
)

// AssignmentIntakeDraft uses pointers so missing values are different from
// explicit false or zero values.
type AssignmentIntakeDraft struct {
	Title           *string    `json:"title,omitempty"`
	CustomerCode    *string    `json:"customer_code,omitempty"`
	SKU             *string    `json:"sku,omitempty"`
	Quantity        *int       `json:"quantity,omitempty"`
	WholeLot        *bool      `json:"whole_lot,omitempty"`
	ListPrice       *float64   `json:"list_price,omitempty"`
	ListPriceCustom *bool      `json:"list_price_custom,omitempty"`
	OpeningPrice    *float64   `json:"opening_price,omitempty"`
	FloorPrice      *float64   `json:"floor_price,omitempty"`
	MaxStep         *float64   `json:"max_step,omitempty"`
	Brief           *string    `json:"brief,omitempty"`
	CloseMode       *string    `json:"close_mode,omitempty"`
	AlertGroupID    *string    `json:"alert_group_id,omitempty"`
	Deadline        *time.Time `json:"deadline,omitempty"`
}

type AssignmentIntakeExtraction struct {
	Intent          AssignmentIntakeIntent `json:"intent"`
	Patch           AssignmentIntakeDraft  `json:"patch"`
	AmbiguousFields []string               `json:"ambiguous_fields,omitempty"`
}

type AssignmentIntakeSession struct {
	AgentKey     string                 `json:"agent_key"`
	Status       AssignmentIntakeStatus `json:"status"`
	Draft        AssignmentIntakeDraft  `json:"draft"`
	PendingField string                 `json:"pending_field,omitempty"`
}

type AssignmentIntakeResult struct {
	Session AssignmentIntakeSession `json:"session"`
	Action  AssignmentIntakeAction  `json:"action"`
	Message string                  `json:"message"`
	Input   *Input                  `json:"input,omitempty"`
}

func MatchAssignmentTrigger(text, phrase string) bool {
	want := normalizeAssignmentPhrase(phrase)
	return want != "" && normalizeAssignmentPhrase(text) == want
}

func normalizeAssignmentPhrase(text string) string {
	words := strings.FieldsFunc(strings.ToLower(norm.NFC.String(strings.TrimSpace(text))), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	return strings.Join(words, " ")
}

// BeginAssignmentIntake starts from the manual form's defaults. AgentKey is
// fixed by the frontier account and cannot be overwritten by extracted text.
func BeginAssignmentIntake(agentKey string) AssignmentIntakeResult {
	custom, step, closeMode := false, float64(0), CloseCustomerConfirm
	s := AssignmentIntakeSession{
		AgentKey: strings.TrimSpace(strings.ToLower(agentKey)),
		Status:   AssignmentIntakeCollecting,
		Draft: AssignmentIntakeDraft{
			ListPriceCustom: &custom,
			MaxStep:         &step,
			CloseMode:       &closeMode,
		},
		PendingField: "customer_code",
	}
	return AssignmentIntakeResult{Session: s, Action: AssignmentIntakeAsk, Message: assignmentQuestion(s.PendingField)}
}

// AssignmentIntakeNeedsExtraction is false for sensitive and strictly typed
// fields. Those values are parsed locally and never need to reach a model.
func AssignmentIntakeNeedsExtraction(session AssignmentIntakeSession, text string) bool {
	if isAssignmentCancel(text) || isAssignmentConfirmation(text) {
		return false
	}
	if session.Status == AssignmentIntakeAwaitingConfirm {
		return !looksLikeDeterministicAssignmentEdit(text)
	}
	copy := session
	changed, ambiguous := applyDeterministicAssignmentAnswer(&copy, text)
	return !changed && !ambiguous && assignmentOptionalField(session.PendingField)
}

// AssignmentIntakeExtractionPrompt intentionally contains no draft values.
// The caller sends only the current human message as model input.
func AssignmentIntakeExtractionPrompt(session AssignmentIntakeSession) string {
	return fmt.Sprintf(`Trích xuất câu trả lời cho field %q của một nhiệm vụ bán hàng.
Chỉ trả về một JSON object, không markdown:
{"intent":"answer|unrelated|cancel","patch":{},"ambiguous_fields":[]}
Không đoán. Giá trị chưa rõ phải bỏ khỏi patch và thêm tên field vào ambiguous_fields.
Tin nhắn không phục vụ tạo hoặc sửa nhiệm vụ phải có intent=unrelated.
deadline phải là RFC3339 có múi giờ. Field patch hợp lệ: title, brief, deadline, alert_group_id.`, session.PendingField)
}

func DecodeAssignmentIntakeExtraction(raw string) (AssignmentIntakeExtraction, error) {
	var out AssignmentIntakeExtraction
	start, end := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if start < 0 || end < start {
		return out, fmt.Errorf("assignment intake extraction is not JSON")
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &out); err != nil {
		return out, fmt.Errorf("decode assignment intake extraction: %w", err)
	}
	switch out.Intent {
	case AssignmentIntentAnswer, AssignmentIntentUnrelated, AssignmentIntentCancel:
		return out, nil
	default:
		return out, fmt.Errorf("invalid assignment intake intent %q", out.Intent)
	}
}

// AdvanceAssignmentIntake applies one chat turn without any persistence. The
// caller authorizes and writes Input once when Action is create.
func AdvanceAssignmentIntake(session AssignmentIntakeSession, text string, extracted *AssignmentIntakeExtraction) AssignmentIntakeResult {
	if session.Status == AssignmentIntakeEnded {
		return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeNoop}
	}
	if isAssignmentCancel(text) || extracted != nil && (extracted.Intent == AssignmentIntentCancel || extracted.Intent == AssignmentIntentUnrelated) {
		return endAssignmentIntake(session)
	}
	if session.Status == AssignmentIntakeAwaitingConfirm && isAssignmentConfirmation(text) {
		in, err := assignmentIntakeInput(session)
		if err != nil {
			return RecoverAssignmentIntake(session, err)
		}
		return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeCreate, Message: "Đang tạo nhiệm vụ.", Input: &in}
	}

	changed, ambiguous := false, false
	if session.Status == AssignmentIntakeAwaitingConfirm {
		changed, ambiguous = applyDeterministicAssignmentEdit(&session, text)
	} else {
		changed, ambiguous = applyDeterministicAssignmentAnswer(&session, text)
	}
	if extracted != nil {
		if field := firstAmbiguousAssignmentField(extracted.AmbiguousFields); field != "" {
			session.Status, session.PendingField = AssignmentIntakeCollecting, field
			return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeAsk, Message: assignmentClarification(field)}
		}
		changed = applyAssignmentExtraction(&session.Draft, extracted.Patch) || changed
	}
	if ambiguous {
		return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeAsk, Message: assignmentClarification(session.PendingField)}
	}
	if !changed {
		if extracted != nil || looksLikeAssignmentAnswer(text, session.PendingField) {
			return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeAsk, Message: assignmentClarification(session.PendingField)}
		}
		return endAssignmentIntake(session)
	}
	if field := nextAssignmentField(session.Draft); field != "" {
		session.Status, session.PendingField = AssignmentIntakeCollecting, field
		return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeAsk, Message: assignmentQuestion(field)}
	}

	in, err := assignmentIntakeInput(session)
	if err != nil {
		return RecoverAssignmentIntake(session, err)
	}
	session.Status, session.PendingField = AssignmentIntakeAwaitingConfirm, ""
	return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeConfirm, Message: assignmentSummary(in)}
}

// RecoverAssignmentIntake keeps a failed create editable. FieldError focuses
// the exact field; infrastructure failures return to the confirmation preview.
func RecoverAssignmentIntake(session AssignmentIntakeSession, err error) AssignmentIntakeResult {
	if problem, ok := err.(*FieldError); ok {
		session.Status, session.PendingField = AssignmentIntakeCollecting, problem.Field
		return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeAsk, Message: problem.Message + " Bạn nhập lại giúp mình nhé."}
	}
	session.Status, session.PendingField = AssignmentIntakeAwaitingConfirm, ""
	return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeConfirm, Message: "Chưa tạo được nhiệm vụ. Bạn có thể trả lời “XÁC NHẬN” để thử lại hoặc gửi nội dung cần sửa."}
}

func endAssignmentIntake(session AssignmentIntakeSession) AssignmentIntakeResult {
	session.Status, session.PendingField = AssignmentIntakeEnded, ""
	return AssignmentIntakeResult{Session: session, Action: AssignmentIntakeEnd, Message: "Đã kết thúc phiên nhận nhiệm vụ."}
}

func assignmentIntakeInput(session AssignmentIntakeSession) (Input, error) {
	d := session.Draft
	in := Input{AgentKey: session.AgentKey, Deadline: d.Deadline, WholeLot: d.WholeLot}
	if d.Title != nil {
		in.Title = *d.Title
	}
	if d.CustomerCode != nil {
		in.CustomerCode = *d.CustomerCode
	}
	if d.SKU != nil {
		in.SKU = *d.SKU
	}
	if d.Quantity != nil {
		in.Quantity = *d.Quantity
	}
	if d.ListPrice != nil {
		in.ListPrice = *d.ListPrice
	}
	if d.ListPriceCustom != nil {
		in.ListPriceCustom = *d.ListPriceCustom
	}
	if d.OpeningPrice != nil {
		in.OpeningPrice = *d.OpeningPrice
	}
	if d.FloorPrice != nil {
		in.FloorPrice = *d.FloorPrice
	}
	if d.MaxStep != nil {
		in.MaxStep = *d.MaxStep
	}
	if d.Brief != nil {
		in.Brief = *d.Brief
	}
	if d.CloseMode != nil {
		in.CloseMode = *d.CloseMode
	}
	if d.AlertGroupID != nil {
		in.AlertGroupID = *d.AlertGroupID
	}
	return Normalize(in)
}

func nextAssignmentField(d AssignmentIntakeDraft) string {
	switch {
	case d.CustomerCode == nil || strings.TrimSpace(*d.CustomerCode) == "":
		return "customer_code"
	case d.SKU == nil || strings.TrimSpace(*d.SKU) == "":
		return "sku"
	case d.Quantity == nil || *d.Quantity <= 0:
		return "quantity"
	case d.WholeLot == nil:
		return "whole_lot"
	case d.OpeningPrice == nil || *d.OpeningPrice <= 0:
		return "opening_price"
	case d.FloorPrice == nil || *d.FloorPrice <= 0:
		return "floor_price"
	default:
		return ""
	}
}

func assignmentQuestion(field string) string {
	switch field {
	case "customer_code":
		return "Bạn muốn giao nhiệm vụ bán cho khách hàng mã nào?"
	case "sku":
		return "Sản phẩm cần bán có mã SKU nào?"
	case "quantity":
		return "Cần bán bao nhiêu đơn vị sản phẩm?"
	case "whole_lot":
		return "Khách phải lấy nguyên lô hay có thể lấy một phần?"
	case "opening_price":
		return "Giá chào ban đầu là bao nhiêu?"
	case "floor_price":
		return "Giá sàn thấp nhất được phép bán là bao nhiêu?"
	case "close_mode":
		return "Chọn “khách xác nhận” hoặc “chốt quản lý” nhé."
	case "deadline":
		return "Nhập hạn chót theo ngày/tháng/năm giờ:phút, hoặc “bỏ”."
	case "alert_group_id":
		return "Nhập mã nhóm CRM nhận báo cáo, hoặc “bỏ”."
	default:
		return "Bạn bổ sung thông tin còn thiếu của nhiệm vụ nhé."
	}
}

func assignmentClarification(field string) string {
	return "Mình chưa xác định chắc " + assignmentFieldLabel(field) + ". " + assignmentQuestion(field)
}

func assignmentFieldLabel(field string) string {
	switch field {
	case "customer_code":
		return "mã khách hàng"
	case "sku":
		return "mã SKU"
	case "quantity":
		return "số lượng"
	case "whole_lot":
		return "yêu cầu bán nguyên lô"
	case "opening_price":
		return "giá chào"
	case "floor_price":
		return "giá sàn"
	case "title":
		return "tên nhiệm vụ"
	case "list_price":
		return "giá niêm yết"
	case "max_step":
		return "mức giảm mỗi lần"
	case "brief":
		return "ghi chú cho agent"
	case "close_mode":
		return "cách chốt"
	case "alert_group_id":
		return "nhóm nhận báo cáo"
	case "deadline":
		return "hạn chót"
	default:
		return "thông tin này"
	}
}

func assignmentSummary(in Input) string {
	wholeLot := "có thể bán một phần"
	if in.WholeLot != nil && *in.WholeLot {
		wholeLot = "phải bán nguyên lô"
	}
	closeMode := "báo người phụ trách chốt"
	if in.CloseMode == CloseCustomerConfirm {
		closeMode = "gửi khách xác nhận đơn"
	}
	deadline := "không đặt"
	if in.Deadline != nil {
		deadline = in.Deadline.Format("02/01/2006 15:04")
	}
	listPrice := "lấy từ ERP"
	if in.ListPriceCustom {
		listPrice = fmt.Sprintf("%.0fđ (tự nhập)", in.ListPrice)
	}
	return fmt.Sprintf("Xác nhận nhiệm vụ cho Sales agent %s\n- Tên: %s\n- Khách: %s\n- SKU: %s\n- Số lượng: %d, %s\n- Giá niêm yết: %s\n- Giá chào: %.0fđ\n- Giá sàn: %.0fđ\n- Mức giảm mỗi lần: %.0fđ\n- Cách chốt: %s\n- Hạn chót: %s\n- Nhóm báo cáo: %s\n- Người phụ trách: người giao nhiệm vụ\n- Ghi chú: %s\nTrả lời “XÁC NHẬN” để tạo. Có thể sửa bằng “Sửa <tên trường>: <giá trị>”.", in.AgentKey, optionalAssignmentText(in.Title), in.CustomerCode, in.SKU, in.Quantity, wholeLot, listPrice, in.OpeningPrice, in.FloorPrice, in.MaxStep, closeMode, deadline, optionalAssignmentText(in.AlertGroupID), optionalAssignmentText(in.Brief))
}

func optionalAssignmentText(value string) string {
	if strings.TrimSpace(value) == "" {
		return "không có"
	}
	runes := []rune(value)
	if len(runes) > 240 {
		return string(runes[:240]) + "…"
	}
	return value
}

func isAssignmentConfirmation(text string) bool {
	switch normalizeAssignmentPhrase(text) {
	case "xác nhận", "đồng ý", "tạo nhiệm vụ":
		return true
	default:
		return false
	}
}

func isAssignmentCancel(text string) bool {
	switch normalizeAssignmentPhrase(text) {
	case "hủy", "huỷ", "dừng", "thôi", "kết thúc":
		return true
	default:
		return false
	}
}

func applyDeterministicAssignmentAnswer(session *AssignmentIntakeSession, text string) (bool, bool) {
	ok := setAssignmentField(&session.Draft, session.PendingField, text)
	return ok, !ok && (looksLikeAssignmentAnswer(text, session.PendingField) ||
		strings.Contains(normalizeAssignmentPhrase(text), " hoặc "))
}

func setAssignmentField(draft *AssignmentIntakeDraft, field, text string) bool {
	text = strings.TrimSpace(text)
	phrase := normalizeAssignmentPhrase(text)
	clear := phrase == "bỏ" || phrase == "không có"
	switch field {
	case "title", "brief":
		if text == "" {
			return false
		}
		if clear {
			text = ""
		}
		if field == "title" {
			draft.Title = &text
		} else {
			draft.Brief = &text
		}
	case "customer_code", "sku", "alert_group_id":
		if field == "alert_group_id" && clear {
			empty := ""
			draft.AlertGroupID = &empty
			return true
		}
		value, ok, _ := parseAssignmentCode(text, field)
		if !ok {
			return false
		}
		switch field {
		case "customer_code":
			value = strings.ToUpper(value)
			draft.CustomerCode = &value
		case "sku":
			draft.SKU = &value
		case "alert_group_id":
			draft.AlertGroupID = &value
		}
	case "quantity":
		value, ok := parseAssignmentInteger(text)
		if !ok {
			return false
		}
		draft.Quantity = &value
	case "whole_lot":
		value, ok := parseAssignmentWholeLot(text)
		if !ok {
			return false
		}
		draft.WholeLot = &value
	case "list_price", "opening_price", "floor_price", "max_step":
		if field == "list_price" && (phrase == "erp" || phrase == "mặc định") {
			custom := false
			draft.ListPriceCustom, draft.ListPrice = &custom, nil
			return true
		}
		if field == "max_step" && (clear || phrase == "0") {
			zero := float64(0)
			draft.MaxStep = &zero
			return true
		}
		value, ok := parseAssignmentPrice(text)
		if !ok {
			return false
		}
		switch field {
		case "opening_price":
			draft.OpeningPrice = &value
		case "floor_price":
			draft.FloorPrice = &value
		case "list_price":
			custom := true
			draft.ListPrice, draft.ListPriceCustom = &value, &custom
		case "max_step":
			draft.MaxStep = &value
		}
	case "deadline":
		if clear {
			draft.Deadline = nil
			return true
		}
		value, ok := parseAssignmentDeadline(text)
		if !ok {
			return false
		}
		draft.Deadline = &value
	case "close_mode":
		var value string
		switch phrase {
		case "chốt quản lý", "quản lý", "người phụ trách":
			value = CloseManager
		case "khách xác nhận", "gửi khách xác nhận đơn":
			value = CloseCustomerConfirm
		default:
			return false
		}
		draft.CloseMode = &value
	default:
		return false
	}
	return true
}

func assignmentOptionalField(field string) bool {
	switch field {
	case "title", "list_price", "max_step", "brief", "close_mode", "alert_group_id", "deadline":
		return true
	default:
		return false
	}
}

func looksLikeDeterministicAssignmentEdit(text string) bool {
	field, _ := assignmentEditTail(text)
	if field != "" {
		return true
	}
	return assignmentShorthandEdit(text) != ""
}

func applyDeterministicAssignmentEdit(session *AssignmentIntakeSession, text string) (bool, bool) {
	field, answer := assignmentEditTail(text)
	if field == "" {
		answer = assignmentShorthandText(text)
		field = assignmentShorthandEdit(text)
	}
	if field == "" {
		return false, false
	}
	if setAssignmentField(&session.Draft, field, answer) {
		return true, false
	}
	session.Status, session.PendingField = AssignmentIntakeCollecting, field
	return false, true
}

func assignmentShorthandText(text string) string {
	phrase := normalizeAssignmentPhrase(text)
	return strings.TrimPrefix(strings.TrimPrefix(phrase, "sửa "), "đổi ")
}

func assignmentShorthandEdit(text string) string {
	text = assignmentShorthandText(text)
	if _, ok := parseAssignmentWholeLot(text); ok {
		return "whole_lot"
	}
	switch normalizeAssignmentPhrase(text) {
	case "chốt quản lý", "khách xác nhận":
		return "close_mode"
	default:
		return ""
	}
}

func assignmentEditTail(text string) (string, string) {
	text = strings.TrimSpace(text)
	lower := strings.ToLower(text)
	for _, prefix := range []string{"sửa ", "đổi "} {
		if strings.HasPrefix(lower, prefix) {
			text = strings.TrimSpace(text[len(prefix):])
			lower = strings.ToLower(text)
			break
		}
	}
	fields := []struct{ phrase, field string }{
		{"tên nhiệm vụ", "title"},
		{"mã khách hàng", "customer_code"},
		{"mã khách", "customer_code"},
		{"mã sku", "sku"},
		{"sku", "sku"},
		{"số lượng", "quantity"},
		{"kiểu bán", "whole_lot"},
		{"nguyên lô", "whole_lot"},
		{"cách chốt", "close_mode"},
		{"giá niêm yết", "list_price"},
		{"giá chào", "opening_price"},
		{"giá sàn", "floor_price"},
		{"mức giảm", "max_step"},
		{"hạn chót", "deadline"},
		{"nhóm báo cáo", "alert_group_id"},
		{"group id", "alert_group_id"},
		{"ghi chú", "brief"},
	}
	for _, candidate := range fields {
		tail, ok := strings.CutPrefix(lower, candidate.phrase)
		if !ok || tail == "" || !strings.ContainsRune(" :=-", rune(tail[0])) {
			continue
		}
		return candidate.field, strings.TrimSpace(strings.TrimLeft(text[len(candidate.phrase):], " :=-"))
	}
	return "", ""
}

func parseAssignmentInteger(text string) (int, bool) {
	match := regexp.MustCompile(`(?i)^\s*(\d[\d.,]*)\s*(?:cái|sản phẩm|sp|đơn vị)?\s*$`).FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	digits, ok := parseGroupedDigits(match[1])
	if !ok {
		return 0, false
	}
	value, err := strconv.Atoi(digits)
	return value, err == nil && value > 0 && value <= MaxQuantity
}

func parseGroupedDigits(raw string) (string, bool) {
	if !strings.ContainsAny(raw, ".,") {
		return raw, true
	}
	separator := "."
	if strings.Contains(raw, ",") {
		separator = ","
	}
	if strings.Contains(raw, ".") && strings.Contains(raw, ",") {
		return "", false
	}
	groups := strings.Split(raw, separator)
	if len(groups[0]) < 1 || len(groups[0]) > 3 {
		return "", false
	}
	for _, group := range groups[1:] {
		if len(group) != 3 {
			return "", false
		}
	}
	return strings.Join(groups, ""), true
}

func parseAssignmentWholeLot(text string) (bool, bool) {
	switch normalizeAssignmentPhrase(text) {
	case "không nguyên lô", "bán lẻ", "cho bán lẻ", "một phần", "bán một phần", "có thể bán một phần", "không":
		return false, true
	case "nguyên lô", "bán nguyên lô", "phải bán nguyên lô", "toàn bộ", "có":
		return true, true
	default:
		return false, false
	}
}

func parseAssignmentPrice(text string) (float64, bool) {
	normalized := strings.ToLower(strings.TrimSpace(text))
	compact := strings.ReplaceAll(normalized, " ", "")
	if match := regexp.MustCompile(`^(\d+)tr(\d{1,3})?$`).FindStringSubmatch(compact); match != nil {
		whole, _ := strconv.ParseFloat(match[1], 64)
		fraction := float64(0)
		if match[2] != "" {
			n, _ := strconv.Atoi(match[2])
			fraction = float64(n) * 1_000_000 / float64(pow10(len(match[2])))
		}
		value := whole*1_000_000 + fraction
		return value, value > 0 && value <= maxPrice
	}
	if match := regexp.MustCompile(`^(\d+(?:[.,]\d+)?)\s*(triệu|tr|k|nghìn|ngàn)(?:\s*(?:đ|vnd))?$`).FindStringSubmatch(normalized); match != nil {
		number := strings.ReplaceAll(match[1], ",", ".")
		value, err := strconv.ParseFloat(number, 64)
		if err != nil {
			return 0, false
		}
		switch match[2] {
		case "triệu", "tr":
			value *= 1_000_000
		case "k", "nghìn", "ngàn":
			value *= 1_000
		}
		return value, value > 0 && value <= maxPrice
	}
	digits := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(normalized, "vnd"), "đ"))
	digits, ok := parseGroupedDigits(digits)
	if !ok {
		return 0, false
	}
	value, err := strconv.ParseFloat(digits, 64)
	return value, err == nil && value > 0 && value <= maxPrice
}

func parseAssignmentCode(text, field string) (string, bool, bool) {
	value := strings.TrimSpace(text)
	lower := strings.ToLower(value)
	for _, label := range assignmentCodeLabels(field) {
		if strings.HasPrefix(lower, label) {
			value = strings.Trim(strings.TrimSpace(value[len(label):]), ":=-")
			break
		}
	}
	if strings.Contains(strings.ToLower(value), " hoặc ") || strings.Contains(value, "/") {
		return "", false, true
	}
	if value == "" || len([]rune(value)) > 128 || strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return "", false, false
	}
	for _, r := range value {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-", r) {
			return "", false, false
		}
	}
	return value, true, false
}

func assignmentCodeLabels(field string) []string {
	switch field {
	case "customer_code":
		return []string{"mã khách hàng", "mã khách", "khách"}
	case "sku":
		return []string{"mã sku", "sku"}
	case "alert_group_id":
		return []string{"nhóm báo cáo", "group id"}
	default:
		return nil
	}
}

func parseAssignmentDeadline(text string) (time.Time, bool) {
	value := strings.TrimSpace(text)
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, true
	}
	location := time.FixedZone("UTC+7", 7*60*60)
	for _, layout := range []string{"02/01/2006 15:04", "02-01-2006 15:04", "2006-01-02 15:04"} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func pow10(n int) int {
	out := 1
	for range n {
		out *= 10
	}
	return out
}

func looksLikeAssignmentAnswer(text, field string) bool {
	normalized := normalizeAssignmentPhrase(text)
	words := []string{"mã", "khách", "sku", "số lượng", "lô", "giá", "triệu", "nghìn", "vnd", "nhiệm vụ", "sửa", "hạn chót", "ghi chú"}
	if field != "" {
		words = append(words, field)
	}
	for _, word := range words {
		if strings.Contains(normalized, word) {
			return true
		}
	}
	return false
}

func firstAmbiguousAssignmentField(fields []string) string {
	for _, field := range fields {
		field = strings.TrimSpace(strings.ToLower(field))
		if assignmentOptionalField(field) {
			return field
		}
	}
	return ""
}

func applyAssignmentExtraction(dst *AssignmentIntakeDraft, src AssignmentIntakeDraft) bool {
	changed := false
	if src.Title != nil {
		dst.Title, changed = src.Title, true
	}
	if src.Brief != nil {
		dst.Brief, changed = src.Brief, true
	}
	if src.Deadline != nil {
		dst.Deadline, changed = src.Deadline, true
	}
	if src.AlertGroupID != nil {
		dst.AlertGroupID, changed = src.AlertGroupID, true
	}
	return changed
}
