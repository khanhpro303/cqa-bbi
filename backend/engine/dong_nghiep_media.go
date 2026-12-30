package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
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
	target         *models.ManagedWorkDeliveryTarget
	mentionUID     string
	allowedMembers map[string]bool
}

func (destination dongNghiepDestination) isGroup() bool {
	return destination.mentionUID != ""
}

// takesReplies reports whether the recipient can answer the message itself: the
// bot reads what they write in private while it answers on that channel, and in
// a group that takes work updates.
func (destination dongNghiepDestination) takesReplies(ctx context.Context) bool {
	if db.DB == nil || !destination.channel.AutoReplyEnabled && !destination.channel.PersonalZaloAutoReplyEnabled {
		return false
	}
	if destination.isGroup() {
		group, err := casework.OpenWorkGroup(db.DB.WithContext(ctx), destination.channel.TenantID, destination.channel.ID, destination.id, false)
		if err != nil || group == nil {
			return false
		}
		_, serving, err := CurrentZaloGroupChannel(ctx, destination.channel, destination.id)
		return err == nil && serving
	}
	on, err := agentswitch.Enabled(db.DB.WithContext(ctx), destination.channel.TenantID)
	return err == nil && on
}

var errDongNghiepDestinationChanged = errors.New("internal work destination is no longer authorized")
var errDongNghiepRosterUnavailable = errors.New("cannot verify the complete Zalo group roster")
var errDongNghiepMediaRetry = errors.New("internal work attachment was not sent and may be retried")

const dongNghiepMediaMaxAttempts = 3

func resolveDongNghiepDestination(ctx context.Context, work models.CustomerCase, managed models.ManagedInternalWork, kind string) (dongNghiepDestination, error) {
	target := managed.AssignmentTarget
	if kind != "assigned" && managed.ReminderTarget != nil {
		target = managed.ReminderTarget
	}
	if target != nil {
		channel, err := casework.CurrentManagedWorkDeliveryTarget(ctx, work.TenantID, work.AssigneeID, *target)
		if err != nil {
			return dongNghiepDestination{}, errDongNghiepDestinationChanged
		}
		return dongNghiepDestination{channel: channel, id: target.RecipientID, target: target}, nil
	}
	if managed.DeliveryGroupID == "" {
		target := internalWorkAlertTarget{Kind: "assignee", StaffID: work.AssigneeWhitelistID, UserID: work.AssigneeID}
		oa, id, err := resolveInternalWorkStaff(ctx, work.TenantID, work.ChannelID, target)
		if err != nil || id != work.AssigneeZaloID || !currentDongNghiepRecipient(ctx, work.TenantID, work.AssigneeID, oa.ID, id) {
			return dongNghiepDestination{}, errDongNghiepDestinationChanged
		}
		return dongNghiepDestination{channel: oa, id: id}, nil
	}
	group, err := casework.ManagedWorkGroupDestination(ctx, work.TenantID, managed.DeliveryGroupID, managed.CreatorUserID, work.AssigneeID, work.AssigneeWhitelistID)
	if err != nil || group.Channel.ID != managed.DeliveryGroupOAID || group.ZaloGroupID != managed.DeliveryGroupZaloID ||
		group.MentionUserID != work.AssigneeZaloID || ((group.Channel.ChannelType == "personal_zalo_import" || managed.DeliveryGroupAccount != "") && group.Channel.ExternalID != managed.DeliveryGroupAccount) {
		return dongNghiepDestination{}, errDongNghiepDestinationChanged
	}
	allowed := make(map[string]bool, len(group.ExpectedMemberUserIDs))
	for _, id := range group.ExpectedMemberUserIDs {
		allowed[id] = true
	}
	return dongNghiepDestination{channel: group.Channel, id: group.ZaloGroupID, mentionUID: group.MentionUserID, allowedMembers: allowed}, nil
}

func (destination dongNghiepDestination) groupMembers() []string {
	if !destination.isGroup() {
		return nil
	}
	return slices.Sorted(maps.Keys(destination.allowedMembers))
}

func authorizeDongNghiepOutbound(ctx context.Context, sender dongNghiepReminderSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork) error {
	id := destination.id
	if destination.isGroup() {
		id = destination.mentionUID
		groupSender, ok := sender.(dongNghiepGroupSender)
		_, personal := sender.(dongNghiepPersonalSender)
		if personal != (destination.channel.ChannelType == "personal_zalo_import") || (!ok && !personal) {
			return errDongNghiepDestinationChanged
		}
		fresh, err := resolveDongNghiepDestination(ctx, work, managed, schedule.Kind)
		if err != nil || !sameDongNghiepGroup(fresh, destination) || !maps.Equal(fresh.allowedMembers, destination.allowedMembers) {
			return errDongNghiepDestinationChanged
		}
		// The personal gateway reads the complete live roster in its send queue.
		if !personal {
			if err := verifyDongNghiepLiveGroup(ctx, groupSender, fresh); err != nil {
				return err
			}
		}
		// The remote roster read can take multiple requests. Recheck CRM
		// eligibility, the actor's group access and the full verified set
		// before giving the adapter a grant to proceed.
		current, err := resolveDongNghiepDestination(ctx, work, managed, schedule.Kind)
		if err != nil || !sameDongNghiepGroup(current, fresh) || !maps.Equal(current.allowedMembers, fresh.allowedMembers) {
			return errDongNghiepDestinationChanged
		}
	}
	if err := casework.CanAssignManagedWork(ctx, work.TenantID, managed.CreatorUserID, work.AssigneeID); err != nil {
		return errDongNghiepDestinationChanged
	}
	// Completion, reassignment and schedule cancellation can race a roster read.
	if destination.target != nil {
		if !currentDongNghiepBoundSchedule(ctx, schedule, work) {
			return errDongNghiepDestinationChanged
		}
		_, err := casework.CurrentManagedWorkDeliveryTarget(ctx, work.TenantID, work.AssigneeID, *destination.target)
		if err != nil {
			return errDongNghiepDestinationChanged
		}
		return nil
	}
	if !currentDongNghiepDeliveryTarget(ctx, schedule, work, destination.channel.ID, id) {
		return errDongNghiepDestinationChanged
	}
	return nil
}

func sameDongNghiepGroup(a, b dongNghiepDestination) bool {
	return a.channel.ID == b.channel.ID && a.channel.ExternalID == b.channel.ExternalID &&
		a.id == b.id && a.mentionUID == b.mentionUID
}

func finishDongNghiepOccurrence(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return advanceDongNghiepSchedule(tx, schedule, now)
	})
}

func finishDongNghiepMediaDelivery(ctx context.Context, sender dongNghiepReminderSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork,
	authorize func(context.Context) error, now time.Time) error {
	err := sendDongNghiepMediaParts(ctx, sender, destination, schedule, work, managed, authorize, now)
	if errors.Is(err, errDongNghiepMediaRetry) {
		return db.DB.WithContext(ctx).Model(&models.InternalWorkReminderSchedule{}).
			Where("id = ? AND claim_token = ? AND is_active = ? AND version = ?", schedule.ID, schedule.ClaimToken, true, schedule.Version).
			Updates(map[string]any{"next_run_at": now.Add(dongNghiepReminderRetry), "claim_token": "", "claimed_until": nil}).Error
	}
	if err != nil {
		return err
	}
	return finishDongNghiepOccurrence(ctx, schedule, now)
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
			if !seenOA || !seen[destination.mentionUID] || len(seen) != len(destination.allowedMembers) {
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
	_, supportsMedia := sender.(dongNghiepMediaSender)
	_, personal := sender.(dongNghiepPersonalSender)
	if !supportsMedia && !personal {
		return nil
	}
	var attachments []models.InternalWorkAttachment
	// What came with the assignment, not what the assignee has sent back since.
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND case_id = ? AND type IN ? AND created_at <= ?",
		work.TenantID, work.ID, []string{"file", "image"}, work.CreatedAt).Order("created_at, id").Limit(12).Find(&attachments).Error; err != nil {
		return err
	}
	var retry error
	for _, attachment := range attachments {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attachment.Type == "file" && !strings.EqualFold(path.Ext(attachment.Name), ".pdf") {
			continue
		}
		err := sendDongNghiepMediaPart(ctx, sender, destination, schedule, work, managed, attachment, authorize, now)
		if errors.Is(err, errDongNghiepMediaRetry) {
			retry = err
		} else if err != nil {
			return err
		}
	}
	return retry
}

func sendDongNghiepMediaPart(ctx context.Context, sender dongNghiepReminderSender, destination dongNghiepDestination,
	schedule models.InternalWorkReminderSchedule, work models.CustomerCase, managed models.ManagedInternalWork,
	attachment models.InternalWorkAttachment, authorize func(context.Context) error, now time.Time) error {
	// Earlier versions keyed receipts by the downloaded bytes. Honor those
	// receipts before reading a legacy attachment whose source could change.
	if destination.isGroup() && managed.BatchID != "" && attachment.BatchPartID == "" {
		var alreadyAttempted int64
		err := db.DB.WithContext(ctx).Model(&models.InternalWorkReminderDelivery{}).
			Where("tenant_id = ? AND occurrence_key LIKE ? AND attachment_name = ? AND status IN ?",
				work.TenantID, managed.BatchID+":group-media:%", attachment.Name, []string{"sent", "sending", "unconfirmed"}).
			Count(&alreadyAttempted).Error
		if err != nil || alreadyAttempted > 0 {
			return err
		}
	}
	key := dongNghiepMediaKey(destination, schedule, managed, attachment)
	conn := db.DB.WithContext(ctx)
	part := models.InternalWorkReminderDelivery{
		ID: uuid.NewString(), TenantID: work.TenantID, ScheduleID: schedule.ID, CaseID: work.ID,
		OccurrenceKey: key, AttachmentName: attachment.Name, Status: "pending",
		RecipientChannelID: destination.channel.ID, RecipientZaloID: destination.id,
		CreatedAt: now, UpdatedAt: now,
	}
	var current bool
	err := conn.Transaction(func(tx *gorm.DB) error {
		var err error
		current, err = lockDongNghiepDeliveryCase(tx, work.TenantID, work.ID)
		if err != nil || !current {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&part).Error
	})
	if err != nil || !current {
		return err
	}
	var previous models.InternalWorkReminderDelivery
	if err := conn.Where("tenant_id = ? AND occurrence_key = ?", part.TenantID, key).Take(&previous).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	// A sibling may take over after this particular card was cancelled.
	// Delivery that may have reached Zalo always remains terminal.
	canTakeOver := destination.isGroup() && previous.Status == "skipped" && previous.CaseID != work.ID
	if previous.AttemptCount >= dongNghiepMediaMaxAttempts || (previous.Status != "pending" && !canTakeOver) {
		return nil
	}
	data, readErr := loadDongNghiepMedia(ctx, attachment)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	attempt := previous.AttemptCount + 1
	var claimed bool
	err = conn.Transaction(func(tx *gorm.DB) error {
		current, err := lockDongNghiepDeliveryCase(tx, work.TenantID, work.ID)
		if err != nil || !current {
			return err
		}
		result := tx.Model(&models.InternalWorkReminderDelivery{}).
			Where("id = ? AND status = ? AND attempt_count = ?", previous.ID, previous.Status, previous.AttemptCount).
			Updates(map[string]any{"status": "sending", "attempted_at": time.Now().UTC(), "attempt_count": attempt,
				"case_id": work.ID, "schedule_id": schedule.ID})
		claimed = result.RowsAffected == 1
		return result.Error
	})
	if err != nil || !claimed {
		return err
	}
	var messageID string
	var sendErr error
	if readErr == nil {
		if personal, ok := sender.(dongNghiepPersonalSender); ok {
			if sendErr = authorize(ctx); sendErr == nil {
				messageID, sendErr = personal.send(ctx, channels.PersonalZaloInternalWorkMessage{
					RecipientID: destination.id, MentionID: destination.mentionUID, MemberIDs: destination.groupMembers(), DeliveryID: previous.ID,
					Filename: attachment.Name, ContentType: http.DetectContentType(data), Data: data,
				})
			}
		} else {
			messageID, sendErr = sender.(dongNghiepMediaSender).SendInternalWorkMedia(ctx, destination.id, destination.isGroup(), attachment.Name, data, authorize)
		}
	}
	// A file goes to a group once, for everyone who was given the work: it is
	// not about one person's.
	if readErr == nil && sendErr == nil && !destination.isGroup() {
		linkDongNghiepMessage(ctx, work, destination, messageID)
	}
	status, reason := dongNghiepMediaOutcome(readErr, sendErr, messageID, attempt)
	return saveDongNghiepMediaAttempt(ctx, previous.ID, attempt, status, reason, messageID)
}

func dongNghiepMediaKey(destination dongNghiepDestination, schedule models.InternalWorkReminderSchedule,
	managed models.ManagedInternalWork, attachment models.InternalWorkAttachment) string {
	if destination.isGroup() && managed.BatchID != "" {
		if attachment.BatchPartID != "" {
			return managed.BatchID + ":group-media:" + attachment.BatchPartID
		}
		// Older cards have no shared attachment ID. Identical names of the
		// same media type in such a batch are conservatively treated as one.
		digest := sha256.Sum256([]byte(attachment.Type + "\x00" + attachment.Name))
		return fmt.Sprintf("%s:group-media:legacy:%x", managed.BatchID, digest)
	}
	return dongNghiepOccurrenceKey(schedule) + ":media:" + attachment.ID
}

func dongNghiepMediaOutcome(readErr, sendErr error, messageID string, attempt int) (string, string) {
	retryStatus := "failed"
	if attempt < dongNghiepMediaMaxAttempts {
		retryStatus = "pending"
	}
	switch {
	case errors.Is(readErr, channels.ErrInternalWorkMediaUnsupported), errors.Is(sendErr, channels.ErrInternalWorkMediaUnsupported):
		return "failed", "unsupported media; secure link available"
	case readErr != nil:
		return retryStatus, "attachment could not be read"
	case errors.Is(sendErr, errDongNghiepDestinationChanged):
		return "skipped", "delivery authorization changed"
	case errors.Is(sendErr, channels.ErrInternalWorkUnavailable), errors.Is(sendErr, errDongNghiepRosterUnavailable):
		return retryStatus, "Zalo did not accept the attachment"
	case sendErr == nil && messageID != "":
		return "sent", ""
	default:
		return "unconfirmed", "Zalo did not confirm attachment delivery"
	}
}

func saveDongNghiepMediaAttempt(ctx context.Context, receiptID string, attempt int, status, reason, messageID string) error {
	updates := map[string]any{"status": status, "error": reason, "message_id": ""}
	if status == "sent" {
		updates["sent_at"] = time.Now().UTC()
		updates["message_id"] = messageID
	}
	// A transport timeout must not prevent persisting its ambiguous receipt.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result := db.DB.WithContext(saveCtx).Model(&models.InternalWorkReminderDelivery{}).
		Where("id = ? AND attempt_count = ? AND status = ?", receiptID, attempt, "sending").Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 && status == "pending" {
		return errDongNghiepMediaRetry
	}
	return nil
}
