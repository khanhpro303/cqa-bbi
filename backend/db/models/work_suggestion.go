package models

import "time"

// WorkSuggestion is something worth doing that the AI saw when it looked
// through the app for somebody (package worksuggest).
type WorkSuggestion struct {
	ID       string `gorm:"type:varchar(36);primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null;index:idx_work_suggestion_list,priority:1;index:idx_work_suggestion_group,priority:1"`
	// Audience is whom the AI looked for: worksuggest.Managers, or a user. ""
	// marks one from when it read a single group at a time: everything it rests
	// on is of GroupID, and whoever may read that group may read it.
	Audience string `gorm:"type:varchar(36);not null;default:''"`
	// Rights are the grants the AI read by, for a user (JSON array): whoever has
	// lost one of them does not see what was read by it.
	Rights []byte `gorm:"type:json"`
	// GroupIDs are the CRM groups among colleagues it rests on (JSON array).
	GroupIDs []byte `gorm:"column:group_ids;type:json"`
	// GroupID is a CRM group, ConversationID its chat, when Audience is "".
	GroupID        string `gorm:"type:varchar(36);not null;index:idx_work_suggestion_group,priority:2"`
	ConversationID string `gorm:"type:varchar(36);not null"`
	Title          string `gorm:"size:200;not null"`
	// Reason is what the AI saw, Todo what it suggests, as one would ask for it.
	Reason string `gorm:"type:text;not null"`
	Todo   string `gorm:"type:text;not null"`
	// Tool is what of the app does it: a tool of the in-app chat, or
	// "app_do:<action>". "" when people have to.
	Tool string `gorm:"size:64;not null;default:''"`
	// Evidence is what it rests on (JSON array of worksuggest.Because; older
	// rows have message IDs).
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
	// Notes are what the AI wrote down for itself per day (JSON array), from
	// before it kept them for a whole look (WorkSuggestionLook).
	Notes []byte `gorm:"type:json"`
	// Problem is why the last reading did not get through, "" when it did.
	Problem   string     `gorm:"size:40;not null;default:''"`
	ReadAt    *time.Time `gorm:"type:datetime(3)"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
}

// WorkSuggestionLook is how the AI stands with looking through the app for
// somebody.
type WorkSuggestionLook struct {
	TenantID string `gorm:"type:varchar(36);primaryKey"`
	// Audience is worksuggest.Managers, or a user.
	Audience string `gorm:"type:varchar(36);primaryKey"`
	// Notes are what it wrote down for its next looks (JSON array), Rights the
	// grants they were read by, for a user.
	Notes  []byte `gorm:"type:json"`
	Rights []byte `gorm:"type:json"`
	// Places are how far it read the chosen groups for a user (JSON object by
	// group); for managers WorkSuggestionGroup says.
	Places []byte `gorm:"type:json"`
	// Pages are the pages it read in the last look (JSON array of their names).
	Pages []byte `gorm:"type:json"`
	// Problem is why the last look did not get through, "" when it did.
	Problem   string     `gorm:"size:40;not null;default:''"`
	LookedAt  *time.Time `gorm:"type:datetime(3)"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
}

// WorkSuggestionReader is where a person is told that there are new ones.
type WorkSuggestionReader struct {
	TenantID string `gorm:"type:varchar(36);primaryKey"`
	UserID   string `gorm:"type:varchar(36);primaryKey"`
	ChatID   string `gorm:"type:varchar(36);not null;default:''"`
}
