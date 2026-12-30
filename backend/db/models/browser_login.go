package models

import "time"

// BrowserLogin is a website sign-in that a person made once in a Steel
// browser. Steel keeps the cookies in a profile: CQA stores no password and no
// cookie, only which profile belongs to which website.
type BrowserLogin struct {
	ID       string `gorm:"size:36;primaryKey"`
	TenantID string `gorm:"size:36;not null;index"`
	Name     string `gorm:"size:120;not null"`
	LoginURL string `gorm:"type:text;not null"`
	// SiteURL is a page of the website that tasks work on. It can differ from
	// the sign-in page, for example with single sign-on.
	SiteURL    string `gorm:"type:text;not null"`
	ProfileID  string `gorm:"size:64;not null;default:''"`
	Status     string `gorm:"size:16;not null;default:''"`
	SignedInAt *time.Time
	// SignedInBy opened the last sign-in window, so the profile holds the
	// cookies of that person.
	SignedInBy string `gorm:"size:36;not null;default:''"`
	// SessionID is the browser a person is signing in with right now.
	SessionID    string `gorm:"size:64;not null;default:''"`
	SessionUntil *time.Time
	// TaskID holds the sign-in for one task at a time: two browsers would
	// overwrite each other's cookies.
	TaskID    string `gorm:"size:36;not null;default:'';index"`
	TaskUntil *time.Time
	// SavingUntil is set while Steel stores the cookies of the last browser: a
	// new one would start with older cookies. SavedAt is Steel's time of the
	// save before that one.
	SavingUntil *time.Time
	SavedAt     string `gorm:"size:40;not null;default:''"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
