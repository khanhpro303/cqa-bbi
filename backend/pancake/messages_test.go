package pancake

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMessages(t *testing.T) {
	at := func(minutes int) string {
		return time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC).Add(-time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05")
	}
	asked := []string{}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+" "+r.URL.Query().Get("current_count"))
		first := []string{
			`{"id":"a","message":"<div>Dạ &lt;3<br>còn ạ</div>","inserted_at":"` + at(0) + `","from":{"id":"1","name":"Shop","admin_name":"Lan"}}`,
			`{"id":"b","message":"<div></div>","original_message":"giá < 5tr?","inserted_at":"` + at(1) + `","from":{"id":"9","name":"Khách"}}`,
			`{"id":"c","message":"<div></div>","inserted_at":"` + at(2) + `","from":{"id":"9","name":"Khách"},"attachments":[{"type":"PHOTO","url":"https://x/a.jpg"},{"type":"video","url":"https://x/thumb","video_data":{"url":"https://x/v.mp4"}},{"type":"product","message":"<b>Ghế</b>"}]}`,
			`{"id":"","inserted_at":"` + at(2) + `"}`, `{"id":"d","inserted_at":"never"}`, `{"id":5}`,
		}
		if r.URL.Query().Get("current_count") == "" {
			for i := len(first); i < messagesPerPage; i++ {
				first = append(first, fmt.Sprintf(`{"id":"n%d","message":"x","inserted_at":%q,"from":{"id":"1"}}`, i, at(3)))
			}
			fmt.Fprintf(w, `{"messages":[%s]}`, strings.Join(first, ","))
			return
		}
		// One came meanwhile, so the page begins with one that is known.
		fmt.Fprintf(w, `{"messages":[{"id":"n29","message":"x","inserted_at":%q,"from":{"id":"1"}},{"id":"old","message":"x","inserted_at":%q,"from":{"id":"9"}}]}`, at(3), at(500))
	})
	c.PageID = "igo_1"
	got, err := c.Messages(t.Context(), "igo_1_9", time.Date(2026, 12, 29, 2, 0, 0, 0, time.UTC))
	if err != nil || len(got) != 27 {
		t.Fatalf("%d messages, %v", len(got), err)
	}
	if len(asked) != 2 || asked[0] != "/v1/pages/igo_1/conversations/igo_1_9/messages " || !strings.HasSuffix(asked[1], " 30") {
		t.Errorf("asked %q", asked)
	}
	if a := got[0]; !a.FromPage || a.StaffName != "Lan" || a.Text != "Dạ <3\ncòn ạ" {
		t.Errorf("staff: %+v", a)
	}
	if b := got[1]; b.FromPage || b.SenderName != "Khách" || b.Text != "giá < 5tr?" {
		t.Errorf("customer: %+v", b)
	}
	if files := got[2]; len(files.Attachments) != 2 || files.Attachments[0].Type != "photo" || files.Attachments[1].URL != "https://x/v.mp4" || files.Text != "Ghế" {
		t.Errorf("files: %+v", files)
	}
	// A reply typed in the platform's app, under an ID that is not the Page's.
	apart := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"conv_from":{"id":"9"},"messages":[{"id":"a","message":"dạ","inserted_at":%q,"from":{"id":"777"}},{"id":"b","message":"alo","inserted_at":%q,"from":{"id":"9"}},
			{"id":"c","inserted_at":%q,"from":{"id":"","is_automated":true},"attachments":[{"type":"template","title":"Đơn hàng","link":"https://x/1"}]}]}`, at(0), at(1), at(2))
	})
	if got, err := apart.Messages(t.Context(), "x", time.Time{}); err != nil || len(got) != 3 || !got[0].FromPage || got[1].FromPage || !got[2].FromPage || got[2].Text != "Đơn hàng\nhttps://x/1" {
		t.Errorf("the shop under another ID: %+v %v", got, err)
	}
	// Without the customer among the senders, IDs prove nothing.
	strange := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"conv_customers":[{"id":"other","fb_id":"kind"}],"messages":[{"id":"a","message":"alo","inserted_at":%q,"from":{"id":"9"}}]}`, at(0))
	})
	if got, err := strange.Messages(t.Context(), "x", time.Time{}); err != nil || len(got) != 1 || got[0].FromPage {
		t.Errorf("a sender of whom nothing is known: %+v %v", got, err)
	}
	broken := testClient(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{}`) })
	if _, err := broken.Messages(t.Context(), "x", time.Time{}); ErrorKind(err) != "invalid_response" {
		t.Errorf("an answer without messages: %v", err)
	}
}
