package models

import "time"

type User struct {
	ID           string    `gorm:"type:char(36);primaryKey" json:"id"`
	Email        string    `gorm:"type:varchar(255);uniqueIndex;not null" json:"email"`
	PasswordHash string    `gorm:"type:varchar(255);not null" json:"-"`
	Name         string    `gorm:"type:varchar(255)" json:"name"`
	// The avatar they chose: "photo:<uuid>" or "mascot:<name>". Empty shows their
	// linked Zalo photo; read it through db.UserAvatars.
	Avatar       string    `gorm:"type:varchar(64);not null;default:''" json:"-"`
	IsAdmin      bool      `gorm:"default:false" json:"is_admin"`
	TokenVersion int       `gorm:"default:0" json:"-"` // incremented on refresh to revoke old tokens
	Language     string    `gorm:"type:varchar(10);default:'vi'" json:"language"` // vi | en
	// When they first answered the app guide for new users. Until then it opens
	// by itself; see handlers.MarkGuideSeen.
	GuideSeenAt *time.Time `json:"-"`
	CreatedAt   time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt   time.Time  `gorm:"not null" json:"updated_at"`

	Tenants []Tenant `gorm:"many2many:user_tenants;" json:"tenants,omitempty"`
}

type UserTenant struct {
	UserID   string `gorm:"type:char(36);primaryKey" json:"user_id"`
	TenantID    string `gorm:"type:char(36);primaryKey" json:"tenant_id"`
	Role        string `gorm:"type:varchar(20);default:'member'" json:"role"` // owner | admin | member
	Permissions string `gorm:"type:text" json:"permissions"`                 // JSON: {"channels":"rw","messages":"r","jobs":"rw","settings":"r"}
}

func (UserTenant) TableName() string {
	return "user_tenants"
}
