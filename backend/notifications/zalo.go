package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// ZaloNotifier sends a notification into a Zalo GMF group via an OA adapter.
// Used as a job-output destination (parallel to telegram/email) so analysis
// results can be pushed straight into a GMF group, the same delivery channel
// CRM campaign alerts already use.
type ZaloNotifier struct {
	adapter     *channels.ZaloOAAdapter
	zaloGroupID string
}

// NewZaloNotifier wraps a ready adapter + resolved Zalo group id.
func NewZaloNotifier(adapter *channels.ZaloOAAdapter, zaloGroupID string) *ZaloNotifier {
	return &ZaloNotifier{adapter: adapter, zaloGroupID: zaloGroupID}
}

// Send delivers subject+body as one plain-text group message. Zalo group
// messages are plain text, so the caller's "default" body for type "zalo" is
// already built without HTML tags.
func (z *ZaloNotifier) Send(ctx context.Context, subject string, body string) error {
	msg := strings.TrimSpace(body)
	if s := strings.TrimSpace(subject); s != "" {
		msg = s + "\n\n" + msg
	}
	return z.adapter.SendGroupMessage(ctx, z.zaloGroupID, msg)
}

// SendImage uploads and sends one image to the resolved GMF group.
func (z *ZaloNotifier) SendImage(ctx context.Context, image []byte, filename string) error {
	_, err := z.SendTrackedImage(ctx, image, filename)
	return err
}

// ZaloGroupID returns the actual group resolved by the notifier.
func (z *ZaloNotifier) ZaloGroupID() string {
	return z.zaloGroupID
}

// SendTrackedText sends text and returns Zalo's ID for linking a customer reply.
func (z *ZaloNotifier) SendTrackedText(ctx context.Context, text string) (string, error) {
	return z.adapter.SendTrackedGroupMessage(ctx, z.zaloGroupID, strings.TrimSpace(text))
}

// SendTrackedImage uploads an image and returns the ID of its delivered message.
func (z *ZaloNotifier) SendTrackedImage(ctx context.Context, image []byte, filename string) (string, error) {
	attachmentID, err := z.adapter.UploadGroupImage(ctx, image, filename)
	if err != nil {
		return "", err
	}
	return z.adapter.SendTrackedGroupImage(ctx, z.zaloGroupID, attachmentID)
}

// HealthCheck is a no-op; the send call itself surfaces auth/permission errors.
func (z *ZaloNotifier) HealthCheck(_ context.Context) error { return nil }

// BuildZaloGroupNotifier builds a ZaloNotifier for the given OA channel + CRM
// group. It decrypts the channel credentials, routes token rotation through the
// shared channel token store, then resolves the CRM group's
// Zalo group id. Returns an error (never a partial notifier) on any misconfig so
// callers can log + skip safely.
func BuildZaloGroupNotifier(tenantID, channelID, groupID string) (*ZaloNotifier, error) {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(groupID) == "" {
		return nil, fmt.Errorf("zalo output requires channel_id and group_id")
	}

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ?", channelID, tenantID, "zalo_oa").First(&channel).Error; err != nil {
		return nil, fmt.Errorf("zalo channel not found: %w", err)
	}

	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		return nil, fmt.Errorf("crm group not found: %w", err)
	}
	if !matchesOAGroup(channel, group) {
		return nil, fmt.Errorf("Zalo group is not linked to this channel")
	}
	return oaNotifier(channel, group)
}

func matchesOAGroup(ch models.Channel, group models.CRMGroup) bool {
	return ch.ChannelType == "zalo_oa" && ch.TenantID == group.TenantID &&
		(group.ChannelID == "" || group.ChannelID == ch.ID) && strings.TrimSpace(group.ZaloGroupID) != ""
}

func oaNotifier(channel models.Channel, group models.CRMGroup) (*ZaloNotifier, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("decrypt channel credentials: %w", err)
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		return nil, fmt.Errorf("parse channel credentials: %w", err)
	}

	adapter := zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey)
	return NewZaloNotifier(adapter, group.ZaloGroupID), nil
}
