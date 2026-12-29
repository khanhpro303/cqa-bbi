package inbox

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestPancakeRouteMySQL(t *testing.T) {
	f := newInbox(t)
	const key = "12345678901234567890123456789012"
	status, sent, upload, asked := 200, `{"success":true,"id":"m_1"}`, `{"success":true,"id":"c1"}`, []string{}
	tags := `{"conversations":[]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.URL.Path+" "+string(body))
		w.WriteHeader(status)
		if strings.HasSuffix(r.URL.Path, "/upload_contents") {
			_, _ = io.WriteString(w, upload)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/conversations") {
			_, _ = io.WriteString(w, tags)
			return
		}
		_, _ = io.WriteString(w, sent)
	}))
	defer server.Close()
	route := Pancake{EncryptionKey: key, BaseURL: server.URL}
	channel := models.Channel{ID: f.conversation.ChannelID, TenantID: f.in.TenantID, ChannelType: "facebook", ExternalID: "100", IsActive: true}
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PancakeLabelSnapshot{})
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PancakeLabelState{})
	})
	chat := models.Conversation{TenantID: f.in.TenantID, ChannelID: channel.ID, ExternalConversationID: "t_1", ExternalUserID: "200"}
	reason := func(c models.Conversation) string {
		t.Helper()
		able, err := route.Ability(t.Context(), db.DB, channel, c)
		if err != nil {
			t.Fatal(err)
		}
		return able.Reason
	}
	if got := reason(chat); got != ReasonNoPageToken {
		t.Errorf("without a token: %q", got)
	}
	if err := pancakelabels.SavePageToken(db.DB, channel, "token", key); err != nil {
		t.Fatal(err)
	}
	if got := reason(chat); got != "" {
		t.Errorf("with a token: %q", got)
	}
	nobody := chat
	nobody.ExternalUserID = ""
	if got := reason(nobody); got != ReasonUnsupported {
		t.Errorf("without a customer: %q", got)
	}

	id, err := route.Send(t.Context(), channel, chat, Outgoing{Kind: Text, Text: "Dạ có ạ"})
	if err != nil || id != "m_1" || len(asked) != 1 || !strings.HasPrefix(asked[0], "/v1/pages/100/conversations/100_200/messages ") || !strings.Contains(asked[0], "Dạ có ạ") {
		t.Fatalf("%q %v, asked %q", id, err, asked)
	}
	if err := db.DB.Create(&models.PancakeLabelSnapshot{ChannelID: channel.ID, PSID: "200", TenantID: f.in.TenantID, PancakeConversationID: "100_201", Labels: "[]", Source: "socket", CheckedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	asked = nil
	if _, err := route.Send(t.Context(), channel, chat, Outgoing{Kind: Image, FileName: "mẫu.png", Data: pngFile(t)}); err != nil ||
		len(asked) != 2 || !strings.HasPrefix(asked[0], "/v1/pages/100/upload_contents ") || !strings.Contains(asked[1], "/conversations/100_201/") || !strings.Contains(asked[1], `"content_ids":["c1"]`) {
		t.Errorf("a picture: %v, asked %q", err, asked)
	}
	asked = nil
	if _, err := route.Send(t.Context(), channel, chat, Outgoing{Kind: File, FileName: "báo giá.pdf", Data: []byte("%PDF")}); err != nil || len(asked) != 2 || !strings.Contains(asked[1], `"filename":"báo giá.pdf"`) {
		t.Errorf("a file: %v, asked %q", err, asked)
	}
	sent = `{"success":true,"id":"another-kind-of-id"}`
	if id, err := route.Send(t.Context(), channel, chat, Outgoing{Kind: Text, Text: "a"}); id != "" || err != nil {
		t.Errorf("an ID that is not Facebook's: %q %v", id, err)
	}

	text, picture := Outgoing{Kind: Text, Text: "a"}, Outgoing{Kind: Image, FileName: "a.png", Data: pngFile(t)}
	for _, c := range []struct {
		status       int
		sent, upload string
		out          Outgoing
		want         error
	}{
		{200, `{"success":false,"e_code":10,"e_subcode":2018278}`, "", text, Refused{CodeWindowClosed}},
		{200, `{"success":false,"message":"no"}`, "", text, Refused{CodeRejected}},
		{200, `{"success":false,"message_code":"invalid_upload_fb_attachments_result"}`, `{"success":true,"id":"c1"}`, picture, Refused{CodeFile}},
		{401, "", "", text, Refused{CodeNoAccess}},
		{429, "", "", text, ErrUnavailable},
		{200, "", `{"success":false,"message":"no"}`, picture, Refused{CodeRejected}},
		{502, "", "", picture, ErrUnavailable},
	} {
		status, sent, upload = c.status, c.sent, c.upload
		if _, err := route.Send(t.Context(), channel, chat, c.out); !errors.Is(err, c.want) {
			t.Errorf("%+v = %v", c, err)
		}
	}
	status, sent, tags = 200, `{"success":false,"error_code":1}`, `{"success":false}`
	if _, err := route.Send(t.Context(), channel, chat, text); !errors.Is(err, Refused{CodeNoAccess}) {
		t.Errorf("a dead token = %v", err)
	}
	status = 502
	if _, err := route.Send(t.Context(), channel, chat, text); err == nil || errors.Is(err, ErrUnavailable) || errors.As(err, new(Refused)) {
		t.Errorf("no clear answer to a text = %v", err)
	}
}

// The channel's copy of a message settles with it whichever comes first, also
// when the channel's ID for it was not known; what else was written stays.
func TestSyncedCopyOfAnUnnamedMessageMySQL(t *testing.T) {
	for _, first := range []string{"the copy", "the record"} {
		t.Run(first+" comes first", func(t *testing.T) {
			f := newInbox(t)
			f.route.raw = Pancake{}.Raw(models.Channel{}, models.Conversation{})
			copyOf := func(id, content string, files ...channels.Attachment) channels.SyncedMessage {
				return channels.SyncedMessage{ExternalID: id, SenderType: "agent", SenderName: "Fanpage", Content: content, ContentType: "text",
					Attachments: files, SentAt: time.Now().UTC().Truncate(time.Second), RawData: map[string]any{"id": id, "from": map[string]any{"id": "100"}}}
			}
			bring := func(messages ...channels.SyncedMessage) {
				t.Helper()
				if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, messages); err != nil {
					t.Fatal(err)
				}
			}
			text := copyOf("m_text", "Dạ  có ạ")
			picture := copyOf("m_picture", "", channels.Attachment{Type: "image/png", URL: "https://x/1"})
			f.route.do = func(out Outgoing) (string, error) {
				if first == "the copy" && out.Kind == Text {
					bring(text)
				} else if first == "the copy" {
					bring(picture)
				}
				return "", nil
			}
			f.in.Files = []NewFile{{"mẫu.png", pngFile(t)}}
			f.must(f.in)
			f.due()
			// The same words typed on the Page besides, and the sync again.
			for range 2 {
				bring(copyOf("m_typed", "Dạ có ạ"), text, picture)
			}
			ids := map[string]string{}
			for _, m := range f.messages() {
				ids[m.ExternalMessageID] = m.SenderName
				if strings.Contains(m.RawData, engine.AwaitsCopy) || !strings.Contains(m.RawData, `"from"`) {
					t.Errorf("raw data of %s = %s", m.ExternalMessageID, m.RawData)
				}
			}
			mine := 0
			for _, name := range ids {
				if name == "Lan" {
					mine++
				}
			}
			if len(ids) != 3 || len(f.messages()) != 3 || mine != 2 || ids["m_picture"] != "Lan" {
				t.Errorf("messages = %v", ids)
			}
		})
	}
}

// A colleague's picture sent on the channel is not taken for the one from CQA.
func TestAnotherPictureStaysMySQL(t *testing.T) {
	for _, id := range []string{"", "m_x"} {
		f := newInbox(t)
		f.route.raw = Pancake{}.Raw(models.Channel{}, models.Conversation{})
		f.route.do = func(Outgoing) (string, error) { return id, nil }
		f.in.Text, f.in.Files = "", []NewFile{{"mẫu.png", pngFile(t)}}
		f.must(f.in)
		f.due()
		at := time.Now().UTC()
		picture := func(id string, at time.Time) channels.SyncedMessage {
			return channels.SyncedMessage{ExternalID: id, SenderType: "agent", SenderName: "Fanpage", ContentType: "attachment", SentAt: at,
				Attachments: []channels.Attachment{{Type: "image/png", URL: "https://x/" + id}}, RawData: map[string]any{"id": id}}
		}
		later := []channels.SyncedMessage{picture("m_y", at.Add(20*time.Second)), picture("m_x", at)}
		if id != "" { // one just before it does not matter either when the ID is known
			later[0] = picture("m_y", at.Add(-3*time.Second))
		}
		// Newest first, as Facebook lists them.
		if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, later); err != nil {
			t.Fatal(err)
		}
		names := map[string]string{}
		for _, m := range f.messages() {
			names[m.ExternalMessageID] = m.SenderName
			if strings.Contains(m.RawData, engine.AwaitsCopy) {
				t.Errorf("%q still waits: %s", id, m.RawData)
			}
		}
		if len(names) != 2 || names["m_x"] != "Lan" || names["m_y"] != "Fanpage" {
			t.Errorf("%q: %v", id, names)
		}
	}
}

// Sync and record at the same moment leave one message.
func TestCopyAndRecordAtOnceMySQL(t *testing.T) {
	f := newInbox(t)
	f.route.raw = Pancake{}.Raw(models.Channel{}, models.Conversation{})
	var syncs sync.WaitGroup
	n := 0
	f.route.do = func(out Outgoing) (string, error) {
		n++
		copied := channels.SyncedMessage{ExternalID: "m_" + out.Text, SenderType: "agent", SenderName: "Fanpage", Content: out.Text, ContentType: "text", SentAt: time.Now().UTC(), RawData: map[string]any{}}
		syncs.Go(func() {
			time.Sleep(time.Duration(n%8) * time.Millisecond)
			if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, []channels.SyncedMessage{copied}); err != nil {
				t.Error(err)
			}
		})
		return "", nil
	}
	const sent = 60
	for i := range sent {
		f.in.ClientID, f.in.Text = fmt.Sprint("c", i), fmt.Sprint("tin ", i)
		f.must(f.in)
	}
	f.due()
	syncs.Wait()
	if messages := f.messages(); len(messages) != sent {
		t.Errorf("%d messages of %d sent", len(messages), sent)
	}
}

// A channel of Pancake alone: its own token and conversation ID, no Facebook.
func TestPancakeOnlyRouteMySQL(t *testing.T) {
	f := newInbox(t)
	const key = "12345678901234567890123456789012"
	asked := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + " " + r.URL.Query().Get("page_access_token")
		_, _ = io.WriteString(w, `{"success":true,"id":"x1"}`)
	}))
	defer server.Close()
	route := Pancake{EncryptionKey: key, BaseURL: server.URL}
	for kind, page := range map[string]string{"instagram": "igo_1", "shopee": "spo_1"} {
		credentials, err := pkg.Encrypt([]byte(`{"page_id":"`+page+`","page_access_token":"own"}`), key)
		if err != nil {
			t.Fatal(err)
		}
		channel := models.Channel{ID: f.conversation.ChannelID, TenantID: f.in.TenantID, ChannelType: kind, ExternalID: page, IsActive: true, CredentialsEncrypted: credentials}
		chat := models.Conversation{TenantID: f.in.TenantID, ChannelID: channel.ID, ExternalConversationID: page + "_9"}
		able, err := route.Ability(t.Context(), db.DB, channel, chat)
		if err != nil || able.Reason != "" || able.MaxText == 0 || able.MaxText >= 1000 || len(able.Accept) == 0 {
			t.Errorf("%s: %+v %v", kind, able, err)
		}
		id, err := route.Send(t.Context(), channel, chat, Outgoing{Kind: Text, Text: "Dạ"})
		if want := "/v1/pages/" + page + "/conversations/" + page + "_9/messages own"; err != nil || id != "x1" || asked != want {
			t.Errorf("%s: %q %v, asked %q", kind, id, err, asked)
		}
		channel.CredentialsEncrypted = nil
		if able, err := route.Ability(t.Context(), db.DB, channel, chat); err != nil || able.Reason != ReasonNotConfigured {
			t.Errorf("%s without a token: %+v %v", kind, able, err)
		}
	}
}

// The same picture twice, listed the later one first: two messages, both ours.
func TestTwoOfTheSameListedBackwardsMySQL(t *testing.T) {
	f := newInbox(t)
	f.route.raw = Pancake{}.Raw(models.Channel{ChannelType: "shopee"}, models.Conversation{})
	copyOf := func(id string) channels.SyncedMessage {
		return channels.SyncedMessage{ExternalID: id, SenderType: "agent", SenderName: "Shop", ContentType: "attachment", SentAt: time.Now().UTC(),
			Attachments: []channels.Attachment{{Type: "image", URL: "https://x/" + id}}, RawData: map[string]any{"id": id}}
	}
	bring := func(id string) {
		t.Helper()
		if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, []channels.SyncedMessage{copyOf(id)}); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	f.route.do = func(Outgoing) (string, error) {
		n++
		if n == 2 {
			bring("x2")
		}
		return fmt.Sprint("x", n), nil
	}
	f.in.Text, f.in.Files = "", []NewFile{{"một.png", pngFile(t)}, {"hai.png", pngFile(t)}}
	f.must(f.in)
	f.due()
	bring("x1")
	bring("x2")
	files := map[string]bool{}
	for _, m := range f.messages() {
		files[m.Attachments] = true
		if m.SenderName != "Lan" || strings.Contains(m.RawData, engine.AwaitsCopy) {
			t.Errorf("%+v", m)
		}
	}
	if len(f.messages()) != 2 || len(files) != 2 {
		t.Errorf("%d messages, files %v", len(f.messages()), files)
	}
}

// Pancake names what it sends, maybe not as it lists it later: the copy settles
// with the message by its ID or by what it says, whichever comes first.
func TestCopyUnderAnotherNameMySQL(t *testing.T) {
	for _, first := range []bool{false, true} {
		for _, id := range []string{"x1", "another"} {
			f := newInbox(t)
			f.route.raw = Pancake{}.Raw(models.Channel{ChannelType: "instagram"}, models.Conversation{})
			copied := channels.SyncedMessage{ExternalID: id, SenderType: "agent", SenderName: "Shop", Content: f.in.Text, ContentType: "text", RawData: map[string]any{"id": id}}
			bring := func() {
				t.Helper()
				copied.SentAt = time.Now().UTC()
				if _, err := new(engine.IngestService).IngestMessages(f.in.TenantID, f.conversation.ID, []channels.SyncedMessage{copied}); err != nil {
					t.Fatal(err)
				}
			}
			f.route.do = func(Outgoing) (string, error) {
				if first {
					bring()
				}
				return "x1", nil
			}
			f.must(f.in)
			f.due()
			bring()
			messages := f.messages()
			if len(messages) != 1 || messages[0].ExternalMessageID != id || messages[0].SenderName != "Lan" || strings.Contains(messages[0].RawData, engine.AwaitsCopy) {
				t.Errorf("copy first %v, listed as %s: %+v", first, id, messages)
			}
			// The same words once more are another message.
			copied.ExternalID = "again"
			if bring(); len(f.messages()) != 2 {
				t.Errorf("copy first %v, listed as %s: the next one was taken for it", first, id)
			}
		}
	}
}
