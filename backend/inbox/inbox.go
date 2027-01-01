// Package inbox lets members answer customers from CQA's Messages page. One
// core queues, sends and records the messages of every channel; a Route only
// delivers one message on its channel. For the bots of a channel such a message
// is one a person typed by hand on the channel's own app.
package inbox

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Kinds and states of an outgoing message.
const (
	Text  = "text"
	Image = "image"
	File  = "file"

	// Scheduled: it waits for its time (InboxOutgoing.SendAt), in nobody's way.
	Scheduled = "scheduled"

	Queued  = "queued"
	Sending = "sending"
	Sent    = "sent"
	Failed  = "failed"
	// Unknown: it may have arrived. It is never sent again unless the member
	// asks for it.
	Unknown = "unknown"
)

// Reasons why a conversation cannot be answered from CQA.
const (
	ReasonNoPermission   = "no_permission"
	ReasonChannelOff     = "channel_off"
	ReasonAccountChanged = "account_changed"
	ReasonUnsupported    = "unsupported"
	ReasonNotConfigured  = "not_configured"
	ReasonNoPageToken    = "no_page_token"
	// ReasonCompanyAccount: the chat is on the company's Zalo, which takes
	// models.PermCompanyZalo on top of answering customers.
	ReasonCompanyAccount = "company_account"
	// ReasonStaffAccount: the chat is on a Zalo that is a colleague's own.
	ReasonStaffAccount = "staff_account"
)

// Whose Zalo a conversation is on, for the member who looks at it.
const (
	AccountMine    = "mine"
	AccountStaff   = "staff" // a colleague's, or one whose owner has left
	AccountCompany = "company"
)

// Why a message was not sent, in codes the page translates.
const (
	CodeChannelOff     = "channel_off"
	CodeGatewayOffline = "gateway_offline"
	CodeExpired        = "expired"
	CodeRejected       = "rejected"
	CodeWindowClosed   = "window_closed"
	CodeQuota          = "quota"
	CodeFile           = "file_unsupported"
	CodeFileLarge      = "file_too_large"
	CodeInterrupted    = "interrupted"
	// CodeNoAccess: Pancake, the only way that says so, does not take the Page's
	// token; the owner has to save another.
	CodeNoAccess = "no_access"
	// CodeNoPermission: the member lost the right to write with this account
	// between pressing send and the message's turn.
	CodeNoPermission = "no_permission"
	// CodeConversationGone: the conversation of a scheduled message was deleted.
	CodeConversationGone = "conversation_gone"
)

// MaxAhead is how far ahead a message can be scheduled.
const MaxAhead = 30 * 24 * time.Hour

var (
	ErrNotFound = errors.New("inbox: not found")
	ErrInvalid  = errors.New("inbox: invalid message")
	ErrFile     = errors.New("inbox: this kind of file cannot be sent")
	ErrTooLarge = errors.New("inbox: file too large")
	// ErrWhen: the time to send at has passed or is too far ahead.
	ErrWhen = errors.New("inbox: invalid time to send at")
	// ErrTooLate: the message is being sent, may have been, or was.
	ErrTooLate = errors.New("inbox: too late to take the message back")
	// ErrUnavailable: the channel cannot be reached and nothing was sent.
	ErrUnavailable = errors.New("inbox: channel unavailable")
	// ErrUnknown: nobody will ever know whether it was sent.
	ErrUnknown = errors.New("inbox: no receipt")
)

// Refused is a message the channel certainly did not deliver and will not.
type Refused struct{ Code string }

func (r Refused) Error() string { return "inbox: refused: " + r.Code }

// CannotSend says why a conversation takes no message.
type CannotSend struct{ Reason string }

func (c CannotSend) Error() string { return "inbox: cannot send: " + c.Reason }

// Ability is what can be sent into a conversation.
type Ability struct {
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
	MaxText   int    `json:"max_text"`
	MaxFiles  int    `json:"max_files"`
	MaxFileMB int    `json:"max_file_mb"`
	// MaxTotalMB is for all files of one press of send.
	MaxTotalMB int      `json:"max_total_mb"`
	Accept     []string `json:"accept"`
	// SenderName is who the customer sees the message from.
	SenderName string `json:"sender_name"`
	// Account is whose Zalo that is, "" on other channels.
	Account string `json:"account,omitempty"`
	OwnerID string `json:"-"` // of an account that is a staff member's own
	// OwnerName is the colleague's whose account it is.
	OwnerName string `json:"account_owner,omitempty"`

	folder string // Route.Folder
}

// Outgoing is one message to deliver.
type Outgoing struct {
	// DeliveryID names this attempt: a route may be given the same one again
	// after an interruption.
	DeliveryID string
	Kind       string
	Text       string
	FileName   string
	Data       []byte
}

// Route delivers messages on one type of channel.
type Route interface {
	// Ability is what the conversation takes; the core has checked that the
	// channel is on.
	Ability(ctx context.Context, conn *gorm.DB, channel models.Channel, conversation models.Conversation) (Ability, error)
	// Send delivers one message and returns the channel's ID for it.
	// ErrUnavailable: nothing was sent, try later. Refused: nothing was sent
	// and will not be. ErrUnknown: it may have been, and asking again does not
	// tell. Any other error: it may have been, and with Once asking tells.
	Send(ctx context.Context, channel models.Channel, conversation models.Conversation, out Outgoing) (messageID string, err error)
	// Once: a delivery ID given twice is delivered once.
	Once() bool
	// Folder is where under a conversation's folder its files are kept.
	Folder() string
	// Raw marks the message in the conversation as this channel's own do.
	Raw(channel models.Channel, conversation models.Conversation) map[string]any
}
