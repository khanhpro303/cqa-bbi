package appchat

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The chat on Telegram: a member's own bot, and what waits to be asked or sent
// through it. A message is written down before Telegram is told that it came,
// and an answer before it is worked on, so a restart loses and doubles neither.
// Rows are locked in one order everywhere: membership, chat, bot, items.

const (
	// TelegramWaiting bounds what one member's bot has waiting.
	TelegramWaiting = 30
	// TelegramHold is how long a server that stopped keeps others off a bot.
	TelegramHold = 45 * time.Second
	telegramKeep = 48 * time.Hour
)

var (
	// ErrTelegramFull: TelegramWaiting messages wait already.
	ErrTelegramFull = errors.New("app chat: too much waits on Telegram")
	// ErrTelegramTaken: another member connected this bot.
	ErrTelegramTaken = errors.New("app chat: the Telegram bot belongs to somebody else")
	// ErrTelegramGone: the messages of a question were taken back meanwhile
	// (/dung, the bot disconnected) or asked by another server.
	ErrTelegramGone = errors.New("app chat: the messages do not wait any more")
)

// quiet is the database without its logger, which would write what members
// say, or the token of their bot, to the server's log.
func (s Store) quiet(ctx context.Context) *gorm.DB {
	return s.DB.Session(&gorm.Session{Context: ctx, Logger: logger.Discard})
}

// Telegram is the member's bot; ErrNotFound when they have none.
func (s Store) Telegram(ctx context.Context, owner Owner) (models.AppChatTelegram, error) {
	var bot models.AppChatTelegram
	err := found(owner.scope(s.quiet(ctx)).Take(&bot).Error)
	return bot, err
}

// TelegramHook is the bot Telegram calls about at hook.
func (s Store) TelegramHook(ctx context.Context, hook string) (models.AppChatTelegram, error) {
	var bot models.AppChatTelegram
	err := found(s.quiet(ctx).Where("hook = ?", hook).Take(&bot).Error)
	return bot, err
}

// ConnectTelegram saves the member's bot in place of the one they had.
func (s Store) ConnectTelegram(ctx context.Context, bot models.AppChatTelegram) error {
	bot.CreatedAt = time.Now().UTC().Truncate(time.Millisecond)
	owner := Owner{TenantID: bot.TenantID, UserID: bot.UserID}
	return db.TransactionRetryingDeadlock(s.quiet(ctx), func(tx *gorm.DB) error {
		// Whoever is leaving the company holds this row.
		if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Take(&models.UserTenant{}).Error); err != nil {
			return err
		}
		var others int64
		if err := tx.Model(&models.AppChatTelegram{}).Where("bot_id = ? AND NOT (tenant_id = ? AND user_id = ?)", bot.BotID, bot.TenantID, bot.UserID).
			Count(&others).Error; err != nil {
			return err
		}
		if others > 0 {
			return ErrTelegramTaken
		}
		if err := forgetTelegram(tx, owner); err != nil {
			return err
		}
		return tx.Create(&bot).Error
	})
}

// ForgetTelegram removes the member's bot and what waits on it. hook, when set,
// is the bot meant: one connected since stays.
func (s Store) ForgetTelegram(ctx context.Context, owner Owner, hook string) error {
	return db.TransactionRetryingDeadlock(s.quiet(ctx), func(tx *gorm.DB) error {
		var bot models.AppChatTelegram
		if err := owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Limit(1).Find(&bot).Error; err != nil || hook != "" && bot.Hook != hook {
			return err
		}
		return forgetTelegram(tx, owner)
	})
}

func forgetTelegram(tx *gorm.DB, owner Owner) error {
	if err := owner.scope(tx).Delete(&models.AppChatTelegram{}).Error; err != nil {
		return err
	}
	return owner.scope(tx).Delete(&models.AppChatTelegramItem{}).Error
}

// SetTelegram changes columns of the bot at hook.
func (s Store) SetTelegram(ctx context.Context, hook string, change map[string]any) error {
	return s.quiet(ctx).Model(&models.AppChatTelegram{}).Where("hook = ?", hook).UpdateColumns(change).Error
}

// PairTelegram makes account the one the bot at hook answers, for the code it
// sent. The code works once; false when it is not the one, or too old.
func (s Store) PairTelegram(ctx context.Context, hook, code string, account int64, name string) (bool, error) {
	if code == "" || account == 0 {
		return false, nil
	}
	paired := s.quiet(ctx).Model(&models.AppChatTelegram{}).
		Where("hook = ? AND account_id = 0 AND CAST(pair_code AS BINARY) = CAST(? AS BINARY) AND pair_until > ?", hook, code, time.Now().UTC()).
		UpdateColumns(map[string]any{"account_id": account, "account_name": clip(name, 200), "pair_code": "", "pair_until": nil, "problem": ""})
	return paired.RowsAffected == 1, paired.Error
}

// QueueTelegram writes down a message the bot's account sent, once: false when
// Telegram delivers it again, or the bot is another's by now.
func (s Store) QueueTelegram(ctx context.Context, hook string, account, update int64, message []byte) (bool, error) {
	queued := false
	err := db.TransactionRetryingDeadlock(s.quiet(ctx), func(tx *gorm.DB) error {
		queued = false
		var bot models.AppChatTelegram
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("hook = ? AND account_id = ?", hook, account).Limit(1).Find(&bot).Error; err != nil {
			return err
		}
		// Telegram delivers one at a time and repeats the one it is at. After a
		// quiet week its numbers start anywhere, so a lower one is no repeat.
		if bot.Hook == "" || bot.UpdateID == update {
			return nil
		}
		owner := Owner{TenantID: bot.TenantID, UserID: bot.UserID}
		var waiting int64
		if err := owner.scope(tx.Model(&models.AppChatTelegramItem{})).Where("message_id = ''").Count(&waiting).Error; err != nil {
			return err
		}
		if waiting >= TelegramWaiting {
			return ErrTelegramFull
		}
		if err := owner.scope(tx.Model(&models.AppChatTelegram{})).UpdateColumns(map[string]any{"update_id": update, "problem": ""}).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		queued = true
		return tx.Create(&models.AppChatTelegramItem{TenantID: owner.TenantID, UserID: owner.UserID, Message: message, DueAt: now, CreatedAt: now}).Error
	})
	return queued && err == nil, err
}

// AskedOnTelegram is the Question.Then of a question made of items: they are
// done, its answer waits to be sent, and the bot goes on in this chat.
func AskedOnTelegram(owner Owner, items []uint64) func(tx *gorm.DB, chat models.AppChat, answer models.AppChatMessage) error {
	return func(tx *gorm.DB, chat models.AppChat, answer models.AppChatMessage) error {
		if err := tx.Model(&models.AppChat{}).Where("id = ?", chat.ID).UpdateColumn("telegram", true).Error; err != nil {
			return err
		}
		if err := owner.scope(tx.Model(&models.AppChatTelegram{})).UpdateColumn("chat_id", chat.ID).Error; err != nil {
			return err
		}
		taken := owner.scope(tx).Where("id IN ?", items).Delete(&models.AppChatTelegramItem{})
		if taken.Error != nil {
			return taken.Error
		}
		if taken.RowsAffected != int64(len(items)) {
			return ErrTelegramGone
		}
		return sendOnTelegram(tx, owner, answer.ID, answer.CreatedAt)
	}
}

// sendOnTelegram has a message of the chat sent to the member's bot, when it
// has an account.
func sendOnTelegram(tx *gorm.DB, owner Owner, messageID string, now time.Time) error {
	var bot models.AppChatTelegram
	if err := owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Select("hook", "account_id").Limit(1).Find(&bot).Error; err != nil || bot.AccountID == 0 {
		return err
	}
	return tx.Create(&models.AppChatTelegramItem{TenantID: owner.TenantID, UserID: owner.UserID, MessageID: messageID, DueAt: now, CreatedAt: now}).Error
}

// TelegramItems are what waits on the member's bot, oldest first.
func (s Store) TelegramItems(ctx context.Context, owner Owner) ([]models.AppChatTelegramItem, error) {
	var items []models.AppChatTelegramItem
	err := owner.scope(s.quiet(ctx)).Order("id").Limit(2 * TelegramWaiting).Find(&items).Error
	return items, err
}

// TelegramDue lists the members whose bot has something due that no server
// works on.
func (s Store) TelegramDue(ctx context.Context, now time.Time) ([]Owner, error) {
	var owners []Owner
	err := s.DB.WithContext(ctx).Table("app_chat_telegram_items AS i").Distinct("i.tenant_id", "i.user_id").
		Joins("JOIN app_chat_telegrams b ON b.tenant_id = i.tenant_id AND b.user_id = i.user_id").
		Where("i.due_at <= ? AND (b.held_until IS NULL OR b.held_until < ?)", now.UTC(), now.UTC()).Limit(200).Scan(&owners).Error
	return owners, err
}

// HoldTelegram gives holder the member's bot to work on, or keeps it theirs;
// false when another server has it.
func (s Store) HoldTelegram(ctx context.Context, owner Owner, holder string) (bool, error) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	held := owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatTelegram{})).Where("holder = ? OR held_until IS NULL OR held_until < ?", holder, now).
		UpdateColumns(map[string]any{"holder": holder, "held_until": now.Add(TelegramHold)})
	return held.RowsAffected == 1, held.Error
}

// ReleaseTelegram lets others work on the bot.
func (s Store) ReleaseTelegram(ctx context.Context, owner Owner, holder string) error {
	return owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatTelegram{})).Where("holder = ?", holder).
		UpdateColumns(map[string]any{"holder": "", "held_until": nil}).Error
}

// TelegramSent notes how many parts of an item's message are sent.
func (s Store) TelegramSent(ctx context.Context, item uint64, parts int) error {
	return s.quiet(ctx).Model(&models.AppChatTelegramItem{}).Where("id = ?", item).UpdateColumns(map[string]any{"sent": parts, "tries": 0}).Error
}

// TelegramPlain notes that the parts of an item's message from part on (from 1)
// go as plain messages.
func (s Store) TelegramPlain(ctx context.Context, item uint64, part int) error {
	return s.quiet(ctx).Model(&models.AppChatTelegramItem{}).Where("id = ?", item).UpdateColumn("plain_from", part).Error
}

// TelegramHeard keeps a message with what its voice says; ErrTelegramGone when
// it does not wait any more.
func (s Store) TelegramHeard(ctx context.Context, item uint64, message []byte) error {
	saved := s.quiet(ctx).Model(&models.AppChatTelegramItem{}).Where("id = ?", item).UpdateColumns(map[string]any{"message": message, "tries": 0})
	if saved.Error == nil && saved.RowsAffected == 0 {
		return ErrTelegramGone
	}
	return saved.Error
}

// Answering reports whether an answer to the member is being written, in any
// chat: until it is done they can ask nothing else.
func (s Store) Answering(ctx context.Context, owner Owner) (bool, error) {
	var running int64
	err := owner.scope(s.DB.WithContext(ctx).Model(&models.AppChatMessage{})).
		Where("role = ? AND status = ? AND created_at > ?", RoleAssistant, Running, time.Now().UTC().Add(-TurnTimeout-turnGrace)).Count(&running).Error
	return running > 0, err
}

// TelegramLater puts an item off.
func (s Store) TelegramLater(ctx context.Context, item uint64, tries int, until time.Time) error {
	return s.quiet(ctx).Model(&models.AppChatTelegramItem{}).Where("id = ?", item).UpdateColumns(map[string]any{"tries": tries, "due_at": until.UTC()}).Error
}

// TelegramDone removes items.
func (s Store) TelegramDone(ctx context.Context, items ...uint64) error {
	if len(items) == 0 {
		return nil
	}
	return s.quiet(ctx).Where("id IN ?", items).Delete(&models.AppChatTelegramItem{}).Error
}

// PruneTelegram removes what waits on no bot, or has waited too long to be
// meant any more.
func (s Store) PruneTelegram(ctx context.Context, now time.Time) error {
	var ids []uint64 // read first: a DELETE by this condition locks the bots
	err := s.DB.WithContext(ctx).Table("app_chat_telegram_items AS i").
		Joins("LEFT JOIN app_chat_telegrams b ON b.tenant_id = i.tenant_id AND b.user_id = i.user_id").
		Where("b.hook IS NULL OR i.created_at < ?", now.UTC().Add(-telegramKeep)).Limit(500).Pluck("i.id", &ids).Error
	if err != nil {
		return err
	}
	return s.TelegramDone(ctx, ids...)
}

// TelegramChat is a chat of the member, without its messages.
func (s Store) TelegramChat(ctx context.Context, owner Owner, chatID string) (models.AppChat, error) {
	var chat models.AppChat
	err := found(owner.scope(s.DB.WithContext(ctx)).Where("id = ?", chatID).Take(&chat).Error)
	return chat, err
}

// GoOnTelegram has the member's bot go on in a chat of theirs; "" starts one
// with the next question.
func (s Store) GoOnTelegram(ctx context.Context, owner Owner, chatID string) error {
	return db.TransactionRetryingDeadlock(s.quiet(ctx), func(tx *gorm.DB) error {
		if chatID != "" {
			var chat models.AppChat
			if err := found(owner.scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).Select("id").Where("id = ?", chatID).Take(&chat).Error); err != nil {
				return err
			}
			if err := tx.Model(&chat).UpdateColumn("telegram", true).Error; err != nil {
				return err
			}
		}
		return owner.scope(tx.Model(&models.AppChatTelegram{})).UpdateColumns(map[string]any{"chat_id": chatID, "chat_at": time.Now().UTC()}).Error
	})
}
