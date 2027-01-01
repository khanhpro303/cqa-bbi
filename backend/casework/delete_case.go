package casework

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DeleteCase permanently deletes one case of the requested kind in the tenant.
func DeleteCase(ctx context.Context, tenantID, caseID, kind string) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize deletions in the same tenant. A batch can share archived
		// files across cards, and the last deletion is responsible for cleanup.
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&tenant, "id = ?", tenantID).Error; err != nil {
			return err
		}
		var record models.CustomerCase
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ? AND case_kind = ?", tenantID, caseID, kind).Take(&record).Error; err != nil {
			return err
		}
		if kind == Kind {
			if err := deleteInternalWorkData(tx, tenantID, caseID); err != nil {
				return err
			}
		} else if err := deleteCaseImages(tx, tenantID, caseID); err != nil {
			return err
		}
		for _, model := range []any{&models.InternalWorkBoardRank{}, &models.CustomerCaseEvent{}} {
			if err := tx.Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Delete(model).Error; err != nil {
				return err
			}
		}
		// Keep the audit entry and erase the case title it recorded.
		if err := tx.Model(&models.ActivityLog{}).
			Where("tenant_id = ? AND resource_type = ? AND resource_id = ?", tenantID, "customer_case", caseID).
			Update("detail", "").Error; err != nil {
			return err
		}
		// Foreign keys cascade to case alerts and native-message links.
		return tx.Where("tenant_id = ? AND id = ? AND case_kind = ?", tenantID, caseID, kind).
			Delete(&models.CustomerCase{}).Error
	})
}

func deleteCaseImages(tx *gorm.DB, tenantID, caseID string) error {
	var ids []string
	if err := tx.Model(&models.CustomerCaseImageLink{}).Where("case_id = ?", caseID).Pluck("image_id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	// Claim the same file locks as the image-linking and retention paths.
	var files []models.CustomerImageFile
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND id IN ?", tenantID, ids).Order("id").Find(&files).Error; err != nil {
		return err
	}
	if err := tx.Where("case_id = ?", caseID).Delete(&models.CustomerCaseImageLink{}).Error; err != nil {
		return err
	}
	return tx.Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Where("NOT EXISTS (SELECT 1 FROM customer_case_image_links WHERE image_id = customer_image_files.id)").
		Delete(&models.CustomerImageFile{}).Error
}

func deleteInternalWorkData(tx *gorm.DB, tenantID, caseID string) error {
	var managed models.ManagedInternalWork
	managedErr := tx.Select("batch_id", "delivery_group_id").Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Take(&managed).Error
	if managedErr != nil && !errors.Is(managedErr, gorm.ErrRecordNotFound) {
		return managedErr
	}
	// An archive worker can publish a path while this operation starts. Read
	// with a row lock so we either queue that path or its archive worker sees
	// the deleted attachment and removes the file it just wrote.
	var attachments []models.InternalWorkAttachment
	if err := tx.Select("local_path").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Find(&attachments).Error; err != nil {
		return err
	}
	if err := preserveSharedGroupMediaReceipts(tx, tenantID, caseID, managed); err != nil {
		return err
	}
	for _, model := range []any{&models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{},
		&models.InternalWorkAttachment{}, &models.ManagedInternalWork{}, &models.InternalWorkDeadline{}} {
		if err := tx.Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Delete(model).Error; err != nil {
			return err
		}
	}
	if err := queueUnreferencedWorkFiles(tx, tenantID, attachments); err != nil {
		return err
	}
	if managed.BatchID == "" {
		return nil
	}
	return cleanupDeletedBatchCard(tx, tenantID, managed.BatchID, caseID)
}

// Group media is sent once per batch. Move terminal receipts to a
// surviving assignment in that group so its worker cannot resend the files.
func preserveSharedGroupMediaReceipts(tx *gorm.DB, tenantID, caseID string, managed models.ManagedInternalWork) error {
	if managed.BatchID == "" || managed.DeliveryGroupID == "" {
		return nil
	}
	var sibling models.InternalWorkReminderSchedule
	err := tx.Table("internal_work_reminder_schedules AS s").Select("s.id, s.case_id").
		Joins("JOIN managed_internal_works AS m ON m.tenant_id = s.tenant_id AND m.case_id = s.case_id").
		Where("s.tenant_id = ? AND s.case_id <> ? AND s.kind = ? AND m.batch_id = ? AND m.delivery_group_id = ?",
			tenantID, caseID, "assigned", managed.BatchID, managed.DeliveryGroupID).
		Order("s.case_id").Take(&sibling).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Model(&models.InternalWorkReminderDelivery{}).
		Where("tenant_id = ? AND case_id = ? AND occurrence_key LIKE ? AND status IN ?", tenantID, caseID,
			managed.BatchID+":group-media:%", []string{"sending", "sent", "unconfirmed"}).
		Updates(map[string]any{"schedule_id": sibling.ID, "case_id": sibling.CaseID}).Error
}

func queueUnreferencedWorkFiles(tx *gorm.DB, tenantID string, attachments []models.InternalWorkAttachment) error {
	paths := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment.LocalPath != "" {
			paths = append(paths, attachment.LocalPath)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	var retained []string
	if err := tx.Model(&models.InternalWorkAttachment{}).Where("tenant_id = ? AND local_path IN ?", tenantID, paths).
		Distinct("local_path").Pluck("local_path", &retained).Error; err != nil {
		return err
	}
	queued := make([]models.InternalWorkAttachmentDeletion, 0, len(paths))
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		if !slices.Contains(retained, path) {
			queued = append(queued, models.InternalWorkAttachmentDeletion{
				ID: pkg.NewUUID(), TenantID: tenantID, LocalPath: path, RetryAt: time.Now().UTC(),
			})
		}
	}
	if len(queued) == 0 {
		return nil
	}
	return tx.Create(&queued).Error
}

func cleanupDeletedBatchCard(tx *gorm.DB, tenantID, batchID, caseID string) error {
	var remaining int64
	if err := tx.Model(&models.ManagedInternalWork{}).Where("tenant_id = ? AND batch_id = ?", tenantID, batchID).Count(&remaining).Error; err != nil {
		return err
	}
	if remaining == 0 {
		if err := tx.Where("tenant_id = ? AND batch_id = ?", tenantID, batchID).Delete(&models.InternalWorkManagerReport{}).Error; err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND id = ?", tenantID, batchID).Delete(&models.InternalWorkBatch{}).Error
	}
	var report models.InternalWorkManagerReport
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND batch_id = ? AND kind = ?", tenantID, batchID, ManagedReportProgress).Take(&report).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	changes := DecodeManagedReportChanges(report.Changes)
	before := len(changes)
	changes = slices.DeleteFunc(changes, func(change ManagedReportChange) bool { return change.CaseID == caseID })
	if len(changes) == before {
		return nil
	}
	if len(changes) == 0 {
		return tx.Delete(&report).Error
	}
	encoded, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	return tx.Model(&report).Updates(map[string]any{
		"changes": string(encoded), "version": gorm.Expr("version + 1"),
	}).Error
}
