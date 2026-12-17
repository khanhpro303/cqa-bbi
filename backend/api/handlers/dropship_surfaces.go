package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
)

// RegisterDropshipSurfaces lets shipping notices reach customer groups on
// personal Zalo, as Zalo OA groups already are. A group on a channel whose
// surface is not registered is simply not offered for notices.
func RegisterDropshipSurfaces(cfg *config.Config) {
	if cfg == nil || strings.TrimSpace(cfg.PersonalZaloGatewayBaseURL) == "" {
		return
	}
	sender, ok := NewPersonalZaloOrderDraftSender(cfg).(*personalZaloOrderDraftSender)
	if !ok || sender == nil {
		return
	}
	dropship.RegisterGroupSurface("personal_zalo_import", personalDropshipSurface{sender: sender})
}

// personalDropshipSurface sends through the personal Zalo account that
// serves the group, with the same checks as Cloudify order notices to a
// customer group (the account runs the Chatbot there and the group still
// serves the customer). The gateway keeps a receipt per delivery id, so the
// delivery id is the message id.
type personalDropshipSurface struct {
	sender *personalZaloOrderDraftSender
}

func (s personalDropshipSurface) recipient(ctx context.Context, to dropship.NoticeTarget) (cloudifyorders.InternbotDraftRecipient, error) {
	var channel models.Channel
	if err := s.sender.database.WithContext(ctx).Select("id", "external_id").
		Where("tenant_id = ? AND id = ? AND channel_type = ?", to.TenantID, to.ChannelID, "personal_zalo_import").
		Take(&channel).Error; err != nil {
		return cloudifyorders.InternbotDraftRecipient{}, err
	}
	return cloudifyorders.InternbotDraftRecipient{
		ChannelID: channel.ID, AccountExternalID: channel.ExternalID, GroupID: to.ZaloGroupID,
		CustomerDelivery: true, HidePrices: !to.Priced,
	}, nil
}

func (s personalDropshipSurface) Ready(ctx context.Context, to dropship.NoticeTarget) error {
	recipient, err := s.recipient(ctx, to)
	if err != nil {
		return err
	}
	_, _, err = s.sender.checkOrderTarget(ctx, to.TenantID, to.CustomerCode, to.At, recipient, to.DeliveryID)
	return err
}

// ReadyGroups checks, from CQA's own records only (no gateway call), that
// the account runs the Chatbot in each group and the group is approved.
func (s personalDropshipSurface) ReadyGroups(ctx context.Context, tenant string, groups []dropship.NoticeTarget) map[string]bool {
	ready := make(map[string]bool, len(groups))
	channels := map[string]*models.Channel{}
	for _, group := range groups {
		channel, seen := channels[group.ChannelID]
		if !seen {
			var row models.Channel
			if err := s.sender.database.WithContext(ctx).Where("tenant_id = ? AND id = ? AND channel_type = ? AND is_active = ?",
				tenant, group.ChannelID, "personal_zalo_import", true).Take(&row).Error; err == nil {
				channel = &row
			}
			channels[group.ChannelID] = channel
		}
		if channel == nil {
			continue
		}
		allowed, err := personalZaloCustomerReceiptAllowed(ctx, *channel, group.ZaloGroupID, group.At)
		ready[group.CRMGroupID] = err == nil && allowed
	}
	return ready
}

func (s personalDropshipSurface) SendText(ctx context.Context, to dropship.NoticeTarget, text string) (string, error) {
	recipient, err := s.recipient(ctx, to)
	if err != nil {
		return "", err
	}
	if err := s.sender.SendNotice(ctx, to.TenantID, to.CustomerCode, to.At, recipient, to.DeliveryID, text); err != nil {
		return "", err
	}
	return to.DeliveryID, nil
}

func (s personalDropshipSurface) SendImage(ctx context.Context, to dropship.NoticeTarget, png []byte, filename, caption string) (string, error) {
	if strings.TrimSpace(caption) == "" {
		return "", errors.New("personal Zalo images need a caption")
	}
	recipient, err := s.recipient(ctx, to)
	if err != nil {
		return "", err
	}
	if err := s.sender.SendPage(ctx, to.TenantID, to.CustomerCode, to.At, recipient, to.DeliveryID, filename, png, caption); err != nil {
		return "", err
	}
	return to.DeliveryID, nil
}
