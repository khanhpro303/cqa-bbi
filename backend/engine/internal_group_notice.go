package engine

import (
	"context"
	"errors"
	"slices"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

type internalNoticeSender interface {
	dongNghiepGroupSender
	SendInternalWorkGroupText(context.Context, string, string, func(context.Context) error) (string, error)
}

// SendInternalGroupNotice posts text once to the whole group. The group's live
// members must be the people CRM expects, and resolve must still give the same
// destination right before the message goes out. key names this notice for the
// personal Zalo gateway, which sends one key once. status is models.WorkNoticeSent,
// WorkNoticeFailed or WorkNoticeUnconfirmed, and err says why it is not sent.
func SendInternalGroupNotice(ctx context.Context, cfg *config.Config, destination casework.ManagedWorkGroupDeliveryDestination,
	key, text string, resolve func(context.Context) (casework.ManagedWorkGroupDeliveryDestination, error)) (status, messageID string, err error) {
	unchanged := func(ctx context.Context) error {
		current, err := resolve(ctx)
		if err != nil {
			return err
		}
		if current.Channel.ID != destination.Channel.ID || current.Channel.ExternalID != destination.Channel.ExternalID ||
			current.ZaloGroupID != destination.ZaloGroupID || !slices.Equal(current.ExpectedMemberUserIDs, destination.ExpectedMemberUserIDs) {
			return errDongNghiepDestinationChanged
		}
		return nil
	}
	if destination.Channel.ChannelType == "personal_zalo_import" {
		if err := unchanged(ctx); err != nil {
			return models.WorkNoticeFailed, "", err
		}
		messageID, err = personalzaloalerts.SendGroupNoticeToMembers(ctx, cfg, destination.Channel, destination.ZaloGroupID,
			destination.ExpectedMemberUserIDs, key, text)
		switch {
		case errors.Is(err, personalzaloalerts.ErrUnconfirmed):
			return models.WorkNoticeUnconfirmed, "", err
		case err != nil:
			return models.WorkNoticeFailed, "", err
		}
		return models.WorkNoticeSent, messageID, nil
	}
	adapter, err := dongNghiepReminderSenderFor(destination.Channel)
	if err != nil {
		return models.WorkNoticeFailed, "", err
	}
	sender, ok := adapter.(internalNoticeSender)
	if !ok {
		return models.WorkNoticeFailed, "", channels.ErrInternalWorkUnavailable
	}
	members := make(map[string]bool, len(destination.ExpectedMemberUserIDs))
	for _, id := range destination.ExpectedMemberUserIDs {
		members[id] = true
	}
	live := dongNghiepDestination{channel: destination.Channel, id: destination.ZaloGroupID,
		mentionUID: destination.MentionUserID, allowedMembers: members}
	if err := verifyDongNghiepLiveGroup(ctx, sender, live); err != nil {
		return models.WorkNoticeFailed, "", err
	}
	refused := false
	messageID, err = sender.SendInternalWorkGroupText(ctx, destination.ZaloGroupID, text, func(ctx context.Context) error {
		err := unchanged(ctx)
		refused = err != nil
		return err
	})
	switch {
	case err == nil:
		return models.WorkNoticeSent, messageID, nil
	case refused || errors.Is(err, channels.ErrInternalWorkUnavailable):
		return models.WorkNoticeFailed, "", err
	}
	return models.WorkNoticeUnconfirmed, "", err
}

// InternalNoticeReason explains a notice that did not go out to the owner or
// admin who asked for it.
func InternalNoticeReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errDongNghiepRosterUnavailable):
		return "chưa đọc được danh sách thành viên nhóm từ Zalo"
	case errors.Is(err, errDongNghiepDestinationChanged), errors.Is(err, casework.ErrManagedGroupDestination), errors.Is(err, casework.ErrManagedRecipient):
		return "thành viên trong nhóm Zalo khác với danh sách nhân viên của nhóm trong CRM, hoặc cấu hình nhóm vừa đổi"
	case errors.Is(err, casework.ErrManagedForbidden):
		return "người gửi không còn quyền gửi tin vào cả nhóm"
	case errors.Is(err, channels.ErrInternalWorkUnavailable):
		return "Zalo OA không nhận tin: kết nối OA đã hết hạn, hoặc OA không được gửi vào nhóm này"
	case errors.Is(err, channels.ErrInternalWorkSendUnconfirmed):
		return "Zalo không trả lời rõ tin đã vào nhóm hay chưa"
	}
	return personalzaloalerts.NoticeReason(err)
}
