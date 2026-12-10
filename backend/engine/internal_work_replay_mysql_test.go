package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestReplayInternalWorkVerifiedTargetsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	conn, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := conn.DB()
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldClassify := db.DB, classifyInternalWork
	oldName, oldCopy := nameInternalWorkTitle, summarizeInternalWorkCopy
	db.DB = conn
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "Ghi nhận yêu cầu mới" }
	summarizeInternalWorkCopy = func(context.Context, InternalWorkTurn, bool) internalWorkCopySummary {
		return internalWorkCopySummary{Title: "Ghi nhận yêu cầu mới"}
	}
	t.Cleanup(func() {
		db.DB, classifyInternalWork = oldDB, oldClassify
		nameInternalWorkTitle, summarizeInternalWorkCopy = oldName, oldCopy
		_ = pool.Close()
	})
	if err := conn.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}
	tenantID := pkg.NewUUID()
	t.Cleanup(func() {
		for _, table := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}} {
			if err := conn.Where("tenant_id = ?", tenantID).Delete(table).Error; err != nil {
				t.Error(err)
			}
		}
	})

	now := time.Now()
	openFixture := func(id, title string, at time.Time) models.CustomerCase {
		t.Helper()
		result, err := casework.Save(t.Context(), casework.Input{
			TenantID: tenantID, ChannelID: "pz", ThreadType: "user", ThreadID: "dealer", SenderID: "dealer",
			TurnID: id, Source: "personal_zalo", Title: title, Detail: title, MessageIDs: []string{id}, At: at,
		})
		if err != nil || result.ID == "" || !strings.HasPrefix(result.DisplayRef(), "T") {
			t.Fatalf("save fixture %q = %+v, %v", id, result, err)
		}
		return result
	}
	shirt := openFixture("shirt", "Đổi áo Apollo Man XL", now.Add(-48*time.Hour))
	helmet := openFixture("helmet", "Đổi nón Storm", now.Add(-47*time.Hour))
	makeTurn := func(id, content string) InternalWorkTurn {
		return InternalWorkTurn{
			TenantID: tenantID, ChannelID: "pz", ThreadType: "user", ThreadID: "dealer", SenderID: "dealer",
			TurnID: id, Source: "personal_zalo", Text: content, At: now, MessageIDs: []string{id},
			LinkEvidence:  caselink.Evidence{Messages: []caselink.Message{{ID: id, Text: content}}},
			SuppressAlert: true,
		}
	}

	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, _ []InternalWorkMention) (internalWorkDecision, error) {
		if turn.verifiedWorkIndex != 0 {
			t.Fatalf("unexpected verified target = %+v", candidates[turn.verifiedWorkIndex-1])
		}
		// Replay an overconfident old matcher that tries to attach unrelated stock returns.
		return internalWorkDecision{Action: "update", Existing: 1, Title: "Đổi áo Apollo Man XL", Detail: "Gửi lại nón"}, nil
	}
	unrelated := makeTurn("mismatch", "Gửi lại nón này")
	probe := makeTurn("probe", "Gửi lại nón này #"+shirt.DisplayRef())
	previousClassify := classifyInternalWork
	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		return internalWorkDecision{Action: "create", Title: "Gửi lại nón", Detail: "Yêu cầu riêng"}, nil
	}
	if result, err := TrackInternalWorkFollowup(t.Context(), probe, shirt.ID); err != nil || result.Event.ID != "" {
		t.Fatalf("fast route consumed a separate request: %+v, %v", result, err)
	}
	classifyInternalWork = previousClassify
	unrelated.Text += "\nMã được AI đọc từ video: #" + shirt.DisplayRef()
	mismatch, err := TrackInternalWorkOutcome(t.Context(), unrelated)
	if err != nil || mismatch.Event.Kind != "opened" || mismatch.Work.ID == shirt.ID || mismatch.Work.ID == helmet.ID {
		t.Fatalf("wrong model merge = %+v, %v", mismatch, err)
	}
	conflictTurn := makeTurn("conflict", "Gửi lại nón này #"+helmet.DisplayRef())
	conflict, err := RecordInternalWorkReplyOutcome(t.Context(), conflictTurn, "shirt", "")
	if err != nil || !conflict.Matched || conflict.Event.Kind != "opened" || conflict.Work.ID == shirt.ID || conflict.Work.ID == helmet.ID {
		t.Fatalf("code versus native reply = %+v, %v", conflict, err)
	}
	mixed := makeTurn("mixed", "#"+shirt.DisplayRef()+" Đổi áo Apollo sang cỡ L")
	mixed.MessageIDs = append(mixed.MessageIDs, "separate-helmet")
	mixed.LinkEvidence.Messages = append(mixed.LinkEvidence.Messages, caselink.Message{ID: "separate-helmet", Text: "Nhờ gửi lại nón Storm"})
	mixed.Text += "\nNhờ gửi lại nón Storm"
	batched, err := TrackInternalWorkOutcome(t.Context(), mixed)
	if err != nil || batched.Event.Kind != "opened" || batched.Work.ID == shirt.ID {
		t.Fatalf("batch with unattributed bubble = %+v, %v", batched, err)
	}
	for _, old := range []models.CustomerCase{shirt, helmet} {
		var count int64
		if err := conn.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", old.ID).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("old case %s changed: %d events, %v", old.DisplayRef(), count, err)
		}
	}

	// An exact old code is usable past the direct-chat candidate limit.
	for index := 0; index < casework.RecentOpenLimit; index++ {
		openFixture(fmt.Sprintf("newer-%d", index), "Soạn hàng", now.Add(-time.Hour))
	}
	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, _ []InternalWorkMention) (internalWorkDecision, error) {
		if turn.verifiedWorkIndex == 0 || candidates[turn.verifiedWorkIndex-1].ID != shirt.ID {
			t.Fatal("exact old code was lost outside the recent window")
		}
		return internalWorkDecision{Action: "update", Existing: turn.verifiedWorkIndex, Title: "Không ghi đè tiêu đề", Detail: "Khách đổi sang size L."}, nil
	}
	updateTurn := makeTurn("update", "#"+shirt.DisplayRef()+" Mẫu áo Apollo đổi sang cỡ L")
	update, err := TrackInternalWorkOutcome(t.Context(), updateTurn)
	if err != nil || update.Work.ID != shirt.ID || update.Work.Title != shirt.Title || update.Event.Kind != "followup" ||
		update.Event.ID == "" || !strings.Contains(update.Event.Text, "đổi sang cỡ L") {
		t.Fatalf("verified update = %+v, %v", update, err)
	}

	// Replay the same input after storage, simulating a failure before delivery.
	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		t.Error("replayed event should not depend on a second classification")
		return internalWorkDecision{}, errors.New("model offline")
	}
	replayed, err := TrackInternalWorkOutcome(t.Context(), updateTurn)
	if err != nil || !replayed.Repeated || replayed.Event.ID != update.Event.ID || replayed.Event.Text != update.Event.Text {
		t.Fatalf("committed update replay = %+v, %v", replayed, err)
	}
	attempts := 0
	send := func() bool {
		attempts++
		return attempts == 2
	}
	if DeliverInternalWorkNotice(t.Context(), update, send) {
		t.Fatal("a failed send was reported as delivered")
	}
	if !DeliverInternalWorkNotice(t.Context(), replayed, send) || !DeliverInternalWorkNotice(t.Context(), replayed, send) || attempts != 2 {
		t.Fatalf("the saved update was lost or sent twice after recovery: attempts=%d", attempts)
	}
	var count int64
	if err := conn.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND kind = ?", shirt.ID, "followup").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("replay added another follow-up: %d, %v", count, err)
	}
}
