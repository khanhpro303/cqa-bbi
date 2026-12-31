package db

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// ZaloPlace is a Zalo group or person as the account of one channel numbers it.
type ZaloPlace struct{ ChannelID, Number string }

// CompanyZalos are the Zalos that write to the workspace's channels and are no
// customer's: staff, by the Zalo linked there or by their own one, and the other
// accounts of the workspace. Each maps to the CQA user behind it, "" when nobody
// is named. It is engine.IsCompanyZaloSender for every channel at once, for
// lists and reports.
type CompanyZalos map[ZaloPlace]string

// LoadCompanyZalos reads the CompanyZalos of a workspace as they are now.
func LoadCompanyZalos(tx *gorm.DB, tenantID string) (CompanyZalos, error) {
	tx = tx.Session(&gorm.Session{NewDB: true})
	zalos := CompanyZalos{}
	if err := zalos.addStaff(tx, tenantID); err != nil {
		return nil, fmt.Errorf("list staff on Zalo: %w", err)
	}
	if err := zalos.addSiblings(tx, tenantID); err != nil {
		return nil, fmt.Errorf("list the workspace's own Zalo accounts: %w", err)
	}
	if err := zalos.addOwners(tx, tenantID); err != nil {
		return nil, fmt.Errorf("list the owners of Zalo accounts: %w", err)
	}
	return zalos, nil
}

// add keeps what is known first: a staff record says who a Zalo is before the
// owner of its account does.
func (z CompanyZalos) add(channelID, number, userID string) {
	if place := (ZaloPlace{channelID, number}); z[place] == "" {
		z[place] = userID
	}
}

// addStaff adds who ZaloStaffPeers names.
func (z CompanyZalos) addStaff(tx *gorm.DB, tenantID string) error {
	var peers []struct{ ChannelID, PeerID, UserID string }
	if err := tx.Table("(?) AS peer", ZaloStaffPeers(tx, ZaloStaffScope{TenantID: tenantID, OwnZalo: true})).
		Select("COALESCE(peer.channel_id, '') AS channel_id, peer.peer_id, peer.user_id").Find(&peers).Error; err != nil {
		return err
	}
	var accounts []string
	if err := tx.Model(&models.Channel{}).Where("tenant_id = ? AND channel_type = 'zalo_oa'", tenantID).Pluck("id", &accounts).Error; err != nil {
		return err
	}
	for _, peer := range peers {
		if peer.ChannelID != "" {
			z.add(peer.ChannelID, peer.PeerID, peer.UserID)
			continue
		}
		// An older record of an Official Account names none: it counts on each.
		for _, account := range accounts {
			z.add(account, peer.PeerID, peer.UserID)
		}
	}
	return nil
}

// addSiblings adds the accounts of the workspace as the others see them.
func (z CompanyZalos) addSiblings(tx *gorm.DB, tenantID string) error {
	var seen []struct{ ChannelID, SenderID, ID, TenantID, ExternalID, Metadata string }
	if err := tx.Table("personal_zalo_identity_links AS seen").
		Select("seen.channel_id, seen.sender_id, theirs.id, theirs.tenant_id, theirs.external_id, theirs.metadata").
		Joins("JOIN channels AS viewer ON viewer.id = seen.channel_id AND viewer.tenant_id = seen.tenant_id AND viewer.external_id = seen.account_external_id").
		Joins("JOIN channels AS theirs ON theirs.id = seen.target_id AND theirs.tenant_id = seen.tenant_id AND theirs.id <> viewer.id").
		Where("seen.tenant_id = ? AND seen.kind = ? AND seen.sender_id <> ''", tenantID, models.PersonalZaloSiblingIdentity).
		Where("(("+siblingStaffZalo("theirs", "seen")+") OR theirs.id IN (?))", PersonalZaloBotChannels(tx, tenantID).Select("id")).
		Find(&seen).Error; err != nil {
		return err
	}
	theirs := make([]models.Channel, len(seen))
	for i, row := range seen {
		theirs[i] = models.Channel{ID: row.ID, TenantID: row.TenantID, ExternalID: row.ExternalID, Metadata: row.Metadata}
	}
	owners, err := StaffZaloOwners(tx, theirs...)
	if err != nil {
		return err
	}
	for _, row := range seen {
		z.add(row.ChannelID, row.SenderID, owners[row.ID])
	}
	return nil
}

// addOwners adds the accounts a channel has or had, by the owner named there.
func (z CompanyZalos) addOwners(tx *gorm.DB, tenantID string) error {
	var named []models.Channel
	if err := tx.Select("id", "tenant_id", "metadata").
		Where("tenant_id = ? AND JSON_LENGTH(metadata, '$.account_owners') > 0", tenantID).Find(&named).Error; err != nil {
		return err
	}
	for _, ch := range named {
		owners, err := ZaloAccountOwners(tx, ch)
		if err != nil {
			return fmt.Errorf("channel %s: %w", ch.ID, err)
		}
		for account, userID := range owners {
			z.add(ch.ID, account, userID)
		}
	}
	return nil
}

// Has tells whether a Zalo is one of them.
func (z CompanyZalos) Has(channelID, number string) bool {
	_, ours := z[ZaloPlace{channelID, number}]
	return ours
}

// Wrote tells whether a message stored as a customer's came from one of them:
// an imported or synced group keeps everyone but its own account that way.
func (z CompanyZalos) Wrote(channelID string, m models.Message) bool {
	return m.SenderType == "customer" && z.Has(channelID, MessageSender(m))
}

// Places are the pairs of a query on (channel_id, Zalo ID). There is always
// one, so that IN and NOT IN both hold: no channel has the ID "-", while a
// record without a channel or a sender may well be asked about.
func (z CompanyZalos) Places() [][]any {
	places := [][]any{{"-", "-"}}
	for place := range z {
		places = append(places, []any{place.ChannelID, place.Number})
	}
	return places
}

// MessageSender is who wrote a message, by their ID on the channel; "" when it
// is not known. An imported message of personal Zalo keeps it in raw_data.
func MessageSender(m models.Message) string {
	if id := strings.TrimSpace(m.SenderExternalID); id != "" {
		return id
	}
	var raw struct {
		SenderUID string `json:"sender_uid"`
	}
	_ = json.Unmarshal([]byte(m.RawData), &raw)
	return strings.TrimSpace(raw.SenderUID)
}
