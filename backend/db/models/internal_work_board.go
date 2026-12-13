package models

import "time"

// InternalWorkBoardList is one column of a tenant's internal work Kanban board.
// Each list belongs to one work status, so moving a card into it sets that
// status; bot tools, reminders and manager reports keep reading the status.
type InternalWorkBoardList struct {
	ID        string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID  string    `gorm:"type:char(36);not null;index:idx_work_board_list_order,priority:1" json:"-"`
	Name      string    `gorm:"type:varchar(120);not null" json:"name"`
	Status    string    `gorm:"type:varchar(20);not null" json:"status"`
	Color     string    `gorm:"type:varchar(20);not null;default:''" json:"color"`
	Position  int       `gorm:"not null;default:0;index:idx_work_board_list_order,priority:2" json:"position"`
	CreatedBy string    `gorm:"type:char(36);not null;default:''" json:"-"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}

// InternalWorkBoardCard keeps where a person put a work card on the board.
// It is shared by everyone in the tenant and only counts while the list's
// status equals the work's status; otherwise the card shows in the first list
// of its status.
type InternalWorkBoardCard struct {
	TenantID  string    `gorm:"type:char(36);primaryKey" json:"-"`
	CaseID    string    `gorm:"type:char(36);primaryKey" json:"case_id"`
	ListID    string    `gorm:"type:char(36);not null;index" json:"list_id"`
	Position  float64   `gorm:"type:double;not null;default:0" json:"position"`
	UpdatedBy string    `gorm:"type:char(36);not null;default:''" json:"-"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}
