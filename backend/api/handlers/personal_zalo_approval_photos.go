package handlers

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/sync/errgroup"
)

// personalZaloApprovalPhotoBudget bounds how long the approval list waits for
// photos. An admin decides on the list, so it must show even when Zalo is slow.
const personalZaloApprovalPhotoBudget = 5 * time.Second

type personalZaloApprovalItem struct {
	models.PersonalZaloThreadApproval
	Avatar string `json:"avatar,omitempty"`
}

// personalZaloApprovalPhotos finds the Zalo photo of the people and groups in
// one page of the approval list. The gateway is asked first; a photo CRM saved
// earlier covers a person it cannot describe now. Photos are only shown: a
// thread without one is listed all the same.
func personalZaloApprovalPhotos(ctx context.Context, channel models.Channel, items []models.PersonalZaloThreadApproval) map[personalZaloRosterEntryKey]string {
	photos := make(map[personalZaloRosterEntryKey]string, len(items))
	var people, groups []string
	for _, item := range items {
		if item.ThreadType == personalZaloThreadUser {
			people = append(people, item.ThreadID)
		} else {
			groups = append(groups, item.ThreadID)
		}
	}
	keep := func(threadType, id, avatar string) {
		if avatar = personalZaloMemberAvatar(avatar); avatar != "" {
			photos[personalZaloRosterEntryKey{threadType, id}] = avatar
		}
	}

	if len(people) > 0 {
		var saved []models.CRMGroupZaloMember
		if err := db.DB.WithContext(ctx).Select("sender_id", "avatar").
			Where("channel_id = ? AND account_external_id = ? AND sender_id IN ? AND avatar <> ''", channel.ID, channel.ExternalID, people).
			Find(&saved).Error; err != nil {
			log.Printf("[personal-zalo] saved approval photos of channel %s: %v", channel.ID, err)
		}
		for _, person := range saved {
			keep(personalZaloThreadUser, person.SenderID, person.Avatar)
		}
	}

	cfg, err := config.Load()
	if err != nil || cfg.PersonalZaloGatewayBaseURL == "" || len(items) == 0 || !personalZaloUIDPattern.MatchString(channel.ExternalID) {
		return photos
	}
	ctx, cancel := context.WithTimeout(ctx, personalZaloApprovalPhotoBudget)
	defer cancel()

	var profiles []personalZaloProfile
	groupPhotos := make(map[string]string, len(groups))
	var reads errgroup.Group
	if len(people) > 0 {
		reads.Go(func() error {
			accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
			if err != nil {
				log.Printf("[personal-zalo] list accounts for approval photos: %v", personalZaloGatewayErrorCause(err))
				return nil
			}
			account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
			if account == nil || account.ID == "" || account.ZaloUID != channel.ExternalID {
				return nil
			}
			for batch := range slices.Chunk(people, crmZaloProfileBatch) {
				found, err := readPersonalZaloProfiles(ctx, cfg.PersonalZaloGatewayBaseURL, account.ID, channel.ExternalID, batch)
				if err != nil {
					log.Printf("[personal-zalo] read approval photos of channel %s: %v", channel.ID, personalZaloGatewayErrorCause(err))
					return nil
				}
				profiles = append(profiles, found...)
			}
			return nil
		})
	}
	if len(groups) > 0 {
		reads.Go(func() error {
			// The CRM member count read, which also carries each group's photo.
			for batch := range slices.Chunk(groups, personalZaloCRMMemberBatch) {
				wanted := make([]personalZaloCRMMemberGroup, len(batch))
				for i, id := range batch {
					wanted[i] = personalZaloCRMMemberGroup{ID: id, ZaloGroupID: id, ChannelID: channel.ID, AccountExternalID: channel.ExternalID}
				}
				for id, snapshot := range loadPersonalZaloCRMMemberSnapshots(ctx, cfg.PersonalZaloGatewayBaseURL, channel.TenantID, wanted, "") {
					groupPhotos[id] = snapshot.Avatar
				}
			}
			return nil
		})
	}
	_ = reads.Wait()
	for _, profile := range profiles {
		if slices.Contains(people, profile.ID) {
			keep(personalZaloThreadUser, profile.ID, profile.Avatar)
		}
	}
	for id, avatar := range groupPhotos {
		keep(personalZaloThreadGroup, id, avatar)
	}
	return photos
}
