package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var (
	errFollowUpAlreadyDelivered = errors.New("follow-up already sent or possibly sent to this destination")
	errFollowUpTransportBusy    = errors.New("follow-up transport is owned by another delivery")
)

// PersonalNoticeDeliveryUncertain marks an ambiguous gateway response while
// leaving the underlying error available to senders using the shared gateway.
type PersonalNoticeDeliveryUncertain struct {
	Err error
}

func (e *PersonalNoticeDeliveryUncertain) Error() string { return e.Err.Error() }
func (e *PersonalNoticeDeliveryUncertain) Unwrap() error { return e.Err }

func followUpJobVersion(db *gorm.DB, job models.CampaignFollowUpDelivery) *gorm.DB {
	query := db.Model(&models.CampaignFollowUpDelivery{}).
		Where("id = ? AND tenant_id = ? AND status = ? AND event_id = ? AND due_at = ?", job.ID, job.TenantID, job.Status, job.EventID, job.DueAt)
	if job.ClaimedAt != nil {
		query = query.Where("claimed_at = ?", *job.ClaimedAt)
	}
	return query
}

// reserveFollowUpTransport reserves the real endpoint before a provider call.
// CRM group IDs can alias the same thread. Several distinct customer groups
// can also resolve to one Internbot supervisor thread.
func (r *FollowUpRunner) reserveFollowUpTransport(ctx context.Context, job models.CampaignFollowUpDelivery, destination string) (string, error) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{
		"crm-follow-up", job.TenantID, job.CampaignID, strings.ToUpper(strings.TrimSpace(job.OrderCode)), destination,
	}, "\x00"))))
	query := r.db.WithContext(ctx)
	claim := followUpJobVersion(query, job).Where("transport_key IS NULL").Update("transport_key", key)
	if claim.Error == nil {
		if claim.RowsAffected == 1 {
			return key, nil
		}
		return "", errFollowUpTransportBusy
	}
	var duplicate *mysql.MySQLError
	if !errors.Is(claim.Error, gorm.ErrDuplicatedKey) && (!errors.As(claim.Error, &duplicate) || duplicate.Number != 1062) {
		return "", claim.Error
	}
	var owner models.CampaignFollowUpDelivery
	err := query.Select("status").Where("transport_key = ?", key).Take(&owner).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	switch owner.Status {
	case followUpSent, followUpDrafted, followUpUnknown:
		return "", errFollowUpAlreadyDelivered
	default:
		return "", errFollowUpTransportBusy
	}
}
