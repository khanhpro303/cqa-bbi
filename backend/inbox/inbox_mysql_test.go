package inbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// routeStub is a channel that does as it is told.
type routeStub struct {
	mu   sync.Mutex
	once bool
	do   func(out Outgoing) (string, error)
	got  []Outgoing
	raw  map[string]any
}

func (r *routeStub) Ability(context.Context, *gorm.DB, models.Channel, models.Conversation) (Ability, error) {
	return Ability{MaxText: 20, MaxFiles: 2, MaxFileMB: 1, MaxTotalMB: 1, Accept: append(pictures(), ".pdf")}, nil
}

func (r *routeStub) Send(_ context.Context, _ models.Channel, _ models.Conversation, out Outgoing) (string, error) {
	r.mu.Lock()
	r.got = append(r.got, out)
	r.mu.Unlock()
	return r.do(out)
}

func (r *routeStub) Once() bool     { return r.once }
func (r *routeStub) Folder() string { return "bots" }
func (r *routeStub) Raw(models.Channel, models.Conversation) map[string]any {
	if r.raw != nil {
		return maps.Clone(r.raw)
	}
	return map[string]any{"sender_uid": "shop"}
}

type inboxFixture struct {
	*Service
	*testing.T
	route        *routeStub
	conversation models.Conversation
	in           Request
}

func newInbox(t *testing.T) *inboxFixture {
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
	f := &inboxFixture{T: t, route: &routeStub{once: true}}
	tenant, n := uuid.NewString(), 0
	f.route.do = func(Outgoing) (string, error) { n++; return fmt.Sprintf("m-%d", n), nil }
	f.Service = New(db.DB, map[string]Route{"stub": f.route})
	f.FilesRoot = t.TempDir()
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, Name: "Shop", ChannelType: "stub", ExternalID: "shop", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte{1}}
	f.conversation = models.Conversation{ID: uuid.NewString(), TenantID: tenant, ChannelID: channel.ID, ExternalConversationID: "user:1", CustomerName: "Chị Huy", Metadata: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "Inbox", Slug: "ib-" + tenant, Settings: "{}"}, &channel, &f.conversation} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.InboxOutgoing{}, &models.InboxRead{}, &models.AppChat{}, &models.Message{}, &models.Conversation{}, &models.Channel{}, &models.UserTenant{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	f.in = Request{TenantID: tenant, UserID: "lan", SenderName: "Lan", ConversationID: f.conversation.ID, ClientID: "c1", Text: "Dạ có ạ"}
	f.member("lan", "member", `{"messages":"rw"}`)
	return f
}

// member lets userID into the workspace, or changes what they may do there.
func (f *inboxFixture) member(userID, role, permissions string) {
	f.Helper()
	if err := db.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.User{ID: userID, Email: userID + "@inbox.test", Name: userID, PasswordHash: "x"}).Error; err != nil {
		f.Fatal(err)
	}
	if err := db.DB.Save(&models.UserTenant{UserID: userID, TenantID: f.in.TenantID, Role: role, Permissions: permissions}).Error; err != nil {
		f.Fatal(err)
	}
}

func (f *inboxFixture) must(in Request) []models.InboxOutgoing {
	f.Helper()
	rows, err := f.Send(f.Context(), in)
	if err != nil {
		f.Fatal(err)
	}
	return rows
}

// due lets what waits for its next try go now, then empties the queue.
func (f *inboxFixture) due() {
	f.Helper()
	if err := db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND status = ?", f.in.TenantID, Queued).Update("next_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		f.Fatal(err)
	}
	f.drain(f.Context(), f.conversation.ChannelID)
}

func (f *inboxFixture) rows() (rows []models.InboxOutgoing) {
	f.Helper()
	if err := db.DB.Where("tenant_id = ?", f.in.TenantID).Order("queued_at, seq").Find(&rows).Error; err != nil {
		f.Fatal(err)
	}
	return rows
}

func (f *inboxFixture) messages() (messages []models.Message) {
	f.Helper()
	if err := db.DB.Where("conversation_id = ?", f.conversation.ID).Order("created_at, id").Find(&messages).Error; err != nil {
		f.Fatal(err)
	}
	return messages
}

func pngFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// One press of send is one message for the customer and one in the
// conversation, however often the request comes.
func TestSendsOnceMySQL(t *testing.T) {
	f := newInbox(t)
	f.in.Files = []NewFile{{"C:\\anh\\mẫu.PNG", pngFile(t)}}
	queued := f.must(f.in)
	if len(queued) != 2 || queued[0].Kind != Text || queued[1].Kind != Image || queued[1].FileName != "mẫu.PNG" || queued[0].Status != Queued {
		t.Fatalf("queued = %+v", queued)
	}
	if again := f.must(f.in); len(again) != 2 || again[0].ID != queued[0].ID {
		t.Errorf("the same request made %+v", again)
	}
	f.due()
	if again := f.must(f.in); len(again) != 0 {
		t.Errorf("sent already, yet %+v", again)
	}
	f.due()
	messages := f.messages()
	if len(f.route.got) != 2 || f.route.got[0].Text != "Dạ có ạ" || len(f.route.got[1].Data) == 0 || len(messages) != 2 {
		t.Fatalf("sent %d, recorded %+v", len(f.route.got), messages)
	}
	text, picture := messages[0], messages[1]
	if text.SenderType != "agent" || text.SenderName != "Lan" || text.Content != "Dạ có ạ" || text.ExternalMessageID != "m-1" || !strings.Contains(text.RawData, `"lan"`) || !strings.Contains(text.RawData, `"sender_uid"`) {
		t.Errorf("recorded %+v", text)
	}
	if picture.ContentType != Image || !strings.Contains(queued[1].FilePath, f.conversation.ID+"/bots/") || !strings.Contains(picture.Attachments, queued[1].FilePath) {
		t.Errorf("recorded %+v", picture)
	}
	if _, err := os.Stat(filepath.Join(f.FilesRoot, queued[1].FilePath)); err != nil {
		t.Errorf("the picture in the conversation is gone: %v", err)
	}
	var now models.Conversation
	if db.DB.Take(&now, "id = ?", f.conversation.ID); now.MessageCount != 2 || now.LastMessageAt == nil {
		t.Errorf("conversation = %+v", now)
	}
	for _, row := range f.rows() {
		if row.Status != Sent || row.Text != "" || row.FilePath != "" {
			t.Errorf("the row keeps %+v", row)
		}
	}
}

func TestTwoPressesAtOnceMySQL(t *testing.T) {
	f := newInbox(t)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if _, err := f.Send(t.Context(), f.in); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	f.due()
	if len(f.route.got) != 1 || len(f.messages()) != 1 {
		t.Errorf("sent %d, recorded %d", len(f.route.got), len(f.messages()))
	}
}

// Many members press send at the same moment.
func TestManySendAtOnceMySQL(t *testing.T) {
	f := newInbox(t)
	for i := range 20 {
		f.member(fmt.Sprint("member ", i), "member", `{"messages":"rw"}`)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			in := f.in
			in.UserID, in.ClientID = fmt.Sprint("member ", i), uuid.NewString()
			if _, err := f.Send(t.Context(), in); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if rows := f.rows(); len(rows) != 20 {
		t.Errorf("queued %d", len(rows))
	}
}

// A message that cannot go yet holds back its own conversation, in order, and
// no other one of the channel.
func TestConversationsDoNotWaitForEachOtherMySQL(t *testing.T) {
	f := newInbox(t)
	other := f.conversation
	other.ID, other.ExternalConversationID = uuid.NewString(), "user:2"
	if err := db.DB.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	say := func(conversation, text string) {
		in := f.in
		in.ConversationID, in.ClientID, in.Text = conversation, uuid.NewString(), text
		f.must(in)
		time.Sleep(2 * time.Millisecond) // the order is by the millisecond
	}
	ok, down := f.route.do, true
	f.route.do = func(out Outgoing) (string, error) {
		if down && out.Text == "một" {
			return "", ErrUnavailable
		}
		return ok(out)
	}
	went := func() (texts []string) {
		for _, out := range f.route.got {
			texts = append(texts, out.Text)
		}
		f.route.got = nil
		return texts
	}
	say(f.conversation.ID, "một")
	say(f.conversation.ID, "hai")
	say(other.ID, "khác")
	f.drain(t.Context(), f.conversation.ChannelID)
	if got := went(); !slices.Equal(got, []string{"một", "khác"}) {
		t.Errorf("while the first cannot go: %q", got)
	}
	// Another server is sending the first.
	first := db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND text = 'một'", f.in.TenantID)
	first.Session(&gorm.Session{}).Update("status", Sending)
	f.due()
	if got := went(); len(got) != 0 {
		t.Errorf("passed the one being sent: %q", got)
	}
	first.Session(&gorm.Session{}).Update("status", Queued)
	down = false
	f.due()
	if got := went(); !slices.Equal(got, []string{"một", "hai"}) {
		t.Errorf("afterwards: %q", got)
	}
}

// However many conversations keep failing, one that can be sent has its turn.
func TestFailingConversationsDoNotStarveOthersMySQL(t *testing.T) {
	f := newInbox(t)
	ok := f.route.do
	f.route.do = func(out Outgoing) (string, error) {
		if out.Text != "khác" {
			return "", ErrUnavailable
		}
		return ok(out)
	}
	for i := range giveUp + 2 {
		other := f.conversation
		other.ID, other.ExternalConversationID = uuid.NewString(), fmt.Sprint("user:x", i)
		if err := db.DB.Create(&other).Error; err != nil {
			t.Fatal(err)
		}
		in := f.in
		in.ConversationID, in.ClientID, in.Text = other.ID, uuid.NewString(), "một"
		if i == giveUp+1 {
			in.Text = "khác"
		}
		f.must(in)
		time.Sleep(2 * time.Millisecond)
	}
	f.drain(t.Context(), f.conversation.ChannelID)
	if len(f.route.got) != giveUp {
		t.Errorf("a channel that is down was tried %d times", len(f.route.got))
	}
	// Those tried are due again at once.
	db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND error <> ''", f.in.TenantID).Update("next_at", time.Now().UTC())
	f.drain(t.Context(), f.conversation.ChannelID)
	if len(f.messages()) != 0 || len(f.route.got) < giveUp+2 || f.route.got[giveUp+1].Text != "khác" {
		t.Errorf("tried %+v", f.route.got)
	}
}

func TestRefusesWhatCannotGoMySQL(t *testing.T) {
	f := newInbox(t)
	for name, c := range map[string]struct {
		change func(in *Request)
		want   error
	}{
		"nothing":       {func(in *Request) { in.Text = "  " }, ErrInvalid},
		"too long":      {func(in *Request) { in.Text = strings.Repeat("đ", 21) }, ErrInvalid},
		"no request ID": {func(in *Request) { in.ClientID = "" }, ErrInvalid},
		"three files":   {func(in *Request) { in.Files = make([]NewFile, 3) }, ErrInvalid},
		"a program":     {func(in *Request) { in.Files = []NewFile{{"a.exe", []byte("MZ")}} }, ErrFile},
		"no picture":    {func(in *Request) { in.Files = []NewFile{{"a.png", []byte("text")}} }, ErrFile},
		"too large":     {func(in *Request) { in.Files = []NewFile{{"a.pdf", make([]byte, 1<<20+1)}} }, ErrTooLarge},
		"too much": {func(in *Request) {
			in.Files = []NewFile{{"a.pdf", make([]byte, 600<<10)}, {"b.pdf", make([]byte, 600<<10)}}
		}, ErrTooLarge},
		"elsewhere":     {func(in *Request) { in.ConversationID = uuid.NewString() }, ErrNotFound},
		"other company": {func(in *Request) { in.TenantID = uuid.NewString() }, ErrNotFound},
	} {
		in := f.in
		c.change(&in)
		if _, err := f.Send(t.Context(), in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	db.DB.Model(&models.Channel{}).Where("id = ?", f.conversation.ChannelID).Update("is_active", false)
	var closed CannotSend
	if _, err := f.Send(t.Context(), f.in); !errors.As(err, &closed) || closed.Reason != ReasonChannelOff {
		t.Errorf("a channel that is off: %v", err)
	}
	if rows := f.rows(); len(rows) != 0 {
		t.Errorf("queued %+v", rows)
	}
}

// What the member is told of a message says what is known of it, and nothing
// goes out twice unless they ask.
func TestOutcomesMySQL(t *testing.T) {
	for name, c := range map[string]struct {
		once         bool
		err          error
		status, code string
		later        string // after the next try goes well
	}{
		"refused":              {true, Refused{CodeWindowClosed}, Failed, CodeWindowClosed, Failed},
		"closed":               {true, CannotSend{ReasonAccountChanged}, Failed, CodeChannelOff, Failed},
		"unreachable":          {true, ErrUnavailable, Queued, CodeGatewayOffline, Sent},
		"no receipt":           {true, ErrUnknown, Unknown, CodeInterrupted, Unknown},
		"cut off, may ask":     {true, errors.New("reset"), Queued, "", Sent},
		"cut off, may not ask": {false, errors.New("reset"), Unknown, CodeInterrupted, Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInbox(t)
			f.route.once = c.once
			ok := f.route.do
			f.route.do = func(Outgoing) (string, error) { return "", c.err }
			f.must(f.in)
			f.drain(t.Context(), f.conversation.ChannelID)
			if row := f.rows()[0]; row.Status != c.status || row.Error != c.code || len(f.route.got) != 1 {
				t.Fatalf("now %s %s after %d", row.Status, row.Error, len(f.route.got))
			}
			f.route.do = ok
			f.due()
			if row := f.rows()[0]; row.Status != c.later {
				t.Errorf("later %s", row.Status)
			}
			if len(f.route.got) == 2 && f.route.got[0].DeliveryID != f.route.got[1].DeliveryID {
				t.Error("the same attempt went by another name")
			}
			if c.later == Sent {
				return
			}
			// The member asks for it again: a new attempt.
			if again := f.must(f.in); len(again) != 1 || again[0].Status != Queued || again[0].Error != "" {
				t.Fatalf("again = %+v", again)
			}
			f.due()
			if row := f.rows()[0]; row.Status != Sent || len(f.messages()) != 1 || f.route.got[len(f.route.got)-1].DeliveryID == f.route.got[0].DeliveryID {
				t.Errorf("after asking again: %+v, %d messages", row, len(f.messages()))
			}
		})
	}
}

func TestSettlesMySQL(t *testing.T) {
	f := newInbox(t)
	f.must(f.in)
	id, now := f.rows()[0].ID, time.Now().UTC()
	set := func(values map[string]any) {
		t.Helper()
		if err := db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", id).UpdateColumns(values).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.settle(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	// The server stopped while it was being sent.
	set(map[string]any{"status": Sending, "updated_at": now.Add(-time.Minute)})
	if row := f.rows()[0]; row.Status != Sending {
		t.Errorf("taken from a server that sends it: %s", row.Status)
	}
	set(map[string]any{"status": Sending, "updated_at": now.Add(-lost - time.Second)})
	if row := f.rows()[0]; row.Status != Queued || !row.Tried {
		t.Errorf("a route that can be asked: %+v", row)
	}
	set(map[string]any{"queued_at": now.Add(-waitFor - time.Second)})
	if row := f.rows()[0]; row.Status != Unknown || row.Error != CodeExpired {
		t.Errorf("perhaps sent, and too late now: %+v", row)
	}
	set(map[string]any{"status": Queued, "tried": false, "error": CodeGatewayOffline})
	if row := f.rows()[0]; row.Status != Failed || row.Error != CodeGatewayOffline {
		t.Errorf("never sent: %+v", row)
	}
	f.route.once = false
	set(map[string]any{"status": Sending, "updated_at": now.Add(-lost - time.Second)})
	if row := f.rows()[0]; row.Status != Unknown || row.Error != CodeInterrupted {
		t.Errorf("a route that cannot be asked: %+v", row)
	}
	if err := db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", id).UpdateColumn("updated_at", now.Add(-keepFor-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if f.prune(t.Context(), now); len(f.rows()) != 0 {
		t.Error("kept for ever")
	}
	if len(f.route.got) != 0 {
		t.Error("settling sent something")
	}
}

// The channel's own copy of a sent message may be there first.
func TestRecordMeetsTheImportedCopyMySQL(t *testing.T) {
	f := newInbox(t)
	copyOf := func(id string) channels.SyncedMessage {
		return channels.SyncedMessage{ExternalID: id, SenderType: "agent", SenderName: "Shop", Content: "Dạ có ạ", ContentType: "text",
			SentAt: time.Now(), RawData: map[string]any{"sender_uid": "shop", "thread_id": "1"}}
	}
	bring := func(id string) {
		t.Helper()
		if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, []channels.SyncedMessage{copyOf(id)}); err != nil {
			t.Fatal(err)
		}
	}
	f.route.do = func(Outgoing) (string, error) { bring("m-1"); return "m-1", nil }
	f.must(f.in)
	f.due()
	bring("m-1")
	messages := f.messages()
	if len(messages) != 1 || messages[0].SenderName != "Lan" || !strings.Contains(messages[0].RawData, `"cqa_client_id"`) || !strings.Contains(messages[0].RawData, `"thread_id"`) {
		t.Fatalf("messages = %+v", messages)
	}
}

func TestDiscardAndDeletesMySQL(t *testing.T) {
	f := newInbox(t)
	f.in.Text, f.in.Files = "", []NewFile{{"a.png", pngFile(t)}}
	files := func() (n int) {
		_ = filepath.WalkDir(f.FilesRoot, func(_ string, d os.DirEntry, _ error) error {
			if !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	row := f.must(f.in)[0]
	if _, err := f.Discard(t.Context(), row.TenantID, "minh", row.ConversationID, row.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a colleague drops it: %v", err)
	}
	db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", row.ID).Update("status", Sending)
	if _, err := f.Discard(t.Context(), row.TenantID, "lan", row.ConversationID, row.ID); !errors.Is(err, ErrNotFound) || files() != 1 {
		t.Errorf("dropped while it is sent: %v", err)
	}
	db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", row.ID).Update("status", Failed)
	if _, err := f.Discard(t.Context(), row.TenantID, "lan", row.ConversationID, row.ID); err != nil || files() != 0 || len(f.rows()) != 0 {
		t.Errorf("not dropped: %v, %d files", err, files())
	}

	// A member leaves: only theirs goes.
	f.in.ClientID = "c2"
	f.must(f.in)
	other := f.in
	other.UserID = "minh"
	f.member("minh", "member", `{"messages":"rw"}`)
	f.must(other)
	db.DB.Create(&models.InboxRead{TenantID: f.in.TenantID, UserID: "lan", ReadAt: time.Now().UTC()})
	paths, err := DeleteMember(db.DB, f.in.TenantID, "lan")
	if f.RemoveFiles(paths); err != nil || len(f.rows()) != 1 || files() != 1 {
		t.Errorf("after they left: %v, %d rows, %d files", err, len(f.rows()), files())
	}

	// The conversation goes: the member's chats beside it stay.
	chat := models.AppChat{ID: uuid.NewString(), TenantID: f.in.TenantID, UserID: "minh", Title: "a", ConversationID: f.conversation.ID, AnchorMessageID: "m"}
	db.DB.Create(&chat)
	db.DB.Create(&models.InboxRead{TenantID: f.in.TenantID, UserID: "minh", ConversationID: f.conversation.ID, ReadAt: time.Now().UTC()})
	if err := DeleteConversations(db.DB, f.in.TenantID, []string{f.conversation.ID}); err != nil {
		t.Fatal(err)
	}
	var reads int64
	db.DB.Model(&models.InboxRead{}).Where("tenant_id = ?", f.in.TenantID).Count(&reads)
	if err := db.DB.Take(&chat, "id = ?", chat.ID).Error; err != nil || chat.ConversationID != "" || chat.AnchorMessageID != "" || reads != 0 || len(f.rows()) != 0 {
		t.Errorf("left behind: %v %+v, %d reads, %d rows", err, chat, reads, len(f.rows()))
	}
}

func TestRunSendsMySQL(t *testing.T) {
	f := newInbox(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.Service.Run(ctx); close(done) }()
	f.must(f.in)
	for until := time.Now().Add(4 * time.Second); len(f.messages()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("not sent before the next poll")
		}
	}
	stop()
	<-done
}

func TestPersonalZaloRoute(t *testing.T) {
	secret := strings.Repeat("s", 32)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", secret)
	status, answer := http.StatusOK, `{"status":"sent","messageId":"9"}`
	var got staffReply
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = staffReply{}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/api/v1/staff-reply/delivery" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("X-CQA-Staff-Reply-Signature") != got.signature(secret) {
			t.Errorf("%s %v", r.URL.Path, r.Header)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer gateway.Close()
	route := PersonalZalo{GatewayURL: gateway.URL + "/"}
	channel := models.Channel{ID: "ch", TenantID: "te", ExternalID: "100"}
	chat := models.Conversation{ExternalConversationID: "group:300", Metadata: `{"account_external_id":"100"}`}
	send := func() (string, error) {
		return route.Send(t.Context(), channel, chat, Outgoing{DeliveryID: "d-1", Kind: File, FileName: "giá.pdf", Data: []byte("PK")})
	}
	if id, err := send(); id != "9" || err != nil || got.ThreadType != "group" || got.ThreadID != "300" || got.AccountExternalID != "100" || got.DeliveryID != "d-1" || string(got.Data) != "PK" {
		t.Errorf("%s %v %+v", id, err, got)
	}
	for _, c := range []struct {
		status int
		answer string
		want   error
	}{
		{200, `{"status":"unavailable"}`, ErrUnavailable}, {200, `{"status":"unknown"}`, ErrUnknown}, {200, `{"status":"rejected"}`, Refused{CodeRejected}},
		{409, `{"status":"binding_mismatch"}`, CannotSend{ReasonAccountChanged}}, {404, `{}`, ErrUnavailable}, {415, `{"status":"unsupported"}`, Refused{CodeFile}},
	} {
		if status, answer = c.status, c.answer; true {
			if _, err := send(); !errors.Is(err, c.want) {
				t.Errorf("%d %s = %v, want %v", c.status, c.answer, err, c.want)
			}
		}
	}
	// Its fate is not known, and the gateway can be asked again.
	status, answer = 502, "bad gateway"
	if _, err := send(); err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnknown) || errors.As(err, new(Refused)) {
		t.Errorf("a proxy in between: %v", err)
	}

	reason := func(channel models.Channel, chat models.Conversation) string {
		able, err := route.Ability(t.Context(), nil, channel, chat)
		if err != nil {
			t.Fatal(err)
		}
		return able.Reason
	}
	relinked := channel
	relinked.ExternalID = "200"
	odd := chat
	odd.ExternalConversationID = "300"
	if got := []string{reason(channel, chat), reason(relinked, chat), reason(models.Channel{}, chat), reason(channel, odd)}; !slices.Equal(got, []string{"", ReasonAccountChanged, ReasonNotConfigured, ReasonUnsupported}) {
		t.Errorf("reasons = %q", got)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestZaloOARouteMySQL(t *testing.T) {
	f := newInbox(t)
	const key = "12345678901234567890123456789012"
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"700","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	answer, upload, asked := `{"error":0,"data":{"message_id":"z-1"}}`, `{"error":0,"data":{"attachment_id":"att"}}`, []string{}
	before := http.DefaultTransport
	http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.URL.Path+" "+string(body))
		said := answer
		if strings.Contains(r.URL.Path, "upload") {
			said = upload
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(said)), Request: r}, nil
	})
	defer func() { http.DefaultTransport = before }()
	route := ZaloOA{EncryptionKey: key}
	channel := models.Channel{ID: f.conversation.ChannelID, TenantID: f.in.TenantID, ExternalID: "700", CredentialsEncrypted: credentials}
	person := models.Conversation{TenantID: f.in.TenantID, ChannelID: channel.ID, ExternalConversationID: "55", ExternalUserID: "55", Metadata: "{}"}
	group := models.Conversation{TenantID: f.in.TenantID, ChannelID: channel.ID, ExternalConversationID: "g9", Metadata: `{"zalo_group_id":"g9"}`}
	for _, c := range []struct {
		chat models.Conversation
		out  Outgoing
		want string
	}{
		{person, Outgoing{Kind: Text, Text: "Chào chị"}, `"user_id":"55"`},
		{group, Outgoing{Kind: Text, Text: "Chào nhóm"}, `"group_id":"g9"`},
		{person, Outgoing{Kind: Image, Data: pngFile(t)}, `"user_id":"55"`},
		{group, Outgoing{Kind: Image, Data: pngFile(t)}, `"group_id":"g9"`},
	} {
		asked = nil
		if able, err := route.Ability(t.Context(), db.DB, channel, c.chat); err != nil || able.Reason != "" {
			t.Errorf("%s: %+v %v", c.want, able, err)
		}
		id, err := route.Send(t.Context(), channel, c.chat, c.out)
		if err != nil || id != "z-1" || !strings.Contains(asked[len(asked)-1], c.want) || c.out.Text != "" && !strings.Contains(asked[0], c.out.Text) {
			t.Errorf("%s %s = %q %v, asked %q", c.want, c.out.Kind, id, err, asked)
		}
	}
	for said, want := range map[string]error{
		`{"error":-230,"message":"User has not interacted with the OA in the past 7 days"}`: Refused{CodeWindowClosed},
		`{"error":-201,"message":"Params is invalid"}`:                                      Refused{CodeRejected},
	} {
		answer = said
		if _, err := route.Send(t.Context(), channel, person, Outgoing{Kind: Text, Text: "a"}); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", said, err, want)
		}
	}
	for said, want := range map[string]error{
		`{"error":-201,"message":"file is invalid"}`: Refused{CodeRejected},
		`{"error":-32,"message":"quota"}`:            Refused{CodeQuota},
		`<html>`:                                     ErrUnavailable,
	} {
		upload = said
		if _, err := route.Send(t.Context(), channel, person, Outgoing{Kind: Image, Data: pngFile(t)}); !errors.Is(err, want) {
			t.Errorf("a picture, %s = %v, want %v", said, err, want)
		}
	}
	// A group nobody told CQA of is not taken for a person.
	unknown := group
	unknown.Metadata = "{}"
	if able, err := route.Ability(t.Context(), db.DB, channel, unknown); err != nil || able.Reason != ReasonUnsupported {
		t.Errorf("%+v %v", able, err)
	}
}
