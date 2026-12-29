package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Who a conversation is with, as CRM knows it: one customer is reached on
// several channels, and their customer code is what the chats have in common.
// CRM links Zalo only (Official Account and personal accounts, groups and
// single people). A Messenger, Instagram or Shopee chat has no code, and none
// is guessed from its name.

// Kinds of conversations. The Messages page and CRM's group directory tell the
// same ones apart.
const (
	kindInternal = "internal" // a staff-only group, or a member of staff
	kindCRM      = "crm"      // a customer CRM has a code for
	kindOther    = "other"    // neither: not sorted in CRM yet, or a channel CRM does not link
)

const (
	personalGroup = "group:"
	personalUser  = "user:"
)

// conversationRef is what a conversation is found in CRM by.
type conversationRef struct {
	ID, ChannelID, ChannelType, ExternalConversationID, ExternalUserID string
	// Account is the Zalo account the channel is signed in to.
	Account string
}

const conversationRefColumns = `conversations.id, conversations.channel_id, channels.channel_type, conversations.external_conversation_id,
	conversations.external_user_id, channels.external_id AS account`

// zalo is the Zalo group or person the conversation is with, as its account
// numbers them; both empty for another channel.
func (r conversationRef) zalo() (group, person string) {
	id := strings.TrimSpace(r.ExternalConversationID)
	switch {
	case id == "":
	case r.ChannelType == "zalo_oa" && id == r.ExternalUserID:
		return "", id
	case r.ChannelType == "zalo_oa":
		return id, ""
	case r.ChannelType == "personal_zalo_import" && strings.HasPrefix(id, personalGroup):
		return strings.TrimPrefix(id, personalGroup), ""
	case r.ChannelType == "personal_zalo_import" && strings.HasPrefix(id, personalUser):
		return "", strings.TrimPrefix(id, personalUser)
	}
	return "", ""
}

// ZaloGroup is the Zalo group of a conversation as its account numbers it, ""
// when it is with one person or on another channel.
func ZaloGroup(c models.Conversation) string {
	group, _ := conversationRef{ChannelType: c.Channel.ChannelType, ExternalConversationID: c.ExternalConversationID, ExternalUserID: c.ExternalUserID}.zalo()
	return group
}

type conversationLink struct {
	Kind  string
	Codes []string
}

// groupPlace is a group as one personal Zalo account numbers it.
type groupPlace struct{ ChannelID, Number string }

// rosterGroups are the groups of the company's personal Zalo channels with the
// ID all accounts share: every account numbers the same group differently.
func rosterGroups(conn *gorm.DB, tenantID string) (map[groupPlace]string, error) {
	var rosters []models.PersonalZaloInternbotRoster
	if err := conn.Joins("JOIN channels ON channels.id = personal_zalo_internbot_rosters.channel_id AND channels.external_id = personal_zalo_internbot_rosters.account_external_id").
		Where("channels.tenant_id = ?", tenantID).Find(&rosters).Error; err != nil {
		return nil, err
	}
	shared := map[groupPlace]string{}
	for _, roster := range rosters {
		var groups []struct {
			ID       string `json:"id"`
			GlobalID string `json:"global_id"`
		}
		if err := json.Unmarshal([]byte(roster.Groups), &groups); err != nil {
			// Its groups are then known by their number, as before a roster is read.
			log.Printf("[mcp] group roster of channel %s: %v", roster.ChannelID, err)
			continue
		}
		for _, group := range groups {
			if group.GlobalID != "" {
				shared[groupPlace{roster.ChannelID, group.ID}] = group.GlobalID
			}
		}
	}
	return shared, nil
}

// linksOf tells who each conversation is with. One that CRM does not know is
// kindOther.
func linksOf(conn *gorm.DB, tenantID string, refs []conversationRef) (map[string]conversationLink, error) {
	out := make(map[string]conversationLink, len(refs))
	var groups, people []string
	for _, ref := range refs {
		out[ref.ID] = conversationLink{Kind: kindOther}
		group, person := ref.zalo()
		if group != "" {
			groups = append(groups, group)
		}
		if person != "" {
			people = append(people, person)
		}
	}
	if len(groups) > 0 {
		if err := groupLinks(conn, tenantID, refs, groups, out); err != nil {
			return nil, err
		}
	}
	if len(people) > 0 {
		if err := personLinks(conn, tenantID, refs, people, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func groupLinks(conn *gorm.DB, tenantID string, refs []conversationRef, numbers []string, out map[string]conversationLink) error {
	shared, err := rosterGroups(conn, tenantID)
	if err != nil {
		return err
	}
	globals := []string{""}
	for _, ref := range refs {
		group, _ := ref.zalo()
		if global := shared[groupPlace{ref.ChannelID, group}]; global != "" {
			globals = append(globals, global)
		}
	}
	for place, global := range shared { // the same groups as other accounts number them
		if slices.Contains(globals, global) {
			numbers = append(numbers, place.Number)
		}
	}
	var known []models.CRMGroup
	if err := conn.Select("id", "channel_id", "zalo_group_id", "zalo_global_id", "customer_code", "bot_internal").
		Where("tenant_id = ? AND zalo_group_id <> ''", tenantID).
		Where("(TRIM(zalo_group_id) IN ? OR (zalo_global_id <> '' AND zalo_global_id IN ?))", numbers, globals).Find(&known).Error; err != nil {
		return err
	}
	for i := range known {
		known[i].ZaloGroupID = strings.TrimSpace(known[i].ZaloGroupID)
		known[i].ZaloGlobalID = cmp.Or(known[i].ZaloGlobalID, shared[groupPlace{known[i].ChannelID, known[i].ZaloGroupID}])
	}
	ids := make([]string, len(known))
	for i, group := range known {
		ids[i] = group.ID
	}
	var rows []models.CRMGroupCustomerCode
	if len(ids) > 0 {
		if err := conn.Where("tenant_id = ? AND group_id IN ?", tenantID, ids).Order("customer_code").Find(&rows).Error; err != nil {
			return err
		}
	}
	codes := map[string][]string{}
	for _, row := range rows {
		codes[row.GroupID] = append(codes[row.GroupID], row.CustomerCode)
	}
	for _, ref := range refs {
		number, _ := ref.zalo()
		if number == "" {
			continue
		}
		global := shared[groupPlace{ref.ChannelID, number}]
		link, internal, outside := conversationLink{Kind: kindOther}, false, false
		for _, group := range known {
			sameNumber := group.ZaloGroupID == number &&
				(group.ChannelID == ref.ChannelID || ref.ChannelType == "personal_zalo_import" && (global == "" || group.ZaloGlobalID == ""))
			if !sameNumber && (global == "" || group.ZaloGlobalID != global) {
				continue
			}
			internal, outside = internal || group.BotInternal, outside || !group.BotInternal
			link.Codes = append(link.Codes, linkedCodes(codes[group.ID], group.CustomerCode)...)
		}
		link.Codes = distinctCodes(link.Codes)
		switch {
		case len(link.Codes) > 0:
			link.Kind = kindCRM
		case internal && !outside: // as in db.CheckInternalZaloGroup
			link.Kind = kindInternal
		}
		out[ref.ID] = link
	}
	return nil
}

// linkedCodes are the codes of the table of codes, or the one kept on the row
// itself from before there was a table.
func linkedCodes(table []string, own string) []string {
	if len(table) == 0 && strings.TrimSpace(own) != "" {
		return []string{own}
	}
	return table
}

func distinctCodes(codes []string) []string {
	var out []string
	for _, code := range codes {
		if code = strings.TrimSpace(code); code != "" && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}

func personLinks(conn *gorm.DB, tenantID string, refs []conversationRef, people []string, out map[string]conversationLink) error {
	// A personal Zalo account knows a person by a number of its own, so a chat
	// with it is linked by the check the person passed in that very chat.
	var checked []models.PersonalZaloIdentityLink
	if err := conn.Where("tenant_id = ? AND sender_id IN ? AND verified_at IS NOT NULL", tenantID, people).Find(&checked).Error; err != nil {
		return err
	}
	targets := []string{}
	for _, link := range checked {
		targets = append(targets, link.TargetID)
	}
	var customers []models.ZaloCustomer
	if err := conn.Select("id", "zalo_user_id", "customer_code").Where("tenant_id = ? AND status = ?", tenantID, "approved").
		Where("zalo_user_id IN ? OR id IN ?", people, append(targets, "")).Find(&customers).Error; err != nil {
		return err
	}
	var staff []models.ZaloWhitelist
	if err := conn.Select("id", "channel_id", "zalo_user_id").Where("tenant_id = ? AND status = ?", tenantID, "active").
		Where("zalo_user_id IN ? OR id IN ?", people, append(targets, "")).Find(&staff).Error; err != nil {
		return err
	}
	ids := []string{""}
	for _, customer := range customers {
		ids = append(ids, customer.ID)
	}
	var rows []models.ZaloCustomerCode
	if err := conn.Where("tenant_id = ? AND zalo_customer_id IN ?", tenantID, ids).Order("is_primary DESC, customer_code").Find(&rows).Error; err != nil {
		return err
	}
	codes := map[string][]string{}
	for _, row := range rows {
		codes[row.ZaloCustomerID] = append(codes[row.ZaloCustomerID], row.CustomerCode)
	}
	for _, ref := range refs {
		_, person := ref.zalo()
		if person == "" {
			continue
		}
		var link conversationLink
		is := func(id, zaloUserID, channelID, kind string) bool {
			if ref.ChannelType == "zalo_oa" {
				return zaloUserID == person && (channelID == "" || channelID == ref.ChannelID)
			}
			return slices.ContainsFunc(checked, func(l models.PersonalZaloIdentityLink) bool {
				return l.TargetID == id && l.Kind == kind && l.ChannelID == ref.ChannelID && l.AccountExternalID == ref.Account && l.SenderID != nil && *l.SenderID == person
			})
		}
		for _, customer := range customers {
			if is(customer.ID, customer.ZaloUserID, "", "customer") {
				link.Codes = append(link.Codes, linkedCodes(codes[customer.ID], customer.CustomerCode)...)
			}
		}
		link.Codes = distinctCodes(link.Codes)
		switch {
		case slices.ContainsFunc(staff, func(s models.ZaloWhitelist) bool { return is(s.ID, s.ZaloUserID, s.ChannelID, "staff") }):
			link = conversationLink{Kind: kindInternal}
		case len(link.Codes) > 0:
			link.Kind = kindCRM
		default:
			link.Kind = kindOther
		}
		out[ref.ID] = link
	}
	return nil
}

// InternalConversations tells which of the conversations are between colleagues.
func InternalConversations(ctx context.Context, tenantID string, ids []string) (map[string]bool, error) {
	links, err := conversationLinks(db.DB.WithContext(ctx), tenantID, ids)
	out := map[string]bool{}
	for id, link := range links {
		out[id] = link.Kind == kindInternal
	}
	return out, err
}

// conversationsOf lists the conversations with the customer of a code, on every
// channel CRM links: the groups that serve the code, and the people who carry
// it. A code is the ERP's own, with or without the name behind it.
func conversationsOf(conn *gorm.DB, tenantID, code string) ([]string, error) {
	short, _, _ := strings.Cut(code, " - ")
	short = strings.ToUpper(strings.TrimSpace(short))
	// "S001" and "S001 - Đen Helmets" are one customer; "S0010" is another.
	const matches = "(UPPER(TRIM(customer_code)) = ? OR UPPER(TRIM(customer_code)) LIKE ? ESCAPE '!')"
	labelled := strings.TrimPrefix(containing(short+" - "), "%")

	var groups []models.CRMGroup
	if err := conn.Select("id", "channel_id", "zalo_group_id", "zalo_global_id").Where("tenant_id = ? AND zalo_group_id <> ''", tenantID).
		Where(conn.Where(matches, short, labelled).Or("id IN (?)", conn.Model(&models.CRMGroupCustomerCode{}).Select("group_id").
			Where("tenant_id = ?", tenantID).Where(matches, short, labelled))).Find(&groups).Error; err != nil {
		return nil, err
	}
	var customers []models.ZaloCustomer
	if err := conn.Select("id", "zalo_user_id").Where("tenant_id = ? AND status = ?", tenantID, "approved").
		Where(conn.Where(matches, short, labelled).Or("id IN (?)", conn.Model(&models.ZaloCustomerCode{}).Select("zalo_customer_id").
			Where("tenant_id = ?", tenantID).Where(matches, short, labelled))).Find(&customers).Error; err != nil {
		return nil, err
	}

	// Where each is found: the channel and the number there.
	shared, err := rosterGroups(conn, tenantID)
	if err != nil {
		return nil, err
	}
	var places [][]any
	globals := map[string]bool{}
	for _, group := range groups {
		number := strings.TrimSpace(group.ZaloGroupID)
		places = append(places, []any{group.ChannelID, number}, []any{group.ChannelID, personalGroup + number})
		globals[cmp.Or(group.ZaloGlobalID, shared[groupPlace{group.ChannelID, number}])] = true
	}
	for place, global := range shared {
		if globals[global] {
			places = append(places, []any{place.ChannelID, personalGroup + place.Number})
		}
	}
	ids, onOA := []string{""}, []string{""}
	for _, customer := range customers {
		ids = append(ids, customer.ID)
		if person := strings.TrimSpace(customer.ZaloUserID); person != "" {
			onOA = append(onOA, person)
		}
	}
	var checked []models.PersonalZaloIdentityLink
	if err := conn.Where("tenant_id = ? AND kind = 'customer' AND target_id IN ? AND verified_at IS NOT NULL AND sender_id IS NOT NULL", tenantID, ids).Find(&checked).Error; err != nil {
		return nil, err
	}
	for _, link := range checked {
		places = append(places, []any{link.ChannelID, personalUser + *link.SenderID})
	}
	places = append(places, []any{"", ""})

	var found []string
	err = conn.Model(&models.Conversation{}).Joins("JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.tenant_id = ?", tenantID).
		Where("((conversations.channel_id, conversations.external_conversation_id) IN ? OR (channels.channel_type = 'zalo_oa' AND conversations.external_user_id = conversations.external_conversation_id AND conversations.external_conversation_id IN ?))", places, onOA).
		Limit(200).Pluck("conversations.id", &found).Error
	return found, err
}

// newestOf reads the latest messages of a conversation, oldest first.
func newestOf(conn *gorm.DB, tenantID, conversationID string, n int) ([]message, error) {
	rows := []message{}
	err := conn.Model(&models.Message{}).Select(messageColumns).
		Where("tenant_id = ? AND conversation_id = ? AND sender_type <> 'system'", tenantID, conversationID).
		Order("sent_at DESC, id DESC").Limit(n).Scan(&rows).Error
	slices.Reverse(rows)
	for i := range rows {
		rows[i].ready(previewRunes)
	}
	return rows, err
}
