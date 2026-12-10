package engine

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRecordInternalWorkReplyUsesPersistedCollectedMessageIDsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldClassifier := db.DB, classifyInternalWork
	db.DB = database
	t.Cleanup(func() {
		db.DB, classifyInternalWork = oldDB, oldClassifier
		_ = pool.Close()
	})
	if err := database.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}

	var replyClassifications atomic.Int32
	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, _ []models.CustomerCase, _ []InternalWorkMention) (internalWorkDecision, error) {
		if turn.verifiedWorkIndex > 0 {
			replyClassifications.Add(1)
			return internalWorkDecision{
				Action: "update", Existing: turn.verifiedWorkIndex, Title: "Đổi sang cỡ L",
				Detail: "Khách đổi sang cỡ L.", Evidence: "đổi sang cỡ L", PriorEvidence: "OF600 cỡ M",
			}, nil
		}
		return internalWorkDecision{
			Action: "create", Title: "Xử lý bảo hành miếng lót", Detail: "Kiểm tra mẫu giả lập OF600 cỡ M.",
			Evidence: "kiểm tra hộ",
		}, nil
	}

	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		for _, table := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}} {
			if err := database.Where("tenant_id = ?", tenant).Delete(table).Error; err != nil {
				t.Error(err)
			}
		}
	})
	for _, source := range []string{"zalo_oa", "personal_zalo", "internbot"} {
		t.Run(source, func(t *testing.T) {
			today := time.Now().UTC()
			original := InternalWorkTurn{
				TenantID: tenant, ChannelID: source, ThreadType: "group", ThreadID: "fixture-group", SenderID: "fixture-sender",
				TurnID: "fixture-collected-anchor", Source: source, EvaluateNew: true,
				MessageIDs: []string{"fixture-source-1", "fixture-source-2"}, Text: "Nhờ kiểm tra hộ mẫu thử.",
				At: today.AddDate(0, -7, -5),
			}
			opened, err := TrackInternalWork(t.Context(), original)
			if err != nil || opened.ID == "" {
				t.Fatalf("open original work = %+v, %v", opened, err)
			}
			followup := original
			followup.SenderID, followup.TurnID, followup.At = "other-fixture-sender", "fixture-followup", today
			followup.MessageIDs = []string{"fixture-followup"}
			followup.Text = "Nhờ đổi sang cỡ L. OTP: 987654"
			var replies sync.WaitGroup
			for range 2 {
				replies.Go(func() {
					result, err := RecordInternalWorkReplyOutcome(t.Context(), followup, "fixture-source-2", "")
					if !result.Matched || result.Event.Kind != "followup" || result.Event.ID == "" || err != nil {
						t.Errorf("match archived source bubble = %+v, %v", result, err)
					}
				})
			}
			replies.Wait()
			var events []models.CustomerCaseEvent
			if err := database.Where("case_id = ?", opened.ID).Order("created_at").Find(&events).Error; err != nil {
				t.Fatal(err)
			}
			if len(events) != 2 || events[1].Kind != "followup" ||
				!strings.Contains(events[1].Text, "đổi sang cỡ L") || strings.Contains(events[1].Text, "987654") {
				t.Fatalf("expected one redacted follow-up on the original work, got %+v", events)
			}
			var count int64
			if err := database.Model(&models.CustomerCase{}).Where("tenant_id = ? AND channel_id = ?", tenant, source).Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("number of work items = %d, %v", count, err)
			}
		})
	}
	if replyClassifications.Load() < 3 {
		t.Fatalf("expected a semantic comparison per linked reply, got %d calls", replyClassifications.Load())
	}
}
