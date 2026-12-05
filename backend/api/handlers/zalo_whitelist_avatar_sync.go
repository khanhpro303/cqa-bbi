package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

const zaloWhitelistAvatarInterval = 15 * time.Minute

type zaloWhitelistProfileReader interface {
	FetchUserProfile(context.Context, string) (*channels.ZaloUserProfile, error)
}

// RunZaloWhitelistAvatarSync refreshes linked staff independently of incoming messages.
func RunZaloWhitelistAvatarSync(ctx context.Context, encryptionKey string) {
	ticker := time.NewTicker(zaloWhitelistAvatarInterval)
	defer ticker.Stop()

	openProfileReader := func(channel models.Channel) (zaloWhitelistProfileReader, error) {
		credentials, err := pkg.Decrypt(channel.CredentialsEncrypted, encryptionKey)
		if err != nil {
			return nil, err
		}
		var oaCredentials channels.ZaloOACredentials
		if err := json.Unmarshal(credentials, &oaCredentials); err != nil {
			return nil, err
		}
		return zalotoken.NewAdapter(channel.ID, oaCredentials, encryptionKey), nil
	}
	for ctx.Err() == nil {
		syncZaloWhitelistAvatars(ctx, db.DB, openProfileReader)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func syncZaloWhitelistAvatars(ctx context.Context, database *gorm.DB, openProfileReader func(models.Channel) (zaloWhitelistProfileReader, error)) {
	var activeOAs []models.Channel
	linkedStaff := database.Model(&models.ZaloWhitelist{}).Select("1").
		Where("zalo_whitelist.channel_id = channels.id AND zalo_whitelist.tenant_id = channels.tenant_id").
		Where("status = ? AND zalo_user_id <> ''", "active")
	if err := database.WithContext(ctx).Where("channel_type = ? AND is_active = ? AND EXISTS (?)",
		"zalo_oa", true, linkedStaff).Find(&activeOAs).Error; err != nil {
		log.Printf("[zalo-whitelist-avatar] list OAs: %v", err)
		return
	}

	for _, channel := range activeOAs {
		if ctx.Err() != nil {
			return
		}
		reader, err := openProfileReader(channel)
		if err != nil {
			log.Printf("[zalo-whitelist-avatar] open OA %s: %v", channel.ID, err)
			continue
		}
		changed, err := syncZaloOAStaffAvatars(ctx, database, channel, reader)
		if err != nil {
			log.Printf("[zalo-whitelist-avatar] sync OA %s: %v", channel.ID, err)
		}
		if changed {
			realtime.Publish(ctx, channel.TenantID, realtime.EventZaloWhitelistUpdated)
		}
	}
}

func syncZaloOAStaffAvatars(ctx context.Context, database *gorm.DB, channel models.Channel, reader zaloWhitelistProfileReader) (bool, error) {
	conn := database.WithContext(ctx)
	var staff []models.ZaloWhitelist
	scope := conn.Where("tenant_id = ? AND channel_id = ? AND status = ?", channel.TenantID, channel.ID, "active").
		Session(&gorm.Session{})
	if err := scope.Where("zalo_user_id <> ''").Select("id", "zalo_user_id", "avatar").Order("id").Find(&staff).Error; err != nil {
		return false, err
	}

	changed := false
	for _, employee := range staff {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		profile, err := reader.FetchUserProfile(fetchCtx, strings.TrimSpace(employee.ZaloUserID))
		cancel()
		if channels.IsZaloQuotaError(err) {
			return changed, errors.New("Zalo OA API quota reached")
		}
		if errors.Is(err, channels.ErrZaloReauthRequired) {
			return changed, channels.ErrZaloReauthRequired
		}
		if err != nil || profile == nil {
			continue
		}
		avatar := personalZaloMemberAvatar(profile.Avatar)
		if avatar == "" || avatar == employee.Avatar {
			continue
		}

		// Match the avatar we read so concurrent updates or relinking cannot be overwritten.
		result := scope.Model(&models.ZaloWhitelist{}).
			Where("id = ? AND zalo_user_id = ? AND BINARY COALESCE(avatar, '') = BINARY ?", employee.ID, employee.ZaloUserID, employee.Avatar).
			Where("EXISTS (SELECT 1 FROM channels WHERE id = ? AND tenant_id = ? AND channel_type = ? AND external_id = ? AND is_active = ?)",
				channel.ID, channel.TenantID, "zalo_oa", channel.ExternalID, true).
			UpdateColumn("avatar", avatar)
		if result.Error != nil {
			return changed, result.Error
		}
		changed = changed || result.RowsAffected > 0
	}
	return changed, nil
}
