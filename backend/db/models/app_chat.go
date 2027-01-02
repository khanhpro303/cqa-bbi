package models

import "time"

// AppChat is one conversation of a member with the in-app assistant
// (package appchat). It is private to that member: nobody else in the company
// reads it, managers included.
type AppChat struct {
	ID        string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID  string    `gorm:"type:varchar(36);not null;index:idx_app_chat_list,priority:1" json:"-"`
	UserID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_list,priority:2" json:"-"`
	Title     string    `gorm:"size:160;not null;default:''" json:"title"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null" json:"created_at"`
	UpdatedAt time.Time `gorm:"type:datetime(3);not null;index:idx_app_chat_list,priority:3" json:"updated_at"`
	// NewsAt is when the last report came that the member has not seen yet
	// (AppChatMessage.Report); nil when there is none.
	NewsAt *time.Time `gorm:"type:datetime(3)" json:"news_at,omitempty"`
	// Private: a customer's data came into the chat by a way its messages do
	// not tell (appchat.Store.MarkPrivate). It stays closed to the web.
	Private bool `gorm:"not null;default:false" json:"-"`
	// Telegram: the member used this chat on Telegram, so it says there too
	// what an agent reports in it (AppChatTelegram).
	Telegram bool `gorm:"not null;default:false" json:"telegram,omitempty"`
	// ConversationID is the customer conversation the chat was opened beside
	// on the Messages page, AnchorMessageID the message it was opened on.
	ConversationID  string `gorm:"type:varchar(36);not null;default:'';index:idx_app_chat_conversation" json:"conversation_id,omitempty"`
	AnchorMessageID string `gorm:"type:varchar(36);not null;default:''" json:"anchor_message_id,omitempty"`
	// SuggestionID is the work suggestion the chat was opened to do.
	SuggestionID string `gorm:"type:varchar(36);not null;default:''" json:"suggestion_id,omitempty"`
}

// AppChatMessage is one message. An answer is written when its turn starts
// (Status running) and filled when it ends.
type AppChatMessage struct {
	ID       string `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:varchar(36);not null;index:idx_app_chat_turn,priority:1" json:"-"`
	UserID   string `gorm:"type:varchar(36);not null;index:idx_app_chat_turn,priority:2" json:"-"`
	ChatID   string `gorm:"type:varchar(36);not null;index:idx_app_chat_message,priority:1" json:"chat_id"`
	Role     string `gorm:"size:16;not null;index:idx_app_chat_turn,priority:3" json:"role"`
	Status   string `gorm:"size:16;not null" json:"status"`
	Text     string `gorm:"type:mediumtext" json:"text"`
	// Page is what the member had open when they asked.
	Page string `gorm:"size:200;not null;default:''" json:"page,omitempty"`
	// Steps are the tools the answer used: names and outcomes, never their
	// arguments or results.
	Steps []byte `gorm:"type:json" json:"-"`
	// Charts are the charts the answer shows, with their data (appchat.Chart):
	// part of what it says, like Text.
	Charts []byte `gorm:"type:json" json:"-"`
	// Mentions are the agents a question names with @ (appchat.Mention).
	Mentions []byte `gorm:"type:json" json:"-"`
	// Report is what a report is about (appchat.Report); Text is what the
	// agent asks or did. The four below are the news it tells: run number
	// TaskRun of task TaskID, of the work TaskRootID, came to TaskStatus.
	Report     []byte `gorm:"type:json" json:"-"`
	TaskRootID string `gorm:"type:varchar(36);not null;default:'';index:idx_app_chat_message_work" json:"-"`
	TaskID     string `gorm:"type:varchar(36);not null;default:'';index:idx_app_chat_message_task" json:"-"`
	TaskRun    int    `gorm:"not null;default:0" json:"-"`
	TaskStatus string `gorm:"size:32;not null;default:''" json:"-"`
	// Error is a code the app translates.
	Error     string    `gorm:"size:64;not null;default:''" json:"error,omitempty"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null;index:idx_app_chat_message,priority:2;index:idx_app_chat_turn,priority:4" json:"created_at"`
	UpdatedAt time.Time `gorm:"type:datetime(3);not null" json:"updated_at"`
}

// AppChatAction is a change the assistant prepared for the member to confirm.
// Nothing runs before they do, and it runs once.
type AppChatAction struct {
	ID        string `gorm:"type:varchar(36);primaryKey"`
	TenantID  string `gorm:"type:varchar(36);not null;index:idx_app_chat_action_user,priority:1"`
	UserID    string `gorm:"type:varchar(36);not null;index:idx_app_chat_action_user,priority:2"`
	ChatID    string `gorm:"type:varchar(36);not null;index:idx_app_chat_action_chat"`
	MessageID string `gorm:"type:varchar(36);not null"`
	Tool      string `gorm:"size:64;not null"`
	// Arguments is what runs on confirmation, as checked when it was prepared.
	Arguments []byte `gorm:"type:json"`
	// Card is what the member reads before confirming.
	Card   []byte `gorm:"type:json"`
	Status string `gorm:"size:16;not null;index:idx_app_chat_action_user,priority:3"`
	Result string `gorm:"type:text"`
	// RefID is the order draft (models.OrderAction) of an order action.
	RefID     string    `gorm:"type:varchar(36);not null;default:''"`
	ExpiresAt time.Time `gorm:"type:datetime(3);not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
	UpdatedAt time.Time `gorm:"type:datetime(3);not null"`
}

// AppChatFile is a file the member sent with a question.
type AppChatFile struct {
	ID          string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	TenantID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_file_user,priority:1" json:"-"`
	UserID      string    `gorm:"type:varchar(36);not null;index:idx_app_chat_file_user,priority:2" json:"-"`
	ChatID      string    `gorm:"type:varchar(36);not null;index:idx_app_chat_file_chat" json:"-"`
	MessageID   string    `gorm:"type:varchar(36);not null" json:"-"`
	Name        string    `gorm:"size:160;not null" json:"name"`
	ContentType string    `gorm:"size:120;not null" json:"content_type"`
	Size        int       `gorm:"not null" json:"size"`
	Data        []byte    `gorm:"type:longblob" json:"-"`
	CreatedAt   time.Time `gorm:"type:datetime(3);not null" json:"-"`
}

// AppChatFileReading is a page of such a file as an AI model copied it out: it
// is paid for once.
type AppChatFileReading struct {
	FileID    string    `gorm:"type:varchar(36);primaryKey"`
	Page      int       `gorm:"primaryKey;autoIncrement:false"`
	TenantID  string    `gorm:"type:varchar(36);not null;index:idx_app_chat_reading_user,priority:1"`
	UserID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_reading_user,priority:2"`
	ChatID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_reading_chat"`
	Text      string    `gorm:"type:mediumtext;not null"`
	Cut       bool      `gorm:"not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}

// AppChatTask is a work the member gave an agent from a chat, while the chat is
// to hear of it. The task engine knows nothing of it: what is news is read from
// the tasks (api/handlers/app_chat_reports.go).
type AppChatTask struct {
	RootID    string    `gorm:"type:varchar(36);primaryKey"`
	TenantID  string    `gorm:"type:varchar(36);not null;index:idx_app_chat_task_user,priority:1"`
	UserID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_task_user,priority:2"`
	ChatID    string    `gorm:"type:varchar(36);not null;index:idx_app_chat_task_chat"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}
