package engine

import (
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestProductAdviceGroundingSurvivesTenantStyle(t *testing.T) {
	rule, ok := LookupTaskPrompt(PromptProductAdvice)
	if !ok {
		t.Fatal("product advice task prompt missing")
	}
	style := "Xưng em và trả lời ngắn gọn."
	prompt := ComposeTaskPrompt(style, rule.Format, ToolTexts{}.withToolRules(rule, nil))
	for _, want := range []string{style, "Giữ nguyên tên bộ phận", "căn cứ", "đúng mẫu", "thiết kế chờ lắp", "Dùng ERP",
		"đọc toàn bộ bài gốc", "không gọi tìm kiếm vector", "khách hỏi một tính năng cụ thể", "bài gốc còn thiếu ngữ cảnh",
		"Nếu phiên không nhận được bài gốc, dùng nguồn tài liệu được phép của phiên"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("product advice prompt lost %q", want)
		}
	}
}

func TestInternbotDraftRulesSurviveTenantStyle(t *testing.T) {
	rule, ok := LookupTaskPrompt(PromptPZInternbotDraft)
	if !ok {
		t.Fatal("Internbot draft prompt missing")
	}
	style := "Xưng em. Nếu cần nhân viên xử lý, chỉ trả " + HumanReviewMarker
	if missing := rule.MissingRequired(style); len(missing) != 0 {
		t.Fatalf("existing tenant prompt would be rejected, missing %v", missing)
	}
	prompt := ComposeTaskPrompt(style, rule.Format, nil)
	for _, want := range []string{style, "lời của nhân viên BBI gửi cho người vừa nhắn",
		"ít từ nhất có thể", "lễ phép, chừng mực", "chỉ nhắc phần cần xác nhận trong một câu hỏi ngắn",
		"chỉ gồm một câu hỏi ngắn", "bỏ lời dẫn", "hỏi để xác định món trước khi áp dụng luồng đặt hàng chưa chốt SKU",
		"Đây là lót XXL của mã hàng nào vậy chị?", "Nếu đủ căn cứ, trả lời trực tiếp", "Không hỏi thêm chỉ để trì hoãn",
		"nguồn BBI không xác minh được mẫu phù hợp, bắt buộc chuyển nhân viên",
		"Dòng Phản hồi khách chỉ gồm một câu báo sẽ nhờ nhân viên kiểm tra",
		"thêm một dòng ngắn nêu việc nhân viên cần làm", HumanReviewMarker} {
		if !strings.Contains(prompt, want) {
			t.Errorf("customized Internbot prompt lost %q", want)
		}
	}
}

func TestZaloMandatoryHandoverKeepsClarificationAndSurvivesTenantStyle(t *testing.T) {
	style := "Xưng em và nói ngắn gọn. Dùng " + HumanReviewMarker + " khi chuyển nhân viên."
	for _, key := range []string{PromptUnansweredHandover, PromptPZHandover, PromptPZInternbotDraft} {
		rule, ok := LookupTaskPrompt(key)
		if !ok {
			t.Fatalf("missing prompt %s", key)
		}
		prompt := ComposeTaskPrompt(style, rule.Format, nil)
		for _, want := range []string{
			style, "hỏi đúng một câu ngắn về chi tiết đó", "Nếu công cụ đã đưa lựa chọn hợp lệ, dùng luồng chọn",
			"bắt buộc phát mã bàn giao ngay trong lượt này", "Không hỏi khách có muốn nhờ kiểm tra",
			"kết quả xác nhận không có hàng hoặc không có đơn, trả lời theo dữ liệu", HumanReviewMarker,
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s missing %q with tenant instructions", key, want)
			}
		}
	}
}

func TestDealerOrderRulesSurviveTenantOrderInstructions(t *testing.T) {
	rule, ok := LookupTaskPrompt(PromptOrderRequest)
	if !ok {
		t.Fatal("order request prompt missing")
	}
	prompt := ComposeTaskPrompt("Dùng giọng thân thiện khi hỗ trợ khách đặt hàng.", rule.Format, ToolTexts{}.withToolRules(rule, nil))
	for _, want := range []string{
		"https://dealers.bbi.vn/", "số lượng theo từng size", `intent="sku"`, "include_stock=false",
		"Nếu khách đồng ý tự đặt", ZaloQuietReply, "Nếu khách từ chối tự đặt", "ứng viên gần nhất đáng tin",
		"Xử lý phủ định mẫu trước", "loại mẫu vừa bị từ chối", "Giữ nguyên size và số lượng",
		"Nếu chỉ còn đúng một mẫu, chỉ hỏi xác nhận mẫu đó", "Chỉ hiểu là từ chối tự đặt khi lời đáp nhắm vào lời mời",
		"hai màu hợp lệ", "chừa lại một màu ít khả năng nhất", "tổng số sản phẩm và điểm giao",
		"Chỉ tra tồn khi khách xác nhận đủ chi tiết đã chốt",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("customized order request prompt lost %q", want)
		}
	}
}

// A company that rewrote the guides still has the agent told the words of the
// person from the status of the card.
func TestQuotedWorkLineMeaningSurvivesTenantInstructions(t *testing.T) {
	works := quotedWorkLines("", []QuotedWork{{Text: "Đã xong", Noted: true, Work: casework.ManagedWorkView{
		CustomerCase: models.CustomerCase{WorkRef: "T085781031133", Title: "Kiểm tra khai nhập dây đeo LS2", Status: "open"}}}})
	if works != `- ref: T085781031133 | việc: Kiểm tra khai nhập dây đeo LS2 | trạng thái: Cần làm (thẻ đang mở) | bot tự ghi từ chat | `+
		`tin trả lời: "Đã xong" | đã ghi chú tin này vào việc` {
		t.Fatalf("line = %s", works)
	}
	for _, key := range []string{PromptInternalWorkQuoted, PromptInternalWorkGroup} {
		p, _ := LookupTaskPrompt(key)
		prompt := ComposeTaskPrompt("Trả lời ngắn gọn.", p.Format, map[string]string{"works": works})
		if !strings.Contains(prompt, works) || !strings.Contains(prompt, "là lời người nhắn, không phải trạng thái") {
			t.Errorf("%s:\n%s", key, prompt)
		}
		if !strings.Contains(p.Instructions, `status=resolved, kể cả khi dòng có "đã ghi chú tin này vào việc"`) {
			t.Errorf("%s: a noted message may still finish a work", key)
		}
	}
}

func TestTaskPromptsRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range TaskPrompts() {
		if seen[p.Key] {
			t.Fatalf("duplicate key %s", p.Key)
		}
		seen[p.Key] = true
		if strings.TrimSpace(p.Instructions) == "" || p.Title == "" || p.Group == "" {
			t.Fatalf("incomplete prompt %+v", p)
		}
		if strings.Contains(p.Instructions, "{{") {
			t.Fatalf("%s: placeholders belong in the fixed format, not the editable part", p.Key)
		}
	}
}

func TestBuildTaskPromptFillsFormatOnly(t *testing.T) {
	got := BuildTaskPrompt("", PromptProductCodeMatch, map[string]string{"keyword": `"ff 818"`, "candidates": "FF818 | LS2 FF818"})
	if !strings.HasPrefix(got, "Bạn là trợ lý mapping mã sản phẩm BBI.") {
		t.Fatalf("prompt starts with %q", got[:40])
	}
	for _, want := range []string{`Khách hàng tìm kiếm: "ff 818"`, "FF818 | LS2 FF818", `trả "NONE"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "{{") {
		t.Fatalf("unfilled placeholder:\n%s", got)
	}
	// Tenant text is not expanded.
	if out := ComposeTaskPrompt("rule {{keyword}}", "kw: {{keyword}}", map[string]string{"keyword": "x"}); out != "rule {{keyword}}\n\nkw: x" {
		t.Fatalf("compose = %q", out)
	}
}

func TestIntentClassifierPromptKeepsJSONContract(t *testing.T) {
	got := BuildTaskPrompt("", PromptIntentClassifier, nil)
	if !strings.Contains(got, `"label": "IN_SCOPE" | "HANDOVER" | "CASUAL" | "OUT_OF_SCOPE"`) || !strings.Contains(got, `2. "HANDOVER"`) {
		t.Fatalf("classifier prompt changed:\n%s", got)
	}
}

// The worker hands a small-talk turn back to the main bot when the model
// answers the marker, so the marker must stay in the fixed, read-only part.
func TestCasualReplyPromptKeepsHandoffMarker(t *testing.T) {
	p, ok := LookupTaskPrompt(PromptCasualReply)
	if !ok {
		t.Fatal("small-talk prompt is not registered")
	}
	if !strings.Contains(p.Format, CasualReplyHandoff) || strings.Contains(p.Instructions, CasualReplyHandoff) {
		t.Fatalf("handoff marker must live in the fixed format only:\n%s\n---\n%s", p.Instructions, p.Format)
	}
	for _, want := range []string{"<nguoi_nhan>", "<luot_cuoi>", "<im_lang>", "<tin_gan_day>", "Tin mới:"} {
		if !strings.Contains(p.Format, want) {
			t.Fatalf("format does not describe %s:\n%s", want, p.Format)
		}
	}
	if !strings.Contains(p.Instructions, "<luot_cuoi>") {
		t.Fatal("default instructions should say what to do on the last small-talk reply")
	}
}

func TestStockPromptsDoNotMandatePublicStockCounts(t *testing.T) {
	cartPrompt, ok := LookupTaskPrompt(PromptOrderCart)
	if !ok {
		t.Fatal("order cart prompt missing")
	}
	if strings.Contains(cartPrompt.Instructions, "báo số còn lại") {
		t.Fatalf("order cart prompt should not require reporting remaining stock count: %s", cartPrompt.Instructions)
	}
	groupPrompt, ok := LookupTaskPrompt(PromptGroupAssistant)
	if !ok {
		t.Fatal("group assistant prompt missing")
	}
	if !strings.Contains(groupPrompt.Instructions, "không nêu số lượng tồn") {
		t.Fatalf("group assistant prompt should forbid stock counts in customer groups: %s", groupPrompt.Instructions)
	}
}

// A prompt whose default asks the bot for a marker the code reads must list
// it in Required, so an edit in AI Engine cannot drop it.
func TestMarkersInDefaultsAreRequired(t *testing.T) {
	markers := []string{HumanReviewMarker, GuestVerificationMarker, ComplaintCodeMarker, KnowledgeImageMarker}
	for _, p := range TaskPrompts() {
		for _, m := range markers {
			if strings.Contains(p.Instructions, m) && !slicesContains(p.Required, m) {
				t.Errorf("%s: default uses %s but does not require it", p.Key, m)
			}
		}
		if missing := p.MissingRequired(p.Instructions); len(missing) > 0 {
			t.Errorf("%s: default lacks its own required %v", p.Key, missing)
		}
	}
}

func TestMissingRequired(t *testing.T) {
	p, _ := LookupTaskPrompt(PromptUnansweredHandover)
	if got := p.MissingRequired("Không có mã."); len(got) != 1 || got[0] != HumanReviewMarker {
		t.Fatalf("missing = %v", got)
	}
	if got := p.MissingRequired("Trả " + HumanReviewMarker + " khi cần."); len(got) != 0 {
		t.Fatalf("missing = %v", got)
	}
}

// The rules added to a chat turn keep the wording the code used before they
// became editable; spot-check the parts other code and tests rely on.
func TestTurnRuleDefaults(t *testing.T) {
	checks := map[string][]string{
		PromptMissingDataRules:   {"QUY TẮC TRẢ LỜI KHI THIẾU DỮ LIỆU", "lookup_outcome=no_visible_match"},
		PromptPublicOrderLookup:  {"lookup_order", "is_orders_prompt=true"},
		PromptUnansweredHandover: {"chỉ trả nguyên văn " + HumanReviewMarker + " trên một dòng"},
		PromptBusinessScope:      {"OUT_OF_SCOPE", "Bitcoin"},
		PromptGuestKnowledge:     {"chỉ trả đúng một dòng " + GuestVerificationMarker, DefaultToolText(PromptToolPhotoRules, nil)},
		PromptZaloFollowUp:       {DefaultToolText(PromptToolPhotoRules, nil), "state=no_visible_match và handover_required=true", "Giữ nguyên công dụng trong truy vấn", "dùng tín hiệu chuyển nhân viên theo đúng định dạng của lượt để hệ thống bàn giao và báo khách"},
		PromptImageReader:        {"Giữ đúng chú thích và câu hỏi liên quan đọc được trong ảnh"},
		PromptPZHandover:         {"trả đúng " + HumanReviewMarker + " ở dòng đầu", "thêm một dòng ngắn nêu việc nhân viên cần làm"},
		PromptPZStaffNoCode:      {"Chỉ trả " + ComplaintCodeMarker + "."},
		PromptOrderApproval:      {"Return exactly CONFIRMED", "Return NONE"},
	}
	for key, wants := range checks {
		got := TaskPromptText("", key)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s: default lacks %q", key, want)
			}
		}
	}
	staff := BuildTaskPrompt("", PromptPZStaffCode, map[string]string{"customer_code": "KH123"})
	if !strings.HasSuffix(staff, "\n\nMã khách đã xác thực: KH123") {
		t.Errorf("staff code prompt = %q", staff)
	}
}

func slicesContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestFillMessageTemplate(t *testing.T) {
	tpl := "A {x}\n{cond}Chỉ khi cần\nB {y}"
	vars := map[string]string{"x": "{y}\nhai dòng", "y": "{cond}"}
	if got := FillMessageTemplate(tpl, vars, map[string]bool{"cond": false}); got != "A {y}\nhai dòng\nB {cond}" {
		t.Fatalf("hidden line = %q", got)
	}
	if got := FillMessageTemplate(tpl, vars, map[string]bool{"cond": true}); got != "A {y}\nhai dòng\nChỉ khi cần\nB {cond}" {
		t.Fatalf("shown line = %q", got)
	}
}

// Message templates use single-brace placeholders the code fills, and each
// one the default uses is documented for the AI Engine page.
func TestMessageTemplatesDocumentTheirPlaceholders(t *testing.T) {
	for _, p := range TaskPrompts() {
		if p.Kind != TaskKindMessage && p.Kind != TaskKindTool {
			if len(p.Placeholders) > 0 {
				t.Errorf("%s: placeholders on a prompt", p.Key)
			}
			continue
		}
		for _, ph := range p.Placeholders {
			if ph.Description == "" || (!ph.Line && ph.Example == "") {
				t.Errorf("%s: placeholder %s needs a description and an example", p.Key, ph.Name)
			}
		}
		for _, r := range p.Required {
			found := false
			for _, ph := range p.Placeholders {
				found = found || "{"+ph.Name+"}" == r
			}
			if !found {
				t.Errorf("%s: required %s is not a documented placeholder", p.Key, r)
			}
		}
	}
}

// Knowledge prompts: the editable rules come first, then the fixed step
// whose length the code enforces.
func TestKnowledgePromptsComposeRulesThenStep(t *testing.T) {
	summary, ok := LookupTaskPrompt(PromptKnowledgeSummary)
	if !ok || summary.Group != "knowledge" {
		t.Fatalf("knowledge summary prompt = %+v", summary)
	}
	for _, step := range []string{KnowledgeSummaryNotesStep, KnowledgeSummaryFinalStep, KnowledgeProductSummaryStep} {
		got := KnowledgeSummaryPrompt("", step)
		if !strings.HasPrefix(got, summary.Instructions) || !strings.HasSuffix(got, step) {
			t.Errorf("summary prompt for step %q = %q", step, got)
		}
		if !strings.Contains(summary.Format, step) {
			t.Errorf("format shown in AI Engine lacks step %q", step)
		}
	}
	caption := BuildTaskPrompt("", PromptKnowledgeImageCaption, nil)
	if !strings.Contains(caption, "Không đoán chi tiết") || !strings.HasSuffix(caption, "tối đa 450 ký tự.") {
		t.Errorf("caption prompt = %q", caption)
	}
}
