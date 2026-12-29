package pancake

import (
	"cmp"
	"context"
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Conversation is a customer's inbox conversation with a Page of any platform.
type Conversation struct {
	ID, CustomerID, CustomerName string
	UpdatedAt                    time.Time
}

// Message is one message of an inbox conversation.
type Message struct {
	ID   string
	Text string
	// FromPage: the company wrote it, StaffName did when Pancake says who.
	FromPage             bool
	SenderID, SenderName string
	StaffName            string
	SentAt               time.Time
	Attachments          []Attachment
}

type Attachment struct {
	Type, MIME, URL, Name string
}

const (
	messagesPerPage = 30
	// maxMessagePages bounds one read of a conversation: 1,200 messages.
	maxMessagePages = 40
)

func (c rawConversation) conversation(pageID string, at time.Time) Conversation {
	out := Conversation{ID: c.ID, UpdatedAt: at}
	for _, customer := range c.Customers {
		if out.CustomerID == "" && customer.FBID != "" && !samePage(customer.FBID, pageID) {
			out.CustomerID, out.CustomerName = customer.FBID, customer.Name
		}
	}
	if c.From != nil && c.From.ID != "" && !samePage(c.From.ID, pageID) {
		if out.CustomerID == "" {
			out.CustomerID = c.From.ID
		}
		if out.CustomerName == "" || c.From.ID == out.CustomerID && c.From.Name != "" {
			out.CustomerName = c.From.Name
		}
	}
	return out
}

// samePage: a Page's ID has its platform in front (igo_1), which the ID of a
// sender may leave out.
func samePage(id, pageID string) bool {
	_, bare, prefixed := strings.Cut(pageID, "_")
	return id == pageID || prefixed && id == bare
}

type rawMessage struct {
	ID       string  `json:"id"`
	Text     string  `json:"message"`
	Original *string `json:"original_message"`
	At       string  `json:"inserted_at"`
	From     struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		UID       json.RawMessage `json:"uid"`
		AdminID   json.RawMessage `json:"admin_id"`
		AdminName string          `json:"admin_name"`
		Automated bool            `json:"is_automated"`
		AI        bool            `json:"ai_generated"`
	} `json:"from"`
	Attachments []rawAttachment `json:"attachments"`
}

type rawAttachment struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	Link  string `json:"link"`
	Title string `json:"title"`
	Name  string `json:"name"`
	MIME  string `json:"mime_type"`
	Text  string `json:"message"`
	Video struct {
		URL string `json:"url"`
	} `json:"video_data"`
}

// Messages returns what was written in a conversation since then, newest first.
func (c *Client) Messages(ctx context.Context, conversationID string, since time.Time) ([]Message, error) {
	var out []Message
	customers := map[string]bool{}
	seen, met := map[string]bool{}, false
	for page := range maxMessagePages {
		query := url.Values{}
		if page > 0 {
			query.Set("current_count", strconv.Itoa(page*messagesPerPage))
		}
		var body struct {
			Messages []json.RawMessage `json:"messages"`
			From     struct {
				ID string `json:"id"`
			} `json:"conv_from"`
			Customers []struct {
				ID   string `json:"id"`
				FBID string `json:"fb_id"`
			} `json:"conv_customers"`
		}
		if err := c.get(ctx, "v1", "/conversations/"+url.PathEscape(conversationID)+"/messages", query, &body); err != nil {
			return nil, err
		}
		if body.Messages == nil {
			return nil, &APIError{Kind: "invalid_response"}
		}
		for _, customer := range body.Customers {
			customers[customer.ID], customers[customer.FBID] = true, true
		}
		if !samePage(body.From.ID, c.PageID) {
			customers[body.From.ID] = true
		}
		delete(customers, "")
		fresh, older := false, false
		for _, raw := range body.Messages {
			var in rawMessage
			if json.Unmarshal(raw, &in) != nil || in.ID == "" || seen[in.ID] {
				continue
			}
			at, ok := parseTime(in.At)
			if !ok {
				continue
			}
			seen[in.ID], fresh = true, true
			met = met || customers[in.From.ID]
			if at.Before(since) {
				older = true
				continue
			}
			out = append(out, in.message(c.PageID, at))
		}
		if older || !fresh || len(body.Messages) < messagesPerPage {
			break
		}
	}
	// What was written in the platform's own app may bear another ID of the shop
	// than the Page's. Where the customer is known among the senders, whoever
	// else wrote is the shop.
	for i := range out {
		if met && out[i].SenderID != "" && !customers[out[i].SenderID] {
			out[i].FromPage = true
		}
	}
	return out, nil
}

func (m rawMessage) message(pageID string, at time.Time) Message {
	out := Message{ID: m.ID, SenderID: m.From.ID, SenderName: strings.TrimSpace(m.From.Name), StaffName: strings.TrimSpace(m.From.AdminName), SentAt: at}
	out.FromPage = samePage(m.From.ID, pageID) || out.StaffName != "" || given(m.From.UID) || given(m.From.AdminID) || m.From.Automated || m.From.AI
	if m.Original != nil && strings.TrimSpace(*m.Original) != "" {
		out.Text = strings.TrimSpace(*m.Original)
	} else {
		out.Text = plainText(m.Text)
	}
	for _, raw := range m.Attachments {
		file := Attachment{Type: strings.ToLower(raw.Type), MIME: raw.MIME, URL: raw.URL, Name: raw.Title}
		if file.Name == "" {
			file.Name = raw.Name
		}
		if raw.Video.URL != "" {
			file.URL = raw.Video.URL
		}
		if file.URL == "" {
			// A note of the platform, or a kind that has no file.
			if out.Text == "" {
				out.Text = strings.TrimSpace(strings.Join([]string{cmp.Or(plainText(raw.Text), raw.Title, raw.Name), raw.Link}, "\n"))
			}
			if out.Text == "" && raw.Type != "" {
				out.Text = "[" + strings.ToLower(raw.Type) + "]"
			}
			continue
		}
		out.Attachments = append(out.Attachments, file)
	}
	return out
}

func given(raw json.RawMessage) bool {
	value := strings.Trim(string(raw), `" `)
	return value != "" && value != "null"
}

var (
	lineBreak = regexp.MustCompile(`(?i)<br\s*/?>|</(div|p)>`)
	anyTag    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
)

// plainText is the text of what Pancake rendered.
func plainText(rendered string) string {
	return strings.TrimSpace(html.UnescapeString(anyTag.ReplaceAllString(lineBreak.ReplaceAllString(rendered, "\n"), "")))
}
