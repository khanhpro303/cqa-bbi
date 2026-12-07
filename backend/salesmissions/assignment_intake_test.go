package salesmissions

import (
	"errors"
	"strings"
	"testing"
)

func TestMatchAssignmentTriggerRequiresWholeMessage(t *testing.T) {
	trigger := "Bạn ơi, thời sales tới rồi"
	if !MatchAssignmentTrigger("  BẠN ƠI thời sales tới rồi!!! ", trigger) {
		t.Fatal("expected normalized trigger to match")
	}
	if MatchAssignmentTrigger("Nhắc rằng bạn ơi thời sales tới rồi nhưng để mai", trigger) {
		t.Fatal("embedded phrase must not trigger assignment mode")
	}
}

func TestAssignmentIntakeCollectsTypedFieldsAndCreates(t *testing.T) {
	result := BeginAssignmentIntake(" Sales-One ")
	steps := []struct {
		text, next string
	}{
		{"S062", "sku"},
		{"FF800-2205", "quantity"},
		{"100", "whole_lot"},
		{"nguyên lô", "opening_price"},
		{"1tr7", "floor_price"},
	}
	for _, step := range steps {
		if AssignmentIntakeNeedsExtraction(result.Session, step.text) {
			t.Fatalf("typed field %s should stay local", result.Session.PendingField)
		}
		result = AdvanceAssignmentIntake(result.Session, step.text, nil)
		if result.Action != AssignmentIntakeAsk || result.Session.PendingField != step.next {
			t.Fatalf("after %q expected %s, got %+v", step.text, step.next, result)
		}
	}
	result = AdvanceAssignmentIntake(result.Session, "1.500.000đ", nil)
	if result.Action != AssignmentIntakeConfirm || !strings.Contains(result.Message, "XÁC NHẬN") {
		t.Fatalf("expected preview, got %+v", result)
	}
	created := AdvanceAssignmentIntake(result.Session, "xác nhận!", nil)
	if created.Action != AssignmentIntakeCreate || created.Input == nil {
		t.Fatalf("expected create action, got %+v", created)
	}
	if created.Input.AgentKey != "sales-one" || created.Input.CustomerCode != "S062" || created.Input.OpeningPrice != 1_700_000 || created.Input.FloorPrice != 1_500_000 {
		t.Fatalf("unexpected input: %+v", created.Input)
	}
}

func TestAssignmentIntakeUnrelatedMessageEnds(t *testing.T) {
	s := BeginAssignmentIntake("sale").Session
	result := AdvanceAssignmentIntake(s, "trưa nay ăn gì?", nil)
	if result.Action != AssignmentIntakeEnd || result.Session.Status != AssignmentIntakeEnded {
		t.Fatalf("unexpected result: %+v", result)
	}
	if AdvanceAssignmentIntake(result.Session, "S062", nil).Action != AssignmentIntakeNoop {
		t.Fatal("ended session must remain inert")
	}
}

func TestAssignmentIntakeExplicitUnrelatedExtractionEnds(t *testing.T) {
	s := BeginAssignmentIntake("sale").Session
	extracted := AssignmentIntakeExtraction{Intent: AssignmentIntentUnrelated}
	result := AdvanceAssignmentIntake(s, "một câu mơ hồ", &extracted)
	if result.Action != AssignmentIntakeEnd {
		t.Fatalf("expected end, got %+v", result)
	}
}

func TestAssignmentIntakeAmbiguousValueIsNotApplied(t *testing.T) {
	s := BeginAssignmentIntake("sale").Session
	result := AdvanceAssignmentIntake(s, "S062 hoặc S063", nil)
	if result.Action != AssignmentIntakeAsk || result.Session.PendingField != "customer_code" || result.Session.Draft.CustomerCode != nil {
		t.Fatalf("ambiguous code must be clarified: %+v", result)
	}
}

func TestAssignmentIntakeEditsPreviewLocally(t *testing.T) {
	s := completeAssignmentIntake(t)
	if AssignmentIntakeNeedsExtraction(s, "sửa giá sàn 1tr4") {
		t.Fatal("floor edits must never need model extraction")
	}
	result := AdvanceAssignmentIntake(s, "sửa giá sàn 1tr4", nil)
	if result.Action != AssignmentIntakeConfirm || result.Session.Draft.FloorPrice == nil || *result.Session.Draft.FloorPrice != 1_400_000 {
		t.Fatalf("expected edited preview: %+v", result)
	}
}

func TestAssignmentParsersRejectPartialOrCompetingNumbers(t *testing.T) {
	for _, text := range []string{"10 hoặc 20", "mai 6 giờ", "1.5"} {
		if _, ok := parseAssignmentInteger(text); ok {
			t.Fatalf("quantity parser accepted %q", text)
		}
	}
	if value, ok := parseAssignmentPrice("1.500"); !ok || value != 1500 {
		t.Fatalf("expected Vietnamese thousands separator, got %v %v", value, ok)
	}
	if value, ok := parseAssignmentPrice("1,5 triệu"); !ok || value != 1_500_000 {
		t.Fatalf("expected decimal million, got %v %v", value, ok)
	}
}

func TestAssignmentCodesAllowCompactCodesWithoutDigits(t *testing.T) {
	for _, code := range []string{"KHABC", "ĐẠI_LÝ_A", "ABC-DEF"} {
		value, ok, ambiguous := parseAssignmentCode(code, "customer_code")
		if !ok || ambiguous || value != code {
			t.Fatalf("valid compact code %q rejected: %q %v %v", code, value, ok, ambiguous)
		}
	}
	if _, ok, ambiguous := parseAssignmentCode("S062 hoặc S063", "customer_code"); ok || !ambiguous {
		t.Fatal("two candidate codes must be ambiguous")
	}
}

func TestAssignmentPreviewOffTopicEndsWithoutEmptyFieldMatch(t *testing.T) {
	s := completeAssignmentIntake(t)
	result := AdvanceAssignmentIntake(s, "mai mình đi ăn trưa nhé", nil)
	if result.Action != AssignmentIntakeEnd {
		t.Fatalf("off-topic preview message must end: %+v", result)
	}
}

func TestAssignmentPreviewSupportsManualOptionalFields(t *testing.T) {
	s := completeAssignmentIntake(t)
	commands := []string{
		"Sửa tên nhiệm vụ: Bán lô tháng 12",
		"Sửa giá niêm yết: 2 triệu",
		"Sửa mức giảm: 50k",
		"Sửa hạn chót: 20/12/2026 17:00",
		"Sửa ghi chú: khách ưu tiên giao sớm",
		"Sửa chốt quản lý",
		"Sửa nhóm báo cáo: group-123",
	}
	for _, command := range commands {
		result := AdvanceAssignmentIntake(s, command, nil)
		if result.Action != AssignmentIntakeConfirm {
			t.Fatalf("command %q failed: %+v", command, result)
		}
		s = result.Session
	}
	if s.Draft.Title == nil || *s.Draft.Title != "Bán lô tháng 12" || s.Draft.ListPriceCustom == nil || !*s.Draft.ListPriceCustom || s.Draft.Deadline == nil || s.Draft.AlertGroupID == nil {
		t.Fatalf("optional edits not retained: %+v", s.Draft)
	}
	if _, offset := s.Draft.Deadline.Zone(); offset != 7*60*60 {
		t.Fatalf("deadline must use +07: %v", s.Draft.Deadline)
	}
}

func TestAssignmentIntakePromptDoesNotContainDraftValues(t *testing.T) {
	s := completeAssignmentIntake(t)
	s.PendingField = "brief"
	prompt := AssignmentIntakeExtractionPrompt(s)
	for _, secret := range []string{"S062", "FF800-2205", "1500000"} {
		if strings.Contains(prompt, secret) {
			t.Fatalf("prompt leaked draft value %q: %s", secret, prompt)
		}
	}
	if !AssignmentIntakeNeedsExtraction(s, "hãy thêm lưu ý giao hàng sớm") {
		t.Fatal("free-text field should use optional extraction")
	}
}

func TestRecoverAssignmentIntakeFocusesFieldError(t *testing.T) {
	s := completeAssignmentIntake(t)
	result := RecoverAssignmentIntake(s, &FieldError{Field: "floor_price", Message: "giá sàn không hợp lệ"})
	if result.Action != AssignmentIntakeAsk || result.Session.Status != AssignmentIntakeCollecting || result.Session.PendingField != "floor_price" {
		t.Fatalf("unexpected field recovery: %+v", result)
	}
	retry := RecoverAssignmentIntake(s, errors.New("database unavailable"))
	if retry.Action != AssignmentIntakeConfirm || retry.Session.Status != AssignmentIntakeAwaitingConfirm {
		t.Fatalf("unexpected transient recovery: %+v", retry)
	}
}

func TestAssignmentIntakeSummaryCapsBrief(t *testing.T) {
	s := completeAssignmentIntake(t)
	brief := strings.Repeat("nội dung dài ", 300)
	s.Draft.Brief = &brief
	in, err := assignmentIntakeInput(s)
	if err != nil {
		t.Fatal(err)
	}
	summary := assignmentSummary(in)
	if len([]rune(summary)) >= 2000 || !strings.Contains(summary, "…") {
		t.Fatalf("summary should be bounded, got %d runes", len([]rune(summary)))
	}
}

func completeAssignmentIntake(t *testing.T) AssignmentIntakeSession {
	t.Helper()
	result := BeginAssignmentIntake("sale")
	for _, text := range []string{"S062", "FF800-2205", "100", "nguyên lô", "1tr7", "1tr5"} {
		result = AdvanceAssignmentIntake(result.Session, text, nil)
	}
	if result.Action != AssignmentIntakeConfirm {
		t.Fatalf("could not build complete session: %+v", result)
	}
	return result.Session
}
