package opsreport

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// zaloChannelTypes are the channel types whose chats form the Zalo section.
var zaloChannelTypes = []string{"zalo_oa", "personal_zalo_import"}

// maxZaloChats bounds one report; beyond it the busiest chats are kept.
const maxZaloChats = 1000

func chatKey(channelID, externalID string) string { return channelID + "|" + externalID }

// zaloNumber splits the external ID of a conversation into what kind of chat it
// is and the number of its group or person. Only personal Zalo names the kind.
func zaloNumber(externalID string) (kind, number string) {
	if kind, number, ok := strings.Cut(externalID, ":"); ok && (kind == "group" || kind == "user") {
		return kind, number
	}
	return "", externalID
}

// collectZalo gathers every Zalo chat with messages, a chatbot session, a
// complaint case or a confirmed order in [from, to), but for those among
// colleagues. It makes no AI call;
// chats that still need one are marked by needsDigest.
func collectZalo(ctx context.Context, database *gorm.DB, tenantID string, channelIDs []string, from, to time.Time) (ZaloSection, error) {
	database = database.WithContext(ctx)
	section := ZaloSection{Included: true, CustomersOnly: true, Chats: []ZaloChat{}, Channels: []ChannelID{}}
	var channels []models.Channel
	q := database.Where("tenant_id = ? AND channel_type IN ?", tenantID, zaloChannelTypes)
	if len(channelIDs) > 0 {
		q = q.Where("id IN ?", channelIDs)
	}
	if err := q.Order("name ASC").Find(&channels).Error; err != nil {
		return section, err
	}
	if len(channelIDs) == 0 {
		// Every channel means the company's: a staff member's own Zalo is only
		// reported on when it is chosen.
		channels = slices.DeleteFunc(channels, models.Channel.StaffZalo)
	}
	if len(channels) == 0 {
		section.Included = len(channelIDs) == 0
		return section, nil
	}
	ids := make([]string, 0, len(channels))
	names, personal := map[string]string{}, map[string]bool{}
	for _, ch := range channels {
		ids = append(ids, ch.ID)
		names[ch.ID], personal[ch.ID] = ch.Name, ch.ChannelType == "personal_zalo_import"
		section.Channels = append(section.Channels, ChannelID{ID: ch.ID, Name: ch.Name, Type: ch.ChannelType})
	}

	chats := map[string]*ZaloChat{} // by chatKey
	get := func(channelID, externalID string) *ZaloChat {
		key := chatKey(channelID, externalID)
		if c := chats[key]; c != nil {
			return c
		}
		kind, _ := zaloNumber(externalID)
		c := &ZaloChat{ChannelID: channelID, ChannelName: names[channelID], Kind: kind, externalID: externalID,
			OpenIssues: []string{}, ResolvedIssues: []string{}, ChatComplaints: []string{}, Cases: []CaseItem{}, Orders: []OrderItem{}, ChatOrders: []string{}}
		chats[key] = c
		return c
	}
	// A session, a complaint and an order name their group or person by number
	// alone; the conversation of a personal Zalo says which of the two it is.
	about := func(channelID, kind, number string) *ZaloChat {
		if personal[channelID] && kind != "" {
			number = chatmemory.PersonalConversationExternalID(kind, number)
		}
		return get(channelID, number)
	}

	// What colleagues write to each other and to the bots is no chat with a
	// customer. A complaint or an order they recorded from there still is one.
	internal, err := db.LoadInternalChats(database, tenantID)
	if err != nil {
		return section, fmt.Errorf("chats among colleagues: %w", err)
	}

	// 1. Message activity per conversation. Bot replies carry
	// raw_data.cqa_source = chatbot; messages without a cqa_session_id came
	// from outside any chatbot session (sync, personal Zalo, group lines). A
	// synced group keeps the lines of colleagues as the customer's.
	type activity struct {
		ConversationID string
		ChannelID      string
		ExternalID     string
		Customer       int
		Bot            int
		Staff          int
		Outside        int
	}
	const ours = "((c.channel_id, " + db.MessageSenderSQL + ") IN ?)"
	places := internal.Zalos.Places()
	var acts []activity
	if err := database.Table("messages AS m").
		Select(`m.conversation_id AS conversation_id, c.channel_id AS channel_id, c.external_conversation_id AS external_id,
			SUM(CASE WHEN m.sender_type = 'customer' AND NOT `+ours+` THEN 1 ELSE 0 END) AS customer,
			SUM(CASE WHEN m.sender_type <> 'customer' AND JSON_UNQUOTE(JSON_EXTRACT(m.raw_data, '$.cqa_source')) = 'chatbot' THEN 1 ELSE 0 END) AS bot,
			SUM(CASE WHEN (m.sender_type = 'customer' AND `+ours+`)
				OR (m.sender_type <> 'customer' AND COALESCE(JSON_UNQUOTE(JSON_EXTRACT(m.raw_data, '$.cqa_source')), '') <> 'chatbot') THEN 1 ELSE 0 END) AS staff,
			SUM(CASE WHEN JSON_EXTRACT(m.raw_data, '$.cqa_session_id') IS NULL THEN 1 ELSE 0 END) AS outside`, places, places).
		Joins("JOIN conversations AS c ON c.id = m.conversation_id").
		Where("c.tenant_id = ? AND c.channel_id IN ? AND m.tenant_id = ? AND m.sent_at >= ? AND m.sent_at < ?", tenantID, ids, tenantID, from, to).
		Group("m.conversation_id, c.channel_id, c.external_conversation_id").
		Scan(&acts).Error; err != nil {
		return section, fmt.Errorf("message activity: %w", err)
	}
	for _, a := range acts {
		if internal.Conversation(a.ChannelID, a.ExternalID) {
			continue
		}
		c := get(a.ChannelID, a.ExternalID)
		c.ConversationID = a.ConversationID
		c.CustomerMessages, c.BotMessages, c.StaffMessages, c.outside = a.Customer, a.Bot, a.Staff, a.Outside
	}

	// 2. Chatbot sessions active in the day (Insights khách summaries).
	var sessions []models.ChatSession
	if err := database.Where("tenant_id = ? AND channel_id IN ? AND last_activity_at >= ? AND started_at < ?", tenantID, ids, from, to).
		Order("started_at ASC").Find(&sessions).Error; err != nil {
		return section, fmt.Errorf("chat sessions: %w", err)
	}
	var summaries = map[*ZaloChat][]string{}
	for _, s := range sessions {
		if internal.Subject(s.ChannelID, s.SubjectType, s.SubjectID) {
			continue
		}
		c := about(s.ChannelID, s.SubjectType, s.SubjectID)
		if c.ConversationID == "" {
			c.ConversationID = s.ConversationID
		}
		if c.CustomerCode == "" {
			c.CustomerCode = s.CustomerCode
		}
		if c.Name == "" {
			c.Name = s.CustomerName
		}
		c.Kind = s.SubjectType
		if s.Status != "summarized" {
			c.unfinished++
			continue
		}
		c.summarized++
		if t := strings.TrimSpace(s.Summary); t != "" {
			summaries[c] = append(summaries[c], t)
		}
		var issues []struct {
			Type, Severity, Detail string
			NeedsCase              bool `json:"needs_case"`
		}
		_ = json.Unmarshal([]byte(s.Issues), &issues)
		for _, is := range issues {
			if d := strings.TrimSpace(is.Detail); d != "" && !is.NeedsCase {
				// Issues that need a case are listed with the case itself.
				c.OpenIssues = append(c.OpenIssues, d)
			}
		}
		if s.Outcome == "answered" {
			var intents []string
			_ = json.Unmarshal([]byte(s.Intents), &intents)
			if len(intents) > 0 {
				c.ResolvedIssues = append(c.ResolvedIssues, "Đã trả lời: "+strings.Join(intents, ", "))
			}
		}
	}
	for c, list := range summaries {
		c.Summary = strings.Join(list, " ")
		c.SummarySource = "sessions"
	}

	// 3. Complaint cases opened, changed or resolved in the day.
	var cases []models.CustomerCase
	if err := database.Where("tenant_id = ? AND case_kind = ? AND channel_id IN ?", tenantID, customercases.CaseKindComplaint, ids).
		Where("(created_at >= ? AND created_at < ?) OR (updated_at >= ? AND updated_at < ?) OR (resolved_at >= ? AND resolved_at < ?)", from, to, from, to, from, to).
		Order("created_at ASC").Find(&cases).Error; err != nil {
		return section, fmt.Errorf("complaint cases: %w", err)
	}
	for _, cs := range cases {
		if cs.SubjectID == "" {
			continue
		}
		c := about(cs.ChannelID, cs.SubjectType, cs.SubjectID)
		if c.Kind == "" {
			c.Kind = cs.SubjectType
		}
		if c.CustomerCode == "" {
			c.CustomerCode = cs.CustomerCode
		}
		if c.Name == "" {
			c.Name = cs.CustomerName
		}
		c.Cases = append(c.Cases, CaseItem{
			ID: cs.ID, Title: firstNonEmpty(cs.Title, cs.Detail), Type: cs.Type, Severity: cs.Severity, Status: cs.Status,
			Opened:   !cs.CreatedAt.Before(from) && cs.CreatedAt.Before(to),
			Resolved: cs.ResolvedAt != nil && !cs.ResolvedAt.Before(from) && cs.ResolvedAt.Before(to),
		})
	}

	// 4. Orders confirmed in the day: customer confirmations of Cloudify
	// order notices in the group, and orders the bot created on confirmation.
	var confirmations []models.CloudifyOrderConfirmation
	if err := database.Select("id, channel_id, zalo_group_id, group_name, order_code, customer_code, customer_name, confirmed_at").
		Where("tenant_id = ? AND channel_id IN ? AND confirmed_at >= ? AND confirmed_at < ?", tenantID, ids, from, to).
		Order("confirmed_at ASC").Find(&confirmations).Error; err != nil {
		return section, fmt.Errorf("order confirmations: %w", err)
	}
	totals := orderTotals(database, tenantID, confirmations)
	for _, oc := range confirmations {
		c := about(oc.ChannelID, "group", oc.ZaloGroupID)
		c.Kind = "group"
		if c.Name == "" {
			c.Name = oc.GroupName
		}
		if c.CustomerCode == "" {
			c.CustomerCode = oc.CustomerCode
		}
		c.Orders = append(c.Orders, OrderItem{Code: oc.OrderCode, Total: totals[oc.OrderCode], Source: "cloudify_confirmation", ConfirmedAt: *oc.ConfirmedAt})
	}
	var actions []models.OrderAction
	if err := database.Select("id, channel_id, zalo_user_id, zalo_group_id, customer_code, customer_name, order_code, confirmed_at").
		Where("tenant_id = ? AND channel_id IN ? AND kind = ? AND status = ? AND confirmed_at >= ? AND confirmed_at < ?", tenantID, ids, "create", "done", from, to).
		Order("confirmed_at ASC").Find(&actions).Error; err != nil {
		return section, fmt.Errorf("bot orders: %w", err)
	}
	for _, oa := range actions {
		ext, kind := oa.ZaloGroupID, "group"
		if ext == "" {
			ext, kind = oa.ZaloUserID, "user"
		}
		if ext == "" {
			continue
		}
		c := about(oa.ChannelID, kind, ext)
		if c.Kind == "" {
			c.Kind = kind
		}
		if c.CustomerCode == "" {
			c.CustomerCode = oa.CustomerCode
		}
		if c.Name == "" {
			c.Name = oa.CustomerName
		}
		if hasOrder(c.Orders, oa.OrderCode) {
			continue
		}
		c.Orders = append(c.Orders, OrderItem{Code: oa.OrderCode, Total: totals[oa.OrderCode], Source: "bot_order", ConfirmedAt: *oa.ConfirmedAt})
	}

	if err := fillChatNames(database, tenantID, ids, chats); err != nil {
		return section, err
	}
	for _, c := range chats {
		if c.SummarySource == "" {
			c.SummarySource = "none"
		}
		section.Chats = append(section.Chats, *c)
	}
	sortChats(section.Chats)
	if len(section.Chats) > maxZaloChats {
		section.Chats = section.Chats[:maxZaloChats]
	}
	return section, nil
}

// needsDigest: the chat had messages the session summaries do not cover
// (outside any chatbot session, or in a session not summarized yet).
func (c ZaloChat) needsDigest() bool {
	if c.ConversationID == "" || c.CustomerMessages+c.StaffMessages+c.BotMessages == 0 {
		return false
	}
	return c.outside > 0 || c.unfinished > 0 || c.summarized == 0
}

// fillChatNames names chats from CRM groups (name, mã KH) and conversations.
func fillChatNames(database *gorm.DB, tenantID string, channelIDs []string, chats map[string]*ZaloChat) error {
	if len(chats) == 0 {
		return nil
	}
	externalIDs, numbers := make([]string, 0, len(chats)), make([]string, 0, len(chats))
	for _, c := range chats {
		_, number := zaloNumber(c.externalID)
		externalIDs, numbers = append(externalIDs, c.externalID), append(numbers, number)
	}
	var convs []models.Conversation
	if err := database.Select("id, channel_id, external_conversation_id, external_user_id, customer_name, metadata").
		Where("tenant_id = ? AND channel_id IN ? AND external_conversation_id IN ?", tenantID, channelIDs, externalIDs).
		Find(&convs).Error; err != nil {
		return fmt.Errorf("conversations: %w", err)
	}
	for _, conv := range convs {
		c := chats[chatKey(conv.ChannelID, conv.ExternalConversationID)]
		if c == nil {
			continue
		}
		if c.ConversationID == "" {
			c.ConversationID = conv.ID
		}
		if c.Name == "" {
			c.Name = conv.CustomerName
		}
		if c.Kind == "" {
			if conv.ExternalUserID == "" || strings.Contains(conv.Metadata, "zalo_group_id") || strings.Contains(conv.Metadata, `"is_group":true`) {
				c.Kind = "group"
			} else {
				c.Kind = "user"
			}
		}
	}
	// Archived CRM groups keep their name for the report too.
	var groups []models.CRMGroup
	if err := database.Unscoped().Select("id, name, zalo_group_id, customer_code").
		Where("tenant_id = ? AND zalo_group_id IN ?", tenantID, numbers).Find(&groups).Error; err != nil {
		return fmt.Errorf("crm groups: %w", err)
	}
	byGroup := map[string]models.CRMGroup{}
	for _, g := range groups {
		byGroup[g.ZaloGroupID] = g
	}
	for _, c := range chats {
		kind, number := zaloNumber(c.externalID)
		if g, ok := byGroup[number]; ok && kind != "user" {
			c.Kind = "group"
			if strings.TrimSpace(g.Name) != "" {
				c.Name = g.Name
			}
			if c.CustomerCode == "" {
				c.CustomerCode = g.CustomerCode
			}
		}
		if c.Kind == "" {
			c.Kind = "user"
		}
		if strings.TrimSpace(c.Name) == "" {
			c.Name = "Khách " + shortID(number)
		}
	}
	return nil
}

func orderTotals(database *gorm.DB, tenantID string, confirmations []models.CloudifyOrderConfirmation) map[string]float64 {
	out := map[string]float64{}
	codes := []string{}
	for _, c := range confirmations {
		if c.OrderCode != "" {
			codes = append(codes, c.OrderCode)
		}
	}
	if len(codes) == 0 {
		return out
	}
	var rows []models.CloudifyOrderSnapshot
	database.Select("order_code, total").Where("tenant_id = ? AND order_code IN ?", tenantID, codes).Find(&rows)
	for _, r := range rows {
		out[r.OrderCode] = r.Total
	}
	return out
}

// sortChats puts chats needing attention first: open complaint cases, open
// issues, then confirmed orders, then by customer activity.
func sortChats(chats []ZaloChat) {
	weight := func(c ZaloChat) int {
		w := 0
		for _, cs := range c.Cases {
			if cs.Status == "open" || cs.Status == "in_progress" {
				w += 1000
				if cs.Severity == "high" {
					w += 1000
				}
			}
		}
		w += 100 * (len(c.OpenIssues) + len(c.ChatComplaints))
		w += 50 * len(c.Orders)
		return w + c.CustomerMessages
	}
	sort.SliceStable(chats, func(i, j int) bool {
		wi, wj := weight(chats[i]), weight(chats[j])
		if wi != wj {
			return wi > wj
		}
		return chats[i].Name < chats[j].Name
	})
}

func hasOrder(orders []OrderItem, code string) bool {
	if code == "" {
		return false
	}
	for _, o := range orders {
		if o.Code == code {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func shortID(id string) string {
	if len(id) <= 6 {
		return id
	}
	return "…" + id[len(id)-6:]
}

// totalsOf recomputes the section totals after digests.
func totalsOf(chats []ZaloChat, aiSummarized int) ZaloTotals {
	t := ZaloTotals{Chats: len(chats), AISummarized: aiSummarized}
	for _, c := range chats {
		t.CustomerMessages += c.CustomerMessages
		t.StaffMessages += c.StaffMessages
		t.BotMessages += c.BotMessages
		t.OpenIssues += len(c.OpenIssues)
		t.ResolvedIssues += len(c.ResolvedIssues)
		t.OrdersConfirmed += len(c.Orders) + len(c.ChatOrders)
		t.ComplaintsNew += len(c.ChatComplaints)
		for _, cs := range c.Cases {
			if cs.Opened {
				t.ComplaintsNew++
			}
			if cs.Resolved {
				t.ComplaintsDone++
			} else if cs.Status == "open" || cs.Status == "in_progress" {
				t.ComplaintsOpen++
			}
		}
	}
	return t
}
