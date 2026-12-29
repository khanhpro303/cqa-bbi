package inbox

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"path"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/pancake"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
)

// Pancake sends as a Facebook Page, through the company's Pancake account and
// with the Page token the owner stored.
type Pancake struct {
	EncryptionKey string
	// BaseURL is Pancake's API, "" for the real one.
	BaseURL string
}

// pageCustomer is the customer of a conversation with a Page, "" when that is
// not one person.
func pageCustomer(channel models.Channel, conversation models.Conversation) string {
	id := conversation.ExternalUserID
	if id == "" || id == channel.ExternalID || strings.Trim(id, "0123456789") != "" {
		return ""
	}
	return id
}

func (r Pancake) token(ctx context.Context, conn *gorm.DB, channel models.Channel) (pageID, token string, err error) {
	state, err := pancakelabels.LoadState(conn.WithContext(ctx), channel)
	return state.PancakePageID, pancakelabels.PageToken(state, r.EncryptionKey), err
}

func (r Pancake) Ability(ctx context.Context, conn *gorm.DB, channel models.Channel, conversation models.Conversation) (Ability, error) {
	able := Ability{MaxText: 2000, MaxFiles: 10, MaxFileMB: 10, MaxTotalMB: 11, Accept: append(pictures(), documentTypes...)}
	pageID, token, err := r.token(ctx, conn, channel)
	switch {
	case pageID == "" || token == "":
		able.Reason = ReasonNoPageToken
	case pageCustomer(channel, conversation) == "":
		able.Reason = ReasonUnsupported
	}
	return able, err
}

// Once: Pancake sends again what it is given again.
func (Pancake) Once() bool { return false }

// Folder: a Page's files are in the conversation's own folder.
func (Pancake) Folder() string { return "" }

// Raw has the copy that the sync brings from Facebook settle with this one,
// when Pancake did not give Facebook's ID; record puts in when it was sent.
func (Pancake) Raw(models.Channel, models.Conversation) map[string]any {
	return map[string]any{engine.AwaitsCopy: 0, "cqa_via": "pancake"}
}

func (r Pancake) Send(ctx context.Context, channel models.Channel, conversation models.Conversation, out Outgoing) (string, error) {
	pageID, token, err := r.token(ctx, db.DB, channel)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	client := pancake.NewClient(pageID, token)
	client.HTTP.Timeout = 60 * time.Second
	if r.BaseURL != "" {
		client.BaseURL = r.BaseURL
	}
	// Two calls for a file, of the five a second a Page has.
	client.MinInterval = 250 * time.Millisecond
	var contents []string
	fileName := ""
	if out.Kind != Text {
		name, data := out.FileName, out.Data
		if out.Kind == Image {
			picture, err := fileread.Photo(data, pancake.MaxImageBytes)
			if errors.Is(err, fileread.ErrPicture) {
				return "", Refused{CodeFileLarge}
			}
			if err != nil {
				return "", Refused{CodeFile}
			}
			if len(picture) != len(data) {
				name = "image.jpg"
			}
			data = picture
		} else if kind := mime.TypeByExtension(strings.ToLower(path.Ext(name))); !strings.HasPrefix(kind, "video/") && !strings.HasPrefix(kind, "audio/") {
			fileName = name // Pancake takes it for documents only
		}
		content, err := client.Upload(ctx, name, data)
		if err != nil {
			if refused := pancakeRefusal(ctx, client, err); refused != nil {
				return "", refused
			}
			// Nothing reached the customer yet.
			return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		contents = []string{content}
	}
	id, err := client.SendInbox(ctx, r.conversationID(ctx, channel, conversation, pageID), out.Text, contents, fileName)
	if err != nil {
		if refused := pancakeRefusal(ctx, client, err); refused != nil {
			return "", refused
		}
		return "", err
	}
	if !strings.HasPrefix(id, "m_") {
		id = "" // not Facebook's, which the sync knows it by
	}
	return id, nil
}

// conversationID is Pancake's own ID of the conversation when a scan of its
// tags saw it, else the one Pancake makes for a customer of a Page.
func (Pancake) conversationID(ctx context.Context, channel models.Channel, conversation models.Conversation, pageID string) string {
	customer := pageCustomer(channel, conversation)
	var seen models.PancakeLabelSnapshot
	err := db.DB.WithContext(ctx).Select("pancake_conversation_id").Where("channel_id = ? AND psid = ? AND pancake_conversation_id <> ''", channel.ID, customer).Limit(1).Find(&seen).Error
	if err == nil && seen.PancakeConversationID != "" {
		return seen.PancakeConversationID
	}
	return pageID + "_" + customer
}

// pancakeRefusal is what the page tells of an answer that says nothing was
// sent, or nil when it may have been.
func pancakeRefusal(ctx context.Context, client *pancake.Client, err error) error {
	var answered *pancake.APIError
	var refused *pancake.RefusedError
	switch {
	case errors.Is(err, pancake.ErrUnreachable):
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	case errors.As(err, &refused):
		log.Printf("[inbox] Pancake refused a message: %v", err)
		// Facebook's code for a message outside the time a Page may write in.
		if slices.Contains(refused.Codes, "2018278") {
			return Refused{CodeWindowClosed}
		}
		if slices.Contains(refused.Codes, "invalid_upload_fb_attachments_result") {
			return Refused{CodeFile}
		}
		// Pancake says so of a dead token too, with a code it does not document:
		// one that cannot read either is dead.
		if _, err := client.FetchTags(ctx); errors.As(err, &answered) && (answered.Kind == "auth" || answered.Kind == "permission") {
			return Refused{CodeNoAccess}
		}
		return Refused{CodeRejected}
	case errors.As(err, &answered):
		switch answered.Kind {
		case "rate_limit":
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		case "auth", "permission":
			log.Printf("[inbox] Pancake refused the Page token: %v", err)
			return Refused{CodeNoAccess}
		case "not_found":
			log.Printf("[inbox] Pancake does not know the conversation: %v", err)
			return Refused{CodeRejected}
		}
	}
	return nil
}
