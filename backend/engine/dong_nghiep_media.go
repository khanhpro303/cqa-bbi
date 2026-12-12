package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type dongNghiepGroupSender interface {
	SendInternalWorkMention(context.Context, string, string, string, func(context.Context) error) (string, error)
	GetInternalWorkGroupPage(context.Context, string, int, int) (channels.GMFGroupMembersData, error)
}

type dongNghiepMediaSender interface {
	SendInternalWorkMedia(context.Context, string, bool, string, []byte, func(context.Context) error) (string, error)
}

type dongNghiepDestination struct {
	channel        models.Channel
	id             string
	mentionUID     string
	allowedMembers map[string]bool
}

func (destination dongNghiepDestination) isGroup() bool {
	return destination.mentionUID != ""
}

var errDongNghiepDestinationChanged = errors.New("internal work destination is no longer authorized")
var errDongNghiepRosterUnavailable = errors.New("cannot verify the complete Zalo group roster")

func resolveDongNghiepDestination(ctx context.Context, work models.CustomerCase, managed models.ManagedInternalWork) (dongNghiepDestination, error) {
	if managed.DeliveryGroupID == "" {
		target := internalWorkAlertTarget{Kind: "assignee", StaffID: work.AssigneeWhitelistID, UserID: work.AssigneeID}
		oa, id, err := resolveInternalWorkStaff(ctx, work.TenantID, work.ChannelID, target)
		if err != nil || !currentDongNghiepRecipient(ctx, work.TenantID, work.AssigneeID, oa.ID, id) {
			return dongNghiepDestination{}, errDongNghiepDestinationChanged
		}
		return dongNghiepDestination{channel: oa, id: id}, nil
	}
	group, err := casework.ManagedWorkGroupDestination(ctx, work.TenantID, managed.DeliveryGroupID, work.AssigneeID, work.AssigneeWhitelistID)
	if err != nil || group.Channel.ID != managed.DeliveryGroupOAID || group.ZaloGroupID != managed.DeliveryGroupZaloID ||
		group.MentionUserID != work.AssigneeZaloID {
		return dongNghiepDestination{}, errDongNghiepDestinationChanged
	}
	allowed := make(map[string]bool, len(group.ExpectedMemberUserIDs))
	for _, id := range group.ExpectedMemberUserIDs {
		allowed[id] = true
	}
	return dongNghiepDestination{channel: group.Channel, id: group.ZaloGroupID, mentionUID: group.MentionUserID, allowedMembers: allowed}, nil
}

func authorizeDongNghiepOutbound(ctx context.Context, sender dongNghiepReminderSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork) error {
	if err := casework.CanAssignManagedWork(ctx, work.TenantID, managed.CreatorUserID, work.AssigneeID); err != nil {
		return errDongNghiepDestinationChanged
	}
	id := destination.id
	if destination.isGroup() {
		id = destination.mentionUID
		groupSender, ok := sender.(dongNghiepGroupSender)
		if !ok {
			return errDongNghiepDestinationChanged
		}
		fresh, err := resolveDongNghiepDestination(ctx, work, managed)
		if err != nil || fresh.channel.ID != destination.channel.ID || fresh.id != destination.id || fresh.mentionUID != id {
			return errDongNghiepDestinationChanged
		}
		if err := verifyDongNghiepLiveGroup(ctx, groupSender, fresh); err != nil {
			return err
		}
	}
	// Completion, reassignment and schedule cancellation can race a roster read.
	if !currentDongNghiepDeliveryTarget(ctx, schedule, work, destination.channel.ID, id) {
		return errDongNghiepDestinationChanged
	}
	return nil
}

func finishDongNghiepOccurrence(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return advanceDongNghiepSchedule(tx, schedule, now)
	})
}

func verifyDongNghiepLiveGroup(ctx context.Context, sender dongNghiepGroupSender, destination dongNghiepDestination) error {
	const pageSize = 50
	seen := map[string]bool{}
	seenOA := false
	total := 0
	for offset := 0; offset < 500; {
		page, err := sender.GetInternalWorkGroupPage(ctx, destination.id, offset, pageSize)
		if err != nil || page.Offset != offset || page.MemberCount != len(page.Members) || len(page.Members) == 0 ||
			(offset > 0 && total != page.Total) {
			return errDongNghiepRosterUnavailable
		}
		total = page.Total
		for _, member := range page.Members {
			if member.OAID != "" {
				if member.OAID != destination.channel.ExternalID || member.UserID != "" || seenOA {
					return errDongNghiepDestinationChanged
				}
				seenOA = true
				continue
			}
			if member.UserID == "" || !destination.allowedMembers[member.UserID] || seen[member.UserID] {
				return errDongNghiepDestinationChanged
			}
			seen[member.UserID] = true
		}
		offset += page.MemberCount
		if offset == total {
			if !seen[destination.mentionUID] || len(seen) != len(destination.allowedMembers) {
				return errDongNghiepDestinationChanged
			}
			return nil
		}
		if offset > total {
			return errDongNghiepRosterUnavailable
		}
	}
	return errDongNghiepRosterUnavailable
}

var loadDongNghiepMedia = func(ctx context.Context, attachment models.InternalWorkAttachment) ([]byte, error) {
	file, err := casework.OpenWorkAttachment(ctx, attachment)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > casework.ManagedUploadMaxBytes {
		return nil, channels.ErrInternalWorkMediaUnsupported
	}
	data, err := io.ReadAll(io.LimitReader(file, casework.ManagedUploadMaxBytes+1))
	if len(data) > casework.ManagedUploadMaxBytes {
		return nil, channels.ErrInternalWorkMediaUnsupported
	}
	return data, err
}

func sendDongNghiepMediaParts(ctx context.Context, sender dongNghiepReminderSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork,
	authorize func(context.Context) error, now time.Time) error {
	// Initial assignments carry native media. Reminders keep the secure task
	// links so recurring follow-ups do not resend the same documents.
	if schedule.Kind != "assigned" {
		return nil
	}
	mediaSender, supportsMedia := sender.(dongNghiepMediaSender)
	if !supportsMedia {
		return nil
	}
	var attachments []models.InternalWorkAttachment
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND case_id = ? AND type IN ?",
		work.TenantID, work.ID, []string{"file", "image"}).Order("created_at, id").Limit(12).Find(&attachments).Error; err != nil {
		return err
	}
	for _, attachment := range attachments {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attachment.Type == "file" && !strings.EqualFold(path.Ext(attachment.Name), ".pdf") {
			continue
		}
		if err := sendDongNghiepMediaPart(ctx, mediaSender, destination, schedule, work, managed, attachment, authorize, now); err != nil {
			return err
		}
	}
	return nil
}

func sendDongNghiepMediaPart(ctx context.Context, sender dongNghiepMediaSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork,
	attachment models.InternalWorkAttachment, authorize func(context.Context) error, now time.Time) error {
	data, readErr := loadDongNghiepMedia(ctx, attachment)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	key := dongNghiepOccurrenceKey(schedule) + ":media:" + attachment.ID
	if destination.isGroup() && managed.BatchID != "" && readErr == nil {
		// A group sees the shared document once even if this assignment
		// generated several per-person cards and native mentions.
		digest := sha256.New()
		fmt.Fprintf(digest, "%s\x00%s\x00%s\x00", destination.id, attachment.Type, attachment.Name)
		_, _ = digest.Write(data)
		key = fmt.Sprintf("%s:group-media:%x", managed.BatchID, digest.Sum(nil))
	}
	conn := db.DB.WithContext(ctx)
	part := models.InternalWorkReminderDelivery{
		ID: uuid.NewString(), TenantID: work.TenantID, ScheduleID: schedule.ID, CaseID: work.ID,
		OccurrenceKey: key, AttachmentName: attachment.Name, Status: "pending",
		RecipientChannelID: destination.channel.ID, RecipientZaloID: destination.id,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&part).Error; err != nil {
		return err
	}
	claimed := conn.Model(&models.InternalWorkReminderDelivery{}).
		Where("tenant_id = ? AND occurrence_key = ? AND status = ?", part.TenantID, key, "pending").
		Updates(map[string]any{"status": "sending", "attempted_at": time.Now().UTC()})
	if claimed.Error != nil || claimed.RowsAffected != 1 {
		return claimed.Error
	}
	status, code, id := "sent", "", ""
	switch {
	case readErr != nil:
		status, code = "failed", "attachment could not be read"
	default:
		var err error
		id, err = sender.SendInternalWorkMedia(ctx, destination.id, destination.isGroup(), attachment.Name, data, authorize)
		switch {
		case errors.Is(err, errDongNghiepDestinationChanged):
			status, code = "skipped", "delivery authorization changed"
		case errors.Is(err, channels.ErrInternalWorkSendUnconfirmed) || (err == nil && id == ""):
			status, code = "unconfirmed", "Zalo did not confirm attachment delivery"
		case errors.Is(err, channels.ErrInternalWorkMediaUnsupported):
			status, code = "failed", "unsupported media; secure link available"
		case err != nil:
			status, code = "failed", "Zalo rejected attachment delivery"
		}
	}
	updates := map[string]any{"status": status, "error": code, "message_id": id}
	if status == "sent" {
		updates["sent_at"] = time.Now().UTC()
	}
	// A transport timeout must not prevent persisting its ambiguous receipt.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return db.DB.WithContext(saveCtx).Model(&models.InternalWorkReminderDelivery{}).
		Where("tenant_id = ? AND occurrence_key = ? AND status = ?", part.TenantID, key, "sending").
		Updates(updates).Error
}
