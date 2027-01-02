package models

import "time"

// WorkSuggestion is something worth doing that the AI saw in an internal Zalo
// group (package worksuggest). Everything it read to write one is of GroupID,
// so whoever may read that group may read the whole of it.
type WorkSuggestion struct {
	ID       string `gorm:"type:varchar(36);primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null;index:idx_work_suggestion_list,priority:1;index:idx_work_suggestion_group,priority:1"`
	// GroupID is the CRM group, ConversationID its chat.
	GroupID        string `gorm:"type:varchar(36);not null;index:idx_work_suggestion_group,priority:2"`
	ConversationID string `gorm:"type:varchar(36);not null"`
	Title          string `gorm:"size:200;not null"`
	// Reason is what the AI saw, Todo what it suggests, as one would ask for it.
	Reason string `gorm:"type:text;not null"`
	Todo   string `gorm:"type:text;not null"`
	// Tool is the one of the app that does it, "" when people have to.
	Tool string `gorm:"size:64;not null;default:''"`
	// Evidence are the IDs of the messages it rests on (JSON array).
	Evidence []byte `gorm:"type:json"`
	// At is the time it is about, when the messages name one.
	At *time.Time `gorm:"type:datetime(3)"`
	// Unsure: the AI would rather have someone look than leave it out.
	Unsure bool `gorm:"not null;default:false"`
	// Rank orders what one reading found, the most useful first.
	Rank int `gorm:"column:rank_no;not null;default:0"`
	// WorkID is the internal work that looks like the same thing.
	WorkID string `gorm:"type:varchar(36);not null;default:''"`
	// TakenBy last asked the app to do it, in a chat of theirs.
	TakenBy string     `gorm:"type:varchar(36);not null;default:''"`
	TakenAt *time.Time `gorm:"type:datetime(3)"`
	// DoneAt closes it for everyone; DoneBy is "" when the AI read that it was.
	DoneBy string     `gorm:"type:varchar(36);not null;default:''"`
	DoneAt *time.Time `gorm:"type:datetime(3);index:idx_work_suggestion_list,priority:2"`
	// SeenAt is when a reading last came upon it.
	SeenAt    time.Time `gorm:"type:datetime(3);not null;index:idx_work_suggestion_list,priority:3"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}

// WorkSuggestionMark is one person's word on a suggestion. It hides it from
// them alone.
type WorkSuggestionMark struct {
	SuggestionID string    `gorm:"type:varchar(36);primaryKey"`
	UserID       string    `gorm:"type:varchar(36);primaryKey"`
	TenantID     string    `gorm:"type:varchar(36);not null;index"`
	Mark         string    `gorm:"size:16;not null"`
	CreatedAt    time.Time `gorm:"type:datetime(3);not null"`
}

// WorkSuggestionGroup is an internal group the company lets the AI read, and
// how far it has.
type WorkSuggestionGroup struct {
	TenantID string `gorm:"type:varchar(36);primaryKey"`
	GroupID  string `gorm:"type:varchar(36);primaryKey"`
	// ReadTo and ReadToID are the last message read, by when it reached the app.
	ReadTo   *time.Time `gorm:"type:datetime(3)"`
	ReadToID string     `gorm:"type:varchar(36);not null;default:''"`
	// Notes are what the AI wrote down for itself per day (JSON array).
	Notes []byte `gorm:"type:json"`
	// Problem is why the last reading did not get through, "" when it did.
	Problem   string     `gorm:"size:40;not null;default:''"`
	ReadAt    *time.Time `gorm:"type:datetime(3)"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
}

// WorkSuggestionReader is where a person is told that there are new ones.
type WorkSuggestionReader struct {
	TenantID string `gorm:"type:varchar(36);primaryKey"`
	UserID   string `gorm:"type:varchar(36);primaryKey"`
	ChatID   string `gorm:"type:varchar(36);not null;default:''"`
}
