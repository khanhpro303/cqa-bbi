package engine

import (
	"context"
	"errors"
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

// Two colleagues talked about one late order (31/12/2026) and the answer opened
// a second card. An answer belongs on the card of the message it quotes, and a
// message that may be new work is never dropped.
func TestInternalWorkStaffAnswerStaysOnItsCardMySQL(t *testing.T) {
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
	oldDB, oldClassify, oldName, oldCopy := db.DB, classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy
	db.DB = conn
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "Kiểm tra đơn mới" }
	t.Cleanup(func() {
		db.DB, classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy = oldDB, oldClassify, oldName, oldCopy
		_ = pool.Close()
	})
	if err := conn.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}

	const answer = "mới có đơn mới á chị"
	const update = `{"action":"update","existing":1,"title":"Đơn LS22","detail":"Đơn vừa mới có","evidence":"mới có đơn"}`
	const create = `{"action":"create","existing":0,"title":"Soạn đơn mới","detail":"Soạn đơn vừa có","evidence":"mới có đơn mới"}`
	for _, tc := range []struct {
		name string
		// linked: the quoted message had its card before this turn; late: it
		// gets one while the model reads this turn.
		linked, late, closed bool
		naming               bool     // the card is saved while the new one gets its name
		answers              []string // one per model call; "" fails
		cards                int64
		note                 bool // the answer is a note on the first card
		related              bool // the new card names the first one
	}{
		{name: "answer to a carded message", linked: true, answers: []string{update}, cards: 1, note: true},
		{name: "answer without the card number", linked: true, answers: []string{strings.Replace(update, `"existing":1`, `"existing":0`, 1)}, cards: 1, note: true},
		{name: "answer taken for another card", linked: true, answers: []string{strings.Replace(update, `"existing":1`, `"existing":9`, 1)}, cards: 2, related: true},
		{name: "card saved while the new one is named", naming: true, answers: []string{strings.Replace(update, `"existing":1`, `"existing":9`, 1)}, cards: 2, related: true},
		{name: "separate request in a reply", linked: true, answers: []string{create}, cards: 2},
		{name: "card saved while the model reads", late: true, answers: []string{create, update}, cards: 1, note: true},
		{name: "card saved meanwhile, separate request", late: true, answers: []string{create, create}, cards: 2},
		{name: "card saved meanwhile, model then fails", late: true, answers: []string{create, ""}, cards: 2, related: true},
		{name: "continues an open card without a quote of it", answers: []string{update}, cards: 1, note: true},
		{name: "continues a card that is not listed", answers: []string{strings.Replace(update, `"existing":1`, `"existing":9`, 1)}, cards: 2},
		{name: "new work that may repeat a card", answers: []string{strings.Replace(create, `"existing":0`, `"existing":1`, 1)}, cards: 2, related: true},
		{name: "new work", answers: []string{create}, cards: 2},
		{name: "answer to a closed card", linked: true, closed: true, answers: []string{create}, cards: 2, related: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenant := pkg.NewUUID()
			t.Cleanup(func() {
				for _, table := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}} {
					if err := conn.Where("tenant_id = ?", tenant).Delete(table).Error; err != nil {
						t.Error(err)
					}
				}
			})
			var first models.CustomerCase
			open := func(messageID string) {
				first, err = casework.Save(t.Context(), casework.Input{
					TenantID: tenant, ChannelID: "pz", ThreadType: "group", ThreadID: "kho", SenderID: "trinh", TurnID: messageID,
					Source: "personal_zalo", Title: "Kiểm tra đơn LS22 chưa xử lý", Detail: "Đơn LS22 chưa xử lý, nay đã đóng đơn.",
					MessageIDs: []string{messageID}, At: time.Now().Add(-time.Minute),
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if !tc.late && !tc.naming {
				quoted := "other"
				if tc.linked {
					quoted = "question"
				}
				open(quoted)
			}
			if tc.closed {
				if err := conn.Model(&first).Update("status", "resolved").Error; err != nil {
					t.Fatal(err)
				}
			}
			calls, named := 0, false
			summarizeInternalWorkCopy = func(context.Context, InternalWorkTurn, bool) internalWorkCopySummary {
				if tc.naming && !named {
					named = true
					open("question")
				}
				return internalWorkCopySummary{Title: "Kiểm tra đơn mới", Detail: "Kiểm tra đơn vừa phát sinh."}
			}
			classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, staff []InternalWorkMention) (internalWorkDecision, error) {
				if calls >= len(tc.answers) {
					t.Fatalf("unexpected model call %d", calls+1)
				}
				raw := tc.answers[calls]
				calls++
				if tc.late && calls == 1 {
					open("question")
				}
				if tc.linked && !strings.Contains(turn.ReplyContext, "hqa có đơn LS22") {
					t.Errorf("the model was not shown the quoted message: %q", turn.ReplyContext)
				}
				if raw == "" {
					return internalWorkDecision{}, errors.New("model offline")
				}
				return parseInternalWorkDecision(raw, turn, candidates, staff)
			}
			turn := InternalWorkTurn{
				TenantID: tenant, ChannelID: "pz", ThreadType: "group", ThreadID: "kho", SenderID: "khai", TurnID: "answer",
				Source: "personal_zalo", Text: answer, At: time.Now(), MessageIDs: []string{"answer"}, EvaluateNew: true,
				LinkEvidence: caselink.Evidence{Messages: []caselink.Message{{ID: "answer", Text: answer, QuoteID: "question"}}},
			}
			// The chat handlers try the quote first, then the ordinary path.
			reply := turn
			reply.LoadContext = func() (string, string) { return "", "Trinh: hqa có đơn LS22 ko xử lý" }
			saved, err := RecordInternalWorkReplyOutcome(t.Context(), reply, "question", "")
			if err != nil {
				t.Fatal(err)
			}
			got := casework.Result{Work: saved.Work, Event: saved.Event}
			if !saved.Matched {
				if got, err = TrackInternalWorkOutcome(t.Context(), turn); err != nil {
					t.Fatal(err)
				}
			}
			var cards int64
			if err := conn.Model(&models.CustomerCase{}).Where("tenant_id = ?", tenant).Count(&cards).Error; err != nil {
				t.Fatal(err)
			}
			related := strings.HasPrefix(got.Work.Detail, "Có thể trùng với #"+first.DisplayRef()+": Kiểm tra đơn LS22 chưa xử lý.\n")
			if cards != tc.cards || calls != len(tc.answers) || related != tc.related ||
				(got.Event.Kind == "followup" && got.Work.ID == first.ID) != tc.note {
				t.Fatalf("cards = %d, model calls = %d, event = %q %q, detail = %q", cards, calls, got.Event.Kind, got.Event.Text, got.Work.Detail)
			}
			if tc.note && got.Event.Text != answer {
				t.Fatalf("note = %q", got.Event.Text)
			}
		})
	}
}

// Rewriting a raw detail in the background keeps the line on the possible repeat.
func TestInternalWorkRefinementKeepsTheRelatedLine(t *testing.T) {
	const raw = "chị ơi xem giúp em đơn LS22 này sao chưa đi nhé"
	related := models.CustomerCase{ID: "old", WorkRef: "abc", Title: "Đơn LS22 của @Khải"}
	item := models.CustomerCase{CaseKind: casework.Kind, Title: "Kiểm tra đơn LS22", Detail: withRelatedWork(raw, related), Evidence: raw}
	plan := extractInternalWorkRefinementTurn(item)
	if plan.relatedLine == "" || !plan.needsDetail || strings.Contains(plan.turn.Text, relatedWorkPrefix) {
		t.Fatalf("plan = %+v", plan)
	}
	item.Detail = withRelatedWork("Kiểm tra lý do đơn chưa giao.", related)
	if internalWorkNeedsRefinement(item) {
		t.Fatal("the line alone made a clean detail look raw")
	}
}

// Without a quote or a code the model may still continue a card it recognises.
// Turns with a reply already drafted or a handover to deliver keep their own card.
func TestInternalWorkContinuesARecognisedCardMySQL(t *testing.T) {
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
	oldDB, oldClassify, oldName, oldCopy := db.DB, classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy
	oldVerify, oldAnnounce := verifyInternalWorkStaff, announceInternalWorkNote
	db.DB = conn
	announced := 0
	announceInternalWorkNote = func(context.Context, InternalWorkTurn, casework.Result) { announced++ }
	verifyInternalWorkStaff = func(_ context.Context, _, _, _ string, people []casework.AssigneeCandidate) ([]casework.AssigneeCandidate, error) {
		return people, nil
	}
	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "Kiểm tra đơn mới" }
	summarizeInternalWorkCopy = func(context.Context, InternalWorkTurn, bool) internalWorkCopySummary {
		return internalWorkCopySummary{Title: "Kiểm tra đơn mới", Detail: "Kiểm tra đơn vừa phát sinh."}
	}
	classifyInternalWork = func(_ context.Context, turn InternalWorkTurn, candidates []models.CustomerCase, staff []InternalWorkMention) (internalWorkDecision, error) {
		if want := turn.Source != "internbot" && !turn.Handover && !turn.SuppressAlert && !strings.Contains(turn.Text, "#"); turn.mayContinue != want {
			t.Errorf("the model was told mayContinue = %t", turn.mayContinue)
		}
		return parseInternalWorkDecision(`{"action":"update","existing":1,"detail":"Đơn vừa mới có"}`, turn, candidates, staff)
	}
	t.Cleanup(func() {
		db.DB, classifyInternalWork, nameInternalWorkTitle, summarizeInternalWorkCopy = oldDB, oldClassify, oldName, oldCopy
		verifyInternalWorkStaff, announceInternalWorkNote = oldVerify, oldAnnounce
		_ = pool.Close()
	})
	if err := conn.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}
	const answer = "mới có đơn mới á chị"
	tag := func(id, name string) func(*InternalWorkTurn) {
		return func(turn *InternalWorkTurn) {
			turn.Text = "@" + name + " " + answer
			turn.LinkEvidence.Messages[0].Text = turn.Text
			turn.Mentions = []InternalWorkMention{{UserID: id, DisplayName: name}}
		}
	}
	const photo = "[Ảnh đính kèm]\nẢnh chụp phiếu đơn LS22"
	for _, tc := range []struct {
		name   string
		change func(*InternalWorkTurn)
		note   string // "" opens a new card
	}{
		{"words only", func(*InternalWorkTurn) {}, answer},
		{"picture only", func(turn *InternalWorkTurn) {
			turn.Text, turn.LinkEvidence = photo, caselink.Evidence{Messages: []caselink.Message{{ID: "answer"}}}
		}, photo},
		{"tags the person in charge", tag("mia", "Mia"), "@Mia " + answer},
		{"tags someone else", tag("vi", "Vi"), ""},
		{"code of no open card", func(turn *InternalWorkTurn) {
			turn.Text = answer + " #ABCDEF123456"
			turn.LinkEvidence.Messages[0].Text = turn.Text
		}, ""},
		{"internbot", func(turn *InternalWorkTurn) { turn.Source = "internbot" }, ""},
		{"handover", func(turn *InternalWorkTurn) { turn.Handover = true }, ""},
		{"alert sent by the caller", func(turn *InternalWorkTurn) { turn.SuppressAlert = true }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenant := pkg.NewUUID()
			t.Cleanup(func() {
				for _, table := range []any{&models.InternalWorkMessageLink{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}} {
					if err := conn.Where("tenant_id = ?", tenant).Delete(table).Error; err != nil {
						t.Error(err)
					}
				}
			})
			first, err := casework.Save(t.Context(), casework.Input{
				TenantID: tenant, ChannelID: "pz", ThreadType: "group", ThreadID: "kho", SenderID: "trinh", TurnID: "question",
				Source: "personal_zalo", Title: "Kiểm tra đơn LS22 chưa xử lý", Detail: "Đơn LS22 chưa xử lý.", At: time.Now().Add(-time.Minute),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := conn.Model(&first).Updates(map[string]any{"assignee_zalo_id": "mia", "assignee_name": "Mia"}).Error; err != nil {
				t.Fatal(err)
			}
			turn := InternalWorkTurn{
				TenantID: tenant, ChannelID: "pz", ThreadType: "group", ThreadID: "kho", SenderID: "khai", TurnID: "answer",
				Source: "personal_zalo", Text: answer, At: time.Now(), MessageIDs: []string{"answer"}, EvaluateNew: true,
				LinkEvidence: caselink.Evidence{Messages: []caselink.Message{{ID: "answer", Text: answer}}},
			}
			tc.change(&turn)
			announced = 0
			got, err := TrackInternalWorkOutcome(t.Context(), turn)
			if err != nil {
				t.Fatal(err)
			}
			if tc.note == "" {
				if got.Event.Kind != "opened" || got.Work.ID == first.ID || got.Quiet || announced != 0 {
					t.Fatalf("event = %q on %s", got.Event.Kind, got.Work.Title)
				}
				return
			}
			if got.Event.Kind != "followup" || got.Work.ID != first.ID || got.Event.Text != tc.note ||
				got.Work.Title != first.Title || got.Work.Detail != first.Detail || got.Work.Status != "open" {
				t.Fatalf("event = %q %q, work = %+v", got.Event.Kind, got.Event.Text, got.Work)
			}
			// The caller stays silent, also when the same turn comes again.
			again, err := TrackInternalWorkOutcome(t.Context(), turn)
			if err != nil || again.Event.ID != got.Event.ID || !got.Quiet || !again.Quiet || InternalWorkNotice(again) != "" || announced != 2 {
				t.Fatalf("again = %+v, announced = %d, err = %v", again, announced, err)
			}
		})
	}
}

func TestInternalWorkCandidateNote(t *testing.T) {
	now := time.Now()
	item := models.CustomerCase{ReporterName: "Trinh", AssigneeName: "Khải", UpdatedAt: now.Add(-5 * time.Minute)}
	if got := internalWorkCandidateNote(item, now); got != " (người nhắn: Trinh; phụ trách: Khải; cập nhật 5 phút trước)" {
		t.Fatal(got)
	}
	if got := internalWorkCandidateNote(models.CustomerCase{}, now); got != "" {
		t.Fatal(got)
	}
}

func TestInternalWorkNoteNeedsAlert(t *testing.T) {
	old := verifyInternalWorkStaff
	t.Cleanup(func() { verifyInternalWorkStaff = old })
	verifyInternalWorkStaff = func(_ context.Context, _, _, _ string, people []casework.AssigneeCandidate) ([]casework.AssigneeCandidate, error) {
		if people[0].ZaloID == "khai" {
			return people, nil
		}
		return nil, nil
	}
	tagged := InternalWorkTurn{SenderID: "khai", Text: "@Mia xem giúp", Mentions: []InternalWorkMention{{UserID: "mia", DisplayName: "Mia"}}}
	for want, turns := range map[bool][]InternalWorkTurn{
		false: {{SenderID: "khai", Text: "mới có đơn"}},
		true:  {{SenderID: "khach", Text: "lấy thêm 2 cái"}, tagged},
	} {
		for _, turn := range turns {
			if got := internalWorkNoteNeedsAlert(t.Context(), turn); got != want {
				t.Errorf("%s: alert = %t", turn.Text, got)
			}
		}
	}
}
