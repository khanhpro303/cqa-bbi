package models

import "time"

// CaseMessageLink associates a native Zalo message with a saved complaint.
// A message that reported several issues can point to several cases.
type CaseMessageLink struct {
	ID        string       `gorm:"type:char(64);primaryKey" json:"-"`
	ScopeKey  string       `gorm:"type:char(64);not null;index" json:"-"`
	CaseID    string       `gorm:"type:char(36);not null;index" json:"-"`
	CreatedAt time.Time    `gorm:"not null" json:"-"`
	Case      CustomerCase `gorm:"foreignKey:CaseID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}
