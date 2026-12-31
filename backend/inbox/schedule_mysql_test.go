package inbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// later is the fixture's request for in an hour.
func (f *inboxFixture) later(text string) Request {
	in := f.in
	in.ClientID, in.Text, in.SendAt = uuid.NewString(), text, time.Now().Add(time.Hour)
	return in
}

// comes lets the time of every scheduled message have come so long ago.
func (f *inboxFixture) comes(ago time.Duration) {
	f.Helper()
	at := time.Now().UTC().Add(-ago)
	if err := db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND status = ?", f.in.TenantID, Scheduled).
		UpdateColumns(map[string]any{"send_at": at, "next_at": at, "queued_at": at}).Error; err != nil {
		f.Fatal(err)
	}
}

// looks is one look of a server at the queue.
func (f *inboxFixture) looks(now time.Time) {
	f.Helper()
	if err := errors.Join(f.release(f.Context(), now), f.settle(f.Context(), now)); err != nil {
		f.Fatal(err)
	}
	f.drain(f.Context(), f.conversation.ChannelID)
}

func (f *inboxFixture) went() (texts []string) {
	f.route.mu.Lock()
	defer f.route.mu.Unlock()
	for _, out := range f.route.got {
		texts = append(texts, out.Text)
	}
	return texts
}

func TestScheduledWaitsForItsTimeMySQL(t *testing.T) {
	f := newInbox(t)
	in := f.later("Chào buổi sáng")
	saved := f.must(in)
	if len(saved) != 1 || saved[0].Status != Scheduled || saved[0].SendAt == nil || !saved[0].SendAt.Equal(in.SendAt.Truncate(time.Millisecond)) {
		t.Fatalf("saved %+v", saved)
	}
	if again := f.must(in); len(again) != 1 || again[0].ID != saved[0].ID || again[0].Status != Scheduled {
		t.Errorf("the same request made %+v", again)
	}
	// Neither its turn nor the ten minutes a message may wait begin before.
	f.looks(time.Now())
	f.looks(time.Now().Add(59 * time.Minute))
	if row := f.rows()[0]; row.Status != Scheduled || len(f.went()) != 0 {
		t.Fatalf("before its time: %s, sent %q", row.Status, f.went())
	}
	// It is in nobody's way.
	f.in.Text = "Dạ còn ạ"
	f.must(f.in)
	f.looks(time.Now())
	if got := f.went(); !slices.Equal(got, []string{"Dạ còn ạ"}) {
		t.Fatalf("sent %q", got)
	}
	f.comes(9 * time.Minute) // a server that was away that long
	f.looks(time.Now())
	f.looks(time.Now())
	messages := f.messages()
	if got := f.went(); !slices.Equal(got, []string{"Dạ còn ạ", "Chào buổi sáng"}) || len(messages) != 2 || messages[1].Content != "Chào buổi sáng" {
		t.Fatalf("sent %q, recorded %+v", got, messages)
	}
	if again := f.must(in); len(again) != 0 {
		t.Errorf("sent already, yet %+v", again)
	}
}

// Many servers look at the same moment: the customer gets it once.
func TestScheduledGoesOnceMySQL(t *testing.T) {
	f := newInbox(t)
	for _, text := range []string{"một", "hai", "ba"} {
		in := f.later(text)
		f.must(in)
	}
	f.comes(time.Second)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			other := New(db.DB, f.Routes)
			for range 4 {
				if err := errors.Join(other.release(t.Context(), time.Now().UTC()), other.settle(t.Context(), time.Now().UTC())); err != nil {
					t.Error(err)
				}
				other.drain(t.Context(), f.conversation.ChannelID)
			}
		})
	}
	wg.Wait()
	f.due()
	got := f.went()
	if slices.Sort(got); !slices.Equal(got, []string{"ba", "hai", "một"}) || len(f.messages()) != 3 {
		t.Errorf("sent %q, recorded %d", got, len(f.messages()))
	}
}

// Several that are due at once go in the order of their times, not in the one
// they were written in.
func TestScheduledGoInOrderMySQL(t *testing.T) {
	f := newInbox(t)
	second, first := f.later("sau"), f.later("trước")
	first.SendAt = second.SendAt.Add(-time.Minute)
	f.must(second)
	f.must(first)
	if waiting, err := f.Scheduled(t.Context(), f.in.TenantID, "lan", ""); err != nil || len(waiting) != 2 || waiting[0].Text != "trước" {
		t.Errorf("listed %+v, %v", waiting, err)
	}
	db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ?", f.in.TenantID).UpdateColumns(map[string]any{
		"send_at": gorm.Expr("send_at - INTERVAL 61 MINUTE"), "queued_at": gorm.Expr("queued_at - INTERVAL 61 MINUTE"), "next_at": gorm.Expr("next_at - INTERVAL 61 MINUTE")})
	f.looks(time.Now())
	if got := f.went(); !slices.Equal(got, []string{"trước", "sau"}) {
		t.Errorf("sent %q", got)
	}
}

func TestScheduledTimesMySQL(t *testing.T) {
	f := newInbox(t)
	for name, c := range map[string]struct {
		change func(in *Request)
		want   error
	}{
		"past":     {func(in *Request) { in.SendAt = time.Now().Add(-time.Second) }, ErrWhen},
		"too far":  {func(in *Request) { in.SendAt = time.Now().Add(MaxAhead + time.Minute) }, ErrWhen},
		"files":    {func(in *Request) { in.Files = []NewFile{{"a.png", pngFile(t)}} }, ErrInvalid},
		"nothing":  {func(in *Request) { in.Text = " " }, ErrInvalid},
		"30 days":  {func(in *Request) { in.SendAt = time.Now().Add(MaxAhead - time.Minute) }, nil},
		"one more": {func(in *Request) { in.SendAt = time.Now().Add(time.Minute) }, nil},
	} {
		in := f.later("Dạ")
		c.change(&in)
		if _, err := f.Send(t.Context(), in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if rows := f.rows(); len(rows) != 2 {
		t.Errorf("saved %+v", rows)
	}
}

func TestScheduledIsTakenBackMySQL(t *testing.T) {
	f := newInbox(t)
	f.member("minh", "admin", "")
	drop := func(userID, id string) error {
		_, err := f.Discard(t.Context(), f.in.TenantID, userID, f.conversation.ID, id)
		return err
	}
	set := func(values map[string]any) {
		db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ?", f.in.TenantID).UpdateColumns(values)
	}
	id := f.must(f.later("Dạ"))[0].ID
	if err := drop("minh", id); !errors.Is(err, ErrNotFound) || len(f.rows()) != 1 {
		t.Errorf("an admin takes back what Lan scheduled: %v", err)
	}
	if err := drop("lan", id); err != nil {
		t.Error(err)
	}
	f.comes(time.Second)
	if f.looks(time.Now()); len(f.went()) != 0 || len(f.rows()) != 0 {
		t.Errorf("sent all the same: %q", f.went())
	}

	id = f.must(f.later("Dạ"))[0].ID
	set(map[string]any{"status": Sending})
	if err := drop("lan", id); !errors.Is(err, ErrTooLate) {
		t.Errorf("while it is sent: %v", err)
	}
	// Handed to the channel, which did not say what came of it.
	set(map[string]any{"status": Queued, "tried": true})
	if err := drop("lan", id); !errors.Is(err, ErrTooLate) {
		t.Errorf("perhaps sent: %v", err)
	}
	set(map[string]any{"status": Sent})
	if err := drop("lan", id); !errors.Is(err, ErrTooLate) || len(f.rows()) != 1 {
		t.Errorf("sent: %v", err)
	}
	set(map[string]any{"status": Queued, "tried": false}) // its time has come, its turn not yet
	if err := drop("lan", id); err != nil || len(f.rows()) != 0 {
		t.Errorf("not sent yet: %v", err)
	}
}

// Whoever is told that it was taken back is told the truth.
func TestTakenBackOrSentMySQL(t *testing.T) {
	f := newInbox(t)
	for range 25 {
		in := f.later(uuid.NewString()[:8])
		id := f.must(in)[0].ID
		f.comes(time.Second)
		var wg sync.WaitGroup
		var err error
		wg.Go(func() { _, err = f.Discard(t.Context(), f.in.TenantID, "lan", f.conversation.ID, id) })
		for range 2 {
			wg.Go(func() {
				_ = f.release(t.Context(), time.Now().UTC())
				f.drain(t.Context(), f.conversation.ChannelID)
			})
		}
		wg.Wait()
		f.looks(time.Now())
		sent := slices.Contains(f.went(), in.Text)
		if err == nil && sent || err != nil && !sent {
			t.Fatalf("taken back: %v, sent: %v", err, sent)
		}
	}
}

// One card changes the time or the words: the customer never gets both.
func TestScheduledIsReplacedMySQL(t *testing.T) {
	f := newInbox(t)
	old := f.must(f.later("9 giờ"))[0]
	next := f.later("10 giờ")
	next.Replaces = old.ID
	if saved := f.must(next); len(saved) != 1 || len(f.rows()) != 1 || f.rows()[0].Text != "10 giờ" {
		t.Fatalf("left %+v", f.rows())
	}
	// Gone, somebody else's, or on its way: neither changes.
	theirs := f.later("của Minh")
	theirs.UserID = "minh"
	f.member("minh", "member", `{"messages":"rw"}`)
	minh := f.must(theirs)[0]
	for name, id := range map[string]string{"gone": old.ID, "a colleague's": minh.ID} {
		in := f.later("11 giờ")
		in.Replaces = id
		if _, err := f.Send(t.Context(), in); !errors.Is(err, ErrTooLate) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if rows := f.rows(); len(rows) != 2 {
		t.Errorf("left %+v", rows)
	}
	now := f.in
	now.Replaces = f.rows()[0].ID
	if now.Replaces == minh.ID {
		now.Replaces = f.rows()[1].ID
	}
	f.must(now) // at once after all
	f.looks(time.Now())
	if got := f.went(); !slices.Equal(got, []string{"Dạ có ạ"}) {
		t.Errorf("sent %q", got)
	}
}

// What did not go out is told once, to who scheduled it.
func TestScheduledThatFailsIsToldMySQL(t *testing.T) {
	for name, c := range map[string]struct {
		before       func(f *inboxFixture)
		late         time.Duration
		status, code string
	}{
		"rights": {func(f *inboxFixture) { f.member("lan", "member", `{"messages":"r"}`) }, time.Second, Failed, CodeNoPermission},
		"channel": {func(f *inboxFixture) {
			db.DB.Model(&models.Channel{}).Where("id = ?", f.conversation.ChannelID).Update("is_active", false)
		}, time.Second, Failed, CodeChannelOff},
		"late": {func(*inboxFixture) {}, waitFor + time.Second, Failed, CodeExpired},
		"window": {func(f *inboxFixture) {
			f.route.do = func(Outgoing) (string, error) { return "", Refused{CodeWindowClosed} }
		}, time.Second, Failed, CodeWindowClosed},
		"unsure": {func(f *inboxFixture) { f.route.do = func(Outgoing) (string, error) { return "", ErrUnknown } }, time.Second, Unknown, CodeInterrupted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInbox(t)
			var told []models.InboxOutgoing
			busy := true
			f.Tell = func(_ context.Context, row models.InboxOutgoing, claim func(*gorm.DB) (bool, error)) error {
				if row.TenantID != f.in.TenantID || busy {
					return nil
				}
				if ok, err := claim(db.DB); err != nil || !ok {
					t.Errorf("claim: %v %v", ok, err)
				}
				told = append(told, row)
				if ok, err := claim(db.DB); err != nil || ok {
					t.Errorf("claimed twice: %v %v", ok, err)
				}
				return nil
			}
			in := f.later("Dạ")
			in.ThreadID = "chat"
			f.must(in)
			f.tell(t.Context())
			c.before(f)
			f.comes(c.late)
			f.looks(time.Now())
			if n, err := f.Expected(t.Context(), f.in.TenantID, "lan"); err != nil || n != 1 {
				t.Errorf("news to come: %d %v", n, err)
			}
			f.tell(t.Context()) // an answer is being written in the chat
			if busy = false; len(told) != 0 {
				t.Fatalf("told %+v", told)
			}
			f.tell(t.Context())
			f.tell(t.Context())
			if len(told) != 1 || told[0].Status != c.status || told[0].Error != c.code || told[0].ThreadID != "chat" || len(f.messages()) != 0 {
				t.Errorf("told %+v", told)
			}
			if n, err := f.Expected(t.Context(), f.in.TenantID, "lan"); err != nil || n != 0 {
				t.Errorf("no more news: %d %v", n, err)
			}
			// It is not on time any more: sent again, it goes at once and tells here.
			f.member("lan", "member", `{"messages":"rw"}`)
			db.DB.Model(&models.Channel{}).Where("id = ?", f.conversation.ChannelID).Update("is_active", true)
			f.route.do = func(Outgoing) (string, error) { return "m", nil }
			in.SendAt = time.Time{}
			if again := f.must(in); len(again) != 1 || again[0].Status != Queued || again[0].SendAt != nil {
				t.Errorf("again %+v", again)
			}
			if f.looks(time.Now()); len(f.messages()) != 1 {
				t.Errorf("recorded %d", len(f.messages()))
			}
		})
	}
}

// A message that is sent at once tells its fate where it was written, as ever.
func TestSentAtOnceIsNotToldMySQL(t *testing.T) {
	f := newInbox(t)
	f.Tell = func(_ context.Context, row models.InboxOutgoing, _ func(*gorm.DB) (bool, error)) error {
		if row.TenantID == f.in.TenantID {
			t.Errorf("told of %+v", row)
		}
		return nil
	}
	f.route.do = func(Outgoing) (string, error) { return "", Refused{CodeRejected} }
	f.must(f.in)
	f.looks(time.Now())
	f.tell(t.Context())
	if row := f.rows()[0]; row.Status != Failed || row.SendAt != nil {
		t.Errorf("%+v", row)
	}
}

func TestScheduledAndDeletesMySQL(t *testing.T) {
	f := newInbox(t)
	f.member("minh", "member", `{"messages":"rw"}`)
	f.must(f.later("của Lan"))
	theirs := f.later("của Minh")
	theirs.UserID = "minh"
	f.must(theirs)
	f.prune(t.Context(), time.Now().Add(keepFor-time.Hour))
	if len(f.rows()) != 2 {
		t.Fatal("pruned before their time")
	}
	if _, err := DeleteMember(db.DB, f.in.TenantID, "lan"); err != nil || len(f.rows()) != 1 || f.rows()[0].UserID != "minh" {
		t.Fatalf("after Lan left: %v %+v", err, f.rows())
	}
	f.must(f.in) // at once, and still in the queue
	if err := DeleteConversations(db.DB, f.in.TenantID, []string{f.conversation.ID}); err != nil {
		t.Fatal(err)
	}
	if rows := f.rows(); len(rows) != 1 || rows[0].Text != "của Minh" || rows[0].Status != Failed || rows[0].Error != CodeConversationGone {
		t.Fatalf("left %+v", rows)
	}
	told := 0
	f.Tell = func(_ context.Context, row models.InboxOutgoing, claim func(*gorm.DB) (bool, error)) error {
		if row.TenantID == f.in.TenantID {
			told++
			_, err := claim(db.DB)
			return err
		}
		return nil
	}
	f.comes(time.Second)
	f.looks(time.Now())
	f.tell(t.Context())
	if f.tell(t.Context()); told != 1 || len(f.rows()) != 0 || len(f.went()) != 0 {
		t.Errorf("told %d times, left %+v, sent %q", told, f.rows(), f.went())
	}
}

// What may be with the customer already is not told as unsent, nor kept quiet,
// when its conversation is deleted.
func TestScheduledMayBeSentAsItsConversationGoesMySQL(t *testing.T) {
	for name, c := range map[string]struct {
		is           map[string]any
		status, code string
	}{
		"waits":    {map[string]any{"status": Scheduled}, Failed, CodeConversationGone},
		"its turn": {map[string]any{"status": Queued}, Failed, CodeConversationGone},
		"tried":    {map[string]any{"status": Queued, "tried": true}, Unknown, CodeConversationGone},
		"unknown":  {map[string]any{"status": Unknown, "error": CodeInterrupted}, Unknown, CodeConversationGone},
		"sending":  {map[string]any{"status": Sending}, Sending, ""},
		"told":     {map[string]any{"status": Failed, "told": true}, "", ""},
		"sent":     {map[string]any{"status": Sent}, "", ""},
	} {
		f := newInbox(t)
		f.must(f.later("Dạ"))
		db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ?", f.in.TenantID).UpdateColumns(c.is)
		if err := DeleteConversations(db.DB, f.in.TenantID, []string{f.conversation.ID}); err != nil {
			t.Fatal(name, err)
		}
		rows := f.rows()
		if c.status == "" && len(rows) != 0 || c.status != "" && (len(rows) != 1 || rows[0].Status != c.status || rows[0].Error != c.code) {
			t.Errorf("%s: left %+v", name, rows)
		}
	}
}

// A server from before this writes its messages without the new columns, while
// both run during a deploy.
func TestOlderServerStillSendsMySQL(t *testing.T) {
	f := newInbox(t)
	id := uuid.NewString()
	if err := db.DB.Exec(`INSERT INTO inbox_outgoings (id, tenant_id, user_id, client_id, seq, conversation_id, channel_id, sender_name, thread_id, kind, text, status, attempt, tried, next_at, queued_at, created_at, updated_at)
		VALUES (?, ?, 'lan', ?, 0, ?, ?, 'Lan', '', 'text', 'Dạ', 'queued', 1, false, UTC_TIMESTAMP(3), UTC_TIMESTAMP(3), UTC_TIMESTAMP(3), UTC_TIMESTAMP(3))`,
		id, f.in.TenantID, id, f.conversation.ID, f.conversation.ChannelID).Error; err != nil {
		t.Fatal(err)
	}
	f.due()
	if got := f.went(); !slices.Equal(got, []string{"Dạ"}) {
		t.Errorf("sent %q", got)
	}
}

func TestRunSendsOnTimeMySQL(t *testing.T) {
	f := newInbox(t)
	in := f.later("đúng giờ " + strings.Repeat("!", 3))
	in.SendAt = time.Now().Add(1200 * time.Millisecond)
	f.must(in)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.Service.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	time.Sleep(500 * time.Millisecond)
	if len(f.went()) != 0 {
		t.Fatal("sent before its time")
	}
	for until := time.Now().Add(poll + 3*time.Second); len(f.messages()) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("not sent by the next poll after its time")
		}
	}
	if at := f.messages()[0].SentAt; at.Before(in.SendAt.Truncate(time.Millisecond)) {
		t.Errorf("sent at %v, before %v", at, in.SendAt)
	}
}
