package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func intakeChannel(t *testing.T) models.Channel {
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
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, Name: "Fanpage", ChannelType: "facebook", ExternalID: "100", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte{1}}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "Intake", Slug: "in-" + tenant, Settings: "{}"}, &channel} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Message{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Conversation{})
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PancakeLabelState{})
		db.DB.Where("id = ?", channel.ID).Delete(&models.Channel{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})
	return channel
}

func TestPancakeIntakeMySQL(t *testing.T) {
	const key = "12345678901234567890123456789012"
	channel := intakeChannel(t)
	tenant := channel.TenantID
	status, newest, asked := 200, time.Now().UTC().Add(-time.Hour), 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"conversations":[{"id":"100_200","type":"INBOX","updated_at":%q}]}`, newest.Format("2006-01-02T15:04:05.999999"))
	}))
	defer server.Close()
	var since []time.Time
	var fails error
	intake := &PancakeIntake{DB: db.DB, Key: key, BaseURL: server.URL, kick: make(chan string, 1), Bring: func(_ context.Context, got models.Channel, from time.Time) error {
		if got.ID == channel.ID {
			since = append(since, from)
		}
		return fails
	}}
	look := func(gap time.Duration) { t.Helper(); intake.look(t.Context(), channel.ID, gap).Wait() }
	state := func() (row models.PancakeLabelState) {
		t.Helper()
		if err := db.DB.Take(&row, "channel_id = ?", channel.ID).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}

	if err := db.DB.Create(&models.PancakeLabelState{ChannelID: channel.ID, TenantID: tenant, PancakePageID: "100", Rules: "[]", Catalog: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	if look(0); asked != 0 {
		t.Fatal("asked without a token")
	}
	if err := pancakelabels.SavePageToken(db.DB, channel, "token", key); err != nil {
		t.Fatal(err)
	}
	// What is old already is the channel sync's.
	if look(0); asked != 1 || len(since) != 0 || state().InboxSeenAt == nil {
		t.Fatalf("first look: asked %d, brought %v, %+v", asked, since, state().InboxSeenAt)
	}
	if look(time.Minute); asked != 1 {
		t.Error("asked again too soon")
	}
	before := newest
	newest = time.Now().UTC().Add(-10 * time.Minute)
	if look(0); len(since) != 1 || since[0].Sub(before.Add(-intakeOverlap)).Abs() > 2*time.Second && time.Since(since[0]) > intakeReach+2*time.Second {
		t.Fatalf("new messages: brought %v", since)
	}
	if look(0); len(since) != 1 {
		t.Errorf("brought the same again: %v", since)
	}
	// What is this new is looked at once more.
	newest = time.Now().UTC().Add(-time.Second)
	look(0)
	if look(0); len(since) != 3 {
		t.Errorf("brought %d times, want 3", len(since))
	}
	// A failure is not taken for seen, and leaves the Page alone for a while.
	seen := *state().InboxSeenAt
	newest, fails = time.Now().UTC().Add(time.Second), errors.New("Facebook is away")
	if look(0); !state().InboxSeenAt.Equal(seen) || time.Until(*state().InboxCheckedAt) < time.Minute {
		t.Errorf("after a failure: %+v", state())
	}
	if n := asked; true {
		if look(0); asked != n {
			t.Error("asked while it is left alone")
		}
	}
	// Only a sync that runs already does not.
	db.DB.Model(&models.PancakeLabelState{}).Where("channel_id = ?", channel.ID).Update("inbox_checked_at", nil)
	fails = errSyncRunning
	if look(0); time.Until(*state().InboxCheckedAt) > time.Second {
		t.Errorf("while a sync runs: %v", state().InboxCheckedAt)
	}
	status = 401
	if look(0); time.Until(*state().InboxCheckedAt) < 5*time.Minute {
		t.Errorf("a refused token: %v", state().InboxCheckedAt)
	}
	// A new token is tried at once.
	if err := pancakelabels.SavePageToken(db.DB, channel, "token-2", key); err != nil {
		t.Fatal(err)
	}
	if n := asked; true {
		if look(time.Minute); asked != n+1 {
			t.Error("a new token has to wait")
		}
	}
	db.DB.Model(&models.PancakeLabelState{}).Where("channel_id = ?", channel.ID).Update("inbox_checked_at", nil)
	db.DB.Model(&channel).Update("is_active", false)
	if n := asked; true {
		if look(0); asked != n {
			t.Error("asked after a channel that is off")
		}
	}
}

// brokenOne is a Page with one conversation that cannot be read.
type brokenOne struct{ channels.ChannelAdapter }

func (brokenOne) FetchRecentConversations(context.Context, time.Time, int) ([]channels.SyncedConversation, error) {
	return []channels.SyncedConversation{{ExternalID: "bad", CustomerName: "A", LastMessageAt: time.Now()}, {ExternalID: "good", CustomerName: "B", LastMessageAt: time.Now()}}, nil
}

func (brokenOne) FetchMessages(_ context.Context, id string, _ time.Time) ([]channels.SyncedMessage, error) {
	if id == "bad" {
		return nil, errors.New("no")
	}
	now := time.Now().UTC()
	return []channels.SyncedMessage{{ExternalID: "m_2", SenderType: "customer", Content: "hai", ContentType: "text", SentAt: now}, {ExternalID: "m_1", SenderType: "customer", Content: "một", ContentType: "text", SentAt: now.Add(-time.Second)}}, nil
}

func TestSyncRecentPassesAFailureMySQL(t *testing.T) {
	channel := intakeChannel(t)
	if err := NewSyncEngine(&config.Config{EncryptionKey: "12345678901234567890123456789012"}).syncRecent(t.Context(), channel, brokenOne{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.DB.Model(&models.Message{}).Where("tenant_id = ?", channel.TenantID).Count(&n)
	if n != 2 {
		t.Errorf("%d messages, want 2", n)
	}
}

// A Page that CQA has only through Pancake is looked at with its channel's own
// token, from the moment it is connected.
func TestPancakeOnlyIntakeMySQL(t *testing.T) {
	const key = "12345678901234567890123456789012"
	channel := intakeChannel(t)
	credentials, err := pkg.Encrypt([]byte(`{"page_id":"spo_1","page_access_token":"own"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	channel.ChannelType, channel.ExternalID, channel.CredentialsEncrypted = "shopee", "spo_1", credentials
	if err := db.DB.Save(&channel).Error; err != nil {
		t.Fatal(err)
	}
	asked, brought := "", 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + " " + r.URL.Query().Get("page_access_token")
		_, _ = fmt.Fprintf(w, `{"conversations":[{"id":"spo_1_2","type":"INBOX","updated_at":%q}]}`, time.Now().UTC().Format("2006-01-02T15:04:05.999999"))
	}))
	defer server.Close()
	intake := &PancakeIntake{DB: db.DB, Key: key, BaseURL: server.URL, Bring: func(_ context.Context, got models.Channel, _ time.Time) error {
		if got.ID == channel.ID {
			brought++
		}
		return nil
	}}
	if err := pancakelabels.ConnectPage(db.DB, channel); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		intake.look(t.Context(), channel.ID, 0).Wait()
	}
	if asked != "/v2/pages/spo_1/conversations own" || brought == 0 {
		t.Errorf("asked %q, brought %d", asked, brought)
	}
}
