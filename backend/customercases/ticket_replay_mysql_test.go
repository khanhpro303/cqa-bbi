package customercases

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestReplayComplaintLinkingMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := t.Context()
	tenantID, channelID := setupTenant(t)
	stubAlerts(t)
	model := &fakeModel{}
	stubModel(t, model)
	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: "team",
		ZaloGroupID: "team", ZaloUserID: "customer", CustomerCode: "KH01", Source: SourceBot, Type: "product_defect"}
	record := func(title string, messages ...caselink.Message) Outcome {
		t.Helper()
		r := base
		r.Title, r.Detail, r.Evidence, r.TurnID = title, title, title, pkg.NewUUID()
		r.LinkEvidence = caselink.Evidence{Messages: messages}
		out, err := Record(ctx, r)
		if err != nil || out.Case.ID == "" || !strings.HasPrefix(out.Case.DisplayRef(), "KH") {
			t.Fatalf("save %q: %+v, %v", title, out, err)
		}
		return out
	}
	first := record("Đổi áo Apollo Man XL", caselink.Message{ID: "ao", Text: "Đổi áo Apollo Man XL"})
	second := record("Xử lý kính nứt", caselink.Message{ID: "kinh", Text: "Xử lý kính nứt"})

	for _, tc := range []struct {
		title    string
		messages []caselink.Message
		answer   string
	}{
		{
			title:    "Gửi lại nón này",
			messages: []caselink.Message{{ID: "non", Text: "Gửi lại nón này"}},
		},
		{
			title:    "Code xuất hiện trong phần AI tóm tắt #" + first.Case.DisplayRef(),
			messages: []caselink.Message{{ID: "no-code", Text: "Khách báo chuyện khác"}},
		},
		{
			title:    "Bổ sung ảnh vào khiếu nại",
			messages: []caselink.Message{{ID: "conflict", Text: "Bổ sung ảnh vào khiếu nại #" + first.Case.DisplayRef(), QuoteID: "kinh"}},
		},
		{
			title: "Gửi ảnh nón",
			messages: []caselink.Message{
				{ID: "batch1", Text: "Sao rồi #" + first.Case.DisplayRef(), QuoteID: "ao"},
				{ID: "batch2", Text: "Gửi ảnh nón"},
			},
		},
		{
			title:    "Nhân tiện, gửi lại nón",
			messages: []caselink.Message{{ID: "reply-wrong-subject", Text: "Nhân tiện, gửi lại nón", QuoteID: "ao"}},
			answer:   `{"decision":"new","case":0,"reason":"Khách nói một việc khác"}`,
		},
	} {
		before := len(model.inputs)
		if tc.answer != "" {
			model.answers = []string{tc.answer}
		}
		out := record(tc.title, tc.messages...)
		if out.Action != ActionCreated || out.Case.ID == first.Case.ID || out.Case.ID == second.Case.ID {
			t.Fatalf("%q updated a previous case: %+v", tc.title, out)
		}
		if tc.answer == "" && len(model.inputs) != before {
			t.Fatalf("%q presented a guessed complaint candidate to the model", tc.title)
		}
	}
	for _, id := range []string{first.Case.ID, second.Case.ID} {
		var count int64
		if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", id).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("earlier complaint %s events = %d, err = %v", id, count, err)
		}
	}

	// A source message already linked to two complaints stays ambiguous until
	// one of the saved receipt codes identifies the intended case.
	if err := caselink.SaveMessages(db.DB.WithContext(ctx), complaintLinkScope(base), second.Case.ID, []string{"ao"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	ambiguous := record("Bổ sung vào phiếu", caselink.Message{ID: "ambiguous", Text: "Bổ sung vào phiếu", QuoteID: "ao"})
	if ambiguous.Action != ActionCreated {
		t.Fatalf("ambiguous reply updated a case: %+v", ambiguous)
	}
	model.answers = []string{`{"decision":"same","case":1,"material_update":true}`}
	linked := record("Áo bị bung chỉ", caselink.Message{ID: "match", Text: "Áo bị bung chỉ #" + first.Case.DisplayRef(), QuoteID: "ao"})
	if linked.Action != ActionFollowup || linked.Case.ID != first.Case.ID || !linked.MaterialUpdate || linked.EventID == "" {
		t.Fatalf("verified followup: %+v", linked)
	}
}

func TestReplayComplaintNoticeAfterCommitMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := t.Context()
	tenantID, channelID := setupTenant(t)
	model := &fakeModel{}
	stubModel(t, model)
	orig := sendAlert
	t.Cleanup(func() { sendAlert = orig })
	var sends []engine.CaseAlert
	var fail bool
	sendAlert = func(_ context.Context, _ models.Channel, alert engine.CaseAlert) bool {
		sends = append(sends, alert)
		status := "sent"
		if fail {
			status = "failed"
		}
		engine.RecordCaseAlertAttempt(alert, "", "supervisors", status, "")
		return !fail
	}
	r := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "customer", ZaloUserID: "customer",
		Title: "Kính nón bị nứt", TurnID: pkg.NewUUID(), Source: SourceBot, Type: "product_defect"}
	first, err := Record(ctx, r)
	if err != nil || !first.StaffNotified || first.DeliveryStatus != "sent" {
		t.Fatalf("opened: %+v, %v", first, err)
	}
	r.Title, r.TurnID = "Bổ sung kính bung khỏi ngàm", pkg.NewUUID()
	r = reportWithReceipt(r, first.Case)
	fail = true
	model.answers = []string{`{"decision":"same","case":1,"material_update":true}`}
	update, err := Record(ctx, r)
	if err != nil || update.Action != ActionFollowup || update.EventID == "" || update.StaffNotified || update.DeliveryStatus != "failed" {
		t.Fatalf("followup should be saved and its failed send visible: %+v, %v", update, err)
	}
	if len(sends) != 2 || sends[1].EventID != update.EventID || sends[1].ReceiptCode != first.Case.DisplayRef() ||
		!sends[1].MaterialUpdate || !strings.Contains(sends[1].Detail, "bung khỏi ngàm") {
		t.Fatalf("material followup did not send immediately with saved data: %+v", sends)
	}
	r.Retry = true
	fail = false
	replayed, err := Record(ctx, r)
	if err != nil || replayed.EventID != update.EventID || !replayed.StaffNotified || replayed.DeliveryStatus != "sent" {
		t.Fatalf("failed send did not retry the committed event: %+v, %v", replayed, err)
	}
	if len(sends) != 3 || sends[2].EventID != update.EventID || !strings.Contains(sends[2].Detail, "bung khỏi ngàm") {
		t.Fatalf("retried message does not describe the saved event: %+v", sends)
	}

	// Model an interruption after a durable send receipt but before the event
	// was marked notified. The next replay must repair state without a send.
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("id = ?", update.EventID).Update("staff_notified", false).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		out, err := Record(ctx, r)
		if err != nil || out.EventID != update.EventID || !out.StaffNotified || len(sends) != 3 {
			t.Fatalf("replay duplicated an alert: %+v, %v, sends=%d", out, err, len(sends))
		}
	}
	var count int64
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND turn_id = ?", first.Case.ID, r.TurnID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("saved events for the update = %d, err = %v", count, err)
	}
	if code := TurnReceiptCode(ctx, tenantID, channelID, r.SubjectID, r.TurnID); code != first.Case.DisplayRef() {
		t.Fatalf("saved customer receipt = %q, want %q", code, first.Case.DisplayRef())
	}
	r.Title, r.TurnID, r.Retry, r.SkipStaffAlert = "Ảnh cận cảnh kính", pkg.NewUUID(), false, true
	model.answers = []string{`{"decision":"same","case":1,"material_update":true}`}
	saved, err := Record(ctx, r)
	if err != nil || saved.StaffNotified || saved.EventID == "" {
		t.Fatalf("pending fallback = %+v, %v", saved, err)
	}
	fallbacks := 0
	for range 2 {
		if !DeliverComplaintFallback(ctx, tenantID, r.TurnID, func(_ string, observe engine.HandoverDeliveryObserver) bool {
			fallbacks++
			observe("", "supervisors", "fallback", "sent", "")
			return true
		}) {
			t.Fatal("fallback should report prior or current delivery")
		}
	}
	r.Retry, r.SkipStaffAlert = true, false
	if replayed, err := Record(ctx, r); err != nil || !replayed.StaffNotified || len(sends) != 3 || fallbacks != 1 {
		t.Fatalf("fallback and primary replay duplicate or drop a notice: %+v, %v, primary=%d fallback=%d", replayed, err, len(sends), fallbacks)
	}

	multiple := r
	multiple.TurnID, multiple.Retry = pkg.NewUUID(), false
	multiple.LinkEvidence = caselink.Evidence{}
	multiple.Title = "Một tin nêu hai khiếu nại"
	fail = true
	older, err := Record(ctx, multiple)
	if err != nil || older.StaffNotified {
		t.Fatalf("first of multiple reports = %+v, %v", older, err)
	}
	fail = false
	multiple.Title = "Khiếu nại thứ hai"
	newer, err := Record(ctx, multiple)
	if err != nil || newer.Case.ID == older.Case.ID || !newer.StaffNotified {
		t.Fatalf("second of multiple reports = %+v, %v", newer, err)
	}
	multiple.Retry = true
	before := len(sends)
	if out, err := Record(ctx, multiple); err != nil || !out.StaffNotified ||
		len(sends) != before+1 || sends[before].EventID != older.EventID {
		t.Fatalf("retry missed the earlier pending event: %+v, %v, sends=%+v", out, err, sends)
	}

}

func TestReplayComplaintAfterUnconfirmedTaggedHandoverMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenantID, channelID := setupTenant(t)
	stubModel(t, &fakeModel{})
	originalSend := sendAlert
	t.Cleanup(func() { sendAlert = originalSend })

	for _, test := range []struct {
		name, kind, crmGroupID, zaloGroupID string
	}{
		{name: "tagged employee", kind: "tagged_staff"},
		{name: "configured employee", kind: "fallback_staff"},
		{name: "configured OA group", kind: "fallback", crmGroupID: pkg.NewUUID(), zaloGroupID: "213"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			primarySends := 0
			sendAlert = func(_ context.Context, _ models.Channel, alert engine.CaseAlert) bool {
				primarySends++
				if primarySends != 1 {
					t.Fatal("replaying an ambiguous handover sent a second primary complaint alert")
				}
				engine.RecordCaseAlertAttempt(alert, "", "", "failed", "delivery_failed")
				return false
			}
			customer := pkg.NewUUID()
			report := Report{
				TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: customer, ZaloUserID: customer,
				Title: "Kính nón bị nứt", TurnID: pkg.NewUUID(), Source: SourceBot, Type: "product_defect",
			}
			initial, err := Record(ctx, report)
			if err != nil || initial.EventID == "" || initial.StaffNotified || primarySends != 1 {
				t.Fatalf("initial complaint: %+v, %v, primary sends %d", initial, err, primarySends)
			}

			attempted := false
			if confirmed := DeliverComplaintFallback(ctx, tenantID, report.TurnID, func(_ string, observe engine.HandoverDeliveryObserver) bool {
				attempted = true
				observe(test.crmGroupID, test.zaloGroupID, test.kind, "unconfirmed", engine.PersonalZaloCaseDeliveryUnconfirmed)
				return false
			}); confirmed || !attempted {
				t.Fatalf("expected one unconfirmed fallback, attempted=%t confirmed=%t", attempted, confirmed)
			}

			report.Retry = true
			replay, err := Record(ctx, report)
			if err != nil || replay.EventID != initial.EventID || replay.StaffNotified || replay.DeliveryStatus != "unconfirmed" || primarySends != 1 {
				t.Fatalf("retry after timeout: %+v, %v, primary sends %d", replay, err, primarySends)
			}
			if DeliverComplaintFallback(ctx, tenantID, report.TurnID, func(string, engine.HandoverDeliveryObserver) bool {
				t.Fatal("replaying an ambiguous handover sent a second fallback complaint alert")
				return false
			}) {
				t.Fatal("ambiguous handover must not report confirmed delivery")
			}
		})
	}
}
