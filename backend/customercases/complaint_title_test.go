package customercases

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func stubComplaintNaming(t *testing.T, title string) *[]engine.ComplaintTitleInput {
	t.Helper()
	var calls []engine.ComplaintTitleInput
	orig := nameComplaintTitle
	nameComplaintTitle = func(_ context.Context, in engine.ComplaintTitleInput) string {
		calls = append(calls, in)
		return title
	}
	t.Cleanup(func() { nameComplaintTitle = orig })
	return &calls
}

func TestNameReportNamesOnlyRawTitles(t *testing.T) {
	calls := stubComplaintNaming(t, "Dây gài và đường khâu kém chất lượng")
	raw := "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ"

	// A product defect on Zalo OA or personal Zalo: the customer's words
	// are the detail, and normalizeReport copies them into the title.
	defect := Report{TenantID: "t1", SubjectID: "u1", Title: raw, Detail: raw}
	if got := nameReport(context.Background(), defect); got.Title != "Dây gài và đường khâu kém chất lượng" || got.Detail != raw {
		t.Fatalf("named report = %+v", got)
	}
	if len(*calls) != 1 || (*calls)[0].Detail != raw || (*calls)[0].TenantID != "t1" {
		t.Fatalf("naming calls = %+v", *calls)
	}

	// complaint_record with a title the bot wrote keeps it.
	*calls = nil
	good := Report{TenantID: "t1", Title: "Kính FF800 bị nứt khi nhận hàng",
		Detail: "Kính FF800 bị nứt khi nhận hàng, khách muốn đổi", Evidence: "mới nhận mà kính nứt rồi shop ơi"}
	if got := nameReport(context.Background(), good); got.Title != good.Title || len(*calls) != 0 {
		t.Fatalf("model title replaced: %+v, calls %d", got, len(*calls))
	}

	// The bot copied the customer's words as the title.
	copied := good
	copied.Title = copied.Evidence
	if got := nameReport(context.Background(), copied); got.Title != "Dây gài và đường khâu kém chất lượng" {
		t.Fatalf("copied title kept: %q", got.Title)
	}

	// No answer: the provisional title stays.
	stubComplaintNaming(t, "")
	if got := nameReport(context.Background(), defect); got.Title != raw {
		t.Fatalf("title without an answer = %q", got.Title)
	}
}

func TestRecordAndPreviewNameProductDefectMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	alerts := stubAlerts(t)
	stubModel(t, &fakeModel{})
	calls := stubComplaintNaming(t, "2 mũ E8 bể đuôi gió")
	raw := "2 con E8 này bị bể đuôi gió anh ơi"
	report := Report{
		TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-title", ZaloUserID: "zu-title",
		CustomerName: "Anh Tú", TurnID: "turn-title-1", Detail: raw,
	}

	// Internbot shows the supervisors the same name it would save.
	preview, err := Preview(ctx, report)
	if err != nil || preview.Case.Title != "2 mũ E8 bể đuôi gió" {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	out, err := RecordZaloProductDefect(ctx, report)
	if err != nil || out.Action != ActionCreated {
		t.Fatalf("record = %+v, %v", out, err)
	}
	var saved models.CustomerCase
	if err := db.DB.Where("id = ?", out.Case.ID).First(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Title != "2 mũ E8 bể đuôi gió" || saved.Detail != raw {
		t.Fatalf("saved = %q / %q", saved.Title, saved.Detail)
	}
	if len(*alerts) != 1 || (*alerts)[0].Title != "2 mũ E8 bể đuôi gió" {
		t.Fatalf("alerts = %+v", *alerts)
	}

	// A retried turn replays what it saved without naming again.
	*calls = nil
	start := time.Now()
	again, err := RecordZaloProductDefect(ctx, report)
	if err != nil || again.Case.ID != out.Case.ID || len(*calls) != 0 {
		t.Fatalf("replay = %+v, %v, naming calls %d", again, err, len(*calls))
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("replay took too long")
	}
}
