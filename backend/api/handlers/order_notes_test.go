package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMergeOrderNote(t *testing.T) {
	cases := []struct{ current, note, mode, want string }{
		{"", "giao sáng", orderNoteAppend, "giao sáng"},
		{"giao sáng", "gọi trước khi giao", orderNoteAppend, "giao sáng | gọi trước khi giao"},
		{"giao sáng", "giao sáng", orderNoteAppend, "giao sáng"},
		{"giao sáng | gọi trước", "gọi trước", orderNoteAppend, "giao sáng | gọi trước"},
		// The model resent the whole note with an addition.
		{"giao sáng", "giao sáng, gọi trước", orderNoteAppend, "giao sáng, gọi trước"},
		{"giao sáng", "giao chiều", orderNoteReplace, "giao chiều"},
		{"giao sáng", "", orderNoteAppend, "giao sáng"},
		{"giao sáng", "", orderNoteReplace, ""},
	}
	for _, c := range cases {
		if got := mergeOrderNote(c.current, c.note, c.mode); got != c.want {
			t.Errorf("mergeOrderNote(%q, %q, %s) = %q, want %q", c.current, c.note, c.mode, got, c.want)
		}
	}
	long := mergeOrderNote(strings.Repeat("a", 900), "mới nhất", orderNoteAppend)
	if len([]rune(long)) > orderNoteMaxRunes || !strings.HasSuffix(long, "mới nhất") {
		t.Errorf("an over-long note must keep the newest text: %q", long[len(long)-20:])
	}
	if _, err := orderNoteMode("xoá"); err == nil {
		t.Error("an unknown note_mode must be refused")
	}
}

func TestCloudifyTextReadsFalseAsEmpty(t *testing.T) {
	var row map[string]any
	_ = json.Unmarshal([]byte(`{"GHI_CHU":false,"TEN_KHACH_HANG":" Shop A ","SO":12}`), &row)
	if got := cloudifyText(row, "GHI_CHU"); got != "" {
		t.Errorf("false must read as empty, got %q", got)
	}
	if cloudifyText(row, "TEN_KHACH_HANG") != "Shop A" || cloudifyText(row, "SO") != "12" || cloudifyText(row, "MISSING") != "" {
		t.Errorf("unexpected reads: %q %q", cloudifyText(row, "TEN_KHACH_HANG"), cloudifyText(row, "SO"))
	}
}

// taggedOrderRow is a chatbot order: Cloudify kept the note on line 1 only.
const taggedOrderRow = `{"id":25458,"MA_HOA_DON":"CQA-TEST","THOI_GIAN_TAO":"2026-11-18","MA_KHACH_HANG":[2773,"Test01"],"TEN_KHACH_HANG":false,
"TRANG_THAI":"1","GHI_CHU":false,"GIAM_GIA_HOA_DON":0,
"DON_DAT_HANG_CHI_TIET":[
{"MA_HANG":[24018,"SP003055"],"TEN_HANG":"Nút mắt cáo","DVT":[41,"Cái"],"SO_LUONG":1,"DON_GIA":100,"GHI_CHU":"[CQA:ab12cd34] giao sáng","CHIET_KHAU":0},
{"MA_HANG":[24019,"SP462694"],"TEN_HANG":"LS2 FF818 Black XL","DVT":[41,"Cái"],"SO_LUONG":1,"DON_GIA":4490000,"GHI_CHU":false,"CHIET_KHAU":0}]}`

// staffOrderRow is an order made in Cloudify with an order-level note.
const staffOrderRow = `{"id":25459,"MA_HOA_DON":"DH0000123","MA_KHACH_HANG":[2773,"Test01"],"TEN_KHACH_HANG":"Shop A",
"TRANG_THAI":"0","GHI_CHU":"Giao kho Q7","GIAM_GIA_HOA_DON":0,
"DON_DAT_HANG_CHI_TIET":[{"MA_HANG":[24018,"SP003055"],"TEN_HANG":"Nút mắt cáo","DVT":[41,"Cái"],"SO_LUONG":2,"DON_GIA":100,"GHI_CHU":false,"CHIET_KHAU":0}]}`

func rowDeps(t *testing.T, code, raw string) orderDraftDeps {
	return orderDraftDeps{findOrder: func(_ context.Context, c string) (map[string]any, error) {
		if !strings.EqualFold(c, code) {
			return nil, nil
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(err)
		}
		return row, nil
	}}
}

type sentNoteOrder struct {
	Note    string      `json:"GHI_CHU"`
	Created string      `json:"THOI_GIAN_TAO"`
	Name    string      `json:"TEN_KHACH_HANG"`
	Lines   []orderLine `json:"DON_DAT_HANG_CHI_TIET"`
}

func noteDraft(t *testing.T, tool string, args orderDraftArgs, deps orderDraftDeps) (sentNoteOrder, string) {
	t.Helper()
	setupDraftFixture(t)
	found, _ := findOrderTool(tool)
	action, err := buildOrderDraft(context.Background(), customerWithOrderRights(), found, args, deps)
	if err != nil {
		t.Fatal(err)
	}
	var body sentNoteOrder
	if err := json.Unmarshal([]byte(action.Payload), &body); err != nil {
		t.Fatal(err)
	}
	return body, action.Summary
}

func TestUpdateDraftAppendsNoteOnChatbotOrder(t *testing.T) {
	deps := rowDeps(t, "CQA-TEST", taggedOrderRow)
	body, summary := noteDraft(t, "draft_order_update", orderDraftArgs{OrderCode: "CQA-TEST", Note: "gọi trước khi giao"}, deps)
	if body.Lines[0].Note != "[CQA:ab12cd34] giao sáng | gọi trước khi giao" {
		t.Errorf("note must be appended on the tagged first line: %+v", body)
	}
	if body.Created != "2026-11-18" {
		t.Errorf("the order date must be resent or Cloudify resets it to today: %q", body.Created)
	}
	if body.Lines[1].Note != "" || body.Name != "" || body.Note != "" {
		t.Errorf("a false field must not come back as \"false\": %+v", body)
	}
	if !strings.Contains(summary, "Ghi chú cũ: giao sáng") || !strings.Contains(summary, "Ghi chú sau khi sửa: giao sáng | gọi trước khi giao") {
		t.Errorf("summary must show the old and new note: %s", summary)
	}

	body, _ = noteDraft(t, "draft_order_update", orderDraftArgs{OrderCode: "CQA-TEST", Note: "giao chiều", NoteMode: orderNoteReplace}, deps)
	if body.Lines[0].Note != "[CQA:ab12cd34] giao chiều" {
		t.Errorf("replace must keep the tag and drop the old note: %+v", body)
	}
}

func TestUpdateDraftAppendsNoteOnStaffOrder(t *testing.T) {
	deps := rowDeps(t, "DH0000123", staffOrderRow)
	body, summary := noteDraft(t, "draft_order_update", orderDraftArgs{OrderCode: "DH0000123", Note: "gọi trước khi giao"}, deps)
	// Cloudify ignores the order-level note over the API: the note goes on line 1.
	if body.Note != "Giao kho Q7" || body.Lines[0].Note != "gọi trước khi giao" {
		t.Errorf("staff order: note on line 1, order-level note resent as is: %+v", body)
	}
	if strings.Contains(summary, "Giao kho Q7") || !strings.Contains(summary, "Ghi chú chung của đơn được giữ nguyên.") ||
		!strings.Contains(summary, "Ghi chú: gọi trước khi giao") {
		t.Errorf("unexpected summary: %s", summary)
	}

	// A quantity change alone keeps the note as it is.
	body, _ = noteDraft(t, "draft_order_update", orderDraftArgs{OrderCode: "DH0000123", Items: []orderDraftItem{{SKU: "SP462694", Quantity: 1}}}, deps)
	if body.Note != "Giao kho Q7" || body.Lines[0].Note != "" {
		t.Errorf("an items-only edit must not change notes: %+v", body)
	}
}

func TestUpdateDraftMovesTagWhenFirstLineRemoved(t *testing.T) {
	deps := rowDeps(t, "CQA-TEST", taggedOrderRow)
	body, _ := noteDraft(t, "draft_order_update", orderDraftArgs{OrderCode: "CQA-TEST", Items: []orderDraftItem{{SKU: "SP003055", Quantity: 0}}}, deps)
	if len(body.Lines) != 1 || body.Lines[0].SKU != "SP462694" || body.Lines[0].Note != "[CQA:ab12cd34] giao sáng" {
		t.Errorf("the tagged note must move to the new first line: %+v", body.Lines)
	}
}

func TestCancelDraftAppendsReasonWithoutFalse(t *testing.T) {
	body, _ := noteDraft(t, "draft_order_cancel", orderDraftArgs{OrderCode: "CQA-TEST", Reason: "đặt nhầm"}, rowDeps(t, "CQA-TEST", taggedOrderRow))
	if body.Note != "" || body.Lines[0].Note != "[CQA:ab12cd34] giao sáng | Huỷ qua chatbot: đặt nhầm" {
		t.Errorf("unexpected cancel note: %+v", body)
	}
	body, _ = noteDraft(t, "draft_order_cancel", orderDraftArgs{OrderCode: "DH0000123", Reason: "đặt nhầm"}, rowDeps(t, "DH0000123", staffOrderRow))
	if body.Note != "Giao kho Q7" || body.Lines[0].Note != "Huỷ qua chatbot: đặt nhầm" {
		t.Errorf("an empty (false) line note must not become \"false | ...\": %+v", body)
	}
}

func TestOrderRecordNoteReadsChatbotLine(t *testing.T) {
	var row map[string]any
	_ = json.Unmarshal([]byte(taggedOrderRow), &row)
	if got := normalizeOrderRecord(row)["ghi_chu"]; got != "giao sáng" {
		t.Errorf("lookup_order note = %q, want the tagged line's note", got)
	}
	_ = json.Unmarshal([]byte(staffOrderRow), &row)
	if got := normalizeOrderRecord(row)["ghi_chu"]; got != "Giao kho Q7" {
		t.Errorf("lookup_order note = %q", got)
	}
	row["DON_DAT_HANG_CHI_TIET"].([]any)[0].(map[string]any)["GHI_CHU"] = "gọi trước"
	if got := normalizeOrderRecord(row)["ghi_chu"]; got != "Giao kho Q7 | gọi trước" {
		t.Errorf("lookup_order note = %q", got)
	}
}
