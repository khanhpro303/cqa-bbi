package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	alertReplyAssignee = "55002"
	alertReplyGiver    = "55003"
	alertReplyCustomer = "55004"
)

type alertReplyWorld struct {
	tenant string
	bot    models.Channel
	staff  models.ZaloWhitelist // in charge of the work
	giver  models.ZaloWhitelist

	mu  sync.Mutex
	dms map[string][]string
}

func (w *alertReplyWorld) sent(uid string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.dms[uid]...)
}

func newAlertReplyWorld(t *testing.T) *alertReplyWorld {
	t.Helper()
	w := &alertReplyWorld{tenant: connectAIUsageMySQL(t), dms: map[string][]string{}}
	oldRedis := db.RedisClient
	db.RedisClient = unansweredHandoverTestRedis(t)
	t.Cleanup(func() { db.RedisClient = oldRedis })
	now := time.Now().UTC()
	w.bot = models.Channel{TenantID: w.tenant, ID: pkg.NewUUID(), ChannelType: "personal_zalo_import", ExternalID: "55001", IsActive: true,
		PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("test"), Metadata: "{}"}
	w.staff = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: w.tenant, ChannelID: w.bot.ID, UserID: pkg.NewUUID(), ZaloUserID: alertReplyAssignee, Name: "Bình", Status: "active"}
	w.giver = models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: w.tenant, ChannelID: w.bot.ID, ZaloUserID: alertReplyGiver, Name: "Tùng", Status: "active"}
	t.Cleanup(func() {
		db.DB.Where("channel_id=?", w.bot.ID).Delete(&models.PersonalZaloThreadApproval{})
		for _, m := range []any{&models.NotificationLog{}, &models.InternalWorkAlertMessage{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.ZaloWhitelist{}, &models.UserTenant{}, &models.Channel{}} {
			db.DB.Where("tenant_id=?", w.tenant).Delete(m)
		}
		db.DB.Where("id=?", w.staff.UserID).Delete(&models.User{})
		db.DB.Where("id=?", w.tenant).Delete(&models.Tenant{})
	})
	rows := []any{
		&models.Tenant{ID: w.tenant, Name: "test", Slug: w.tenant, Settings: "{}"}, &w.bot,
		&models.User{ID: w.staff.UserID, Email: w.staff.UserID + "@example.test"},
		&models.UserTenant{TenantID: w.tenant, UserID: w.staff.UserID, Role: "member", Permissions: "{}"},
		&w.staff, &w.giver,
	}
	for _, uid := range []string{alertReplyAssignee, alertReplyGiver, alertReplyCustomer} {
		rows = append(rows, &models.PersonalZaloThreadApproval{ChannelID: w.bot.ID, AccountExternalID: w.bot.ExternalID,
			ThreadType: "user", ThreadID: uid, Status: "approved", Present: true, FirstSeenAt: now})
	}
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	gateway := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var msg struct{ RecipientID, Text string }
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.dms[msg.RecipientID] = append(w.dms[msg.RecipientID], msg.Text)
		_, _ = fmt.Fprintf(rw, `{"status":"sent","messageId":"%s%d"}`, msg.RecipientID, len(w.dms[msg.RecipientID]))
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	return w
}

// alerted is group work whose alert reached the person in charge as messageID.
func (w *alertReplyWorld) alerted(t *testing.T, messageID, reporter string, edit func(*models.CustomerCase)) models.CustomerCase {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	work := models.CustomerCase{ID: pkg.NewUUID(), TenantID: w.tenant, ChannelID: w.bot.ID, CaseKind: casework.Kind, WorkRef: "R" + pkg.NewUUID()[:8],
		SubjectType: "group", SubjectID: "55900", ZaloGroupID: "55900", ZaloUserID: reporter, ReporterName: "Tùng", Title: "Tìm link shop", Images: "[]", Status: "open",
		AssigneeWhitelistID: w.staff.ID, AssigneeID: w.staff.UserID, AssigneeName: "Bình", CreatedAt: now, UpdatedAt: now}
	if edit != nil {
		edit(&work)
	}
	if err := db.DB.Create(&work).Error; err != nil {
		t.Fatal(err)
	}
	if err := casework.SaveAlertMessage(t.Context(), work, w.bot.ID, alertReplyAssignee, messageID); err != nil {
		t.Fatal(err)
	}
	return work
}

func (w *alertReplyWorld) answer(t *testing.T, quoted string) (string, bool) {
	t.Helper()
	reply, handled, err := AnswerInternalWorkAlert(t.Context(), casework.AlertReply{TenantID: w.tenant, ChannelID: w.bot.ID,
		SenderID: alertReplyAssignee, QuotedID: quoted, TurnID: "turn-" + quoted, Text: "Cho em xin link shop"}, false)
	if err != nil {
		t.Fatal(err)
	}
	return reply, handled
}

func TestAnswerInternalWorkAlertTellsTheGiverOnceMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	work := w.alerted(t, "alert-1", alertReplyGiver, nil)

	reply, handled := w.answer(t, "alert-1")
	again, _ := w.answer(t, "alert-1")

	if !handled || !strings.Contains(reply, "#"+work.WorkRef) || !strings.Contains(reply, "đã báo Tùng") {
		t.Fatalf("handled=%t reply=%q", handled, reply)
	}
	if again != reply {
		t.Errorf("a retried turn answered differently: %q", again)
	}
	told := w.sent(alertReplyGiver)
	if len(told) != 1 || !strings.Contains(told[0], "#"+work.WorkRef) || !strings.Contains(told[0], "Bình: Cho em xin link shop") {
		t.Fatalf("giver messages: %q", told)
	}
	if len(w.sent(alertReplyAssignee)) != 0 {
		t.Error("the writer was alerted about their own note")
	}
}

func TestAnswerInternalWorkAlertNeverMessagesACustomerMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	work := w.alerted(t, "alert-1", alertReplyCustomer, nil)

	reply, handled := w.answer(t, "alert-1")

	if !handled || !strings.Contains(reply, "Đã ghi chú vào việc #"+work.WorkRef) || strings.Contains(reply, "báo") {
		t.Fatalf("handled=%t reply=%q", handled, reply)
	}
	if told := w.sent(alertReplyCustomer); len(told) != 0 {
		t.Fatalf("customer received an internal note: %q", told)
	}
}

func TestAnswerInternalWorkAlertSaysWhenTheGiverWasNotToldMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	w.alerted(t, "alert-1", alertReplyGiver, nil)
	if err := db.DB.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id=? AND thread_id=?", w.bot.ID, alertReplyGiver).
		Update("present", false).Error; err != nil {
		t.Fatal(err)
	}

	reply, handled := w.answer(t, "alert-1")

	if !handled || !strings.Contains(reply, "Đã ghi chú") || !strings.Contains(reply, "chưa nhắn được cho Tùng") {
		t.Fatalf("handled=%t reply=%q", handled, reply)
	}
}

func TestAnswerInternalWorkAlertExplainsARefusalMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	for _, tc := range []struct {
		name, want string
		edit       func(*models.CustomerCase)
		before     func(*testing.T)
	}{
		{name: "someone else is in charge", want: "do Tùng phụ trách", edit: func(c *models.CustomerCase) {
			c.AssigneeWhitelistID, c.AssigneeID, c.AssigneeName = w.giver.ID, "", "Tùng"
		}},
		{name: "nobody is in charge", want: "chưa có người phụ trách", edit: func(c *models.CustomerCase) {
			c.AssigneeWhitelistID, c.AssigneeID, c.AssigneeName = "", "", ""
		}},
		{name: "closed work", want: "đã đóng", edit: func(c *models.CustomerCase) { c.Status = "resolved" }},
		{name: "no CQA account", want: "chưa gắn với tài khoản CQA", before: func(t *testing.T) {
			if err := db.DB.Model(&w.staff).Update("user_id", "").Error; err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := pkg.NewUUID()
			w.alerted(t, id, alertReplyGiver, tc.edit)
			if tc.before != nil {
				tc.before(t)
			}

			reply, handled := w.answer(t, id)

			if !handled || !strings.Contains(reply, tc.want) || strings.Contains(reply, "Đã ghi chú") {
				t.Fatalf("handled=%t reply=%q, want %q", handled, reply, tc.want)
			}
			if told := w.sent(alertReplyGiver); len(told) != 0 {
				t.Fatalf("a refused note was passed on: %q", told)
			}
		})
	}
}

func TestAnswerInternalWorkAlertLeavesOtherQuotesAloneMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)

	if reply, handled := w.answer(t, "not-an-alert"); handled || reply != "" {
		t.Fatalf("handled=%t reply=%q", handled, reply)
	}
}

func TestAnswerInternalWorkAlertMasksSecretsMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	work := w.alerted(t, "alert-secret", alertReplyGiver, nil)

	if _, handled, err := AnswerInternalWorkAlert(t.Context(), casework.AlertReply{TenantID: w.tenant, ChannelID: w.bot.ID,
		SenderID: alertReplyAssignee, QuotedID: "alert-secret", TurnID: "turn-secret", Text: "shop đây, mật khẩu: abc123"}, false); err != nil || !handled {
		t.Fatalf("handled=%t err=%v", handled, err)
	}

	var note models.CustomerCaseEvent
	if err := db.DB.Where("case_id = ?", work.ID).Take(&note).Error; err != nil {
		t.Fatal(err)
	}
	if told := strings.Join(w.sent(alertReplyGiver), "\n"); strings.Contains(note.Text+told, "abc123") || !strings.Contains(note.Text, "shop đây") {
		t.Fatalf("note=%q told=%q", note.Text, told)
	}
}

func TestAnswerInternalWorkAlertLeavesOthersToAListeningBotMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	w.alerted(t, "alert-other", alertReplyGiver, func(work *models.CustomerCase) {
		work.AssigneeWhitelistID, work.AssigneeID, work.AssigneeName = w.giver.ID, "", "Tùng"
	})
	reply := casework.AlertReply{TenantID: w.tenant, ChannelID: w.bot.ID, SenderID: alertReplyAssignee, QuotedID: "alert-other", TurnID: "t", Text: "việc này tới đâu rồi"}

	_, listening, err := AnswerInternalWorkAlert(t.Context(), reply, true)
	if err != nil || listening {
		t.Fatalf("a question to the bot was taken: handled=%t err=%v", listening, err)
	}
	answer, idle, err := AnswerInternalWorkAlert(t.Context(), reply, false)
	if err != nil || !idle || !strings.Contains(answer, "do Tùng phụ trách") {
		t.Fatalf("answer=%q handled=%t err=%v", answer, idle, err)
	}
}

func TestSendInternalWorkAlertAnswerKeepsOneDeliveryPerMessage(t *testing.T) {
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	var ids []string
	gateway := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var msg struct{ DeliveryID string }
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
		}
		ids = append(ids, msg.DeliveryID)
		_, _ = fmt.Fprint(rw, `{"status":"sent","messageId":"1"}`)
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)
	bot := models.Channel{TenantID: "tenant", ID: "bot", ChannelType: "personal_zalo_import", ExternalID: "55001"}

	for _, turn := range []string{"m1", "m1", "m2"} {
		if err := SendInternalWorkAlertAnswer(t.Context(), bot, alertReplyAssignee, turn, "Đã ghi chú"); err != nil {
			t.Fatal(err)
		}
	}

	if len(ids) != 3 || ids[0] == "" || ids[0] != ids[1] || ids[0] == ids[2] {
		t.Fatalf("delivery IDs = %q", ids)
	}
}

func TestAnswerInternalWorkAlertConfirmsTheNoteWhenTellingTheGiverFailsMySQL(t *testing.T) {
	w := newAlertReplyWorld(t)
	work := w.alerted(t, "alert-broken", alertReplyGiver, nil)
	const failing = "test:channel_unreadable"
	if err := db.DB.Callback().Query().Before("gorm:query").Register(failing, func(tx *gorm.DB) {
		// The note is written in a transaction; only what follows it breaks.
		_, saving := tx.Statement.ConnPool.(gorm.TxCommitter)
		if _, ok := tx.Statement.Dest.(*models.Channel); ok && !saving {
			_ = tx.AddError(errors.New("database is down"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(failing) })

	answer, handled := w.answer(t, "alert-broken")

	if !handled || !strings.Contains(answer, "Đã ghi chú vào") || !strings.Contains(answer, "chưa nhắn được cho người giao việc") {
		t.Fatalf("answer=%q handled=%t", answer, handled)
	}
	var notes int64
	if err := db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ? AND kind = ?", work.ID, "followup").Count(&notes).Error; err != nil || notes != 1 {
		t.Fatalf("notes=%d err=%v", notes, err)
	}
}
