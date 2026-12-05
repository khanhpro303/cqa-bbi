package casework_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func connectMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}
}

func TestSaveTracksInternalWorkWithoutEnteringComplaintQueueMySQL(t *testing.T) {
	connectMySQL(t)
	ctx := context.Background()
	tenant := "casework-integration"
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})

	openedAt := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	input := casework.Input{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "group",
		SenderID: "customer", TurnID: "message-one", Source: "internbot", Ref: "8231461891e0",
		Title: "Nhờ kho soạn hàng", Detail: "1 áo XL, 1 áo XXL, 1 quần XXL", At: openedAt,
	}
	created, err := casework.Save(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if created.CaseKind != casework.Kind || created.WorkRef != input.Ref || created.Status != customercases.StatusOpen {
		t.Fatalf("unexpected work: %+v", created)
	}
	retried, err := casework.Save(ctx, input)
	if err != nil || retried.ID != created.ID {
		t.Fatalf("retry = %+v, %v", retried, err)
	}

	input.TurnID, input.ExistingID, input.Title = "message-two", created.ID, "Kho đã nhận yêu cầu"
	input.At = openedAt.Add(time.Hour)
	updated, err := casework.Save(ctx, input)
	if err != nil || updated.ID != created.ID || updated.Title != input.Title {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	var events int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", created.ID).Count(&events)
	if events != 2 {
		t.Fatalf("events = %d, want 2", events)
	}
	if complaints := customercases.OpenCases(ctx, tenant, "group", "group", ""); len(complaints) != 0 {
		t.Fatalf("internal work entered complaint context: %+v", complaints)
	}

	doneAt := openedAt.Add(3 * time.Hour)
	if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", created.ID).
		Updates(map[string]any{"status": customercases.StatusResolved, "resolved_at": doneAt}).Error; err != nil {
		t.Fatal(err)
	}
	input.TurnID, input.Title, input.At = "message-three", "Tin đến sau khi hoàn tất", doneAt.Add(time.Hour)
	done, err := casework.Save(ctx, input)
	if err != nil || done.Status != customercases.StatusResolved || done.Title == input.Title {
		t.Fatalf("completed work was changed or reopened: %+v, %v", done, err)
	}
	open, err := casework.FindOpen(ctx, tenant, "personal", "group", "group")
	if err != nil || len(open) != 0 {
		t.Fatalf("open work = %+v, %v", open, err)
	}
}

func TestRecordReplyFindsDurableWorkAfterFiveDaysAndAvoidsDuplicatesMySQL(t *testing.T) {
	connectMySQL(t)
	ctx := context.Background()
	tenant := "casework-reply-integration"
	cleanup := func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	}
	cleanup()
	t.Cleanup(cleanup)

	openedAt := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	original, err := casework.Save(ctx, casework.Input{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "dealer-group",
		SenderID: "customer", TurnID: "original-message", Source: "internbot",
		Title: "Xử lý đổi phụ kiện OF600", Detail: "Đổi miếng nhựa lót size M-XXL.",
		MessageIDs: []string{"original-message", "collected-original"}, At: openedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	// More than the normal eight candidate works must not hide the exact link.
	for i := 0; i < 9; i++ {
		_, err := casework.Save(ctx, casework.Input{
			TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "dealer-group",
			SenderID: "customer", TurnID: "newer-message-" + string(rune('a'+i)), Source: "internbot",
			Title: "Việc mới", Detail: "Một việc khác.", At: openedAt.Add(time.Duration(i+1) * time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	reply := casework.ReplyInput{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "dealer-group",
		SenderID: "customer", TurnID: "reply-after-five-days", Source: "internbot",
		Text: "Phụ kiện này vẫn chưa xử lý xong", OriginalMessageID: "collected-original",
		MessageIDs: []string{"reply-bubble-alias"}, At: openedAt.Add(5 * 24 * time.Hour),
	}
	result, err := casework.RecordReply(ctx, reply)
	if err != nil || !result.Matched || !result.Open || !result.Updated || result.Work.ID != original.ID {
		t.Fatalf("five-day reply = %+v, %v", result, err)
	}
	var events int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ? AND case_id = ?", tenant, original.ID).Count(&events)
	if events != 2 {
		t.Fatalf("events after exact update = %d, want 2", events)
	}
	if retried, err := casework.RecordReply(ctx, reply); err != nil || !retried.Matched || retried.Updated {
		t.Fatalf("idempotent retry = %+v, %v", retried, err)
	}
	db.DB.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ? AND case_id = ?", tenant, original.ID).Count(&events)
	if events != 2 {
		t.Fatalf("retry created a duplicate event: %d", events)
	}

	chain := reply
	chain.TurnID = "reply-one-month-later"
	chain.Text = "Em kiểm tra tiếp giúp chị"
	chain.OriginalMessageID = "reply-bubble-alias"
	chain.MessageIDs = nil
	chain.At = openedAt.Add(35 * 24 * time.Hour)
	chained, err := casework.RecordReply(ctx, chain)
	if err != nil || !chained.Updated || chained.Work.ID != original.ID {
		t.Fatalf("reply chain = %+v, %v", chained, err)
	}

	resolvedAt := chain.At.Add(time.Hour)
	if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", original.ID).
		Updates(map[string]any{"status": customercases.StatusResolved, "resolved_at": resolvedAt}).Error; err != nil {
		t.Fatal(err)
	}
	closed := chain
	closed.TurnID = "reply-to-resolved-work"
	closed.Text = "Cảm ơn em"
	closed.OriginalMessageID = chain.TurnID
	closed.At = resolvedAt.Add(24 * time.Hour)
	closedResult, err := casework.RecordReply(ctx, closed)
	if err != nil || !closedResult.Matched || closedResult.Open || closedResult.Updated {
		t.Fatalf("resolved work reply = %+v, %v", closedResult, err)
	}
	closedChain := closed
	closedChain.TurnID = "reply-to-closed-reply"
	closedChain.OriginalMessageID = closed.TurnID
	closedChain.At = closed.At.Add(30 * 24 * time.Hour)
	closedChainResult, err := casework.RecordReply(ctx, closedChain)
	if err != nil || !closedChainResult.Matched || closedChainResult.Open || closedChainResult.Updated {
		t.Fatalf("closed reply chain = %+v, %v", closedChainResult, err)
	}
}

func TestRecordReplyBackfillsLegacyOATurnIdentityMySQL(t *testing.T) {
	connectMySQL(t)
	ctx := context.Background()
	tenant := "casework-legacy-reply"
	cleanup := func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	}
	cleanup()
	t.Cleanup(cleanup)

	const legacyTurn = "oa-derived-original-turn"
	work, err := casework.Save(ctx, casework.Input{
		TenantID: tenant, ChannelID: "oa", ThreadType: "group", ThreadID: "oa-group",
		SenderID: "customer", TurnID: legacyTurn, Source: "zalo_oa",
		Title: "Kiểm tra bảo hành", Detail: "Kiểm tra sản phẩm lỗi.", At: time.Now().Add(-180 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a case created before durable native message mappings existed.
	if err := db.DB.Where("tenant_id = ? AND case_id = ?", tenant, work.ID).Delete(&models.InternalWorkMessageLink{}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := casework.RecordReply(ctx, casework.ReplyInput{
		TenantID: tenant, ChannelID: "oa", ThreadType: "group", ThreadID: "oa-group",
		SenderID: "customer", TurnID: "native-current", Source: "zalo_oa", Text: "Nhờ kiểm tra lại",
		OriginalMessageID: "native-original", OriginalTurnID: legacyTurn,
		MessageIDs: []string{"native-current"}, At: time.Now(),
	})
	if err != nil || !result.Matched || !result.Updated || result.Work.ID != work.ID {
		t.Fatalf("legacy OA reply = %+v, %v", result, err)
	}
	var links []models.InternalWorkMessageLink
	if err := db.DB.Where("tenant_id = ? AND case_id = ?", tenant, work.ID).Find(&links).Error; err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 {
		t.Fatalf("legacy backfill/current mappings = %+v", links)
	}
}
