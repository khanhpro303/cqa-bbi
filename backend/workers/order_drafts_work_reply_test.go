package workers

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPendingZaloOrderReplyReadsOnlyMatchingDraft(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		_ = pool.Close()
	})

	at := time.Now().Truncate(time.Millisecond)
	draft := models.OrderAction{
		ZaloUserID: "customer", ZaloGroupID: "group", CreatedAt: at.Add(-time.Minute),
		Summary: "fixture" + orderactions.ConfirmationFooter(orderactions.DraftTTL),
	}
	var reads int
	var readFails bool
	if err := database.Callback().Query().After("gorm:query").Register("test:pending-order", func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*models.OrderAction); ok {
			reads++
			if readFails {
				_ = tx.AddError(errors.New("database unavailable"))
				return
			}
			*row = draft
		}
	}); err != nil {
		t.Fatal(err)
	}

	payload := ZaloWebhookPayload{
		SignatureVerified: true, EventName: "user_send_group_text", Timestamp: strconv.FormatInt(at.UnixMilli(), 10),
	}
	payload.Message.MsgID, payload.Sender.ID, payload.Recipient.ID = "reply", "customer", "group"
	payload.Message.Text = orderactions.ConfirmText
	pending := func(hasSession bool) bool {
		t.Helper()
		ok, err := isPendingZaloOrderReply(t.Context(), "tenant", "work-key", "group", payload, hasSession)
		if err != nil {
			t.Fatalf("pending order reply: %v", err)
		}
		return ok
	}
	if !pending(false) {
		t.Fatal("valid pending confirmation must stay on its original route")
	}
	payload.Sender.ID = "other-customer"
	if pending(false) {
		t.Fatal("another customer's draft blocked case update")
	}
	payload.Sender.ID, payload.Message.Text = "customer", "Dạ cho em đổi qua size L."
	if pending(true) || reads != 2 {
		t.Fatalf("ordinary case followup should skip the draft lookup, reads=%d", reads)
	}
	// An unreadable draft is not "no draft": the turn is retried instead of
	// filing the confirmation as durable work.
	payload.Message.Text, readFails = orderactions.ConfirmText, true
	if ok, err := isPendingZaloOrderReply(t.Context(), "tenant", "work-key", "group", payload, false); ok || err == nil {
		t.Fatalf("unreadable draft = %v, %v; want an error", ok, err)
	}
}
