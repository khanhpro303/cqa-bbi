package casework

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const ManagedWorkSource = "dong_nghiep"

var (
	ErrManagedForbidden = errors.New("managed work permission denied")
	ErrManagedRecipient = errors.New("managed work recipient unverified")
	ErrManagedInvalid   = errors.New("invalid managed work input")
	ErrManagedConflict  = errors.New("managed work version conflict")
)

type ManagedCreateInput struct {
	AssignmentChannelID                                                     string
	TenantID, CreatorUserID, IdempotencyKey                                 string
	SourceChannelID, SourceThreadType, SourceThreadID, SourceMessageID      string
	Title, Detail, Evidence                                                 string
	DeliveryGroupID, ExpectedDeliveryGroupZaloID, ExpectedDeliveryGroupOAID string
	ExpectedDeliveryGroupAssignees                                          map[string]ManagedGroupAssignee
	ReminderChannelID                                                       string
	ExpectedAssignmentTargets, ExpectedReminderTargets                      map[string]models.ManagedWorkDeliveryTarget
	ExpectedReportTarget                                                    *models.ManagedWorkDeliveryTarget
	AssigneeUserIDs, AssigneeWhitelistIDs                                   []string
	ExpectedWhitelistUsers                                                  map[string]string
	Attachments                                                             []models.WorkAttachmentSource
	ArchivedFiles                                                           []ManagedArchivedFile
	At                                                                      time.Time
	DueAt, RemindAt                                                         *time.Time
	// DueSource, DueLevel and DueReason say where DueAt comes from.
	DueSource, DueLevel, DueReason string
	ReminderEveryMinutes           int
	// BoardListID, when set, pins the new cards to the end of that open
	// board list in the same transaction.
	BoardListID string
	// Confirm runs in the write transaction for verified chat confirmations.
	// It can check and consume the expected draft revision.
	Confirm func(*gorm.DB, ManagedBatchResult) error
}

type ManagedBatchResult struct {
	BatchID  string            `json:"batch_id"`
	Work     []ManagedWorkView `json:"items"`
	Repeated bool              `json:"repeated"`
}

type ManagedWorkView struct {
	models.CustomerCase
	BatchID             string     `json:"batch_id,omitempty"`
	CreatorUserID       string     `json:"creator_user_id,omitempty"`
	DeliveryGroupID     string     `json:"delivery_group_id,omitempty"`
	AssignmentChannelID string     `json:"assignment_channel_id,omitempty"`
	ReminderChannelID   string     `json:"reminder_channel_id,omitempty"`
	DueAt               *time.Time `json:"due_at,omitempty"`
	DueSource           string     `json:"due_source,omitempty"`
	DueLevel            string     `json:"due_level,omitempty"`
	DueReason           string     `json:"due_reason,omitempty"`
	ETA                 *time.Time `json:"eta,omitempty"`
	Position            int64      `json:"position"`
	Version             uint64     `json:"version"`
	NextReminderAt      *time.Time `json:"next_reminder_at,omitempty"`
	AttachmentCount     int        `json:"attachment_count"`
	CanManage           bool       `json:"can_manage"`
	CanProgress         bool       `json:"can_progress"`
}

type ManagedWorkScope struct {
	TenantID, UserID string
	// Group narrows the work to one group chat's, for a turn that everyone
	// there reads: the group's work instead of the person's. What the person
	// may change stays theirs (ManagedWorkView.CanManage, CanProgress).
	Group *WorkGroup
}

func CreateManagedBatch(ctx context.Context, input ManagedCreateInput) (ManagedBatchResult, error) {
	var result ManagedBatchResult
	input.Title = strings.TrimSpace(input.Title)
	input.Detail = strings.TrimSpace(input.Detail)
	if input.At.IsZero() {
		input.At = time.Now()
	}
	input.At = input.At.UTC()
	if input.IdempotencyKey == "" || len(input.IdempotencyKey) > 200 {
		return result, ErrManagedInvalid
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(input.CreatorUserID+"\x00"+input.IdempotencyKey)))
	var opts []*sql.TxOptions
	if input.BoardListID != "" {
		opts = append(opts, boardTxOptions)
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", input.TenantID).Take(&tenant).Error; err != nil {
			return err
		}
		if _, err := managedMember(tx, input.TenantID, input.CreatorUserID, true); err != nil {
			return err
		}
		var prior models.InternalWorkBatch
		existing := tx.Where("tenant_id = ? AND idempotency_key = ?", input.TenantID, key).Take(&prior).Error
		if existing == nil {
			return loadRepeatedManagedBatch(tx, prior, &result)
		}
		if !errors.Is(existing, gorm.ErrRecordNotFound) {
			return existing
		}
		if err := validateManagedCreation(input); err != nil {
			return err
		}
		batch := models.InternalWorkBatch{
			ID: pkg.NewUUID(), TenantID: input.TenantID, CreatorUserID: input.CreatorUserID,
			IdempotencyKey: key, Title: input.Title, Detail: input.Detail,
			DueAt: managedUTC(input.DueAt), SourceChannelID: input.SourceChannelID,
			SourceThreadID: input.SourceThreadID, SourceMessageID: input.SourceMessageID, CreatedAt: input.At,
		}
		if channelID := managedSourceDeliveryChannel(input); channelID != "" {
			target, _, err := resolveManagedWorkDeliveryTarget(tx, input.TenantID, channelID, input.CreatorUserID, true)
			if err != nil {
				return err
			}
			if target.RecipientID != input.SourceThreadID ||
				(input.ExpectedReportTarget != nil && target != *input.ExpectedReportTarget) {
				return ErrManagedRecipient
			}
			batch.ReportTarget = &target
		} else if input.SourceChannelID == "" {
			target, err := defaultManagedTarget(tx, input.TenantID, input.CreatorUserID, true)
			if err != nil && !errors.Is(err, ErrManagedRecipient) {
				return err
			}
			if err == nil && target.ChannelType == managedDeliveryPersonal {
				batch.ReportTarget = &target
			}
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND idempotency_key = ?", input.TenantID, key).Take(&prior).Error; err != nil {
			return err
		}
		if prior.ID != batch.ID {
			return loadRepeatedManagedBatch(tx, prior, &result)
		}
		recipients, err := managedCreationRecipients(tx, input)
		if err != nil {
			return err
		}
		result.BatchID = batch.ID
		for _, recipient := range recipients {
			view, err := createManagedCard(tx, input, batch, recipient)
			if err != nil {
				return err
			}
			result.Work = append(result.Work, view)
		}
		if err := scheduleManagedDueReport(tx, batch, input.At); err != nil {
			return err
		}
		if input.BoardListID != "" {
			ids := make([]string, 0, len(result.Work))
			for _, work := range result.Work {
				ids = append(ids, work.ID)
			}
			if err := placeNewBoardCards(tx, input.TenantID, input.BoardListID, ids, input.At); err != nil {
				return err
			}
		}
		if input.Confirm != nil {
			return input.Confirm(tx, result)
		}
		return nil
	}, opts...)
	if err != nil {
		return ManagedBatchResult{}, err
	}
	return result, nil
}

func managedUTC(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	at := value.UTC().Truncate(time.Second)
	return &at
}

func validateManagedCreation(input ManagedCreateInput) error {
	if input.AssignmentChannelID != "" && (input.SourceChannelID != "" || input.DeliveryGroupID != "") {
		return ErrManagedInvalid
	}
	n := len(input.AssigneeUserIDs) + len(input.AssigneeWhitelistIDs)
	if n == 0 || n > 20 || input.Title == "" || utf8.RuneCountInString(input.Title) > 200 ||
		utf8.RuneCountInString(input.Detail) > 4000 || (input.DueAt != nil && !input.DueAt.After(input.At)) ||
		len(input.Attachments)+len(input.ArchivedFiles) > maxWorkAttachmentsPerTurn ||
		len(NormalizeAttachments(input.Attachments)) != len(input.Attachments) {
		return ErrManagedInvalid
	}
	if !validDueOrigin(input) {
		return ErrManagedInvalid
	}
	return validateManagedSchedule(input.At, input.DueAt, input.RemindAt, input.ReminderEveryMinutes)
}

// validDueOrigin checks what the work says about its due time. A level alone,
// without a due time, records that the work needs none.
func validDueOrigin(input ManagedCreateInput) bool {
	if utf8.RuneCountInString(input.DueReason) > workdeadline.MaxReason {
		return false
	}
	switch input.DueSource {
	case "":
		return input.DueLevel == "" && input.DueReason == ""
	case workdeadline.SourceStated, workdeadline.SourceStaff:
		return input.DueAt != nil && input.DueLevel == ""
	case workdeadline.SourceAI:
		return slices.Contains(workdeadline.Levels, input.DueLevel) && (input.DueAt == nil) == (input.DueLevel == workdeadline.LevelNone)
	}
	return false
}

func validateManagedSchedule(now time.Time, due, at *time.Time, interval int) error {
	if (at == nil && interval != 0) || (at != nil && (!at.After(now) || at.After(now.AddDate(1, 0, 0)))) ||
		(interval != 0 && (interval < 60 || interval > 7*24*60)) || (due != nil && at != nil && at.After(*due) && interval == 0) {
		return ErrManagedInvalid
	}
	return nil
}

type managedCreationRecipient struct {
	GroupAccount     string
	Staff            models.ZaloWhitelist
	AssignmentTarget *models.ManagedWorkDeliveryTarget
	ReminderTarget   *models.ManagedWorkDeliveryTarget
}

func managedCreationRecipients(tx *gorm.DB, input ManagedCreateInput) ([]managedCreationRecipient, error) {
	// Keep the order the assignees were given in: the board ranks new cards
	// in this order, so it must not depend on map iteration.
	seen := make(map[string]bool, len(input.AssigneeUserIDs)+len(input.AssigneeWhitelistIDs))
	userIDs := make([]string, 0, len(input.AssigneeUserIDs)+len(input.AssigneeWhitelistIDs))
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			userIDs = append(userIDs, id)
		}
	}
	for _, id := range input.AssigneeWhitelistIDs {
		var identity models.ZaloWhitelist
		err := tx.Where("tenant_id = ? AND id = ? AND status = ?", input.TenantID, id, "active").
			Clauses(clause.Locking{Strength: "SHARE"}).Take(&identity).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && identity.UserID == "") {
			return nil, ErrManagedRecipient
		}
		if err != nil {
			return nil, err
		}
		if input.ExpectedWhitelistUsers != nil && input.ExpectedWhitelistUsers[id] != identity.UserID {
			return nil, ErrManagedRecipient
		}
		add(identity.UserID)
	}
	for _, id := range input.AssigneeUserIDs {
		add(id)
	}
	recipients := make([]managedCreationRecipient, 0, len(userIDs))
	for _, id := range userIDs {
		if err := allowedManagedAssignee(tx, input.TenantID, input.CreatorUserID, id, true); err != nil {
			return nil, err
		}
		recipient, err := managedBatchRecipient(tx, input, id)
		if err != nil {
			return nil, err
		}
		recipients = append(recipients, recipient)
	}
	return recipients, nil
}

// Older callers may record just an audit channel, without a source DM.
func managedSourceDeliveryChannel(input ManagedCreateInput) string {
	if input.SourceThreadType != "user" || input.SourceThreadID == "" {
		return ""
	}
	return input.SourceChannelID
}

func managedBatchRecipient(tx *gorm.DB, input ManagedCreateInput, userID string) (managedCreationRecipient, error) {
	var recipient managedCreationRecipient
	channelID := managedSourceDeliveryChannel(input)
	if input.AssignmentChannelID != "" {
		channelID = input.AssignmentChannelID
	}
	if input.DeliveryGroupID == "" && channelID == "" && input.SourceChannelID == "" {
		selected, err := defaultManagedTarget(tx, input.TenantID, userID, true)
		if err != nil {
			return recipient, err
		}
		if selected.ChannelType == managedDeliveryPersonal {
			channelID = selected.ChannelID
		}
	}
	if input.DeliveryGroupID == "" && channelID != "" {
		target, _, err := resolveManagedWorkDeliveryTarget(tx, input.TenantID, channelID, userID, true)
		if err != nil {
			return recipient, err
		}
		if input.ExpectedAssignmentTargets != nil && input.ExpectedAssignmentTargets[userID] != target {
			return recipient, ErrManagedRecipient
		}
		recipient.AssignmentTarget = &target
		if err := tx.Select("id", "user_id", "zalo_user_id", "name").Where("id = ? AND tenant_id = ?", target.WhitelistID, input.TenantID).
			Take(&recipient.Staff).Error; err != nil {
			return recipient, err
		}
		// Legacy OA fields must never contain a personal-Zalo peer ID or
		// imply that the OA backing the staff identity is the sender.
		if target.ChannelType == managedDeliveryPersonal {
			recipient.Staff.ID, recipient.Staff.ZaloUserID = "", ""
		}
	} else {
		if input.DeliveryGroupID != "" {
			group, err := ManagedWorkGroupDestinationTx(tx, input.TenantID, input.DeliveryGroupID, input.CreatorUserID, userID, "", true)
			if err != nil {
				return recipient, err
			}
			if input.ExpectedDeliveryGroupZaloID != "" && (group.ZaloGroupID != input.ExpectedDeliveryGroupZaloID || group.Channel.ID != input.ExpectedDeliveryGroupOAID) {
				return recipient, ErrManagedGroupDestination
			}
			if input.ExpectedDeliveryGroupAssignees != nil &&
				input.ExpectedDeliveryGroupAssignees[userID] != (ManagedGroupAssignee{WhitelistID: group.WhitelistID, ZaloUserID: group.MentionUserID}) {
				return recipient, ErrManagedRecipient
			}
			if err := tx.Where("tenant_id=? AND id=?", input.TenantID, group.WhitelistID).Take(&recipient.Staff).Error; err != nil {
				return recipient, err
			}
			// Their ID on the group's account, not the one on the channel of
			// the whitelist record.
			recipient.Staff.ZaloUserID = group.MentionUserID
			recipient.GroupAccount = group.Channel.ExternalID
		} else {
			staff, err := managedRecipient(tx, input.TenantID, userID, "", true)
			if err != nil {
				return recipient, err
			}
			recipient.Staff = staff
		}
	}

	if input.ReminderChannelID != "" {
		target, _, err := resolveManagedWorkDeliveryTarget(tx, input.TenantID, input.ReminderChannelID, userID, true)
		if err != nil {
			return recipient, err
		}
		if input.ExpectedReminderTargets != nil && input.ExpectedReminderTargets[userID] != target {
			return recipient, ErrManagedRecipient
		}
		recipient.ReminderTarget = &target
	}
	return recipient, nil
}

func createManagedCard(tx *gorm.DB, input ManagedCreateInput, batch models.InternalWorkBatch, targets managedCreationRecipient) (ManagedWorkView, error) {
	recipient := targets.Staff
	var view ManagedWorkView
	var actor models.User
	if err := tx.Select("id", "name").Where("id = ?", input.CreatorUserID).Take(&actor).Error; err != nil {
		return view, err
	}
	var assignee models.User
	if err := tx.Select("id", "name", "email").Where("id = ?", recipient.UserID).Take(&assignee).Error; err != nil {
		return view, err
	}
	name := strings.TrimSpace(recipient.Name)
	if name == "" {
		name = strings.TrimSpace(assignee.Name)
	}
	if name == "" {
		name = assignee.Email
	}
	work := models.CustomerCase{
		ID: pkg.NewUUID(), TenantID: input.TenantID, CaseKind: Kind, WorkSource: ManagedWorkSource,
		ReceiptCode: caselink.NewReceiptCode(Kind), Title: input.Title, Detail: input.Detail,
		Evidence: clip(input.Evidence, 4000), Images: "[]", Type: "staff_request", Severity: "medium",
		Status: "open", Source: "staff", ReporterName: actor.Name, Private: true,
		AssigneeID: recipient.UserID, AssigneeWhitelistID: recipient.ID, AssigneeZaloID: recipient.ZaloUserID, AssigneeName: name,
		CreatedAt: input.At, UpdatedAt: input.At,
	}
	managed := models.ManagedInternalWork{CaseID: work.ID, TenantID: work.TenantID, BatchID: batch.ID, DeliveryGroupID: input.DeliveryGroupID,
		CreatorUserID: actor.ID, DueAt: batch.DueAt, Version: 1, Position: input.At.UnixMilli(),
		DueSource: input.DueSource, DueLevel: input.DueLevel, DueReason: input.DueReason,
		AssignmentTarget: targets.AssignmentTarget, ReminderTarget: targets.ReminderTarget,
		CreatedAt: input.At, UpdatedAt: input.At}
	if input.DeliveryGroupID != "" {
		var group models.CRMGroup
		if err := tx.Select("channel_id", "zalo_group_id").
			Where("tenant_id = ? AND id = ?", input.TenantID, input.DeliveryGroupID).Take(&group).Error; err != nil {
			return view, err
		}
		managed.DeliveryGroupAccount = targets.GroupAccount
		managed.DeliveryGroupZaloID, managed.DeliveryGroupOAID = strings.TrimSpace(group.ZaloGroupID), group.ChannelID
	}
	if err := tx.Create(&work).Error; err != nil {
		return view, err
	}
	if err := tx.Create(&managed).Error; err != nil {
		return view, err
	}
	if err := saveManagedBatchAttachments(tx, work, batch.ID, input); err != nil {
		return view, err
	}
	if err := addManagedEvent(tx, work, actor.Name, "opened", "Đã giao việc cho "+name, input.At); err != nil {
		return view, err
	}
	if err := createManagedSchedule(tx, work, "assigned", input.At, 0); err != nil {
		return view, err
	}
	if input.RemindAt != nil {
		if err := createManagedSchedule(tx, work, "reminder", *managedUTC(input.RemindAt), input.ReminderEveryMinutes); err != nil {
			return view, err
		}
	}
	return ManagedWorkView{CustomerCase: work, BatchID: batch.ID, CreatorUserID: actor.ID, DueAt: batch.DueAt, DeliveryGroupID: input.DeliveryGroupID,
		DueSource: managed.DueSource, DueLevel: managed.DueLevel, DueReason: managed.DueReason,
		Version: 1, Position: managed.Position, NextReminderAt: managedUTC(input.RemindAt), CanManage: true, CanProgress: true,
		AssignmentChannelID: managedTargetChannelID(managed.AssignmentTarget, managed.DeliveryGroupOAID),
		ReminderChannelID:   managedTargetChannelID(managed.ReminderTarget, ""),
		AttachmentCount:     len(input.Attachments) + len(input.ArchivedFiles)}, nil
}

func managedTargetChannelID(target *models.ManagedWorkDeliveryTarget, fallback string) string {
	if target == nil {
		return fallback
	}
	return target.ChannelID
}

func saveManagedBatchAttachments(tx *gorm.DB, work models.CustomerCase, batchID string, input ManagedCreateInput) error {
	rows := workAttachmentRows(work, input.Attachments, input.At)
	for _, file := range input.ArchivedFiles {
		rows = append(rows, models.InternalWorkAttachment{ID: strings.ReplaceAll(pkg.NewUUID(), "-", ""), TenantID: work.TenantID,
			CaseID: work.ID, Type: file.Type, Name: file.Name, LocalPath: file.LocalPath, CreatedAt: input.At})
	}
	for i := range rows {
		// Sibling cards have different attachment row IDs but share the same
		// original attachment at this position in the confirmed batch.
		digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", batchID, i)))
		rows[i].BatchPartID = fmt.Sprintf("%x", digest[:16])
	}
	return persistWorkAttachmentRows(tx, rows)
}

func createManagedSchedule(tx *gorm.DB, work models.CustomerCase, kind string, at time.Time, interval int) error {
	maxRuns := 1
	if interval != 0 {
		maxRuns = 30
	}
	return tx.Create(&models.InternalWorkReminderSchedule{ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID,
		Kind: kind, NextRunAt: &at, IntervalMinutes: interval, MaxRuns: maxRuns, IsActive: true, Version: 1}).Error
}

func addManagedEvent(tx *gorm.DB, work models.CustomerCase, actor, kind, text string, at time.Time) error {
	return tx.Create(&models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID,
		Actor: "staff", ActorName: actor, Kind: kind, Text: clip(text, 4000), Images: "[]", CreatedAt: at}).Error
}

func loadRepeatedManagedBatch(tx *gorm.DB, batch models.InternalWorkBatch, result *ManagedBatchResult) error {
	result.BatchID, result.Repeated = batch.ID, true
	return managedBoardRows(tx, batch.TenantID).Clauses(clause.Locking{Strength: "SHARE"}).
		Where("m.batch_id = ?", batch.ID).Order("customer_cases.id").Find(&result.Work).Error
}

// ManagedBatchOfMessage returns the batch creatorID created with one chat
// message, marked Repeated, or an empty result when there is none.
func ManagedBatchOfMessage(ctx context.Context, tenantID, creatorID, channelID, messageID string) (ManagedBatchResult, error) {
	var result ManagedBatchResult
	if tenantID == "" || creatorID == "" || channelID == "" || messageID == "" {
		return result, nil
	}
	tx := db.DB.WithContext(ctx)
	var batch models.InternalWorkBatch
	err := tx.Where("tenant_id = ? AND creator_user_id = ? AND source_channel_id = ? AND source_message_id = ?",
		tenantID, creatorID, channelID, messageID).Order("created_at DESC").Take(&batch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	err = loadRepeatedManagedBatch(tx, batch, &result)
	return result, err
}

func managedBoardRows(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Model(&models.CustomerCase{}).
		Select(`customer_cases.*, m.batch_id, m.creator_user_id, m.delivery_group_id, m.eta,
			COALESCE(m.due_at, d.due_at) AS due_at, COALESCE(m.due_source, d.source, '') AS due_source,
			COALESCE(m.due_level, d.level, '') AS due_level, COALESCE(m.due_reason, d.reason, '') AS due_reason,
			COALESCE(JSON_UNQUOTE(JSON_EXTRACT(m.assignment_target, '$.channel_id')), m.delivery_group_oa_id, '') AS assignment_channel_id,
			COALESCE(JSON_UNQUOTE(JSON_EXTRACT(m.reminder_target, '$.channel_id')), '') AS reminder_channel_id,
			COALESCE(m.position, 0) AS position, COALESCE(m.version, 0) AS version,
			(SELECT MIN(s.next_run_at) FROM internal_work_reminder_schedules s WHERE s.tenant_id = customer_cases.tenant_id AND s.case_id = customer_cases.id AND s.kind <> 'assigned' AND s.is_active = 1) AS next_reminder_at,
			(SELECT COUNT(*) FROM internal_work_attachments a WHERE a.tenant_id = customer_cases.tenant_id AND a.case_id = customer_cases.id) AS attachment_count`).
		Joins("LEFT JOIN managed_internal_works m ON m.tenant_id = customer_cases.tenant_id AND m.case_id = customer_cases.id").
		Joins("LEFT JOIN internal_work_deadlines d ON d.tenant_id = customer_cases.tenant_id AND d.case_id = customer_cases.id").
		Where("customer_cases.tenant_id = ? AND customer_cases.case_kind = ?", tenantID, Kind)
}

func scopedManagedBoard(tx *gorm.DB, scope ManagedWorkScope, legacy bool) (*gorm.DB, models.UserTenant, error) {
	actor, err := managedMember(tx, scope.TenantID, scope.UserID, false)
	if err != nil {
		return nil, actor, err
	}
	query := managedBoardRows(tx, scope.TenantID)
	if !legacy {
		query = query.Where("m.case_id IS NOT NULL")
	}
	if scope.Group != nil {
		return scope.Group.only(query), actor, nil
	}
	if !managedAdmin(actor) {
		query = query.Where(`(customer_cases.assignee_id = ? OR m.creator_user_id = ?
			OR (m.case_id IS NOT NULL AND EXISTS (SELECT 1 FROM internal_work_staff_profiles p
			WHERE p.tenant_id = customer_cases.tenant_id AND p.user_id = customer_cases.assignee_id AND p.manager_user_id = ?)))`,
			actor.UserID, actor.UserID, actor.UserID)
	}
	return query, actor, nil
}

func managedWorkFlags(tx *gorm.DB, actor models.UserTenant, items []ManagedWorkView) error {
	var reports []string
	if !managedAdmin(actor) {
		if err := tx.Model(&models.InternalWorkStaffProfile{}).
			Where("tenant_id = ? AND manager_user_id = ?", actor.TenantID, actor.UserID).Pluck("user_id", &reports).Error; err != nil {
			return err
		}
	}
	direct := make(map[string]bool, len(reports))
	for _, id := range reports {
		direct[id] = true
	}
	for i := range items {
		item := &items[i]
		item.CanManage = managedAdmin(actor) || item.Version != 0 && (item.CreatorUserID == actor.UserID || direct[item.AssigneeID])
		item.CanProgress = item.CanManage || item.AssigneeID == actor.UserID
	}
	return nil
}

func ListManagedWork(ctx context.Context, scope ManagedWorkScope) ([]ManagedWorkView, error) {
	tx := db.DB.WithContext(ctx)
	query, actor, err := scopedManagedBoard(tx, scope, true)
	if err != nil {
		return nil, err
	}
	rows := []ManagedWorkView{}
	if err := query.Order("customer_cases.updated_at DESC, customer_cases.id").Limit(500).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, managedWorkFlags(tx, actor, rows)
}

func GetManagedWork(ctx context.Context, scope ManagedWorkScope, caseID string) (ManagedWorkView, error) {
	return getScopedWork(ctx, scope, caseID, false)
}

// getScopedWork reads one card as the board shows it; legacy also finds
// older work without a managed row.
func getScopedWork(ctx context.Context, scope ManagedWorkScope, caseID string, legacy bool) (ManagedWorkView, error) {
	tx := db.DB.WithContext(ctx)
	query, actor, err := scopedManagedBoard(tx, scope, legacy)
	if err != nil {
		return ManagedWorkView{}, err
	}
	rows := make([]ManagedWorkView, 0, 1)
	if err := query.Where("customer_cases.id = ?", caseID).Limit(1).Scan(&rows).Error; err != nil {
		return ManagedWorkView{}, err
	}
	if len(rows) == 0 {
		return ManagedWorkView{}, gorm.ErrRecordNotFound
	}
	if err := managedWorkFlags(tx, actor, rows); err != nil {
		return ManagedWorkView{}, err
	}
	return rows[0], nil
}

// CardStates reads the cards with these IDs as they are now, assigned or
// recorded, by ID. It does not ask who may see them: the caller has shown them
// to the person already.
func CardStates(ctx context.Context, tenantID string, ids []string) (map[string]ManagedWorkView, error) {
	var rows []ManagedWorkView
	if err := managedBoardRows(db.DB.WithContext(ctx), tenantID).Where("customer_cases.id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	cards := make(map[string]ManagedWorkView, len(rows))
	for _, row := range rows {
		cards[row.ID] = row
	}
	return cards, nil
}

func FindManagedWork(ctx context.Context, scope ManagedWorkScope, text string) ([]ManagedWorkView, error) {
	return SearchManagedWork(ctx, scope, ManagedWorkQuery{Text: text})
}

// The kinds of work a search can be narrowed to: assigned by a person, or
// recorded by a bot from a chat.
const (
	WorkAssigned = "assigned"
	WorkRecorded = "recorded"
)

// ManagedWorkQuery narrows a board search. Text matches a work code, batch,
// title, detail or the assignee's name. Without Source both kinds of work are
// found.
type ManagedWorkQuery struct {
	Text         string
	AssigneeName string
	Source       string
	ActiveOnly   bool
	AssigneeID   string
	CreatedBy    string
	Limit        int
}

// SearchManagedWork finds work of the board as the person sees it there,
// assigned work first.
func SearchManagedWork(ctx context.Context, scope ManagedWorkScope, filter ManagedWorkQuery) ([]ManagedWorkView, error) {
	tx := db.DB.WithContext(ctx)
	query, actor, err := scopedManagedBoard(tx, scope, true)
	if err != nil {
		return nil, err
	}
	switch filter.Source {
	case "":
	case WorkAssigned:
		query = query.Where("m.case_id IS NOT NULL")
	case WorkRecorded:
		query = query.Where("m.case_id IS NULL")
	default:
		return nil, ErrManagedInvalid
	}
	text := strings.TrimSpace(filter.Text)
	if utf8.RuneCountInString(text) > 200 {
		return nil, ErrManagedInvalid
	}
	if text != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(text) + "%"
		// A group is not shown the instructions of its work, so a word that is
		// only in them finds nothing there.
		query = query.Where(`(customer_cases.id = ? OR customer_cases.receipt_code = ? OR customer_cases.work_ref = ? OR m.batch_id = ?
			OR customer_cases.title LIKE ? ESCAPE '!' OR (? AND customer_cases.detail LIKE ? ESCAPE '!')
			OR customer_cases.assignee_name LIKE ? ESCAPE '!')`, text, text, text, text, pattern, scope.Group == nil, pattern, pattern)
	}
	if name := strings.TrimSpace(filter.AssigneeName); name != "" {
		if utf8.RuneCountInString(name) > 120 {
			return nil, ErrManagedInvalid
		}
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(name) + "%"
		query = query.Where("customer_cases.assignee_name LIKE ? ESCAPE '!'", pattern)
	}
	if filter.ActiveOnly {
		query = query.Where("customer_cases.status IN ?", []string{"open", "in_progress"})
	}
	if filter.AssigneeID != "" {
		query = query.Where("customer_cases.assignee_id = ?", filter.AssigneeID)
	}
	if filter.CreatedBy != "" {
		query = query.Where("m.creator_user_id = ?", filter.CreatedBy)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows := []ManagedWorkView{}
	// Every message of a customer moves recorded work up; it must not push what
	// a person assigned out of a short list.
	if err := query.Order("m.case_id IS NULL, customer_cases.updated_at DESC, customer_cases.id").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, managedWorkFlags(tx.Session(&gorm.Session{Logger: tx.Logger.LogMode(logger.Silent)}), actor, rows)
}

// LatestManagedDeliveryProblems names, per work item, a message the bot could
// not deliver in its most recent attempt, so a chat status reply can say the
// assignee was not reached.
func LatestManagedDeliveryProblems(ctx context.Context, tenantID string, caseIDs []string) (map[string]string, error) {
	problems := map[string]string{}
	if len(caseIDs) == 0 {
		return problems, nil
	}
	var rows []models.InternalWorkReminderDelivery
	if err := db.DB.WithContext(ctx).Select("case_id", "status", "attachment_name", "created_at").
		Where("tenant_id = ? AND case_id IN ?", tenantID, caseIDs).
		Order("created_at DESC, id DESC").Limit(20 * len(caseIDs)).Find(&rows).Error; err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.AttachmentName != "" || seen[row.CaseID] {
			continue
		}
		seen[row.CaseID] = true
		switch row.Status {
		case "failed":
			problems[row.CaseID] = "chưa gửi được tin cho người nhận"
		case "unconfirmed":
			problems[row.CaseID] = "chưa xác nhận Zalo đã nhận tin"
		}
	}
	return problems, nil
}
