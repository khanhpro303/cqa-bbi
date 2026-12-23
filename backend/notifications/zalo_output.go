package notifications

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

var errZaloTarget = errors.New("Kênh Zalo hoặc nhóm nhận tin không khả dụng. Kiểm tra kênh, liên kết nhóm và xác nhận nhóm nội bộ.")

// The channel record, never a client-supplied discriminator, selects the transport.
// OA outputs retain their CRM IDs. Personal outputs carry the exact thread ID
// from the account's approved, staff-confirmed directory.
func zaloTarget(ctx context.Context, tenantID, channelID, groupID string) (models.Channel, models.CRMGroup, error) {
	ch, g, err := zaloTargetTx(db.DB.WithContext(ctx), tenantID, channelID, groupID)
	if err != nil {
		return ch, g, errZaloTarget
	}
	return ch, g, nil
}

// zaloTargetTx returns errZaloTarget for an output that may not be used, and
// any other error when that could not be checked.
func zaloTargetTx(tx *gorm.DB, tenantID, channelID, groupID string) (ch models.Channel, g models.CRMGroup, err error) {
	if tenantID == "" || channelID == "" || groupID == "" {
		return ch, g, errZaloTarget
	}
	err = tx.Where("tenant_id = ? AND id = ? AND is_active = ?", tenantID, channelID, true).Take(&ch).Error
	if err == nil {
		switch ch.ChannelType {
		case "personal_zalo_import":
			_, err = personalzaloalerts.ValidateGroupTx(tx, ch, groupID, nil)
		case "zalo_oa":
			err = tx.Where("tenant_id = ? AND id = ?", tenantID, groupID).Take(&g).Error
			if err == nil && !matchesOAGroup(ch, g) {
				err = errZaloTarget
			}
			if err == nil {
				err = db.CheckInternalZaloGroup(tx, tenantID, g.ZaloGroupID)
			}
		default:
			err = errZaloTarget
		}
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, personalzaloalerts.ErrGroupUnavailable) || errors.Is(err, db.ErrZaloGroupNotInternal) {
		err = errZaloTarget
	}
	return ch, g, err
}

// ZaloOutputThread returns the channel and Zalo group id an internal output
// reaches now, by the rules used to send to it. allowed is false once the
// channel, the group's approval or its internal status is gone.
func ZaloOutputThread(tx *gorm.DB, tenantID, channelID, groupID string) (ch models.Channel, threadID string, allowed bool, err error) {
	ch, g, err := zaloTargetTx(tx, tenantID, channelID, groupID)
	if errors.Is(err, errZaloTarget) {
		return ch, "", false, nil
	}
	if err != nil {
		return ch, "", false, err
	}
	if ch.ChannelType == "zalo_oa" {
		return ch, strings.TrimSpace(g.ZaloGroupID), true, nil
	}
	return ch, groupID, true, nil
}

func ValidateZaloOutputs(ctx context.Context, tenantID, raw string) error {
	outputs, err := ParseOutputs(raw)
	if err != nil {
		return errors.New("Cấu hình nơi nhận không hợp lệ")
	}
	for _, out := range outputs {
		if out.Type != "zalo" {
			continue
		}
		if out.RouteID != "" {
			return errZaloTarget
		}
		if _, _, err := zaloTarget(ctx, tenantID, out.ChannelID, out.GroupID); err != nil {
			return err
		}
	}
	return nil
}

func resolveZaloOutput(ctx context.Context, tenantID string, output OutputConfig) (Notifier, error) {
	ch, g, err := zaloTarget(ctx, tenantID, output.ChannelID, output.GroupID)
	if err != nil {
		return nil, err
	}
	if ch.ChannelType == "zalo_oa" {
		sender, err := oaNotifier(ch, g)
		if err != nil {
			return nil, err
		}
		return &internalOANotifier{sender, ch, g.ID}, nil
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	return &personalGroupNotifier{cfg: cfg, channel: ch, groupID: output.GroupID, key: output.DeliveryKey}, nil
}

// Revalidate each report part without changing customer-facing OA sends.
type internalOANotifier struct {
	sender  *ZaloNotifier
	channel models.Channel
	crmID   string
}

func (n *internalOANotifier) HealthCheck(ctx context.Context) error {
	ch, g, err := zaloTarget(ctx, n.channel.TenantID, n.channel.ID, n.crmID)
	if err != nil || ch.ChannelType != n.channel.ChannelType || ch.ExternalID != n.channel.ExternalID || strings.TrimSpace(g.ZaloGroupID) != n.sender.ZaloGroupID() {
		return errZaloTarget
	}
	return nil
}
func (n *internalOANotifier) Send(ctx context.Context, subject, body string) error {
	if err := n.HealthCheck(ctx); err != nil {
		return err
	}
	return n.sender.Send(ctx, subject, body)
}

func (n *internalOANotifier) SendTracked(ctx context.Context, subject, body string) (SentMessage, error) {
	if err := n.HealthCheck(ctx); err != nil {
		return SentMessage{}, err
	}
	id, err := n.sender.SendTrackedText(ctx, strings.TrimSpace(subject+"\n\n"+body))
	return SentMessage{ThreadID: n.sender.ZaloGroupID(), MessageID: id}, err
}

func (n *internalOANotifier) SendImage(ctx context.Context, image []byte, filename string) error {
	if err := n.HealthCheck(ctx); err != nil {
		return err
	}
	return n.sender.SendImage(ctx, image, filename)
}

type personalGroupNotifier struct {
	cfg          *config.Config
	channel      models.Channel
	groupID, key string
}

func (n *personalGroupNotifier) HealthCheck(ctx context.Context) error {
	_, err := personalzaloalerts.ValidateGroup(ctx, n.channel, n.groupID, nil)
	return err
}

func (n *personalGroupNotifier) Send(ctx context.Context, subject, body string) error {
	_, err := n.SendTracked(ctx, subject, body)
	return err
}

func (n *personalGroupNotifier) SendTracked(ctx context.Context, subject, body string) (SentMessage, error) {
	key := n.key
	if key == "" {
		key = "notification:" + pkg.NewUUID()
	}
	id, err := personalzaloalerts.SendVerifiedGroupNotice(ctx, n.cfg, n.channel, n.groupID, key, strings.TrimSpace(subject+"\n\n"+body))
	return SentMessage{ThreadID: n.groupID, MessageID: id}, err
}

func (n *personalGroupNotifier) SendImage(ctx context.Context, image []byte, filename string) error {
	key := n.key
	if key == "" {
		key = "notification:" + pkg.NewUUID()
	}
	return personalzaloalerts.SendVerifiedGroupImage(ctx, n.cfg, n.channel, n.groupID, key+":"+filename, filename, image, strings.TrimSuffix(filename, ".png"))
}
