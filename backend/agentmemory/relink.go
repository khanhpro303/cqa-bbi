package agentmemory

import (
	"context"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// A Zalo staff record can be linked to another app account: the same person
// got a new account or had the wrong one, or somebody else took the Zalo over.
// Only the administrator knows which, and personal memories follow the person.

// taughtOnRecord are the personal memories taught on a Zalo staff record.
func taughtOnRecord(tx *gorm.DB, tenantID, staffID string) *gorm.DB {
	return tx.Model(&models.AgentMemory{}).Where("tenant_id = ? AND scope = ? AND owner_staff_id = ?", tenantID, models.AgentMemoryPersonal, staffID)
}

// TaughtBeforeLink counts the active personal memories taught on staffID by
// somebody who is not known to be userID: what linking the record to userID
// has to settle (Relink).
func TaughtBeforeLink(ctx context.Context, tx *gorm.DB, tenantID, staffID, userID string) (int64, error) {
	var n int64
	err := taughtOnRecord(tx.WithContext(ctx), tenantID, staffID).
		Where("status = ? AND owner_user_id <> ?", models.AgentMemoryActive, userID).Count(&n).Error
	return n, err
}

// Relink settles who owns the personal memories taught on staffID, which was
// linked to previous ("" when to no account) and now is to userID. The same
// person takes them along; otherwise they stay with whoever taught them, and
// userID gets none. They leave the record then, so a later link asks only
// about what was taught since. Call Changed once tx is committed.
func Relink(ctx context.Context, tx *gorm.DB, tenantID, staffID, previous, userID string, samePerson bool) error {
	tx = tx.WithContext(ctx)
	if !samePerson {
		// Taught while the record had no account: by previous before the link,
		// or by nobody known. A manager still finds and archives the latter.
		if err := taughtOnRecord(tx, tenantID, staffID).Where("owner_user_id = ''").
			UpdateColumns(map[string]any{"owner_user_id": previous, "owner_staff_id": ""}).Error; err != nil {
			return err
		}
		return taughtOnRecord(tx, tenantID, staffID).Where("owner_user_id <> ?", userID).UpdateColumn("owner_staff_id", "").Error
	}
	if previous == "" {
		// Unlinked in between: whoever taught last on the record.
		var last []string
		if err := taughtOnRecord(tx, tenantID, staffID).Where("owner_user_id <> '' AND owner_user_id <> ?", userID).
			Order("updated_at DESC").Limit(1).Pluck("owner_user_id", &last).Error; err != nil {
			return err
		}
		if len(last) > 0 {
			previous = last[0]
		}
	}
	return taughtOnRecord(tx, tenantID, staffID).Where("owner_user_id IN ?", []string{"", previous}).
		UpdateColumn("owner_user_id", userID).Error
}

// Changed drops what is cached of a tenant's memories, after a write outside
// this package's own functions.
func Changed(tenantID string) { invalidate(tenantID) }
