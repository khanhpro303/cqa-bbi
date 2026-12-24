package models

import "time"

// AssistantChat is a Zalo account's own chat with the bot of a channel that
// asked for the personal assistants of UserID, and when that person, signed in
// on the app, said the account is theirs (nil: not yet). The company's staff
// list says whose account it is too, but managers write that list: alone it
// would let whoever does act as anyone.
type AssistantChat struct {
	ID          string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID    string     `gorm:"type:char(36);not null;uniqueIndex:ux_assistant_chat,priority:1" json:"-"`
	UserID      string     `gorm:"type:char(36);not null;uniqueIndex:ux_assistant_chat,priority:2" json:"-"`
	ChannelID   string     `gorm:"type:char(36);not null;uniqueIndex:ux_assistant_chat,priority:3" json:"channel_id"`
	SenderID    string     `gorm:"type:varchar(128);not null;uniqueIndex:ux_assistant_chat,priority:4" json:"-"`
	ConfirmedAt *time.Time `json:"confirmed_at"`
	CreatedAt   time.Time  `gorm:"not null" json:"created_at"`
}
