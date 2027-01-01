package salesmissions

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// Opening: the bot writes to the customer first when a mission starts
// ("Bot nhắn chào hàng trước"), instead of waiting for the customer to
// write. Contacts lists the chats where the customer can be reached,
// writeOpening asks the AI for the first message (AI Engine prompt
// sales_mission_opening; the floor price is never in its input) and
// SendOpening delivers it and keeps it on the mission, so the agent reads
// what it said (Brief) when the customer answers.

// Contact kinds.
const (
	ContactOA       = "oa"       // the customer's 1:1 chat with a Zalo OA
	ContactPersonal = "personal" // a 1:1 chat with a personal Zalo account
	ContactGroup    = "group"    // a Zalo group of a CRM group with the customer's code
)

// Opening statuses (SalesMission.OpeningStatus).
const (
	OpeningSending   = "sending"
	OpeningSent      = "sent"
	OpeningFailed    = "failed"
	OpeningNoContact = "no_contact"
	// OpeningWaiting: the chat is busy (the customer or staff wrote in the
	// last minutes); the opening is tried again later.
	OpeningWaiting = "waiting"
	// OpeningSkipped: the customer wrote first and the bot is already
	// selling, so no opening is needed.
	OpeningSkipped = "skipped"
)

// An automatic opening never cuts into a live chat: it waits until nobody
// has written for QuietGap, and gives up after OpeningMaxWait.
const (
	QuietGap       = 15 * time.Minute
	OpeningMaxWait = 2 * time.Hour
)

// EventOpening is the opening message on the mission's history.
const EventOpening = "opening"

// OAConsultWindow is how long after a user's last interaction Zalo lets an
// OA's API send them a consultation (tư vấn) message.
const OAConsultWindow = 7 * 24 * time.Hour

// openingStale: a "sending" left by a crash may be retried after this.
const openingStale = 5 * time.Minute

// ErrNoContact: the customer has no chat the bot can write in.
var ErrNoContact = errors.New("no reachable chat for the customer")

// ErrOpeningWaiting: the chat is busy; the opening waits.
var ErrOpeningWaiting = errors.New("chat busy: opening waits")

// errHeldByMemory: what staff taught the AI speaks against the opening.
var errHeldByMemory = errors.New("opening held by the memory guard")

// Contact is one chat where the bot could write to a customer first.
type Contact struct {
	// Key names the chat without its Zalo ids: kind:<our row id>.
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ChannelType string `json:"channel_type"`
	// Name is the customer's name in that chat, or the group's.
	Name string `json:"name"`
	// LastCustomerAt is the customer's last message there (nil: unknown).
	LastCustomerAt *time.Time `json:"last_customer_at"`
	Usable         bool       `json:"usable"`
	// Reason says why the bot cannot write there.
	Reason string `json:"reason,omitempty"`

	channel  models.Channel
	threadID string // OA: user or group id; personal Zalo: uid or group id
	convExt  string // the conversation's external id in our tables
	lastAny  *time.Time
}

// busy: someone (customer, staff or bot) wrote in the chat within QuietGap.
func (c Contact) busy(at time.Time) bool {
	return c.lastAny != nil && at.Sub(*c.lastAny) < QuietGap
}

// Label is how the chat is named on the mission ("Zalo OA BBI · chat riêng").
func (c Contact) Label() string {
	where := "chat riêng"
	if c.Kind == ContactGroup {
		where = "nhóm " + c.Name
	}
	kind := "Zalo OA"
	if c.channel.ChannelType == "personal_zalo_import" || c.Kind == ContactPersonal {
		kind = "Zalo cá nhân"
	}
	return strings.TrimSpace(kind + " " + c.ChannelName + " · " + where)
}

// Contacts lists where the bot can reach the customer with this code: the
// customer's 1:1 chats with a Zalo OA (only within Zalo's 7 days), the
// verified 1:1 chats with personal Zalo accounts, and the Zalo groups of CRM
// groups serving the code (never the mission's internal alert group), as
// far as scope (ScopeAll, ScopePrivate, ScopeGroup) allows. Reachable chats
// come first, the one the customer wrote in last on top.
func Contacts(ctx context.Context, tenantID, code, alertGroupID, scope string) ([]Contact, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if tenantID == "" || code == "" {
		return nil, nil
	}
	var chs []models.Channel
	if err := conn(ctx).Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", tenantID, true, []string{"zalo_oa", "personal_zalo_import"}).
		Find(&chs).Error; err != nil {
		return nil, err
	}
	channels := map[string]models.Channel{}
	for _, ch := range chs {
		if !ch.StaffZalo() { // the bot does not write as a staff member
			channels[ch.ID] = ch
		}
	}
	if len(channels) == 0 {
		return nil, nil
	}

	var customers []models.ZaloCustomer
	codes := conn(ctx).Model(&models.ZaloCustomerCode{}).Select("zalo_customer_id").Where("tenant_id = ? AND UPPER(customer_code) = ?", tenantID, code)
	if err := conn(ctx).Select("id", "zalo_user_id", "name").Where("tenant_id = ? AND status = ?", tenantID, "approved").
		Where("UPPER(customer_code) = ? OR id IN (?)", code, codes).Find(&customers).Error; err != nil {
		return nil, err
	}
	var out []Contact
	ids, userIDs := []string{}, []string{}
	names := map[string]string{}
	for _, c := range customers {
		ids = append(ids, c.ID)
		names[c.ID] = c.Name
		if u := strings.TrimSpace(c.ZaloUserID); u != "" {
			userIDs = append(userIDs, u)
		}
	}

	private, group := ScopeAllows(scope, false), ScopeAllows(scope, true)
	// 1:1 chats with a Zalo OA: the conversation key is the user id.
	if private && len(userIDs) > 0 {
		var convs []models.Conversation
		if err := conn(ctx).Select("id", "channel_id", "external_conversation_id", "customer_name").
			Where("tenant_id = ? AND external_user_id IN ? AND external_conversation_id = external_user_id", tenantID, userIDs).
			Find(&convs).Error; err != nil {
			return nil, err
		}
		for _, cv := range convs {
			ch, ok := channels[cv.ChannelID]
			if !ok || ch.ChannelType != "zalo_oa" {
				continue
			}
			out = append(out, Contact{Key: ContactOA + ":" + cv.ID, Kind: ContactOA, ChannelID: ch.ID, ChannelName: ch.Name, ChannelType: ch.ChannelType,
				Name: cv.CustomerName, channel: ch, threadID: cv.ExternalConversationID, convExt: cv.ExternalConversationID})
		}
	}

	// 1:1 chats with a personal Zalo account the customer verified in.
	if private && len(ids) > 0 {
		var links []models.PersonalZaloIdentityLink
		if err := conn(ctx).Where("tenant_id = ? AND kind = ? AND target_id IN ? AND verified_at IS NOT NULL AND sender_id IS NOT NULL", tenantID, "customer", ids).
			Find(&links).Error; err != nil {
			return nil, err
		}
		for _, l := range links {
			ch, ok := channels[l.ChannelID]
			if !ok || ch.ChannelType != "personal_zalo_import" || ch.ExternalID != l.AccountExternalID || l.SenderID == nil || *l.SenderID == "" {
				continue
			}
			out = append(out, Contact{Key: ContactPersonal + ":" + l.ID, Kind: ContactPersonal, ChannelID: ch.ID, ChannelName: ch.Name, ChannelType: ch.ChannelType,
				Name: names[l.TargetID], channel: ch, threadID: *l.SenderID, convExt: "user:" + *l.SenderID})
		}
	}

	// Zalo groups of the CRM groups serving the code.
	var groups []models.CRMGroup
	groupCodes := conn(ctx).Model(&models.CRMGroupCustomerCode{}).Select("group_id").Where("tenant_id = ? AND UPPER(customer_code) = ?", tenantID, code)
	if group {
		if err := conn(ctx).Select("id", "name", "zalo_group_id", "channel_id").Where("tenant_id = ? AND zalo_group_id <> '' AND channel_id <> ''", tenantID).
			Where("UPPER(customer_code) = ? OR id IN (?)", code, groupCodes).Find(&groups).Error; err != nil {
			return nil, err
		}
	}
	for _, g := range groups {
		ch, ok := channels[g.ChannelID]
		if !ok || g.ID == alertGroupID {
			continue
		}
		ext := g.ZaloGroupID
		if ch.ChannelType == "personal_zalo_import" {
			ext = "group:" + g.ZaloGroupID
		}
		out = append(out, Contact{Key: ContactGroup + ":" + g.ID, Kind: ContactGroup, ChannelID: ch.ID, ChannelName: ch.Name, ChannelType: ch.ChannelType,
			Name: g.Name, channel: ch, threadID: g.ZaloGroupID, convExt: ext})
	}
	if len(out) == 0 {
		return nil, nil
	}
	if err := lastCustomerMessages(ctx, tenantID, out); err != nil {
		return nil, err
	}
	cutoff := now().Add(-OAConsultWindow)
	for i := range out {
		c := &out[i]
		c.Usable = true
		if c.Kind == ContactOA && (c.LastCustomerAt == nil || c.LastCustomerAt.Before(cutoff)) {
			c.Usable = false
			c.Reason = "Khách chưa nhắn OA này trong 7 ngày qua: Zalo chỉ cho OA nhắn trước trong 7 ngày kể từ tin cuối của khách."
		}
	}
	rank := map[string]int{ContactOA: 0, ContactPersonal: 1, ContactGroup: 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Usable != b.Usable {
			return a.Usable
		}
		if (a.LastCustomerAt == nil) != (b.LastCustomerAt == nil) {
			return a.LastCustomerAt != nil
		}
		if a.LastCustomerAt != nil && !a.LastCustomerAt.Equal(*b.LastCustomerAt) {
			return a.LastCustomerAt.After(*b.LastCustomerAt)
		}
		return rank[a.Kind] < rank[b.Kind]
	})
	return out, nil
}

// lastCustomerMessages fills LastCustomerAt from the stored messages.
func lastCustomerMessages(ctx context.Context, tenantID string, list []Contact) error {
	exts := make([]string, 0, len(list))
	for _, c := range list {
		exts = append(exts, c.convExt)
	}
	var convs []models.Conversation
	if err := conn(ctx).Select("id", "channel_id", "external_conversation_id", "last_message_at").
		Where("tenant_id = ? AND external_conversation_id IN ?", tenantID, exts).Find(&convs).Error; err != nil {
		return err
	}
	convOf := map[string]models.Conversation{}
	ids := make([]string, 0, len(convs))
	for _, cv := range convs {
		convOf[cv.ChannelID+"|"+cv.ExternalConversationID] = cv
		ids = append(ids, cv.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []struct {
		ConversationID string
		LastCustomer   *time.Time
		LastAny        *time.Time
	}
	if err := conn(ctx).Model(&models.Message{}).
		Select("conversation_id, MAX(CASE WHEN sender_type = 'customer' THEN sent_at END) AS last_customer, MAX(sent_at) AS last_any").
		Where("tenant_id = ? AND conversation_id IN ?", tenantID, ids).
		Group("conversation_id").Scan(&rows).Error; err != nil {
		return err
	}
	type times struct{ customer, any *time.Time }
	last := map[string]times{}
	for _, r := range rows {
		last[r.ConversationID] = times{r.LastCustomer, r.LastAny}
	}
	for i := range list {
		cv, ok := convOf[list[i].ChannelID+"|"+list[i].convExt]
		if !ok {
			continue
		}
		t := last[cv.ID]
		list[i].LastCustomerAt = t.customer
		list[i].lastAny = latest(t.any, cv.LastMessageAt)
	}
	return nil
}

func latest(a, b *time.Time) *time.Time {
	if a == nil {
		return b
	}
	if b != nil && b.After(*a) {
		return b
	}
	return a
}

// pickContact finds key among the reachable chats ("" = the first one).
func pickContact(list []Contact, key string) (Contact, bool) {
	for _, c := range list {
		if c.Usable && (key == "" || c.Key == key) {
			return c, true
		}
	}
	return Contact{}, false
}

// OpeningContext returns the customer profile pre-loaded for an opening
// written for the chat where it goes (crmGroupID: the CRM group of a group
// chat, "" = the customer's 1:1 chat): the answers of the mission agent's own
// read tools within that chat's ERP permissions, under the AI Engine prompt
// sales_customer_context, or "". The ERP MCP server lives in package
// handlers, which sets it.
var OpeningContext func(ctx context.Context, m models.SalesMission, crmGroupID string) string

// openingInput is what the opening model reads: the mission brief (never the
// floor price) and, when there is one, the customer's pre-loaded profile.
func openingInput(ctx context.Context, m models.SalesMission, crmGroupID string) string {
	brief := Brief(m, tenantLocation(m.TenantID))
	if OpeningContext == nil {
		return brief
	}
	profile := strings.TrimSpace(OpeningContext(ctx, m, crmGroupID))
	if profile == "" {
		return brief
	}
	return "<nhiem_vu>\n" + brief + "\n</nhiem_vu>\n\n" + profile
}

// contactGroupID is the CRM group of a group chat contact ("" otherwise).
func contactGroupID(c Contact) string {
	if c.Kind != ContactGroup {
		return ""
	}
	return strings.TrimPrefix(c.Key, ContactGroup+":")
}

// writeOpening asks the AI for the first message of a mission, for the chat
// where it goes (crmGroupID, see OpeningContext); replaced in tests.
var writeOpening = func(ctx context.Context, m models.SalesMission, crmGroupID string) (string, error) {
	provider, err := engine.ResolveTaskClient(m.TenantID, engine.PromptSalesMissionOpening)
	if err != nil || provider.Client == nil {
		return "", fmt.Errorf("opening model unavailable: %v", err)
	}
	modelCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	resp, err := provider.Client.AnalyzeChat(modelCtx, engine.BuildTaskPrompt(m.TenantID, engine.PromptSalesMissionOpening, nil), openingInput(ctx, m, crmGroupID))
	engine.RecordAITask(ctx, m.TenantID, engine.PromptSalesMissionOpening, provider, resp, err)
	if err != nil {
		if !m.Sandbox {
			engine.ReportAIFailure(ctx, engine.AIFailure{TenantID: m.TenantID, Task: engine.PromptSalesMissionOpening, Err: err})
		}
		return "", err
	}
	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return "", errors.New("empty opening message")
	}
	return channels.ZaloPlainText(text), nil
}

// leaksFloor: text names the floor price while the bot may not offer it yet.
func leaksFloor(m models.SalesMission, text string) bool {
	if samePrice(m.FloorPrice, currentOffer(m)) || approvedPrice(m, m.FloorPrice) {
		return false
	}
	return MentionsPrice(text, m.FloorPrice)
}

// OpeningRequest is a manager's "send the opening now".
type OpeningRequest struct {
	// Contact is a Contact.Key ("" = the mission's choice, else the best).
	Contact string `json:"contact"`
	// Text is the message as the manager wrote it ("" = the AI writes it).
	Text   string `json:"text"`
	UserID string `json:"-"`
	// Auto: sent by itself (on save, at the start time, or a retry): it
	// waits while the chat is busy, and the person in charge is asked what
	// to do when it cannot be sent.
	Auto bool `json:"-"`
	// AskOnFail: the person in charge chose this chat in Zalo; ask them
	// again when it fails too.
	AskOnFail bool `json:"-"`
}

// StartOpening sends a mission's automatic opening if no one else is
// sending it. It returns false when another send holds it.
func StartOpening(ctx context.Context, tenantID, id string) bool {
	if !MarkOpening(ctx, tenantID, id) {
		return false
	}
	if _, err := SendOpening(ctx, tenantID, id, OpeningRequest{Auto: true}); err != nil && !errors.Is(err, ErrOpeningWaiting) {
		log.Printf("[sales-missions] mission %s: opening not sent: %v", id, err)
	}
	return true
}

// DraftOpening writes the opening message of a mission without sending it,
// for the chat contact names ("" = the mission's chosen chat, else the best
// reachable one).
func DraftOpening(ctx context.Context, tenantID, id, contact string) (string, error) {
	m, err := openingMission(ctx, tenantID, id)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(contact)
	if key == "" {
		key = m.OpeningContact
	}
	groupID := ""
	scope := m.ChatScope
	if contact != "" {
		scope = ScopeAll
	}
	if contacts, err := Contacts(ctx, tenantID, m.CustomerCode, m.AlertGroupID, scope); err == nil {
		if c, ok := pickContact(contacts, key); ok {
			groupID = contactGroupID(c)
		}
	}
	text, err := writeOpening(ctx, m, groupID)
	if err != nil {
		return "", err
	}
	if leaksFloor(m, text) {
		return "", errors.New("opening message names the floor price")
	}
	return text, nil
}

func openingMission(ctx context.Context, tenantID, id string) (models.SalesMission, error) {
	var m models.SalesMission
	err := conn(ctx).Where("id = ? AND tenant_id = ? AND sandbox = ?", id, tenantID, false).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	if m.Status != StatusActive {
		return m, fieldErr("opening", "nhiệm vụ không còn chạy, bot không nhắn khách được")
	}
	return m, nil
}

// MarkOpening claims the mission's opening for this caller: it is set to
// "sending" unless another send is under way. false: someone else has it.
func MarkOpening(ctx context.Context, tenantID, id string) bool {
	res := conn(ctx).Model(&models.SalesMission{}).
		Where("id = ? AND tenant_id = ? AND sandbox = ? AND (opening_status <> ? OR updated_at < ?)", id, tenantID, false, OpeningSending, now().Add(-openingStale)).
		Updates(map[string]any{"opening_status": OpeningSending, "updated_at": now()})
	return res.Error == nil && res.RowsAffected == 1
}

// SendOpening sends the mission's opening message to the customer now: the
// manager's text or one the AI writes, in the chat asked for or the best
// reachable one. The outcome is kept on the mission (OpeningStatus...) and
// its history. The caller has claimed the opening with MarkOpening. While AI
// Agents is off nothing is sent (agentswitch.ErrOff): an automatic opening
// waits for the schedule loop, which takes it up once the switch is on.
func SendOpening(ctx context.Context, tenantID, id string, req OpeningRequest) (models.SalesMission, error) {
	m, err := openingMission(ctx, tenantID, id)
	if err != nil {
		releaseOpening(ctx, tenantID, id)
		return m, err
	}
	// Asked before the AI writes and again before the message goes out: the
	// switch may be turned off in between.
	stopped := func() error {
		err := agentswitch.Require(conn(ctx), tenantID)
		if err != nil && req.Auto {
			return errors.Join(err, holdOpening(ctx, m))
		}
		if err != nil {
			releaseOpening(ctx, tenantID, id)
		}
		return err
	}
	if err := stopped(); err != nil {
		return m, err
	}
	text := strings.TrimSpace(req.Text)
	if text != "" && leaksFloor(m, text) {
		releaseOpening(ctx, tenantID, id)
		return m, fieldErr("text", "tin nhắn đang có giá sàn; bỏ giá sàn ra trước khi gửi khách")
	}
	if req.Auto && (m.Offers > 0 || m.CustomerBid > 0) {
		return finishOpening(ctx, m, OpeningSkipped, "", "", "khách nhắn trước và bot đã tư vấn nên không cần mở lời", "", nil)
	}
	key := strings.TrimSpace(req.Contact)
	if key == "" {
		key = m.OpeningContact
	}
	ask := req.Auto || req.AskOnFail
	// fail records why the opening did not go out and, when no one is
	// watching the screen, asks the person in charge what to do instead.
	fail := func(status, text, via, problem, failedKey string, cause error) (models.SalesMission, error) {
		out, err := finishOpening(ctx, m, status, text, via, problem, req.UserID, cause)
		if ask {
			askOpening(ctx, out, problem, failedKey)
		}
		return out, err
	}
	// A chat a person picked may lie outside the mission's chat scope: the
	// scope then widens once the opening is out, so the bot can go on
	// selling where it wrote.
	scope := m.ChatScope
	if req.Contact != "" {
		scope = ScopeAll
	}
	contacts, err := Contacts(ctx, tenantID, m.CustomerCode, m.AlertGroupID, scope)
	if err != nil {
		return fail(OpeningFailed, "", "", "không đọc được danh sách chat của khách", "", err)
	}
	at := now()
	c, ok := pickContact(contacts, key)
	if !ok {
		return fail(OpeningNoContact, "", "", unreachable(ctx, m, contacts, key), key, ErrNoContact)
	}
	// An automatic opening never cuts into a live chat.
	since := at.Add(-time.Second)
	if req.Auto {
		since = at.Add(-QuietGap)
		if c.busy(at) {
			return waitForQuiet(ctx, m, c, at)
		}
	}
	actor := ActorManager
	if text == "" {
		actor = ActorBot
		text, err = writeOpening(ctx, m, contactGroupID(c))
	}
	// The agents may have been stopped while one was writing.
	if off := stopped(); off != nil {
		return m, off
	}
	if err != nil {
		return fail(OpeningFailed, "", c.Label(), "AI chưa viết được lời chào", c.Key, err)
	}
	if actor == ActorBot && leaksFloor(m, text) {
		return fail(OpeningFailed, "", c.Label(), "lời chào AI viết có giá sàn nên không gửi", c.Key, errors.New("opening names the floor price"))
	}
	// What staff taught the AI can stop an opening it sends by itself; the
	// person in charge is asked instead. A message a person chose to send goes.
	if req.Auto {
		held := engine.CheckAction(ctx, engine.ActionCheck{
			TenantID: tenantID, Kind: engine.ActionSalesOpening, Label: m.Title, RefID: m.ID, ChannelID: c.ChannelID,
			CRMGroupID: contactGroupID(c), CustomerCodes: []string{m.CustomerCode}, At: at, Text: text,
		})
		if held.Hold {
			return fail(OpeningFailed, "", c.Label(), held.HeldText(), c.Key, errHeldByMemory)
		}
		if off := stopped(); off != nil {
			return m, off
		}
	}
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := sendToContact(sendCtx, c, text, since); err != nil {
		return fail(OpeningFailed, text, c.Label(), "gửi qua "+c.Label()+" không được ("+plainerr.Reason(err.Error())+")", c.Key, err)
	}
	if !ScopeAllows(m.ChatScope, c.Kind == ContactGroup) {
		if err := conn(context.WithoutCancel(ctx)).Model(&models.SalesMission{}).Where("id = ?", m.ID).Update("chat_scope", ScopeAll).Error; err != nil {
			log.Printf("[sales-missions] mission %s: chat scope not widened: %v", m.ID, err)
		}
		m.ChatScope = ScopeAll
	}
	if actor == ActorManager {
		return finishOpening(ctx, m, OpeningSent, text, c.Label(), "", req.UserID, nil)
	}
	return finishOpening(ctx, m, OpeningSent, text, c.Label(), "", "", nil)
}

// unreachable says why no chat in the mission's scope can be used: the
// chosen chat's own reason, else each chat's.
func unreachable(ctx context.Context, m models.SalesMission, inScope []Contact, key string) string {
	if key != "" {
		all, _ := Contacts(ctx, m.TenantID, m.CustomerCode, m.AlertGroupID, ScopeAll)
		for _, c := range all {
			if c.Key != key {
				continue
			}
			if c.Usable {
				return c.Label() + " nằm ngoài chỗ tư vấn của nhiệm vụ (" + scopeText(m.ChatScope) + ")"
			}
			return c.Label() + " không nhắn được: " + c.Reason
		}
		return "chỗ nhắn đã chọn không còn (khách rời nhóm, kênh bị tắt hoặc liên kết bị gỡ)"
	}
	if len(inScope) == 0 {
		return "khách chưa có chat nào với công ty ở " + scopeText(m.ChatScope)
	}
	reasons := make([]string, 0, len(inScope))
	for _, c := range inScope {
		reasons = append(reasons, c.Label()+": "+c.Reason)
	}
	return "không chat nào ở " + scopeText(m.ChatScope) + " nhắn được (" + strings.Join(reasons, "; ") + ")"
}

func scopeText(scope string) string {
	switch scope {
	case ScopePrivate:
		return "chat riêng"
	case ScopeGroup:
		return "nhóm"
	}
	return "chat riêng và nhóm"
}

// waitForQuiet puts off an automatic opening while the chat is busy, and
// gives up (telling the person in charge) after OpeningMaxWait.
func waitForQuiet(ctx context.Context, m models.SalesMission, c Contact, at time.Time) (models.SalesMission, error) {
	since := at
	if m.OpeningWaitSince != nil {
		since = *m.OpeningWaitSince
	}
	if at.Sub(since) >= OpeningMaxWait {
		problem := c.Label() + " bận suốt 2 tiếng (khách đang nhắn việc khác) nên bot không chen ngang"
		out, err := finishOpening(ctx, m, OpeningFailed, "", c.Label(), problem, "", errors.New("chat busy"))
		askOpening(ctx, out, problem, c.Key)
		return out, err
	}
	next := c.lastAny.Add(QuietGap)
	if next.Before(at.Add(time.Minute)) {
		next = at.Add(time.Minute)
	}
	updates := map[string]any{"opening_status": OpeningWaiting, "opening_via": truncate(c.Label(), 255), "opening_error": "",
		"opening_next_at": next, "opening_wait_since": since, "updated_at": at}
	if err := conn(context.WithoutCancel(ctx)).Model(&models.SalesMission{}).Where("id = ?", m.ID).Updates(updates).Error; err != nil {
		return m, err
	}
	m.OpeningStatus, m.OpeningVia, m.OpeningNextAt, m.OpeningWaitSince = OpeningWaiting, c.Label(), &next, &since
	realtime.Publish(context.WithoutCancel(ctx), m.TenantID, realtime.EventSalesMissionsUpdated)
	return m, ErrOpeningWaiting
}

// holdOpening leaves an automatic opening waiting, due at once.
func holdOpening(ctx context.Context, m models.SalesMission) error {
	at := now()
	return conn(context.WithoutCancel(ctx)).Model(&models.SalesMission{}).Where("id = ?", m.ID).Updates(map[string]any{
		"opening_status": OpeningWaiting, "opening_error": "", "opening_next_at": at, "opening_wait_since": nil, "updated_at": at}).Error
}

func releaseOpening(ctx context.Context, tenantID, id string) {
	conn(ctx).Model(&models.SalesMission{}).Where("id = ? AND tenant_id = ? AND opening_status = ?", id, tenantID, OpeningSending).
		Update("opening_status", "")
}

// finishOpening keeps the outcome on the mission and its history.
func finishOpening(ctx context.Context, m models.SalesMission, status, text, via, problem, userID string, cause error) (models.SalesMission, error) {
	at := now()
	updates := map[string]any{"opening_status": status, "opening_via": truncate(via, 255), "opening_error": truncate(problem, 500), "updated_at": at,
		"opening_next_at": nil, "opening_wait_since": nil}
	if status == OpeningSent {
		updates["opening_text"], updates["opening_at"] = text, at
	}
	db := conn(context.WithoutCancel(ctx))
	if err := db.Model(&models.SalesMission{}).Where("id = ?", m.ID).Updates(updates).Error; err != nil {
		log.Printf("[sales-missions] mission %s: opening outcome not saved: %v", m.ID, err)
	}
	m.OpeningStatus, m.OpeningVia, m.OpeningError, m.OpeningNextAt, m.OpeningWaitSince = status, via, problem, nil, nil
	if status == OpeningSent {
		m.OpeningText, m.OpeningAt = text, &at
		actor := ActorBot
		if userID != "" {
			actor = ActorManager
		}
		_ = addEvent(db, &m, models.SalesMissionEvent{Kind: EventOpening, Actor: actor, UserID: userID, Price: currentOffer(m), Text: text})
	}
	if !m.Sandbox {
		realtime.Publish(context.WithoutCancel(ctx), m.TenantID, realtime.EventSalesMissionsUpdated)
	}
	if cause != nil {
		log.Printf("[sales-missions] mission %s: opening %s: %s: %v", m.ID, status, problem, cause)
		if errors.Is(cause, ErrNoContact) {
			return m, ErrNoContact
		}
		return m, fmt.Errorf("%s: %w", problem, cause)
	}
	return m, nil
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// sendToContact delivers text into the chat c.
func sendToContact(ctx context.Context, c Contact, text string, since time.Time) error {
	switch {
	case c.Kind == ContactOA:
		return sendOAText(ctx, c.channel, c.threadID, "", text)
	case c.Kind == ContactPersonal:
		return sendPersonal(ctx, c.channel, "user", c.threadID, text, since)
	case c.Kind == ContactGroup && c.channel.ChannelType == "zalo_oa":
		return sendOAText(ctx, c.channel, "", c.threadID, text)
	case c.Kind == ContactGroup:
		return sendPersonal(ctx, c.channel, "group", c.threadID, text, since)
	}
	return errors.New("unknown chat kind")
}

// SandboxOpening writes the opening of a test-console mission (crmGroupID:
// the CRM group the tester plays the customer in, "" = 1:1) and keeps it
// on the mission as sent, so the agent knows it opened; nothing is sent.
func SandboxOpening(ctx context.Context, tenantID, id, crmGroupID string) (string, error) {
	var m models.SalesMission
	if err := conn(ctx).Where("id = ? AND tenant_id = ? AND sandbox = ?", id, tenantID, true).Take(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNotFound
		}
		return "", err
	}
	if m.Status != StatusActive {
		return "", fieldErr("opening", "nhiệm vụ thử không còn chạy")
	}
	text, err := writeOpening(ctx, m, crmGroupID)
	if err != nil {
		return "", err
	}
	if leaksFloor(m, text) {
		return "", errors.New("opening message names the floor price")
	}
	if _, err := finishOpening(ctx, m, OpeningSent, text, "Thử Sales agent", "", "", nil); err != nil {
		return "", err
	}
	return text, nil
}
