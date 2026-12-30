package sepay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A staff member confirms whose money a transfer is by replying to the bot's
// notice in the internal Zalo group. CaptureStaffReply is the one path for
// every surface (Zalo OA, personal Zalo Chatbot and Internbot): the surfaces
// only hand over the message.

const (
	// A reply may confirm several transfers at once: the AI also sees what the
	// bot reported to the same group in this window.
	replyWindow          = 3 * 24 * time.Hour
	maxReplyTransactions = 20
	maxReplyRunes        = 4000
	maxReplyRounds       = 12
	maxReplyToolCalls    = 80
	// The personal Zalo gateway waits 55 seconds for the whole turn.
	replyTimeout       = 35 * time.Second
	replyLease         = 2 * time.Minute // longer than any reading
	maxReplyAttempts   = 3
	maxSearchResults   = 10
	maxQuestionLength  = 600
	maxConversation    = 8 // earlier messages the AI sees
	answerDeliveryName = "sepay-reply:"
)

// StaffReply is one Zalo group message that quotes another.
type StaffReply struct {
	Channel   models.Channel
	ThreadID  string // Zalo group id
	SenderID  string
	MessageID string
	QuotedID  string
	Text      string
	SentAt    time.Time
}

// messageAbout is what one of the bot's messages says about transactions
// (SePayNoticeMessage.About), so a reply to it is read in that light.
type messageAbout struct {
	Shown []string `json:"shown,omitempty"` // notice: the customer codes it named
	Asked []string `json:"asked,omitempty"` // answer: ids of the transactions it asks about
	Saved []string `json:"saved,omitempty"` // answer: ids of the transactions it reports on
	// A reply keeps who sent it and what it could be about when it was sent, so
	// reading it later cannot give it to someone else or to a newer transfer.
	Staff string   `json:"staff,omitempty"` // engine.ZaloStaffID
	Scope []string `json:"scope,omitempty"` // transaction ids, those of the quoted message first
}

func (a messageAbout) json() string {
	raw, _ := json.Marshal(a)
	return string(raw)
}

func readAbout(raw string) (a messageAbout) {
	_ = json.Unmarshal([]byte(raw), &a)
	return a
}

// main lists the transactions a reply to the message is about by default: the
// open question comes before what was already saved.
func (a messageAbout) main() []string {
	if len(a.Asked) > 0 {
		return a.Asked
	}
	return a.Saved
}

// shownCustomers returns the codes a notice really names: staff can only agree
// with what they saw, and the template may hide the customers. The memo can spell
// a customer out too, so render fills the same notice with a unique mark in
// place of each customer and only the marks that come out count.
func shownCustomers(render func(labels []string) string, found []models.CachedCustomer) []string {
	marks := make([]string, len(found))
	for i := range marks {
		marks[i] = pkg.NewUUID()
	}
	notice := render(marks)
	var codes []string
	for i, c := range found {
		if strings.Contains(notice, marks[i]) {
			codes = append(codes, strings.TrimSpace(c.MA))
		}
	}
	return codes
}

// ReplyAnswer is what the bot says back in the group.
type ReplyAnswer struct {
	row    models.SePayNoticeMessage // how the sent answer is remembered
	output notifications.OutputConfig
}

// ReplyModel picks the AI that reads replies. Tests replace it.
var ReplyModel = func(tenantID string, cfg *config.Config) (engine.TenantAIProvider, error) {
	return engine.ResolveTenantAIProvider(tenantID, cfg, engine.PromptSePayReplyReader)
}

// CaptureStaffReply reads a reply to a transfer notice and records the
// customers it confirms. handled is false for any other message, which then
// takes its usual path. A returned answer still has to be sent. An error means
// the message was not taken and may be delivered again.
func CaptureStaffReply(ctx context.Context, database *gorm.DB, cfg *config.Config, reply StaffReply) (answer *ReplyAnswer, handled bool, err error) {
	text := clipText(reply.Text, maxReplyRunes)
	if text == "" || reply.QuotedID == "" || reply.MessageID == "" || reply.ThreadID == "" || reply.SenderID == "" ||
		reply.Channel.ID == "" || !reply.Channel.IsActive {
		return nil, false, nil
	}
	tenantID := reply.Channel.TenantID
	query := database.WithContext(ctx)
	var quoted models.SePayNoticeMessage
	err = query.Where("tenant_id = ? AND channel_id = ? AND thread_id = ? AND message_id = ? AND kind <> ?",
		tenantID, reply.Channel.ID, reply.ThreadID, reply.QuotedID, models.SePayMessageReply).Take(&quoted).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find the quoted transfer notice: %w", err)
	}
	// The group was internal when the notice went out; it must still be.
	staffID, err := replyStaff(query, reply.Channel, quoted, reply.SenderID)
	if err != nil {
		return nil, false, err
	}
	if staffID == "" {
		log.Printf("[sepay] reply ignored: channel=%s group=%s sender=%s is not staff in an internal group", reply.Channel.ID, reply.ThreadID, reply.SenderID)
		return nil, false, nil
	}

	// Zalo may deliver a message twice: the row lets one delivery through. From
	// here on the row, not the caller, makes sure the reply is read
	// (ResumeReplies).
	now := time.Now().UTC()
	sentAt := reply.SentAt.UTC()
	if reply.SentAt.IsZero() || sentAt.After(now) {
		sentAt = now
	}
	candidates, err := replyCandidates(query, quoted, sentAt)
	if err != nil {
		return nil, false, err
	}
	lease := newLease(now)
	claim := models.SePayNoticeMessage{
		ID: pkg.NewUUID(), TenantID: tenantID, TransactionID: quoted.TransactionID, ChannelID: reply.Channel.ID,
		ThreadID: reply.ThreadID, OutputGroupID: quoted.OutputGroupID, MessageID: &reply.MessageID,
		Kind: models.SePayMessageReply, SenderID: reply.SenderID, Body: text, ParentID: quoted.ID,
		About:      messageAbout{Staff: staffID, Scope: candidates}.json(),
		LeaseUntil: &lease, Attempts: 1, CreatedAt: sentAt,
	}
	res := query.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim)
	if res.Error != nil {
		return nil, false, fmt.Errorf("record the reply: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, true, nil
	}
	answer, handled, err = readReply(ctx, database, cfg, reply.Channel, claim, quoted)
	if err != nil {
		log.Printf("[sepay] tenant %s: reply %s will be read again: %v", tenantID, claim.ID, err)
		return nil, true, nil
	}
	return answer, handled, nil
}

// newLease is how long one reading of a reply may take. MySQL keeps
// milliseconds, and the lease is compared by value.
func newLease(now time.Time) time.Time {
	return now.UTC().Add(replyLease).Truncate(time.Millisecond)
}

// replyStaff returns the staff key of a sender who may confirm customers in the
// quoted message's group now, or "".
func replyStaff(tx *gorm.DB, channel models.Channel, quoted models.SePayNoticeMessage, senderID string) (string, error) {
	current, thread, allowed, err := notifications.ZaloOutputThread(tx, quoted.TenantID, quoted.ChannelID, quoted.OutputGroupID)
	if err != nil {
		return "", fmt.Errorf("check the notice's group: %w", err)
	}
	if !allowed || thread != quoted.ThreadID || current.ExternalID != channel.ExternalID {
		return "", nil
	}
	staffID, err := engine.ZaloStaffIDTx(tx, current, senderID)
	if err != nil {
		return "", fmt.Errorf("check the replying staff member: %w", err)
	}
	return staffID, nil
}

// readReply has the AI read a claimed reply, then saves everything it decided
// together with the end of the claim: a reply is recorded whole or not at all.
// An error leaves the claim to ResumeReplies.
func readReply(ctx context.Context, database *gorm.DB, cfg *config.Config, channel models.Channel, claim, quoted models.SePayNoticeMessage) (*ReplyAnswer, bool, error) {
	query := database.WithContext(ctx)
	// ours limits an update to the claim while this reading still holds it.
	ours := func(tx *gorm.DB) *gorm.DB { return tx.Where("id = ? AND lease_until = ?", claim.ID, claim.LeaseUntil) }
	release := func() (*ReplyAnswer, bool, error) {
		return nil, false, ours(query).Delete(&models.SePayNoticeMessage{}).Error
	}
	about := readAbout(claim.About)
	staffID, err := replyStaff(query, channel, quoted, claim.SenderID)
	if err != nil {
		return nil, true, err
	}
	if staffID == "" || staffID != about.Staff {
		return release()
	}
	staffName, err := replyStaffName(query, claim.TenantID, staffID)
	if err != nil {
		return nil, true, err
	}
	scope, err := loadReplyScope(query, quoted, about.Scope)
	if err != nil {
		return nil, true, err
	}
	if scope == nil { // the transactions were deleted
		return release()
	}

	turn := &replyTurn{tenantID: claim.TenantID, scope: scope, chosen: map[string]CustomerChoice{}}
	runCtx, cancel := context.WithTimeout(engine.WithAIUsageScope(ctx, engine.AIUsageScope{ChannelID: claim.ChannelID}), replyTimeout)
	defer cancel()
	readErr := turn.run(runCtx, cfg, staffName, claim.Body)
	if readErr != nil {
		log.Printf("[sepay] tenant %s: reading a customer confirmation failed: %v", claim.TenantID, readErr)
		turn.drop()
	} else if len(turn.order) == 0 && len(turn.questions) == 0 {
		// Not about the customer: let the usual path have the message.
		return release()
	}

	choice := CustomerChoice{Source: CustomerFromReply, By: staffName, Ref: staffID, MessageID: *claim.MessageID, At: claim.CreatedAt}
	revoked := false
	err = query.Transaction(func(tx *gorm.DB) error {
		done := ours(tx.Model(&models.SePayNoticeMessage{})).Update("lease_until", nil)
		if done.Error != nil {
			return done.Error
		}
		if done.RowsAffected == 0 {
			return errors.New("another reading took the reply over")
		}
		// Reading takes a while: the right to confirm may be gone by now. The
		// transactions are locked first, so nothing waits between this check and
		// the writes.
		if err := lockTransactions(tx, claim.TenantID, turn.order); err != nil {
			return err
		}
		current, err := replyStaff(tx, channel, quoted, claim.SenderID)
		if err != nil {
			return err
		}
		if revoked = current != staffID; revoked {
			return nil
		}
		return turn.save(ctx, tx, choice)
	})
	if err != nil {
		return nil, true, fmt.Errorf("save the confirmed customers: %w", err)
	}
	if revoked {
		log.Printf("[sepay] reply %s dropped: the sender or the group lost access while it was read", claim.ID)
		return nil, true, nil
	}
	for _, change := range turn.changed {
		db.LogActivity(claim.TenantID, "", "", "sepay.customer_confirmed", "sepay_transaction", change.after.ID,
			CustomerChange(change.before, change.after)+" (theo tin của "+staffName+" trong nhóm Zalo)", "", "")
	}
	about = turn.about(readErr != nil)
	if len(about.main()) == 0 { // every transaction was deleted meanwhile
		return nil, true, nil
	}
	return &ReplyAnswer{
		row: models.SePayNoticeMessage{
			TenantID: claim.TenantID, TransactionID: about.main()[0], Kind: models.SePayMessageAnswer,
			Body: turn.answer(staffName, readErr != nil), ParentID: claim.ID, About: about.json(),
		},
		output: notifications.OutputConfig{Type: "zalo", ChannelID: claim.ChannelID, GroupID: claim.OutputGroupID, DeliveryKey: answerDeliveryName + claim.ID},
	}, true, nil
}

// ResumeReplies reads the replies whose reading was cut off: the app stopped
// or the database failed. Nothing of them was saved.
func ResumeReplies(ctx context.Context, database *gorm.DB, cfg *config.Config) error {
	query := database.WithContext(ctx)
	var claims []models.SePayNoticeMessage
	if err := query.Where("lease_until < ? AND kind = ?", time.Now().UTC(), models.SePayMessageReply).
		Order("lease_until").Limit(20).Find(&claims).Error; err != nil {
		return err
	}
	for _, claim := range claims {
		answer, err := resumeReply(ctx, database, cfg, claim)
		if err != nil {
			log.Printf("[sepay] tenant %s: resume reply %s: %v", claim.TenantID, claim.ID, err)
			continue
		}
		answer.Send(ctx, database)
	}
	return nil
}

func resumeReply(ctx context.Context, database *gorm.DB, cfg *config.Config, claim models.SePayNoticeMessage) (*ReplyAnswer, error) {
	query := database.WithContext(ctx)
	next := map[string]any{"lease_until": nil}
	lease := newLease(time.Now())
	if claim.Attempts < maxReplyAttempts {
		next = map[string]any{"lease_until": lease, "attempts": claim.Attempts + 1}
	}
	taken := query.Model(&models.SePayNoticeMessage{}).Where("id = ? AND lease_until = ?", claim.ID, claim.LeaseUntil).Updates(next)
	if taken.Error != nil || taken.RowsAffected == 0 {
		return nil, taken.Error
	}
	if claim.Attempts >= maxReplyAttempts {
		return nil, errors.New("given up after too many attempts")
	}
	claim.LeaseUntil = &lease
	var quoted models.SePayNoticeMessage
	var channel models.Channel
	if err := query.Where("id = ? AND tenant_id = ?", claim.ParentID, claim.TenantID).Take(&quoted).Error; err != nil {
		return nil, fmt.Errorf("find the quoted message: %w", err)
	}
	if err := query.Where("id = ? AND tenant_id = ?", claim.ChannelID, claim.TenantID).Take(&channel).Error; err != nil {
		return nil, fmt.Errorf("find the channel: %w", err)
	}
	answer, _, err := readReply(ctx, database, cfg, channel, claim, quoted)
	return answer, err
}

// Send posts the answer in the group. Staff can reply to it as well.
func (a *ReplyAnswer) Send(ctx context.Context, database *gorm.DB) {
	if a == nil || a.row.Body == "" {
		return
	}
	receipt, err := jobevents.SendFunc(ctx, a.row.TenantID, a.output, jobevents.Message{Body: a.row.Body})
	if err != nil {
		log.Printf("[sepay] tenant %s: answer to a customer confirmation not sent: %v", a.row.TenantID, err)
		return
	}
	trackMessage(ctx, database, a.row, a.output, receipt)
}

// trackMessage remembers a Zalo message the bot sent: row says what it is
// about, output and receipt where it went.
func trackMessage(ctx context.Context, database *gorm.DB, row models.SePayNoticeMessage, output notifications.OutputConfig, receipt jobevents.Receipt) {
	if output.Type != "zalo" || receipt.ThreadID == "" || row.TransactionID == "" {
		return
	}
	row.ID, row.CreatedAt = pkg.NewUUID(), time.Now().UTC()
	row.ChannelID, row.ThreadID, row.OutputGroupID = output.ChannelID, receipt.ThreadID, output.GroupID
	if receipt.MessageID != "" {
		row.MessageID = &receipt.MessageID
	} else {
		log.Printf("[sepay] transaction %s: Zalo gave no id for the %s, replies to it cannot be read", row.TransactionID, row.Kind)
	}
	if err := database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		log.Printf("[sepay] transaction %s: remember the sent %s: %v", row.TransactionID, row.Kind, err)
	}
}

func replyStaffName(query *gorm.DB, tenantID, staffID string) (string, error) {
	var names []string
	var err error
	if userID, owner := strings.CutPrefix(staffID, engine.ZaloOwnerStaffPrefix); owner {
		err = query.Model(&models.User{}).Where("id = ?", userID).Pluck("name", &names).Error
	} else {
		err = query.Model(&models.ZaloWhitelist{}).Where("id = ? AND tenant_id = ?", staffID, tenantID).Pluck("name", &names).Error
	}
	if err != nil {
		return "", fmt.Errorf("read the replying staff member's name: %w", err)
	}
	if len(names) == 0 || strings.TrimSpace(names[0]) == "" {
		return "nhân viên", nil
	}
	return strings.TrimSpace(names[0]), nil
}

// replyItem is one transaction the reply may be about.
type replyItem struct {
	ref       string // GD1, GD2...
	tx        models.SePayTransaction
	suggested []Customer // the customers its notice named
}

// said is one earlier message of the conversation a reply continues.
type said struct {
	Who  string `json:"nguoi"`
	Text string `json:"tin"`
}

type replyScope struct {
	items        []replyItem // the transactions the quoted message is about first
	main         int         // how many those are
	kind         string      // what the quoted message is, for the AI
	conversation []said      // oldest first, empty for a notice
	customers    []models.CachedCustomer
}

// quotedTransactions lists the transactions a message is about by default.
func quotedTransactions(quoted models.SePayNoticeMessage) []string {
	if ids := readAbout(quoted.About).main(); len(ids) > 0 {
		return ids
	}
	return []string{quoted.TransactionID}
}

// replyCandidates lists the transactions a reply may be about: those of the
// quoted message first, then the others the group was told of before the reply
// was sent.
func replyCandidates(query *gorm.DB, quoted models.SePayNoticeMessage, sentAt time.Time) ([]string, error) {
	var recent []string
	if err := query.Model(&models.SePayNoticeMessage{}).Select("transaction_id").
		Where("tenant_id = ? AND channel_id = ? AND thread_id = ? AND kind = ? AND created_at BETWEEN ? AND ?",
			quoted.TenantID, quoted.ChannelID, quoted.ThreadID, models.SePayMessageNotice, sentAt.Add(-replyWindow), sentAt).
		Group("transaction_id").Order("MAX(created_at) DESC").Limit(maxReplyTransactions).Pluck("transaction_id", &recent).Error; err != nil {
		return nil, fmt.Errorf("list recent transfer notices: %w", err)
	}
	var ids []string
	for _, id := range slices.Concat(quotedTransactions(quoted), readAbout(quoted.About).Saved, recent) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// lockTransactions locks the rows in one order, so two replies cannot
// deadlock.
func lockTransactions(tx *gorm.DB, tenantID string, ids []string) error {
	var locked []string
	return tx.Model(&models.SePayTransaction{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND id IN ?", tenantID, ids).Order("id").Pluck("id", &locked).Error
}

// loadReplyScope reads the candidate transactions of a reply, or nil when those
// the quoted message is about are gone.
func loadReplyScope(query *gorm.DB, quoted models.SePayNoticeMessage, ids []string) (*replyScope, error) {
	tenantID, main := quoted.TenantID, quotedTransactions(quoted)
	conversation, notice, err := loadConversation(query, quoted)
	if err != nil {
		return nil, fmt.Errorf("read the conversation: %w", err)
	}
	var rows []models.SePayTransaction
	if err := query.Omit("raw_payload").Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read the reported transactions: %w", err)
	}
	customers, err := loadCustomers(query.Statement.Context, query, tenantID)
	if err != nil {
		return nil, fmt.Errorf("read ERP customers: %w", err)
	}
	byID := map[string]models.SePayTransaction{}
	for _, tx := range rows {
		byID[tx.ID] = tx
	}
	scope := &replyScope{customers: customers, conversation: conversation}
	for _, id := range ids {
		tx, ok := byID[id]
		if !ok {
			continue
		}
		item := replyItem{ref: fmt.Sprintf("GD%d", len(scope.items)+1), tx: tx}
		// Only the notice this person replied to: another one of the same
		// transfer may have named a customer they never saw.
		if notice != nil && notice.TransactionID == id {
			// All of them, also those the ERP list lost since: "ok" to a choice
			// of two stays unclear.
			for _, code := range readAbout(notice.About).Shown {
				c := Customer{Code: code}
				if i := slices.IndexFunc(customers, func(c models.CachedCustomer) bool { return strings.TrimSpace(c.MA) == code }); i >= 0 {
					c.Name = strings.TrimSpace(customers[i].HO_VA_TEN)
				}
				item.suggested = append(item.suggested, c)
			}
		}
		scope.items = append(scope.items, item)
		if slices.Contains(main, id) {
			scope.main++
		}
	}
	if scope.main == 0 {
		return nil, nil
	}
	switch {
	case quoted.Kind == models.SePayMessageNotice:
		scope.kind = "bao_tien"
	case len(readAbout(quoted.About).Asked) > 0:
		scope.kind = "bot_hoi_lai"
	default:
		scope.kind = "bot_da_ghi"
	}
	return scope, nil
}

// loadConversation returns the bot's quoted answer and what led to it, and the
// notice it all started from when it is within reach. The notice's text is not
// kept: it holds the transfer memo.
func loadConversation(query *gorm.DB, quoted models.SePayNoticeMessage) (out []said, notice *models.SePayNoticeMessage, err error) {
	for row := quoted; ; {
		if row.Kind == models.SePayMessageNotice {
			notice = &row
			break
		}
		who := "bot"
		if row.Kind == models.SePayMessageReply {
			who = "nhân viên"
		}
		out = append(out, said{Who: who, Text: row.Body})
		if row.ParentID == "" || len(out) == maxConversation {
			break
		}
		var parent models.SePayNoticeMessage
		err := query.Where("id = ? AND tenant_id = ?", row.ParentID, row.TenantID).Take(&parent).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			break // deleted with its transaction
		}
		if err != nil {
			return nil, nil, err
		}
		row = parent
	}
	slices.Reverse(out)
	return out, notice, nil
}

func (s *replyScope) item(ref string) *replyItem {
	for i := range s.items {
		if strings.EqualFold(s.items[i].ref, strings.TrimSpace(ref)) {
			return &s.items[i]
		}
	}
	return nil
}

// fullCode returns the ERP spelling of a full code, or "" when no customer, or
// more than one that differs by case, has it.
func (s *replyScope) fullCode(code string) string {
	found := ""
	for _, c := range s.customers {
		ma := strings.TrimSpace(c.MA)
		if ma == code {
			return ma
		}
		if strings.EqualFold(ma, code) {
			if found != "" && found != ma {
				return ""
			}
			found = ma
		}
	}
	return found
}

// input is the JSON the AI reads. The transfer memo is typed by whoever sends
// money, so it stays out: only the ERP customers the notice named are listed.
func (s *replyScope) input(staffName, text string) string {
	type transaction struct {
		Ref       string     `json:"ma"`
		Direction string     `json:"chieu"`
		Amount    string     `json:"so_tien"`
		Time      string     `json:"gio"`
		Recorded  *Customer  `json:"khach_da_ghi"`
		Not       string     `json:"khong_phai_tien_khach,omitempty"`
		Suggested []Customer `json:"khach_goi_y"`
	}
	list := make([]transaction, 0, len(s.items))
	for _, item := range s.items {
		row := transaction{
			Ref: item.ref, Direction: "tiền vào", Amount: FormatVND(item.tx.TransferAmount),
			Time: noticeTime(item.tx), Suggested: []Customer{}, Not: item.tx.NotCustomerReason,
		}
		if item.tx.TransferType == DirectionOut {
			row.Direction = "tiền ra"
		}
		if item.tx.CustomerCode != "" {
			row.Recorded = &Customer{Code: item.tx.CustomerCode, Name: item.tx.CustomerName}
		}
		row.Suggested = append(row.Suggested, item.suggested...)
		list = append(list, row)
	}
	refs := make([]string, s.main)
	for i := range refs {
		refs[i] = s.items[i].ref
	}
	conversation := s.conversation
	if conversation == nil {
		conversation = []said{}
	}
	raw, _ := json.Marshal(map[string]any{
		"tin_nhan_vien": text, "nguoi_gui": staffName, "loai_tin_duoc_tra_loi": s.kind, "trao_doi_truoc": conversation,
		"giao_dich_duoc_tra_loi": refs, "giao_dich": list,
	})
	return string(raw)
}

func noticeTime(tx models.SePayTransaction) string {
	return tx.TransactionDate.In(vietnam).Format("15:04 02/01/2006")
}

// replyChange is what one reply did to one transaction.
type replyChange struct{ before, after models.SePayTransaction }

// replyTurn runs the AI over one reply. The tools only note what was decided;
// save writes it once the whole reply is read.
type replyTurn struct {
	tenantID string
	scope    *replyScope
	chosen   map[string]CustomerChoice // Code (a full one) or NotCustomer, or neither for no customer, by transaction id
	order    []string                  // ids in chosen
	changed  []replyChange
	// kept are transactions someone decided on after this reply was sent.
	kept      []models.SePayTransaction
	asked     []string // ids
	questions []string
	// unsaved are the references of refused decisions on known transactions, not
	// made good since. unplaced are the ones that named no known transaction: only
	// the AI can tell which later decision replaced them, once it is told (warned).
	unsaved, unplaced []string
	warned            bool
}

// Tools of the reply reader.
const (
	toolSearchCustomers   = "search_customers"
	toolRecordCustomer    = "record_customer"
	toolRecordNotCustomer = "record_not_customer"
	toolClearCustomer     = "clear_customer"
	toolAskStaff          = "ask_staff"
	toolFinish            = "finish_reading"
)

// ReplyToolNames are the tools of the AI that reads what staff reply to a
// transfer alert. They are its own: no agent is given them.
var ReplyToolNames = []string{toolSearchCustomers, toolRecordCustomer, toolRecordNotCustomer, toolClearCustomer, toolAskStaff, toolFinish}

// ReplyTools are those tools as a company with texts words them.
func ReplyTools(texts engine.ToolTexts) []ai.ToolSpec {
	object := func(fields map[string]string) map[string]any {
		properties, required := map[string]any{}, []string{}
		for _, name := range []string{"query", "transaction", "transactions", "customer_code", "reason", "question"} {
			if description, ok := fields[name]; ok {
				properties[name] = map[string]any{"type": "string", "description": description}
				required = append(required, name)
			}
		}
		return map[string]any{"type": "object", "properties": properties, "required": required}
	}
	const transaction = "Mã giao dịch trong đầu vào, ví dụ GD1."
	return []ai.ToolSpec{
		{Name: toolSearchCustomers, Description: texts.Text(engine.PromptToolReplySearch, nil),
			Parameters: object(map[string]string{"query": "Mã KH hoặc tên khách như nhân viên viết."})},
		{Name: toolRecordCustomer, Description: texts.Text(engine.PromptToolReplyCustomer, nil),
			Parameters: object(map[string]string{"transaction": transaction, "customer_code": "Mã KH đầy đủ, đúng nguyên văn trong kết quả search_customers hoặc khach_goi_y."})},
		{Name: toolRecordNotCustomer, Description: texts.Text(engine.PromptToolReplyNotCustomer, nil),
			Parameters: object(map[string]string{"transaction": transaction, "reason": "Đây là tiền gì, ngắn gọn theo lời nhân viên, ví dụ: chị Trang hoàn lại tiền công ty. Nhân viên chưa nói là tiền gì thì hỏi lại bằng ask_staff."})},
		{Name: toolClearCustomer, Description: texts.Text(engine.PromptToolReplyClear, nil),
			Parameters: object(map[string]string{"transaction": transaction})},
		{Name: toolAskStaff, Description: texts.Text(engine.PromptToolReplyAsk, nil),
			Parameters: object(map[string]string{"transactions": "Các mã giao dịch mà câu hỏi nói tới, cách nhau bằng dấu phẩy, ví dụ GD1 hoặc GD1,GD2.", "question": "Câu hỏi tiếng Việt, ngắn, nêu rõ số tiền và các mã KH cần chọn."})},
		{Name: toolFinish, Description: texts.Text(engine.PromptToolReplyFinish, nil),
			Parameters: object(nil)},
	}
}

func (t *replyTurn) run(ctx context.Context, cfg *config.Config, staffName, text string) error {
	resolved, err := ReplyModel(t.tenantID, cfg)
	if err != nil {
		return err
	}
	if resolved.Client == nil {
		return errors.New("no AI key is configured")
	}
	model, ok := resolved.Client.(ai.ToolCaller)
	if !ok {
		return errors.New("the selected AI model cannot call tools")
	}
	messages := []ai.ToolChatMessage{{Role: ai.RoleUser, Text: t.scope.input(staffName, text)}}
	tools := ReplyTools(engine.LoadToolTexts(ctx, t.tenantID))
	calls, reminded, spoke := 0, false, false
	for round := 0; round < maxReplyRounds; round++ {
		resp, err := model.ChatWithTools(ctx, ai.ToolChatRequest{
			System: engine.TaskPromptText(t.tenantID, engine.PromptSePayReplyReader), Messages: messages, Tools: tools,
		})
		engine.RecordAITask(ctx, t.tenantID, engine.PromptSePayReplyReader, resolved, resp.AIResponse, err)
		if err != nil {
			return err
		}
		if len(resp.ToolCalls) == 0 {
			// A cut-off answer looks the same as a finished one, so the AI has to
			// say that it is done.
			text := strings.TrimSpace(resp.Message.Text) != ""
			if reminded {
				// Small talk: some models just say so, twice, instead of calling
				// the tool. An empty answer is a failure, not small talk.
				if calls == 0 && spoke && text {
					return nil
				}
				return errors.New("the AI stopped without finishing the reply")
			}
			reminded, spoke = true, text
			if text {
				messages = append(messages, resp.Message)
			}
			messages = append(messages, ai.ToolChatMessage{Role: ai.RoleUser, Text: "Đọc xong cả tin thì gọi " + toolFinish + ". Chưa xong thì gọi tiếp công cụ cần dùng."})
			continue
		}
		messages = append(messages, resp.Message)
		finished, failed := false, false
		for _, call := range resp.ToolCalls {
			calls++
			if calls > maxReplyToolCalls {
				return errors.New("the AI made too many tool calls")
			}
			result, toolErr := "Đã xong.", error(nil)
			if call.Name == toolFinish {
				if open := t.unfinished(); open != "" {
					result = open
				} else {
					finished = true
				}
			} else if result, toolErr = t.call(call); toolErr != nil {
				result, failed = toolErr.Error(), true
			}
			messages = append(messages, ai.ToolChatMessage{Role: ai.RoleTool, ToolCallID: call.ID, ToolName: call.Name, Text: result, IsError: toolErr != nil})
		}
		// After a failed call the AI first gets to see what went wrong.
		if finished && !failed {
			return nil
		}
	}
	return errors.New("the AI did not finish reading the reply")
}

func (t *replyTurn) call(call ai.ToolCall) (string, error) {
	var args struct {
		Query       string `json:"query"`
		Transaction string `json:"transaction"`
		Asked       string `json:"transactions"`
		Code        string `json:"customer_code"`
		Reason      string `json:"reason"`
		Question    string `json:"question"`
	}
	err := json.Unmarshal(call.Arguments, &args)
	if call.Name != toolSearchCustomers && call.Name != toolAskStaff {
		t.withdraw(args.Transaction)
	}
	if err != nil {
		if call.Name != toolSearchCustomers {
			t.refuse(args.Transaction + "," + args.Asked) // what could be read of them
		}
		return "", errors.New("tham số không phải JSON hợp lệ")
	}
	switch call.Name {
	case toolSearchCustomers:
		found, total := searchCustomers(t.scope.customers, args.Query, maxSearchResults, true)
		raw, _ := json.Marshal(map[string]any{"customers": found, "total": total})
		return string(raw), nil
	case toolRecordCustomer:
		code := strings.TrimSpace(args.Code)
		if code == "" {
			t.refuse(args.Transaction)
			return "", errors.New("thiếu mã KH")
		}
		if code = t.scope.fullCode(code); code == "" {
			t.refuse(args.Transaction)
			return "", errors.New(ErrUnknownCustomer.Error() + ", hãy tra bằng search_customers và dùng đúng mã đầy đủ")
		}
		return t.set(args.Transaction, CustomerChoice{Code: code})
	case toolRecordNotCustomer:
		reason := strings.Join(strings.Fields(args.Reason), " ")
		if reason == "" {
			t.refuse(args.Transaction)
			return "", errors.New("thiếu lý do, chưa rõ là tiền gì thì hỏi lại bằng " + toolAskStaff)
		}
		if strings.TrimSpace(args.Code) != "" {
			t.refuse(args.Transaction)
			return "", errors.New("là tiền của khách thì dùng " + toolRecordCustomer + ", không phải tiền khách thì bỏ customer_code")
		}
		return t.set(args.Transaction, CustomerChoice{NotCustomer: reason})
	case toolClearCustomer:
		return t.set(args.Transaction, CustomerChoice{})
	case toolAskStaff:
		return t.ask(args.Asked, args.Question)
	}
	t.refuse(args.Transaction + "," + args.Asked) // it may have been meant as a decision
	return "", errors.New("không có công cụ này")
}

func (t *replyTurn) ask(refs, question string) (string, error) {
	question = clipText(strings.Join(strings.Fields(question), " "), maxQuestionLength)
	if question == "" {
		t.refuse(refs)
		return "", errors.New("thiếu câu hỏi")
	}
	var ids []string
	for _, ref := range strings.Split(refs, ",") {
		item := t.scope.item(ref)
		if item == nil {
			t.refuse(refs)
			return "", errors.New("transactions phải là mã giao dịch có trong đầu vào, ví dụ GD1")
		}
		ids = append(ids, item.tx.ID)
	}
	for _, id := range ids {
		if !slices.Contains(t.asked, id) {
			t.asked = append(t.asked, id)
		}
	}
	if !slices.Contains(t.questions, question) {
		t.questions = append(t.questions, question)
	}
	// These are now with the staff; other refused decisions stay open.
	t.unsaved = slices.DeleteFunc(t.unsaved, func(ref string) bool { return slices.Contains(ids, t.scope.item(ref).tx.ID) })
	return "Câu hỏi sẽ được gửi vào nhóm.", nil
}

// refuse remembers a decision that could not be noted, by the references it
// named: the reading is not done before it is made again or staff are asked.
func (t *replyTurn) refuse(refs string) {
	named := false
	for _, ref := range strings.Split(refs, ",") {
		if ref = strings.TrimSpace(ref); ref == "" {
			continue
		}
		named = true
		if item := t.scope.item(ref); item == nil {
			t.misplaced(ref)
		} else if !slices.Contains(t.unsaved, item.ref) {
			t.unsaved = append(t.unsaved, item.ref)
		}
	}
	if !named {
		t.misplaced("(thiếu mã giao dịch)")
	}
}

// withdraw takes back what was decided on a transaction: a new decision
// replaces it, even one that cannot be noted.
func (t *replyTurn) withdraw(refs string) {
	for _, ref := range strings.Split(refs, ",") {
		if item := t.scope.item(ref); item != nil {
			delete(t.chosen, item.tx.ID)
			t.order = slices.DeleteFunc(t.order, func(id string) bool { return id == item.tx.ID })
		}
	}
}

func (t *replyTurn) misplaced(ref string) {
	t.warned = false
	if !slices.Contains(t.unplaced, ref) {
		t.unplaced = append(t.unplaced, ref)
	}
}

// unfinished tells the AI which refused decisions are still open, or returns ""
// when the reading may end. A decision without a known transaction cannot be
// matched to its correction, so finishing again after being told settles it, but
// only when something was decided or asked at all.
func (t *replyTurn) unfinished() string {
	var open []string
	if len(t.unsaved) > 0 {
		open = append(open, "còn quyết định chưa ghi được cho "+strings.Join(t.unsaved, ", ")+
			". Ghi lại cho đúng hoặc hỏi lại bằng "+toolAskStaff+".")
	}
	if len(t.unplaced) > 0 && (!t.warned || len(t.order)+len(t.questions) == 0) {
		t.warned = true
		open = append(open, "lệnh cho "+strings.Join(t.unplaced, ", ")+" không được nhận vì không rõ giao dịch nào. Ghi lại cho đúng giao dịch hoặc hỏi lại bằng "+
			toolAskStaff+". Đã ghi lại đủ rồi thì gọi "+toolFinish+" lần nữa.")
	}
	if len(open) == 0 {
		return ""
	}
	return "Chưa xong: " + strings.Join(open, " Ngoài ra, ")
}

func (t *replyTurn) set(ref string, decided CustomerChoice) (string, error) {
	item := t.scope.item(ref)
	if item == nil {
		t.refuse(ref)
		return "", errors.New("không có giao dịch này trong đầu vào")
	}
	t.order = append(t.order, item.tx.ID)
	t.chosen[item.tx.ID] = decided
	t.unsaved = slices.DeleteFunc(t.unsaved, func(r string) bool { return r == item.ref })
	return "Đã nhận, hệ thống lưu khi đọc xong tin.", nil
}

// drop forgets what was decided so far: the reply was not read to its end.
func (t *replyTurn) drop() {
	t.chosen, t.order, t.asked, t.questions = map[string]CustomerChoice{}, nil, nil, nil
}

// save writes the decisions inside the caller's transaction.
func (t *replyTurn) save(ctx context.Context, tx *gorm.DB, choice CustomerChoice) error {
	for _, id := range t.order {
		choice.Code, choice.NotCustomer = t.chosen[id].Code, t.chosen[id].NotCustomer
		before, after, err := SetCustomer(ctx, tx, t.tenantID, id, choice)
		switch {
		case errors.Is(err, ErrNewerDecision):
			t.kept = append(t.kept, before)
		case errors.Is(err, gorm.ErrRecordNotFound): // deleted meanwhile
		case err != nil:
			return err
		default:
			t.changed = append(t.changed, replyChange{before, after})
		}
	}
	return nil
}

// about says which transactions the answer deals with. After a failure the bot
// asks for the confirmation again.
func (t *replyTurn) about(failed bool) messageAbout {
	about := messageAbout{Asked: t.asked}
	for _, change := range t.changed {
		about.Saved = append(about.Saved, change.after.ID)
	}
	for _, tx := range t.kept {
		about.Saved = append(about.Saved, tx.ID)
	}
	if failed && len(about.Asked) == 0 {
		for _, item := range t.scope.items[:t.scope.main] {
			about.Asked = append(about.Asked, item.tx.ID)
		}
	}
	return about
}

// answer tells the group what was written, read from the saved rows.
func (t *replyTurn) answer(staffName string, failed bool) string {
	var lines []string
	for _, change := range t.changed {
		before, after := change.before, change.after
		line := fmt.Sprintf("• %s (%s): ", FormatVND(after.TransferAmount), noticeTime(after)) + customerText(after, "đã bỏ khách")
		if was := customerText(before, ""); was != "" && (before.CustomerCode != after.CustomerCode || before.NotCustomerReason != after.NotCustomerReason) {
			line += " (trước đó: " + was + ")"
		}
		lines = append(lines, line)
	}
	var kept []string
	for _, tx := range t.kept {
		kept = append(kept, fmt.Sprintf("• %s (%s): %s", FormatVND(tx.TransferAmount), noticeTime(tx), customerText(tx, "không ghi khách")))
	}
	return strings.TrimSpace(engine.FillMessageTemplate(engine.TaskPromptInstructions(t.tenantID, engine.PromptSePayReplyAnswer),
		map[string]string{"nhan_vien": staffName, "danh_sach": strings.Join(lines, "\n"), "danh_sach_giu": strings.Join(kept, "\n"), "cau_hoi": strings.Join(t.questions, "\n")},
		map[string]bool{"neu_ghi": len(lines) > 0, "neu_giu": len(kept) > 0, "neu_hoi": len(t.questions) > 0, "neu_loi": failed}))
}
