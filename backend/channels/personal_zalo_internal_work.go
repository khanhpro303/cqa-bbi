package channels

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

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

type PersonalZaloInternalWorkMessage struct {
	MentionID string
	MemberIDs []string
	// BotChannels maps channel ID to account ID of the workspace's other bots
	// that may also be in the group.
	BotChannels map[string]string
	RecipientID string
	DeliveryID  string
	Text        string
	Filename    string
	ContentType string
	Data        []byte
}

type personalZaloInternalWorkRequest struct {
	MentionID string   `json:"mentionId,omitempty"`
	MemberIDs []string `json:"memberIds,omitempty"`
	// BotChannels is outside the signature: the gateway only accepts a binding
	// that matches one of its own connected accounts of this workspace.
	BotChannels       map[string]string `json:"botChannels,omitempty"`
	TenantID          string            `json:"tenantId"`
	ChannelID         string            `json:"channelId"`
	AccountExternalID string            `json:"accountExternalId"`
	RecipientID       string            `json:"recipientId"`
	DeliveryID        string            `json:"deliveryId"`
	SentAt            string            `json:"sentAt"`
	Text              string            `json:"text,omitempty"`
	Filename          string            `json:"filename,omitempty"`
	ContentType       string            `json:"contentType,omitempty"`
	Data              []byte            `json:"data,omitempty"`
}

func (p personalZaloInternalWorkRequest) signature(secret string) string {
	digest := sha256.Sum256(p.Data)
	mac := hmac.New(sha256.New, []byte(secret))
	binding := []string{"cqa-internal-work-v1", p.TenantID, p.ChannelID, p.AccountExternalID, p.RecipientID, p.DeliveryID}
	if p.MentionID != "" || len(p.MemberIDs) > 0 {
		binding = append(binding, "group", p.MentionID, strings.Join(p.MemberIDs, ","))
	}
	payload := append(binding, p.SentAt, p.Text, p.Filename, p.ContentType, hex.EncodeToString(digest[:]))
	mac.Write([]byte(strings.Join(payload, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

// SendPersonalZaloInternalWork sends one part of a work notification to the
// verified DM or confirmed staff group. DeliveryID identifies the same part across safe retries.
func SendPersonalZaloInternalWork(ctx context.Context, cfg *config.Config, channel models.Channel, input PersonalZaloInternalWorkMessage) (string, error) {
	secret := strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET"))
	if cfg == nil || cfg.PersonalZaloGatewayBaseURL == "" || len(secret) < 32 {
		return "", fmt.Errorf("%w: personal Zalo gateway is not configured", ErrInternalWorkUnavailable)
	}
	if channel.ChannelType != "personal_zalo_import" || channel.ExternalID == "" || input.RecipientID == "" || input.DeliveryID == "" {
		return "", fmt.Errorf("%w: personal Zalo binding is invalid", ErrInternalWorkUnavailable)
	}
	if input.Filename != "" || len(input.Data) > 0 {
		contentType, filename, _, err := validateInternalWorkMedia(input.Filename, input.Data)
		if err != nil {
			return "", err
		}
		input.Filename, input.ContentType = filename, contentType
	}
	payload := personalZaloInternalWorkRequest{
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		MentionID: input.MentionID, MemberIDs: input.MemberIDs, BotChannels: input.BotChannels, RecipientID: input.RecipientID, DeliveryID: input.DeliveryID, SentAt: time.Now().UTC().Format(time.RFC3339),
		Text: input.Text, Filename: input.Filename, ContentType: input.ContentType, Data: input.Data,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInternalWorkUnavailable, err)
	}
	endpoint := strings.TrimRight(cfg.PersonalZaloGatewayBaseURL, "/") + "/api/v1/internal-work/delivery"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return "", fmt.Errorf("%w: invalid gateway address", ErrInternalWorkUnavailable)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("X-CQA-Internal-Work-Signature", payload.signature(secret))
	chat := personalzaloalerts.Chat{TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ThreadType: "user", ThreadID: input.RecipientID}
	said := input.Text
	if input.MentionID != "" || len(input.MemberIDs) > 0 {
		chat.ThreadType = "group"
		if said != "" {
			said = "@Đồng nghiệp " + said // as the gateway sends it
		}
	}
	personalzaloalerts.RememberSaid(ctx, chat, said)
	client := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", ErrInternalWorkSendUnconfirmed
	}
	defer resp.Body.Close()

	var result struct {
		Status    string `json:"status"`
		MessageID string `json:"messageId"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxZaloInternalWorkResponse)).Decode(&result)
	switch {
	case resp.StatusCode == http.StatusOK && result.Status == "sent" && result.MessageID != "":
		return result.MessageID, nil
	case resp.StatusCode == http.StatusUnsupportedMediaType:
		return "", ErrInternalWorkMediaUnsupported
	case resp.StatusCode == http.StatusServiceUnavailable && result.Status == "unavailable":
		return "", ErrInternalWorkUnavailable
	case resp.StatusCode == http.StatusConflict && result.Status == "binding_mismatch":
		return "", fmt.Errorf("%w: personal Zalo binding changed", ErrInternalWorkUnavailable)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest:
		return "", fmt.Errorf("%w: personal Zalo gateway rejected the request (%d)", ErrInternalWorkUnavailable, resp.StatusCode)
	default:
		return "", ErrInternalWorkSendUnconfirmed
	}
}
