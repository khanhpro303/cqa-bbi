package casework

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// AlertReplyStatus says what became of a reply to a work alert.
type AlertReplyStatus string

const (
	AlertReplyUnknown     AlertReplyStatus = ""             // the quoted message is not an alert sent in this chat, or the group takes no updates
	AlertReplyNoted       AlertReplyStatus = "noted"        // the note is in the work history
	AlertReplyNoAccount   AlertReplyStatus = "no_account"   // the sender's Zalo has no CQA account of the tenant
	AlertReplyNotAssignee AlertReplyStatus = "not_assignee" // someone else, or no one, is in charge
	AlertReplyClosed      AlertReplyStatus = "closed"       // the work is done or cancelled
)

// AlertReply is a message that quotes what the bot sent about a work: an alert,
// an assignment or a reminder. SenderID comes from the verified transport; who
// that person is gets looked up again here. Group is the group chat it was
// written in, nil in private.
type AlertReply struct {
	TenantID, ChannelID, SenderID string
	Group                         *WorkGroup
	QuotedID, TurnID, Text        string
	Attachments                   []models.WorkAttachmentSource
	At                            time.Time
}

type AlertReplyResult struct {
	Status                 AlertReplyStatus
	Work                   models.CustomerCase
	Event                  models.CustomerCaseEvent
	StaffName, StaffUserID string
	// AssignerName is who assigned the work and hears of the note from their
	// next progress report. It is empty for work a bot recorded, and when the
	// writer assigned the work to themselves.
	AssignerName string
}

// chat is the kind of chat the reply was written in and its ID there.
func (r AlertReply) chat() (threadType, threadID string) {
	if r.Group != nil {
		return "group", r.Group.ZaloGroupID
	}
	return "user", r.SenderID
}

// SaveAlertMessage links one message about a work, delivered to a person in
// private, to that work.
func SaveAlertMessage(ctx context.Context, work models.CustomerCase, channelID, recipientID, messageID string) error {
	return saveAlertMessage(ctx, work, channelID, "user", recipientID, messageID)
}

// SaveGroupAlertMessage is SaveAlertMessage for a message sent to a group.
func SaveGroupAlertMessage(ctx context.Context, work models.CustomerCase, channelID, groupID, messageID string) error {
	return saveAlertMessage(ctx, work, channelID, "group", groupID, messageID)
}

func saveAlertMessage(ctx context.Context, work models.CustomerCase, channelID, threadType, recipientID, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	if db.DB == nil || work.ID == "" || channelID == "" || recipientID == "" || !validMessageID(messageID) {
		return errors.New("internal work alert link needs work, channel, recipient and message")
	}
	link := models.InternalWorkAlertMessage{
		ID:       messageLinkID(work.TenantID, channelID, threadType, recipientID, messageID),
		TenantID: work.TenantID, CaseID: work.ID, ChannelID: channelID, RecipientID: recipientID,
		MessageID: messageID, CreatedAt: time.Now(),
	}
	if err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&link).Error; err != nil {
		return fmt.Errorf("save internal work alert link: %w", err)
	}
	return nil
}

// AlertedWork returns the ID of the work that the quoted message, sent in this
// chat, was about. It is empty for any other message.
func AlertedWork(ctx context.Context, reply AlertReply) (string, error) {
	quoted := strings.TrimSpace(reply.QuotedID)
	if db.DB == nil || reply.TenantID == "" || reply.ChannelID == "" || reply.SenderID == "" || !validMessageID(quoted) {
		return "", nil
	}
	link, err := findAlertMessage(db.DB.WithContext(ctx), reply, quoted)
	return link.CaseID, err
}

// findAlertMessage is the empty link when the bot sent no such message in the
// chat of the reply.
func findAlertMessage(tx *gorm.DB, reply AlertReply, messageID string) (models.InternalWorkAlertMessage, error) {
	var link models.InternalWorkAlertMessage
	threadType, threadID := reply.chat()
	err := tx.Where("id = ?", messageLinkID(reply.TenantID, reply.ChannelID, threadType, threadID, messageID)).Take(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.InternalWorkAlertMessage{}, nil
	}
	return link, err
}

// alertReplyTxOptions let a delivery that waited for the work row see the note
// that the same message, delivered twice at once, has just written.
var alertReplyTxOptions = &sql.TxOptions{Isolation: sql.LevelReadCommitted}

// RecordAlertReply writes the reply into the history of the alerted work when
// its sender is the person in charge and has a CQA account. A repeated turn
// returns the note it already wrote.
func RecordAlertReply(ctx context.Context, input AlertReply) (AlertReplyResult, error) {
	input.QuotedID, input.TurnID = strings.TrimSpace(input.QuotedID), strings.TrimSpace(input.TurnID)
	input.Text = clip(strings.TrimSpace(input.Text), 6000)
	input.Attachments = NormalizeAttachments(input.Attachments)
	if input.Text == "" && len(input.Attachments) > 0 {
		input.Text = "Gửi ảnh hoặc tệp đính kèm."
	}
	if input.At.IsZero() {
		input.At = time.Now()
	}
	if db.DB == nil || input.TenantID == "" || input.ChannelID == "" || input.SenderID == "" || input.TurnID == "" ||
		input.Text == "" || !validMessageID(input.QuotedID) {
		return AlertReplyResult{}, nil
	}
	var result AlertReplyResult
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = recordAlertReply(tx, input)
		return err
	}, alertReplyTxOptions)
	if err != nil {
		return AlertReplyResult{}, fmt.Errorf("record internal work alert reply: %w", err)
	}
	return result, nil
}

func recordAlertReply(tx *gorm.DB, input AlertReply) (AlertReplyResult, error) {
	link, err := findAlertMessage(tx, input, input.QuotedID)
	if err != nil || link.CaseID == "" {
		return AlertReplyResult{}, err
	}
	// The channel row is locked before the group and work rows, as in
	// RecordReply and the roster sync.
	sender, err := linkedAssignee(tx, Input{TenantID: input.TenantID, ChannelID: input.ChannelID, AssigneeZaloID: input.SenderID})
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && sender.empty() {
		return AlertReplyResult{}, nil // no longer staff on this account
	}
	if err != nil {
		return AlertReplyResult{}, err
	}
	if err := input.Group.confirm(tx, input.TenantID); err != nil {
		if errors.Is(err, ErrWorkGroupClosed) {
			err = nil
		}
		return AlertReplyResult{}, err
	}
	var work models.CustomerCase
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND id = ? AND case_kind = ?", input.TenantID, link.CaseID, Kind).Take(&work).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return AlertReplyResult{}, nil
	}
	if err != nil {
		return AlertReplyResult{}, err
	}
	result := AlertReplyResult{Work: work, StaffName: sender.name, StaffUserID: sender.userID}
	if sender.userID == "" {
		result.Status = AlertReplyNoAccount
		return result, nil
	}
	inCharge, err := isAssignee(tx, work, sender)
	if err != nil {
		return AlertReplyResult{}, err
	}
	if !inCharge {
		result.Status = AlertReplyNotAssignee
		return result, nil
	}
	return noteAlertReply(tx, input, result)
}

func noteAlertReply(tx *gorm.DB, input AlertReply, result AlertReplyResult) (AlertReplyResult, error) {
	work := result.Work
	managed, err := noteAssigner(tx, &result)
	if err != nil {
		return AlertReplyResult{}, err
	}
	threadType, threadID := input.chat()
	turnID := normalizeTurnID(strings.Join([]string{
		input.TenantID, input.ChannelID, threadType, threadID, input.SenderID, input.TurnID}, "\x00"))
	err = tx.Where("tenant_id = ? AND case_id = ? AND turn_id = ?", input.TenantID, work.ID, turnID).Take(&result.Event).Error
	if err == nil {
		result.Status = AlertReplyNoted
		return result, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return AlertReplyResult{}, err
	}
	if work.Status != "open" && work.Status != "in_progress" {
		result.Status = AlertReplyClosed
		return result, nil
	}
	result.Event = models.CustomerCaseEvent{
		ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "followup",
		Actor: "staff", ActorName: clip(result.StaffName, 250), ZaloUserID: input.SenderID,
		TurnID: turnID, Text: input.Text, Images: "[]", CreatedAt: input.At, MaterialUpdate: true,
	}
	if err := tx.Create(&result.Event).Error; err != nil {
		return AlertReplyResult{}, err
	}
	updatedAt := input.At
	if updatedAt.Before(work.UpdatedAt) {
		updatedAt = work.UpdatedAt
	}
	if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
		Update("updated_at", updatedAt).Error; err != nil {
		return AlertReplyResult{}, err
	}
	if err := saveWorkAttachments(tx, work, input.Attachments, input.At); err != nil {
		return AlertReplyResult{}, err
	}
	if result.AssignerName != "" {
		if err := queueManagedProgressReport(tx, managed, result.StaffUserID, result.Event.ActorName, input.Text, input.At); err != nil {
			return AlertReplyResult{}, err
		}
	}
	result.Status = AlertReplyNoted
	return result, nil
}

// noteAssigner names in result the person who assigned its work, unless that is
// the writer, and returns the work's assignment.
func noteAssigner(tx *gorm.DB, result *AlertReplyResult) (models.ManagedInternalWork, error) {
	var managed models.ManagedInternalWork
	if result.Work.WorkSource != ManagedWorkSource {
		return managed, nil
	}
	err := tx.Where("tenant_id = ? AND case_id = ?", result.Work.TenantID, result.Work.ID).Take(&managed).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return managed, nil
	}
	if err != nil || managed.CreatorUserID == "" || managed.CreatorUserID == result.StaffUserID {
		return managed, err
	}
	name, err := managedActorName(tx, managed.CreatorUserID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return managed, nil
	}
	result.AssignerName = name
	return managed, err
}

// isAssignee compares accounts too: work assigned through the person's entry on
// one Zalo account may be answered from another.
func isAssignee(tx *gorm.DB, work models.CustomerCase, sender workAssignee) (bool, error) {
	if work.AssigneeID != "" {
		return work.AssigneeID == sender.userID, nil
	}
	if work.AssigneeWhitelistID == "" {
		return false, nil
	}
	if work.AssigneeWhitelistID == sender.whitelistID {
		return true, nil
	}
	var same int64
	err := tx.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND id = ? AND user_id = ? AND status = ?",
		work.TenantID, work.AssigneeWhitelistID, sender.userID, "active").Count(&same).Error
	return same > 0, err
}
