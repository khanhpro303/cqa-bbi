package appchat

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func testStore(t *testing.T) (Store, Owner, Owner) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, true); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
	tenant := uuid.NewString()
	owners := []Owner{{tenant, uuid.NewString()}, {tenant, uuid.NewString()}}
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "App chat", Slug: "ac-" + tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, owner := range owners {
		for _, row := range []any{&models.User{ID: owner.UserID, Email: owner.UserID + "@example.test", PasswordHash: "x", Name: "Lan"},
			&models.UserTenant{UserID: owner.UserID, TenantID: tenant, Role: "member"}} {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() {
		for _, model := range append(Tables(), &models.UserTenant{}) {
			db.DB.Where("tenant_id = ?", tenant).Delete(model)
		}
		db.DB.Where("id IN ?", []string{owners[0].UserID, owners[1].UserID}).Delete(&models.User{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	return Store{DB: db.DB}, owners[0], owners[1]
}

func (s Store) mustAsk(t *testing.T, owner Owner, q Question) (models.AppChat, models.AppChatMessage, models.AppChatMessage) {
	t.Helper()
	chat, question, answer, err := s.Ask(t.Context(), owner, q)
	if err != nil {
		t.Fatal(err)
	}
	return chat, question, answer
}

func (s Store) mustFinish(t *testing.T, owner Owner, id, text string) {
	t.Helper()
	if ok, err := s.Finish(t.Context(), owner, id, Done, text, "", []Step{{Tool: "lookup_order", Status: "done"}}, nil); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
}

func TestAskMySQL(t *testing.T) {
	s, lan, minh := testStore(t)
	ctx := t.Context()
	for _, text := range []string{"  ", strings.Repeat("đ", MaxText+1)} {
		if _, _, _, err := s.Ask(ctx, lan, Question{Text: text}); !errors.Is(err, ErrInvalid) {
			t.Errorf("a text of %d bytes: %v", len(text), err)
		}
	}
	if _, _, _, err := s.Ask(ctx, Owner{lan.TenantID, uuid.NewString()}, Question{Text: "a"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone who is not a member: %v", err)
	}
	chat, first, answer := s.mustAsk(t, lan, Question{Text: "Đơn của\nanh Huy đâu?", Page: "/orders"})
	if chat.Title != "Đơn của anh Huy đâu?" || answer.Status != Running || !first.CreatedAt.Before(answer.CreatedAt) {
		t.Errorf("chat = %+v, answer = %+v", chat, answer)
	}
	// One answer at a time, in any chat; a colleague is not concerned.
	if _, _, _, err := s.Ask(ctx, lan, Question{Text: "b"}); !errors.Is(err, ErrBusy) {
		t.Errorf("a second question at once: %v", err)
	}
	s.mustAsk(t, minh, Question{Text: "b"})
	s.mustFinish(t, lan, answer.ID, "Đang giao.")
	if ok, err := s.Finish(ctx, lan, answer.ID, Failed, "", "ai_failed", nil, nil); ok || err != nil {
		t.Errorf("an answer ended twice: %t, %v", ok, err)
	}

	// Nobody else reads, continues, renames or deletes the chat.
	if _, _, _, err := s.Chat(ctx, minh, chat.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague reads it: %v", err)
	}
	if _, _, _, err := s.Chat(ctx, Owner{uuid.NewString(), lan.UserID}, chat.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("read from another company: %v", err)
	}
	if _, err := s.Message(ctx, minh, answer.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague reads a message: %v", err)
	}
	if err := errors.Join(s.Rename(ctx, minh, chat.ID, "x"), s.Delete(ctx, minh, chat.ID)); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague changes it: %v", err)
	}

	// Asking again from an earlier message removes what followed it; what the
	// member already confirmed stays on record.
	_, second, reply := s.mustAsk(t, lan, Question{ChatID: chat.ID, Text: "Đặt thêm"})
	confirmed := models.AppChatAction{TenantID: lan.TenantID, UserID: lan.UserID, ChatID: chat.ID, MessageID: reply.ID, Tool: "draft_order_create", Arguments: []byte(`{}`), Card: []byte(`{}`)}
	waiting := confirmed
	for _, action := range []*models.AppChatAction{&confirmed, &waiting} {
		if err := s.Propose(ctx, action); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Claim(ctx, lan, confirmed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(ctx, lan, confirmed.ID, Succeeded, "Đã tạo đơn"); err != nil {
		t.Fatal(err)
	}
	s.mustFinish(t, lan, reply.ID, "Thẻ đang chờ.")
	if _, _, _, err := s.Ask(ctx, lan, Question{ChatID: chat.ID, Replaces: reply.ID, Text: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("replacing an answer: %v", err)
	}
	_, edited, third := s.mustAsk(t, lan, Question{ChatID: chat.ID, Replaces: second.ID, Text: "Đặt 3 cái"})
	_, messages, actions, err := s.Chat(ctx, lan, chat.ID)
	if err != nil || len(messages) != 4 || messages[2].ID != edited.ID || messages[3].ID != third.ID {
		t.Fatalf("messages = %+v, %v", messages, err)
	}
	// It stands under the answer that took their place.
	if len(actions) != 1 || actions[0].ID != confirmed.ID || actions[0].MessageID != third.ID {
		t.Errorf("actions = %+v", actions)
	}
	earlier, _, err := s.History(ctx, lan, chat.ID, edited.CreatedAt)
	if err != nil || len(earlier) != 2 || earlier[0].ID != first.ID {
		t.Errorf("history = %+v, %v", earlier, err)
	}

	// An answer whose server stopped does not hold the member up.
	if err := db.DB.Model(&models.AppChatMessage{}).Where("id = ?", third.ID).UpdateColumn("created_at", time.Now().UTC().Add(-TurnTimeout-turnGrace-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if lost, err := s.Message(ctx, lan, third.ID); err != nil || lost.Status != Failed || lost.Error != "interrupted" {
		t.Errorf("a lost answer = %+v, %v", lost, err)
	}
	s.mustAsk(t, lan, Question{ChatID: chat.ID, Text: "Còn đó không?"})
}

// A chart is a part of the answer: kept with it, and gone with it, also from
// the empty row that counts for the daily limit.
func TestChartsGoWithTheAnswerMySQL(t *testing.T) {
	s, lan, _ := testStore(t)
	ctx := t.Context()
	pie, err := ParseChart([]byte(validChart("pie")))
	if err != nil {
		t.Fatal(err)
	}
	chat, _, answer := s.mustAsk(t, lan, Question{Text: "Vẽ biểu đồ"})
	if ok, err := s.Finish(ctx, lan, answer.ID, Done, "Đây.", "", nil, []Chart{pie}); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
	saved, err := s.Message(ctx, lan, answer.ID)
	if notes := chartNotes(saved.Charts); err != nil || !strings.Contains(notes, `"type":"pie"`) || !strings.Contains(notes, `"values":[3,2,1]`) {
		t.Errorf("saved = %s, %v", saved.Charts, err)
	}
	_, _, plain := s.mustAsk(t, lan, Question{ChatID: chat.ID, Text: "Cảm ơn"})
	s.mustFinish(t, lan, plain.ID, "Dạ.")
	if saved, err := s.Message(ctx, lan, plain.ID); err != nil || saved.Charts != nil {
		t.Errorf("an answer without charts keeps %q, %v", saved.Charts, err)
	}
	if err := s.Delete(ctx, lan, chat.ID); err != nil {
		t.Fatal(err)
	}
	var left, drawn int64
	rows := func() *gorm.DB { return lan.scope(db.DB.Model(&models.AppChatMessage{})) }
	if err := errors.Join(rows().Count(&left).Error, rows().Where("charts IS NOT NULL").Count(&drawn).Error); err != nil || left != 2 || drawn != 0 {
		t.Errorf("after the delete %d rows are left, %d with charts, %v", left, drawn, err)
	}
}

// MySQL sorts the messages of a chat with their charts in a small buffer.
func TestLongChatOfLargeChartsIsReadMySQL(t *testing.T) {
	s, lan, _ := testStore(t)
	charts := slices.Repeat([]Chart{largestChart()}, MaxCharts)
	id := ""
	for range 25 {
		chat, _, answer := s.mustAsk(t, lan, Question{ChatID: id, Text: "Vẽ biểu đồ"})
		if ok, err := s.Finish(t.Context(), lan, answer.ID, Done, "Đây.", "", nil, charts); err != nil || !ok {
			t.Fatalf("finish = %t, %v", ok, err)
		}
		id = chat.ID
	}
	_, messages, _, err := s.Chat(t.Context(), lan, id)
	if err != nil || len(messages) != 50 || len(messages[49].Charts) < 100<<10 {
		t.Errorf("read %d messages, %v", len(messages), err)
	}
	if history, _, err := s.History(t.Context(), lan, id, time.Now().Add(time.Hour)); err != nil || len(history) == 0 {
		t.Errorf("history of %d messages, %v", len(history), err)
	}
}

// Questions sent at the same moment from two tabs: one is answered.
func TestAskAtOnceMySQL(t *testing.T) {
	s, lan, _ := testStore(t)
	var wg sync.WaitGroup
	results := make([]error, 6)
	for i := range results {
		wg.Go(func() { _, _, _, results[i] = s.Ask(t.Context(), lan, Question{Text: "a"}) })
	}
	wg.Wait()
	asked := 0
	for _, err := range results {
		if err == nil {
			asked++
		} else if !errors.Is(err, ErrBusy) {
			t.Error(err)
		}
	}
	if asked != 1 {
		t.Errorf("%d of %d were accepted", asked, len(results))
	}
}

func TestDailyLimitMySQL(t *testing.T) {
	s, lan, _ := testStore(t)
	rows := make([]models.AppChatMessage, DailyMessages)
	for i := range rows {
		rows[i] = models.AppChatMessage{ID: uuid.NewString(), TenantID: lan.TenantID, UserID: lan.UserID, ChatID: "old", Role: RoleAssistant, Status: Done, CreatedAt: time.Now().UTC().Add(-time.Hour)}
	}
	if err := db.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Ask(t.Context(), lan, Question{Text: "a"}); !errors.Is(err, ErrDailyLimit) {
		t.Errorf("over the daily limit: %v", err)
	}
}

// A question the member replaced meanwhile does not name the chat.
func TestNameOfAReplacedQuestionMySQL(t *testing.T) {
	s, lan, _ := testStore(t)
	chat, first, answer := s.mustAsk(t, lan, Question{Text: "Đơn của KH0123"})
	s.mustFinish(t, lan, answer.ID, "Không có")
	s.mustAsk(t, lan, Question{ChatID: chat.ID, Replaces: first.ID, Text: "Đơn hôm nay"})
	if ok, err := s.Name(t.Context(), lan, first, chat.Title, "Đơn khách KH0123"); ok || err != nil {
		t.Errorf("name = %t, %v", ok, err)
	}
}

func TestChatsMySQL(t *testing.T) {
	s, lan, minh := testStore(t)
	ctx := t.Context()
	chat, first, answer := s.mustAsk(t, lan, Question{Text: "Tồn kho 100% nón"})
	s.mustFinish(t, lan, answer.ID, "Còn 5 cái FF901")
	other, _, answer := s.mustAsk(t, lan, Question{Text: "Công nợ"})
	s.mustFinish(t, lan, answer.ID, "Không có")
	for query, want := range map[string]int{"": 2, "ff901": 1, "100%": 1, "%": 1, "_": 0, "không thấy": 0} {
		if chats, more, err := s.Chats(ctx, lan, query, time.Time{}); err != nil || more || len(chats) != want {
			t.Errorf("search %q = %d chats, %v, want %d", query, len(chats), err, want)
		}
	}
	if chats, _, _ := s.Chats(ctx, minh, "", time.Time{}); len(chats) != 0 {
		t.Error("a colleague's list shows them")
	}
	// The model names it, once, and for its owner only.
	if ok, err := s.Name(ctx, minh, first, chat.Title, "Của Minh"); ok || err != nil {
		t.Errorf("a colleague names it: %t, %v", ok, err)
	}
	if ok, err := s.Name(ctx, lan, first, chat.Title, " Tồn kho  nón "); !ok || err != nil {
		t.Errorf("name = %t, %v", ok, err)
	}
	if err := s.Rename(ctx, lan, chat.ID, "  Kho  nón "); err != nil {
		t.Fatal(err)
	}
	for _, was := range []string{"Tồn kho nón", "kho non"} { // the second is the same title to the collation
		if ok, err := s.Name(ctx, lan, first, was, "Tên của AI"); ok || err != nil {
			t.Errorf("the member's title was replaced for %q: %t, %v", was, ok, err)
		}
	}
	if err := s.Rename(ctx, lan, chat.ID, " "); !errors.Is(err, ErrInvalid) {
		t.Errorf("an empty title: %v", err)
	}
	chats, _, err := s.Chats(ctx, lan, "", time.Time{})
	if err != nil || chats[0].ID != other.ID || chats[1].Title != "Kho nón" {
		t.Errorf("after the rename = %+v, %v", chats, err)
	}

	if err := s.Delete(ctx, lan, chat.ID); err != nil {
		t.Fatal(err)
	}
	// Old chats go by themselves, and a member's with the member.
	if err := db.DB.Model(&models.AppChat{}).Where("id = ?", other.ID).UpdateColumn("updated_at", time.Now().UTC().Add(-keepFor-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	kept, _, _ := s.mustAsk(t, minh, Question{Text: "của Minh"})
	if err := s.Prune(ctx, lan.TenantID); err != nil {
		t.Fatal(err)
	}
	count := func(owner Owner) (rows int64) {
		for _, model := range Tables() {
			var n int64
			owner.scope(db.DB.Model(model)).Count(&n)
			rows += n
		}
		return rows
	}
	// Each deleted answer still counts for the day, as a row with nothing in it.
	var left []models.AppChatMessage
	if err := lan.scope(db.DB).Find(&left).Error; err != nil || count(lan) != 2 || len(left) != 2 {
		t.Fatalf("%d rows of deleted chats are left, %v", count(lan), err)
	}
	for _, m := range left {
		if m.ChatID != "" || m.Text != "" || len(m.Steps) != 0 || m.Role != RoleAssistant {
			t.Errorf("a deleted answer keeps %+v", m)
		}
	}
	if err := lan.scope(db.DB.Model(&models.AppChatMessage{})).UpdateColumn("created_at", time.Now().UTC().Add(-25*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, lan.TenantID); err != nil || count(lan) != 0 {
		t.Errorf("a day later %d rows are left, %v", count(lan), err)
	}
	if _, _, _, err := s.Chat(ctx, minh, kept.ID); err != nil {
		t.Errorf("a colleague's chat: %v", err)
	}
	if err := DeleteOf(db.DB, minh.TenantID, minh.UserID); err != nil || count(minh) != 0 {
		t.Errorf("a member who left: %v", err)
	}
}

// A card runs once, for its own member, while it is fresh.
func TestActionsMySQL(t *testing.T) {
	s, lan, minh := testStore(t)
	ctx := t.Context()
	chat, _, answer := s.mustAsk(t, lan, Question{Text: "Nhớ giúp"})
	propose := func(expires time.Time) models.AppChatAction {
		t.Helper()
		action := models.AppChatAction{TenantID: lan.TenantID, UserID: lan.UserID, ChatID: chat.ID, MessageID: answer.ID, Tool: "remember", Arguments: []byte(`{}`), Card: []byte(`{}`), ExpiresAt: expires}
		if err := s.Propose(ctx, &action); err != nil {
			t.Fatal(err)
		}
		return action
	}
	action := propose(time.Time{})
	if _, err := s.Claim(ctx, minh, action.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague confirms it: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed := 0
	for range 8 {
		wg.Go(func() {
			if _, err := s.Claim(ctx, lan, action.ID); err == nil {
				mu.Lock()
				defer mu.Unlock()
				claimed++
			} else if !errors.Is(err, ErrActionClosed) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if claimed != 1 {
		t.Errorf("claimed %d times", claimed)
	}
	if _, err := s.Dismiss(ctx, lan, action.ID); !errors.Is(err, ErrActionClosed) {
		t.Errorf("dismissed while it runs: %v", err)
	}
	if back, err := s.HandBack(ctx, lan, action.ID); err != nil || back.Status != Pending {
		t.Errorf("handed back = %+v, %v", back, err)
	}
	if _, err := s.Claim(ctx, lan, action.ID); err != nil {
		t.Errorf("confirmed again: %v", err)
	}
	if done, err := s.Close(ctx, lan, action.ID, Succeeded, "Đã lưu"); err != nil || done.Result != "Đã lưu" {
		t.Errorf("closed = %+v, %v", done, err)
	}

	late := propose(time.Now().UTC().Add(-time.Second))
	if _, err := s.Claim(ctx, lan, late.ID); !errors.Is(err, ErrActionClosed) {
		t.Errorf("an expired card: %v", err)
	}
	if ActionStatus(late, time.Now()) != "expired" {
		t.Error("it does not read as expired")
	}
	lost := models.AppChatAction{Status: Executing, UpdatedAt: time.Now().Add(-actionStale - time.Second)}
	if ActionStatus(lost, time.Now()) != Unknown {
		t.Error("an action whose server stopped does not read as unknown")
	}
	// The chat cannot go while it is answered or acts, and nothing can be
	// prepared once the answer has ended.
	if err := s.Delete(ctx, lan, chat.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("deleted while it is answered: %v", err)
	}
	put, running := propose(time.Time{}), propose(time.Time{})
	s.mustFinish(t, lan, answer.ID, "Thẻ đang chờ.")
	if err := s.Propose(ctx, &models.AppChatAction{TenantID: lan.TenantID, UserID: lan.UserID, ChatID: chat.ID, MessageID: answer.ID, Tool: "remember", Arguments: []byte(`{}`), Card: []byte(`{}`)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("prepared after the answer ended: %v", err)
	}
	if _, err := s.Claim(ctx, lan, running.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, lan, chat.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("deleted while an action runs: %v", err)
	}
	if _, err := s.Close(ctx, lan, running.ID, Succeeded, ""); err != nil {
		t.Fatal(err)
	}
	if gone, err := s.Dismiss(ctx, lan, put.ID); err != nil || gone.Status != Dismissed {
		t.Errorf("dismissed = %+v, %v", gone, err)
	}
	if err := s.Delete(ctx, lan, chat.ID); err != nil {
		t.Errorf("deleted at rest: %v", err)
	}
}
