package models

import "time"

// AppChatTelegram is the Telegram bot a member made for themselves and gave
// this app the token of: what they write to it is asked in the in-app chat, as
// them. It answers one Telegram account and no other.
type AppChatTelegram struct {
	TenantID string `gorm:"type:varchar(36);primaryKey"`
	UserID   string `gorm:"type:varchar(36);primaryKey;index:idx_app_chat_telegram_user"`
	// BotID is Telegram's number of the bot. A bot has one webhook, so it
	// belongs to one member of one company.
	BotID    int64  `gorm:"not null;uniqueIndex:idx_app_chat_telegram_bot"`
	Username string `gorm:"size:64;not null"`
	Name     string `gorm:"size:255;not null;default:''"`
	Token    string `gorm:"type:text;not null"` // encrypted
	// Hook names the bot in the address Telegram calls.
	Hook string `gorm:"type:varchar(64);not null;uniqueIndex:idx_app_chat_telegram_hook"`
	// PairCode, until PairUntil, makes whoever sends it the bot's account.
	PairCode  string     `gorm:"type:varchar(64);not null;default:''"`
	PairUntil *time.Time `gorm:"type:datetime(3)"`
	// AccountID is the Telegram account the bot answers; 0 until paired.
	AccountID   int64  `gorm:"not null;default:0"`
	AccountName string `gorm:"size:255;not null;default:''"`
	// ChatID is the in-app chat being continued on Telegram.
	ChatID string `gorm:"type:varchar(36);not null;default:''"`
	// ChatAt is when the member last picked that chat there.
	ChatAt *time.Time `gorm:"type:datetime(3)"`
	// UpdateID is the last update Telegram delivered.
	UpdateID int64 `gorm:"not null;default:0"`
	// Problem is a code: why the bot cannot write to its account.
	Problem string `gorm:"size:32;not null;default:''"`
	// Holder is the server working on what waits, until HeldUntil.
	Holder    string     `gorm:"type:varchar(36);not null;default:''"`
	HeldUntil *time.Time `gorm:"type:datetime(3)"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
}

// AppChatTelegramItem is one thing that waits: a message to ask (Message), or
// an answer or a report to send (MessageID). It is deleted once done.
type AppChatTelegramItem struct {
	ID       uint64 `gorm:"primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null;index:idx_app_chat_telegram_item,priority:1"`
	UserID   string `gorm:"type:varchar(36);not null;index:idx_app_chat_telegram_item,priority:2"`
	// Message is what the member wrote, as Telegram gave it.
	Message []byte `gorm:"type:mediumtext"`
	// MessageID is the message of the in-app chat to send, Sent how many of
	// its parts are there already.
	MessageID string `gorm:"type:varchar(36);not null;default:''"`
	Sent      int    `gorm:"not null;default:0"`
	// PlainFrom, when not 0, is the part (from 1) from which on Telegram
	// refused drawn tables: these parts are counted as plain messages.
	PlainFrom int       `gorm:"not null;default:0"`
	Tries     int       `gorm:"not null;default:0"`
	DueAt     time.Time `gorm:"type:datetime(3);not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}
