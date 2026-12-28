package inbox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// PersonalZalo sends as a linked Zalo account, through its gateway: a chatbot
// account, an Internbot one or one that is only read, all the same way.
type PersonalZalo struct{ GatewayURL string }

func (PersonalZalo) secret() string {
	return strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET"))
}

// personalThread splits the ID of an imported conversation.
func personalThread(conversation models.Conversation) (threadType, threadID string) {
	threadType, threadID, _ = strings.Cut(conversation.ExternalConversationID, ":")
	if threadType != "user" && threadType != "group" {
		return "", ""
	}
	return threadType, threadID
}

func (r PersonalZalo) Ability(_ context.Context, _ *gorm.DB, channel models.Channel, conversation models.Conversation) (Ability, error) {
	able := Ability{MaxText: 2000, MaxFiles: 10, MaxFileMB: 10, MaxTotalMB: 11, Accept: append(pictures(), documentTypes...)}
	var metadata struct {
		Account string `json:"account_external_id"`
	}
	_ = json.Unmarshal([]byte(conversation.Metadata), &metadata)
	_, threadID := personalThread(conversation)
	switch {
	case r.GatewayURL == "" || len(r.secret()) < 32 || channel.ExternalID == "":
		able.Reason = ReasonNotConfigured
	case metadata.Account != channel.ExternalID:
		// The chat belongs to the account linked before.
		able.Reason = ReasonAccountChanged
	case threadID == "" || threadID == channel.ExternalID:
		able.Reason = ReasonUnsupported
	}
	return able, nil
}

// Once: the gateway keeps a receipt of every delivery.
func (PersonalZalo) Once() bool { return true }

// Folder is where the bots of a linked account look for the chat's files.
func (PersonalZalo) Folder() string { return channels.PersonalZaloAttachmentDirectory }

// Raw says who sent it and where, as an imported message does.
func (PersonalZalo) Raw(channel models.Channel, conversation models.Conversation) map[string]any {
	_, threadID := personalThread(conversation)
	return map[string]any{"sender_uid": channel.ExternalID, "thread_id": threadID}
}

type staffReply struct {
	TenantID          string `json:"tenantId"`
	ChannelID         string `json:"channelId"`
	AccountExternalID string `json:"accountExternalId"`
	ThreadType        string `json:"threadType"`
	ThreadID          string `json:"threadId"`
	DeliveryID        string `json:"deliveryId"`
	SentAt            string `json:"sentAt"`
	Text              string `json:"text,omitempty"`
	Filename          string `json:"filename,omitempty"`
	Data              []byte `json:"data,omitempty"`
}

func (p staffReply) signature(secret string) string {
	digest := sha256.Sum256(p.Data)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strings.Join([]string{"cqa-staff-reply-v1", p.TenantID, p.ChannelID, p.AccountExternalID, p.ThreadType, p.ThreadID,
		p.DeliveryID, p.SentAt, p.Text, p.Filename, hex.EncodeToString(digest[:])}, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

func (r PersonalZalo) Send(ctx context.Context, channel models.Channel, conversation models.Conversation, out Outgoing) (string, error) {
	threadType, threadID := personalThread(conversation)
	payload := staffReply{TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: threadType, ThreadID: threadID, DeliveryID: out.DeliveryID, SentAt: time.Now().UTC().Format(time.RFC3339Nano),
		Text: out.Text, Filename: out.FileName, Data: out.Data}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(r.GatewayURL, "/")+"/api/v1/staff-reply/delivery", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%w: gateway address", ErrUnavailable)
	}
	secret := r.secret()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-CQA-Staff-Reply-Signature", payload.signature(secret))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("gateway: %w", err)
	}
	defer resp.Body.Close()
	var result struct {
		Status    string `json:"status"`
		MessageID string `json:"messageId"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result)
	switch result.Status {
	case "sent":
		if result.MessageID != "" {
			return result.MessageID, nil
		}
		return "", ErrUnknown
	case "unavailable":
		return "", ErrUnavailable
	case "rejected", "invalid":
		return "", Refused{CodeRejected}
	case "unsupported":
		return "", Refused{CodeFile}
	case "binding_mismatch":
		return "", CannotSend{ReasonAccountChanged}
	case "unknown", "delivery_conflict":
		return "", ErrUnknown
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed:
		// Not set up, or a gateway from before this existed.
		return "", fmt.Errorf("%w: gateway answered %d", ErrUnavailable, resp.StatusCode)
	}
	return "", fmt.Errorf("gateway answered %d %q", resp.StatusCode, result.Status)
}
