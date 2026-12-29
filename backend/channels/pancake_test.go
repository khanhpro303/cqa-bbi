package channels

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/pancake"
)

func TestPancakeCredentials(t *testing.T) {
	for _, kind := range PancakeChannelTypes {
		if !IsPancake(kind) || !SupportsPullSync(kind) {
			t.Errorf("%s is not read", kind)
		}
	}
	if IsPancake("facebook") || len(PancakeChannelTypes) != len(pancakePrefixes) {
		t.Error("the list of types is not the one with prefixes")
	}
	for _, c := range []struct {
		kind, raw string
		want      error
	}{
		{"instagram", `{"page_id":" igo_1 ","page_access_token":" t "}`, nil},
		{"shopee", `{"page_id":"spo_1","page_access_token":"t"}`, nil},
		{"shopee", `{"page_id":"igo_1","page_access_token":"t"}`, ErrPancakePage},
		{"instagram", `{"page_id":"igo_","page_access_token":"t"}`, ErrPancakePage},
		{"instagram", `{"page_id":"igo_1/x","page_access_token":"t"}`, ErrPancakePage},
		{"facebook", `{"page_id":"1","page_access_token":"t"}`, ErrPancakePage},
		{"instagram", `{"page_id":"igo_1"}`, ErrPancakeToken},
	} {
		creds, err := ParsePancakeCredentials(c.kind, []byte(c.raw))
		if !errors.Is(err, c.want) || err == nil && (creds.PageToken != "t" || creds.PageID[3] != '_') {
			t.Errorf("%s %s = %+v %v", c.kind, c.raw, creds, err)
		}
	}
	if _, err := NewAdapter("shopee", []byte(`{"page_id":"spo_1","page_access_token":"t"}`)); err != nil {
		t.Error(err)
	}
}

func TestPancakeFileNames(t *testing.T) {
	file := pancake.Attachment{Type: "file", URL: "https://x/1", Name: "hoadon.pdf"}
	one, two := pancakeAttachment("a", 0, file), pancakeAttachment("b", 0, file)
	if one.Name == two.Name || !strings.HasPrefix(one.Name, "hoadon-") || !strings.HasSuffix(one.Name, ".pdf") || one.Name != pancakeAttachment("a", 0, file).Name {
		t.Errorf("%q and %q", one.Name, two.Name)
	}
}

func TestPancakeAdapter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	at := func(ago time.Duration) string { return now.Add(-ago).Format("2006-01-02T15:04:05") }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/pages/spo_7/conversations/c1/messages":
			fmt.Fprintf(w, `{"messages":[
				{"id":"m3","message":"","inserted_at":%q,"from":{"id":"7","name":"Shop"},"attachments":[{"type":"photo","url":"https://x/1.jpg?a=b"},{"type":"photo","url":"https://x/2"}]},
				{"id":"m2","message":"","inserted_at":%q,"from":{"id":"5","name":"An"},"attachments":[{"type":"sticker","url":"https://x/s.png"}]},
				{"id":"m1","message":"chào shop","inserted_at":%q,"from":{"id":"5","name":"An"}}]}`, at(time.Minute), at(2*time.Minute), at(3*time.Minute))
		case r.URL.Query().Get("last_conversation_id") == "":
			// The first was begun by the shop: it is the sender, not the customer.
			fmt.Fprintf(w, `{"conversations":[{"id":"c1","type":"INBOX","updated_at":%q,"from":{"id":"spo_7","name":"Shop"},"customers":[{"fb_id":"5","name":"An"}]},
				{"id":"c2","type":"INBOX","updated_at":%q,"from":{"id":"6","name":"Bình"}},{"id":"post","type":"COMMENT","updated_at":%q}]}`, at(time.Minute), at(time.Hour), at(time.Hour))
		default:
			fmt.Fprintf(w, `{"conversations":[{"id":"c3","type":"INBOX","updated_at":%q,"from":{"id":"8","name":"Cũ"}}]}`, at(48*time.Hour))
		}
	}))
	defer server.Close()
	adapter := NewPancakeAdapter(PancakeCredentials{"spo_7", "t"})
	adapter.Client.BaseURL, adapter.Client.MinInterval = server.URL, 0

	since := now.Add(-24 * time.Hour)
	chats, err := adapter.FetchRecentConversations(t.Context(), since, 0)
	if err != nil || len(chats) != 2 {
		t.Fatalf("%+v %v", chats, err)
	}
	if c := chats[0]; c.ExternalID != "c1" || c.ExternalUserID != "5" || c.CustomerName != "An" || !c.LastMessageAt.Equal(now.Add(-time.Minute)) {
		t.Errorf("first: %+v", c)
	}
	if c := chats[1]; c.ExternalUserID != "6" || c.CustomerName != "Bình" {
		t.Errorf("second: %+v", c)
	}
	if one, err := adapter.FetchRecentConversations(t.Context(), since, 1); err != nil || len(one) != 1 {
		t.Errorf("a limit of one: %d %v", len(one), err)
	}

	messages, err := adapter.FetchMessages(t.Context(), "c1", since)
	if err != nil || len(messages) != 3 {
		t.Fatalf("%+v %v", messages, err)
	}
	if m := messages[0]; m.SenderType != "agent" || m.ContentType != "attachment" || len(m.Attachments) != 2 ||
		m.Attachments[0].Type != "image" || m.Attachments[0].Name == m.Attachments[1].Name || m.Attachments[0].Name[len(m.Attachments[0].Name)-4:] != ".jpg" {
		t.Errorf("pictures of the shop: %+v", m)
	}
	if m := messages[1]; m.SenderType != "customer" || m.ContentType != "sticker" {
		t.Errorf("a sticker: %+v", m)
	}
	if m := messages[2]; m.Content != "chào shop" || m.ContentType != "text" || m.SenderName != "An" {
		t.Errorf("a text: %+v", m)
	}
	if err := adapter.HealthCheck(t.Context()); err != nil {
		t.Error(err)
	}
}
