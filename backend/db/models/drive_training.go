package models

import (
	"slices"
	"strings"
	"time"
)

// Second brain: members teach the connected Drive folder (the company's
// Obsidian vault) by chatting (drivekb/draft.go, drivekb/save.go).

// States of a DriveNoteDraft.
const (
	NoteDraft    = "draft"    // waits for the person's yes
	NoteReplaced = "replaced" // a newer draft of the same note took its place
	NoteExpired  = "expired"
	NoteSaving   = "saving" // confirmed; the server finishes it, whatever happens to the chat
	NoteSaved    = "saved"  // the note is on Google Drive
	NoteFailed   = "failed" // nothing was written
)

// NoteOnPage is the Code of a draft made on Zalo that is shown and agreed to on
// a page of the app, behind the link that the reply on Zalo gives. Nobody can
// agree to it by typing: it is no number.
const NoteOnPage = "page"

// DriveNoteDraft is one note a member asked the bot to write into the vault:
// the exact text they were shown, and how far saving it got. Content and
// Preview are dropped once it is on Google Drive or given up.
type DriveNoteDraft struct {
	ID       string `gorm:"type:char(36);primaryKey"`
	TenantID string `gorm:"type:char(36);not null;index:idx_drive_draft_open,priority:1;index:idx_drive_draft_file,priority:1"`
	UserID   string `gorm:"type:char(36);not null;index:idx_drive_draft_open,priority:2"`
	Status   string `gorm:"type:varchar(20);not null;index:idx_drive_draft_open,priority:3;index:idx_drive_draft_due,priority:1"`
	// Code is what the person types on Zalo to agree, or NoteOnPage; empty for
	// a card.
	Code string `gorm:"type:varchar(8);not null;default:''"`
	// Turn is the turn on Zalo whose reply shows the draft (engine.SecondBrainGrant).
	Turn string `gorm:"type:varchar(36);not null;default:''"`

	FolderID string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null"`
	// IsNew: the note does not exist yet. Google gave FileID before it is written,
	// so that writing it twice cannot make two notes.
	IsNew    bool   `gorm:"not null;default:false"`
	FileID   string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null;default:'';index:idx_drive_draft_file,priority:2"`
	ParentID string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null;default:''"`
	Name     string `gorm:"type:varchar(512);not null"` // of the file, with .md
	Path     string `gorm:"type:text"`
	// BaseMD5 is the version an edit was made from, NewMD5 that of Content.
	BaseMD5 string `gorm:"column:base_md5;type:char(32);not null;default:''"`
	NewMD5  string `gorm:"column:new_md5;type:char(32);not null;default:''"`
	Content string `gorm:"type:mediumtext"`
	// Preview is what changes, as the person is shown it: on Zalo the whole
	// text with the code at its end.
	Preview string `gorm:"type:mediumtext"`

	// Notice is what the reply on Zalo shows in place of Preview (NoteOnPage).
	Notice string `gorm:"type:text"`

	// The access tags of the note before and after, without the prefix.
	TagsBefore KnowledgeTagList `gorm:"type:json"`
	Tags       KnowledgeTagList `gorm:"type:json"`
	// RightsMD5 is of what Tags opened the note to when the person was shown it
	// (drivekb.rightsSum).
	RightsMD5 string `gorm:"column:rights_md5;type:char(32);not null;default:''"`

	// Work says in a few words what was done, By who agreed to it: both go to
	// the log of the vault.
	Work string `gorm:"type:varchar(500);not null;default:''"`
	By   string `gorm:"column:by_name;type:varchar(255);not null;default:''"`
	// The lines for the tables of contents. An empty one is not written.
	IndexHeading string `gorm:"type:varchar(255);not null;default:''"`
	IndexLine    string `gorm:"type:text"`
	MapHeading   string `gorm:"type:varchar(255);not null;default:''"`
	MapLine      string `gorm:"type:text"`

	// Done lists the steps that are finished, Skipped those given up, as
	// "step: why" (drivekb.Err*).
	Done      KnowledgeTagList `gorm:"type:json"`
	Skipped   KnowledgeTagList `gorm:"type:json"`
	Error     string           `gorm:"type:varchar(60);not null;default:''"`
	Attempts  int              `gorm:"not null;default:0"`
	NextTryAt *time.Time       `gorm:"precision:3;index:idx_drive_draft_due,priority:2"`

	ExpiresAt   time.Time  `gorm:"precision:3;not null"`
	ConfirmedAt *time.Time `gorm:"precision:3"`
	CreatedAt   time.Time  `gorm:"precision:3;not null"`
	UpdatedAt   time.Time  `gorm:"precision:3;not null"`
}

func (DriveNoteDraft) TableName() string { return "drive_note_drafts" }

// DriveNoteAuthor is the Google account that owns the notes the bot creates. A
// service account has no storage of its own, so it can edit a note but not
// create one. It belongs to one connected folder: another folder asks again.
type DriveNoteAuthor struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"-"`
	FolderID string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null" json:"-"`
	// Subject is Google's own ID of the account.
	Subject        string `gorm:"type:varchar(64);not null;index" json:"-"`
	Email          string `gorm:"type:varchar(320);not null" json:"email"`
	TokenEncrypted []byte `gorm:"type:blob" json:"-"`
	// Error says why it no longer works (drivekb.ErrAuthor).
	Error       string    `gorm:"type:varchar(60);not null;default:''" json:"error"`
	ConnectedBy string    `gorm:"type:varchar(255);not null;default:''" json:"connected_by"`
	CreatedAt   time.Time `gorm:"not null" json:"connected_at"`
	UpdatedAt   time.Time `gorm:"not null" json:"-"`
}

func (DriveNoteAuthor) TableName() string { return "drive_note_authors" }

// HasDone reports whether a step of saving is finished.
func (d DriveNoteDraft) HasDone(step string) bool { return slices.Contains(d.Done, step) }

// WhySkipped is why a step of saving was given up, empty when it was not.
func (d DriveNoteDraft) WhySkipped(step string) string {
	for _, skipped := range d.Skipped {
		if why, ok := strings.CutPrefix(skipped, step+": "); ok {
			return why
		}
	}
	return ""
}
