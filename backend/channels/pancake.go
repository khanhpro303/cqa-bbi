package channels

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/pancake"
)

// pancakePrefixes are the channels CQA reads and answers only through Pancake,
// each with what Pancake puts in front of the ID of such a Page. (A Facebook
// Page is read from Facebook itself.)
var pancakePrefixes = map[string]string{"instagram": "igo_", "shopee": "spo_"}

// PancakeChannelTypes are those channels.
var PancakeChannelTypes = []string{"instagram", "shopee"}

// IsPancake reports whether the channel is reached only through Pancake.
func IsPancake(channelType string) bool { return pancakePrefixes[channelType] != "" }

// PancakePagePrefix is what the ID of such a Page begins with.
func PancakePagePrefix(channelType string) string { return pancakePrefixes[channelType] }

// PancakeCredentials open one Page in Pancake.
type PancakeCredentials struct {
	PageID    string `json:"page_id"`
	PageToken string `json:"page_access_token"`
}

// maxPancakeToken leaves room in the 2,048 bytes the encrypted credentials have.
const maxPancakeToken = 1800

var (
	ErrPancakePage  = errors.New("pancake: the Page is not of this kind of channel")
	ErrPancakeToken = errors.New("pancake: no Page token")
)

// ParsePancakeCredentials reads what a member entered or what is stored.
func ParsePancakeCredentials(channelType string, raw []byte) (PancakeCredentials, error) {
	var creds PancakeCredentials
	if err := json.Unmarshal(raw, &creds); err != nil {
		return creds, fmt.Errorf("invalid %s credentials", channelType)
	}
	creds.PageID, creds.PageToken = strings.TrimSpace(creds.PageID), strings.TrimSpace(creds.PageToken)
	prefix := pancakePrefixes[channelType]
	if id, ok := strings.CutPrefix(creds.PageID, prefix); prefix == "" || !ok || id == "" || len(creds.PageID) > 64 || strings.ContainsAny(creds.PageID, "/?#% ") {
		return creds, ErrPancakePage
	}
	if creds.PageToken == "" || len(creds.PageToken) > maxPancakeToken {
		return creds, ErrPancakeToken
	}
	return creds, nil
}

// PancakeAdapter reads a Page through Pancake. What staff write goes out by
// inbox.Pancake.
type PancakeAdapter struct{ Client *pancake.Client }

func NewPancakeAdapter(creds PancakeCredentials) *PancakeAdapter {
	client := pancake.NewClient(creds.PageID, creds.PageToken)
	// Half of the five calls a second a Page has: staff send meanwhile.
	client.MinInterval = 500 * time.Millisecond
	return &PancakeAdapter{Client: client}
}

func (p *PancakeAdapter) FetchRecentConversations(ctx context.Context, since time.Time, limit int) ([]SyncedConversation, error) {
	var out []SyncedConversation
	cursor, seen := "", map[string]bool{}
	for range pancake.MaxConversationPages {
		page, err := p.Client.ListInboxConversations(ctx, cursor)
		if err != nil {
			return nil, err
		}
		fresh := false
		for _, conversation := range page.Conversations {
			if seen[conversation.ID] || conversation.UpdatedAt.Before(since) {
				continue
			}
			seen[conversation.ID], fresh = true, true
			out = append(out, SyncedConversation{ExternalID: conversation.ID, ExternalUserID: conversation.CustomerID, CustomerName: conversation.CustomerName,
				LastMessageAt: conversation.UpdatedAt, Metadata: map[string]any{"pancake_page_id": p.Client.PageID}})
			if limit > 0 && len(out) >= limit {
				return out, nil
			}
		}
		if !fresh || page.Oldest.Before(since) || page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return out, nil
}

func (p *PancakeAdapter) FetchMessages(ctx context.Context, conversationID string, since time.Time) ([]SyncedMessage, error) {
	messages, err := p.Client.Messages(ctx, conversationID, since)
	if err != nil {
		return nil, err
	}
	out := make([]SyncedMessage, 0, len(messages))
	for _, message := range messages {
		synced := SyncedMessage{ExternalID: message.ID, SenderType: "customer", SenderName: message.SenderName, Content: message.Text, ContentType: "text", SentAt: message.SentAt,
			RawData: map[string]any{"id": message.ID, "from": map[string]any{"id": message.SenderID, "name": message.SenderName}, "cqa_via": "pancake"}}
		if message.FromPage {
			synced.SenderType = "agent"
			if message.StaffName != "" {
				synced.SenderName = message.StaffName
			}
		}
		for i, file := range message.Attachments {
			synced.Attachments = append(synced.Attachments, pancakeAttachment(message.ID, i, file))
			synced.ContentType = "attachment"
		}
		if len(message.Attachments) == 1 && message.Attachments[0].Type == "sticker" {
			synced.ContentType = "sticker"
		}
		out = append(out, synced)
	}
	return out, nil
}

func pancakeAttachment(messageID string, i int, file pancake.Attachment) Attachment {
	kind, ending := file.MIME, ""
	address, _, _ := strings.Cut(file.URL, "?")
	if ending = strings.ToLower(path.Ext(address)); len(ending) > 6 || strings.Contains(ending, "/") {
		ending = ""
	}
	if kind == "" {
		switch {
		case file.Type == "photo" || file.Type == "image" || file.Type == "sticker" || file.Type == "gif":
			kind = "image"
		case file.Type == "video" || file.Type == "audio":
			kind = file.Type
		default:
			kind = "file"
		}
	}
	// The name it is kept under in CQA: one for each file.
	sum := sha256.Sum256(fmt.Appendf(nil, "%s %d", messageID, i))
	base, _, _ := strings.Cut(kind, "/")
	if file.Name != "" && !strings.HasPrefix(kind, "image") && file.Type != "video" {
		base, ending = strings.TrimSuffix(file.Name, path.Ext(file.Name)), path.Ext(file.Name)
	}
	name := fmt.Sprintf("%s-%x%s", base, sum[:4], ending)
	return Attachment{Type: kind, URL: file.URL, Name: name}
}

func (p *PancakeAdapter) HealthCheck(ctx context.Context) error {
	_, err := p.Client.ListInboxConversations(ctx, "")
	return err
}

func (p *PancakeAdapter) SendMessage(context.Context, string, string) error {
	return errors.New("messages to a Pancake channel go through the inbox")
}
