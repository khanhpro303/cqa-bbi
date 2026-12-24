package models

import "time"

// GoogleIdentity links one Google account to one local user. The user proved
// that they control the account by signing in with it; Google tokens are
// verified and discarded, never stored.
//
// Subject is the identity: Google never reuses it. Email is what files are
// shared with, so it is refreshed at every sign-in.
type GoogleIdentity struct {
	UserID    string    `gorm:"type:char(36);primaryKey" json:"-"`
	Subject   string    `gorm:"type:varchar(255) CHARACTER SET ascii COLLATE ascii_bin;not null;uniqueIndex" json:"-"`
	Email     string    `gorm:"type:varchar(255);not null" json:"-"`
	CreatedAt time.Time `gorm:"not null" json:"-"`
	UpdatedAt time.Time `gorm:"not null" json:"-"`

	User User `gorm:"foreignKey:UserID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

func (GoogleIdentity) TableName() string { return "google_identities" }
