package workers

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// An email the bot wrote to a customer waits for a staff member's yes in their
// own chat (the email_customer tool, api/handlers/customer_email_mcp.go). The
// model could forget to read it back, or shorten it, so the app shows it, on
// every kind of Zalo channel alike, and an email nobody was shown cannot be
// sent. Their yes must reach the agent too: a short "ok" is not small talk
// while an email waits, and needs no opening keyword.
//
// A chat message the bot is asked to send for them (the message_customer tool,
// api/handlers/customer_message_mcp.go) waits here the same way, and so does
// what they ask of a page of the app or of an agent (app_do and give_agent_work,
// api/handlers/staff_app_mcp.go).

// CustomerEmailTextLimit is one Zalo text message, in UTF-16 units, on every
// kind of channel (the OA adapter splits at 1800 characters): an email is read
// in one piece.
const CustomerEmailTextLimit = 1800

// CustomerEmailChat is a staff member's own chat with the bot; without a
// SenderID nothing waits in it.
type CustomerEmailChat struct{ TenantID, ChannelID, SenderID string }

func (c CustomerEmailChat) waiting(ctx context.Context) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.CustomerEmail{}).
		Where("tenant_id = ? AND source_channel_id = ? AND sender_zalo_id = ? AND status = ? AND expires_at > ?",
			c.TenantID, c.ChannelID, c.SenderID, models.WorkNoticeDraft, time.Now())
}

// Asked reports whether an email waits for this person's yes, also when it
// still has to be shown to them.
func (c CustomerEmailChat) Asked(ctx context.Context) bool { return c.writer(ctx) != "" }

// Keep hands a chat that no agent holds any more to the one whose email waits
// here: no other may have the tool to send it. An agent that answered since
// keeps the chat, and with it a yes to what it asked. The first message after
// the email was shown goes to its writer in any case: it may have been shown
// under the answer of another agent.
func (c CustomerEmailChat) Keep(ctx context.Context, plan *agents.Plan) {
	if !plan.NeedsRouting() || (!c.justShown(ctx) && plan.Selection.Reason == agents.ReasonSticky) {
		return
	}
	if key := c.writer(ctx); key != "" {
		plan.StickTo(key)
	}
}

// writer is the agent that wrote the last waiting email.
func (c CustomerEmailChat) writer(ctx context.Context) string {
	if db.DB == nil || c.SenderID == "" {
		return ""
	}
	var keys []string
	if err := c.waiting(ctx).Order("created_at DESC, id").Limit(1).Pluck("agent_key", &keys).Error; err != nil {
		log.Printf("[customer-email] channel %s: read what waits: %v", c.ChannelID, err)
	}
	return strings.Join(keys, "")
}

// CustomerEmailDrafts are the emails the bot drafted while answering one
// message. Whoever sends that answer shows them under it.
type CustomerEmailDrafts struct {
	rows []models.CustomerEmail
	// left: they are from an earlier message, whose answer did not show them.
	left bool
}

// Drafted finds the emails to show under the answer to turnID: those drafted
// for it, and any whose own answer never reached the person.
func (c CustomerEmailChat) Drafted(ctx context.Context, turnID string) CustomerEmailDrafts {
	var drafts CustomerEmailDrafts
	if db.DB == nil || c.SenderID == "" || turnID == "" {
		return drafts
	}
	if err := c.waiting(ctx).Select("id", "kind", "read_back", "body", "draft_turn_id").Where("draft_turn_id = ? OR shown_at IS NULL", turnID).Order("created_at, id").Find(&drafts.rows).Error; err != nil {
		// Not shown, so never sent: the person is asked again.
		log.Printf("[customer-email] channel %s: read the drafts to show: %v", c.ChannelID, err)
	}
	drafts.left = !slices.ContainsFunc(drafts.rows, func(row models.CustomerEmail) bool { return row.DraftTurnID == turnID })
	return drafts
}

// None reports that the answer has no email to show.
func (d CustomerEmailDrafts) None() bool { return len(d.rows) == 0 }

// Under puts the emails under reply, whole, in one message. Without room for
// both, the bot's words about the emails it just wrote give way; the answer to
// something else does not, and emails left from before wait for the next one.
func (d *CustomerEmailDrafts) Under(reply string) string {
	if d.None() {
		return reply
	}
	own, parts := strings.TrimSpace(reply), make([]string, len(d.rows))
	for i, row := range d.rows {
		parts[i] = row.ReadBack
		// The bot read it back itself: once is enough. A chat message may be
		// one word, or the cancelling of one: that proves nothing.
		if body := squeeze(row.Body); (row.Kind == "" || utf8.RuneCountInString(body) >= 40) && strings.Contains(squeeze(own), body) {
			own = ""
		}
	}
	text := strings.Join(parts, CustomerEmailGap)
	if whole := own + CustomerEmailGap + text; own != "" && len(utf16.Encode([]rune(whole))) <= CustomerEmailTextLimit {
		return whole
	}
	if own != "" && d.left {
		d.rows = nil
		return reply
	}
	return text
}

// ShowLeft shows, in a message of its own, what no answer has shown yet. It
// follows an answer that no agent wrote.
func (c CustomerEmailChat) ShowLeft(ctx context.Context, turnID string, send func(text string) error) {
	drafts := c.Drafted(ctx, turnID)
	if drafts.None() {
		return
	}
	err := send(drafts.Under(""))
	if err == nil {
		err = c.Shown(ctx, drafts.IDs(), time.Now())
	}
	if err != nil {
		log.Printf("[customer-email] channel %s: show what waits: %v", c.ChannelID, err)
	}
}

// IDs name the emails.
func (d CustomerEmailDrafts) IDs() []string {
	ids := make([]string, len(d.rows))
	for i, row := range d.rows {
		ids[i] = row.ID
	}
	return ids
}

// Shown notes that Zalo delivered the text of Under with these emails at that
// time: from here the person can agree.
func (c CustomerEmailChat) Shown(ctx context.Context, ids []string, at time.Time) error {
	if len(ids) == 0 || c.SenderID == "" {
		return nil
	}
	// Also when the turn's own time is up: the person has the message.
	ctx = context.WithoutCancel(ctx)
	if db.RedisClient != nil {
		if err := db.RedisClient.Set(ctx, c.shownKey(), 1, customerEmailShownFor).Err(); err != nil {
			log.Printf("[customer-email] channel %s: note who answers next: %v", c.ChannelID, err)
		}
	}
	return c.waiting(ctx).Where("id IN ?", ids).Update("shown_at", at.UTC()).Error
}

// customerEmailShownFor is longer than an email waits.
const customerEmailShownFor = time.Hour

func (c CustomerEmailChat) shownKey() string {
	return "customer_email_shown:" + c.ChannelID + ":" + c.SenderID
}

// justShown reports whether no message of this person has come since an email
// was shown here. It says so once.
func (c CustomerEmailChat) justShown(ctx context.Context) bool {
	if db.RedisClient == nil || c.SenderID == "" {
		return false
	}
	gone, err := db.RedisClient.Del(ctx, c.shownKey()).Result()
	if err != nil {
		log.Printf("[customer-email] channel %s: read who answers next: %v", c.ChannelID, err)
	}
	return gone > 0
}

// CustomerEmailGap stands between the emails of one answer.
const CustomerEmailGap = "\n\n"

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }
