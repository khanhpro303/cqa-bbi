package db

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// LogActivity records a system activity for audit trail.
func LogActivity(tenantID, userID, userEmail, action, resourceType, resourceID, detail, errMsg, ip string) {
	log := models.ActivityLog{
		ID:           uuid.New().String(),
		TenantID:     tenantID,
		UserID:       userID,
		UserEmail:    userEmail,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Detail:       detail,
		ErrorMessage: errMsg,
		IPAddress:    ip,
		CreatedAt:    time.Now(),
	}
	DB.Create(&log)
}

// ActivityUse is how often people did one thing in the app, and on how many
// things, days and hours of the day. It names nobody: it is there to see work
// that is repeated by hand, not who did how much.
type ActivityUse struct {
	Action string    `json:"action"`
	Times  int64     `json:"times"`
	People int64     `json:"people"`
	Days   int64     `json:"days"`
	Things int64     `json:"things"`
	LastAt time.Time `json:"last_at"`
}

// ActivityThing is one thing an action was done to. Hours is the span of the
// day it was done in, in the zone asked for.
type ActivityThing struct {
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Times        int64     `json:"times"`
	People       int64     `json:"people"`
	Days         int64     `json:"days"`
	FromHour     int       `json:"from_hour"`
	ToHour       int       `json:"to_hour"`
	LastAt       time.Time `json:"last_at"`
}

const activityListed = 100

// activityOf are the log lines people made, not the app by itself. Only what
// was done and to what: details, addresses and mails stay in the log.
func activityOf(tx *gorm.DB, tenantID string, since time.Time) *gorm.DB {
	return tx.Model(&models.ActivityLog{}).Where("tenant_id = ? AND created_at >= ? AND COALESCE(user_id, '') <> ''", tenantID, since)
}

// ActivityUses lists what people did since a time, the most often done first.
// action narrows it to one, or to those that begin with it.
func ActivityUses(tx *gorm.DB, tenantID, action string, since time.Time, zone *time.Location) ([]ActivityUse, error) {
	query := activityOf(tx, tenantID, since)
	if action != "" {
		query = query.Where("LEFT(action, ?) = ?", len([]rune(action)), action)
	}
	uses := []ActivityUse{}
	err := query.Select(`action, COUNT(*) AS times, COUNT(DISTINCT user_id) AS people, COUNT(DISTINCT DATE(created_at + INTERVAL ? SECOND)) AS days,
		COUNT(DISTINCT resource_type, resource_id) AS things, MAX(created_at) AS last_at`, zoneShift(zone)).
		Group("action").Order("times DESC, action").Limit(activityListed).Scan(&uses).Error
	return uses, err
}

// ActivityThings lists what one action was done to since a time. What people did
// about themselves, such as signing in, has nothing to list: the thing would say
// who did it.
func ActivityThings(tx *gorm.DB, tenantID, action string, since time.Time, zone *time.Location) ([]ActivityThing, error) {
	things, shift := []ActivityThing{}, zoneShift(zone)
	err := activityOf(tx, tenantID, since).Where("action = ? AND COALESCE(resource_id, '') <> user_id", action).
		Select(`COALESCE(resource_type, '') AS resource_type, COALESCE(resource_id, '') AS resource_id, COUNT(*) AS times, COUNT(DISTINCT user_id) AS people,
			COUNT(DISTINCT DATE(created_at + INTERVAL ? SECOND)) AS days, MIN(HOUR(created_at + INTERVAL ? SECOND)) AS from_hour,
			MAX(HOUR(created_at + INTERVAL ? SECOND)) AS to_hour, MAX(created_at) AS last_at`, shift, shift, shift).
		Group("COALESCE(resource_type, ''), COALESCE(resource_id, '')").Order("times DESC, resource_id").Limit(activityListed).Scan(&things).Error
	return things, err
}

// zoneShift is how far a zone is from the times as they are stored.
func zoneShift(zone *time.Location) int {
	_, shift := time.Now().In(zone).Zone()
	return shift
}
