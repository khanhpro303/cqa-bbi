package db

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	personalZaloGroup = "group:"
	personalZaloUser  = "user:"
)

// ZaloGroupRecord is a group of CRM with every customer code it has.
type ZaloGroupRecord struct {
	models.CRMGroup
	Codes []string
}

// ZaloGroups finds the CRM records of a Zalo group. Every personal account
// numbers the same group differently; Shared has the ID all accounts share.
type ZaloGroups struct {
	Shared  map[ZaloPlace]string
	records []ZaloGroupRecord
}

// LoadZaloGroups reads the groups of a workspace that CRM knows.
func LoadZaloGroups(tx *gorm.DB, tenantID string) (ZaloGroups, error) {
	tx = tx.Session(&gorm.Session{NewDB: true})
	shared, err := SharedZaloGroups(tx, tenantID)
	if err != nil {
		return ZaloGroups{}, err
	}
	var groups []models.CRMGroup
	if err := tx.Select("id", "channel_id", "zalo_group_id", "zalo_global_id", "customer_code", "bot_internal").
		Where("tenant_id = ? AND zalo_group_id <> ''", tenantID).Order("id").Find(&groups).Error; err != nil {
		return ZaloGroups{}, fmt.Errorf("list CRM groups: %w", err)
	}
	var rows []models.CRMGroupCustomerCode
	if err := tx.Select("group_id", "customer_code").Where("tenant_id = ?", tenantID).Order("customer_code").Find(&rows).Error; err != nil {
		return ZaloGroups{}, fmt.Errorf("list the customer codes of CRM groups: %w", err)
	}
	codes := map[string][]string{}
	for _, row := range rows {
		codes[row.GroupID] = append(codes[row.GroupID], row.CustomerCode)
	}
	records := make([]ZaloGroupRecord, len(groups))
	for i, group := range groups {
		group.ZaloGroupID = strings.TrimSpace(group.ZaloGroupID)
		group.ZaloGlobalID = cmp.Or(group.ZaloGlobalID, shared[ZaloPlace{group.ChannelID, group.ZaloGroupID}])
		// The code on the row itself is from before there was a table of codes.
		if own := strings.TrimSpace(group.CustomerCode); own != "" && len(codes[group.ID]) == 0 {
			codes[group.ID] = []string{own}
		}
		records[i] = ZaloGroupRecord{group, codes[group.ID]}
	}
	return ZaloGroups{Shared: shared, records: records}, nil
}

// SharedZaloGroups are the groups of the workspace's personal Zalo channels with
// the ID all accounts share.
func SharedZaloGroups(tx *gorm.DB, tenantID string) (map[ZaloPlace]string, error) {
	var rosters []models.PersonalZaloInternbotRoster
	if err := tx.Joins("JOIN channels ON channels.id = personal_zalo_internbot_rosters.channel_id AND channels.external_id = personal_zalo_internbot_rosters.account_external_id").
		Where("channels.tenant_id = ?", tenantID).Find(&rosters).Error; err != nil {
		return nil, fmt.Errorf("list group rosters: %w", err)
	}
	shared := map[ZaloPlace]string{}
	for _, roster := range rosters {
		var groups []struct {
			ID       string `json:"id"`
			GlobalID string `json:"global_id"`
		}
		if err := json.Unmarshal([]byte(roster.Groups), &groups); err != nil {
			// Its groups are then known by their number, as before a roster is read.
			log.Printf("[db] group roster of channel %s: %v", roster.ChannelID, err)
			continue
		}
		for _, group := range groups {
			if group.GlobalID != "" {
				shared[ZaloPlace{roster.ChannelID, group.ID}] = group.GlobalID
			}
		}
	}
	return shared, nil
}

// Of are the records of the group at a place; personal tells a personal Zalo
// account from an Official Account. A number alone counts for a group whose
// shared ID is not known yet.
func (g ZaloGroups) Of(place ZaloPlace, personal bool) []ZaloGroupRecord {
	global := g.Shared[place]
	var found []ZaloGroupRecord
	for _, record := range g.records {
		sameNumber := record.ZaloGroupID == place.Number &&
			(record.ChannelID == place.ChannelID || personal && (global == "" || record.ZaloGlobalID == ""))
		if sameNumber || global != "" && record.ZaloGlobalID == global {
			found = append(found, record)
		}
	}
	return found
}

// InternalChats tells the chats among colleagues from those with customers: the
// ones with a Zalo that writes for us (CompanyZalos), and staff-only groups.
// Somebody who is staff and customer is staff, as they are for the bots. A chat
// outside Zalo is always with a customer.
type InternalChats struct {
	Zalos    CompanyZalos
	Groups   ZaloGroups
	personal map[string]bool // the channels on a personal Zalo
}

// LoadInternalChats reads what CRM and the staff list say now.
func LoadInternalChats(tx *gorm.DB, tenantID string) (InternalChats, error) {
	tx = tx.Session(&gorm.Session{NewDB: true})
	zalos, err := LoadCompanyZalos(tx, tenantID)
	if err != nil {
		return InternalChats{}, err
	}
	groups, err := LoadZaloGroups(tx, tenantID)
	if err != nil {
		return InternalChats{}, err
	}
	var ids []string
	if err := tx.Model(&models.Channel{}).Where("tenant_id = ? AND channel_type = 'personal_zalo_import'", tenantID).Pluck("id", &ids).Error; err != nil {
		return InternalChats{}, fmt.Errorf("list personal Zalo channels: %w", err)
	}
	personal := make(map[string]bool, len(ids))
	for _, id := range ids {
		personal[id] = true
	}
	return InternalChats{zalos, groups, personal}, nil
}

// Group tells whether a group is staff-only: CRM says so, and no record of it
// is a customer's, as in CheckInternalZaloGroup.
func (c InternalChats) Group(channelID, number string) bool {
	records := c.Groups.Of(ZaloPlace{channelID, number}, c.personal[channelID])
	return len(records) > 0 && !slices.ContainsFunc(records, func(r ZaloGroupRecord) bool { return !r.BotInternal || len(r.Codes) > 0 })
}

// Conversation tells it of a conversation by its external ID.
func (c InternalChats) Conversation(channelID, externalID string) bool {
	if !c.personal[channelID] {
		return c.Zalos.Has(channelID, externalID) || c.Group(channelID, externalID)
	}
	if number, ok := strings.CutPrefix(externalID, personalZaloUser); ok {
		return c.Zalos.Has(channelID, number)
	}
	number, ok := cutPersonalGroup(externalID)
	return ok && c.Group(channelID, number)
}

// cutPersonalGroup is the number of a group as the conversations of a personal
// Zalo name it.
func cutPersonalGroup(externalID string) (number string, ok bool) {
	return strings.CutPrefix(externalID, personalZaloGroup)
}

// Subject tells it of a chat with one person or in a group, by their own ID:
// what a chat session or a case is about.
func (c InternalChats) Subject(channelID, kind, id string) bool {
	if kind == "group" {
		return c.Group(channelID, id)
	}
	return c.Zalos.Has(channelID, id)
}

// InternalConversations lists the conversations among colleagues, for reports
// about customers to leave out (WithCustomers).
func InternalConversations(tx *gorm.DB, tenantID string) ([]string, error) {
	chats, err := LoadInternalChats(tx, tenantID)
	if err != nil {
		return nil, err
	}
	return chats.Conversations(tx, tenantID)
}

// SessionsWithCustomers keeps, of a query on chat_sessions, what a bot talked
// about with customers: not a chat of staff with a bot of theirs, nor one in an
// internal group.
func SessionsWithCustomers(query *gorm.DB, tenantID string) (*gorm.DB, error) {
	chats, err := LoadInternalChats(query, tenantID)
	if err != nil {
		return query, err
	}
	internal, err := chats.Conversations(query, tenantID)
	if err != nil {
		return query, err
	}
	return query.Where("chat_sessions.agent_type <> 'private' AND COALESCE(chat_sessions.conversation_id, '') NOT IN ?", append(internal, "-")), nil
}

// Conversations is InternalConversations of chats that are read already.
func (c InternalChats) Conversations(tx *gorm.DB, tenantID string) ([]string, error) {
	tx = tx.Session(&gorm.Session{NewDB: true})
	// Those that can be internal, found by the index on both columns.
	places := c.Zalos.Places()
	for place := range c.Zalos {
		places = append(places, []any{place.ChannelID, personalZaloUser + place.Number})
	}
	globals := map[string]bool{}
	for _, record := range c.Groups.records {
		if record.BotInternal {
			places = append(places, []any{record.ChannelID, record.ZaloGroupID})
			for channelID := range c.personal {
				places = append(places, []any{channelID, personalZaloGroup + record.ZaloGroupID})
			}
			globals[record.ZaloGlobalID] = record.ZaloGlobalID != ""
		}
	}
	for place, global := range c.Groups.Shared { // the same groups as other accounts number them
		if globals[global] {
			places = append(places, []any{place.ChannelID, personalZaloGroup + place.Number})
		}
	}
	var found []models.Conversation
	if err := tx.Select("id", "channel_id", "external_conversation_id").
		Where("tenant_id = ? AND (channel_id, external_conversation_id) IN ?", tenantID, places).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("list conversations among colleagues: %w", err)
	}
	var internal []string
	for _, conversation := range found {
		if c.Conversation(conversation.ChannelID, conversation.ExternalConversationID) {
			internal = append(internal, conversation.ID)
		}
	}
	return internal, nil
}

// WithCustomers leaves the conversations among colleagues (internal, as
// InternalConversations lists them) out of a query; column is its conversation.
func WithCustomers(query *gorm.DB, column string, internal []string) *gorm.DB {
	if len(internal) == 0 {
		return query
	}
	return query.Where(column+" NOT IN ?", internal)
}
