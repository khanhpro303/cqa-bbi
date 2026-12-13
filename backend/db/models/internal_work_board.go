package models

import "time"

// InternalWorkBoardList is one column of a tenant's case Kanban board.
// Each list belongs to one work status, so moving a card into it sets that
// status; bot tools, reminders and manager reports keep reading the status.
type InternalWorkBoardList struct {
	ID        string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID  string    `gorm:"type:char(36);not null;index:idx_work_board_list_order,priority:1" json:"-"`
	CaseKind  string    `gorm:"type:varchar(20);not null;default:'internal_work';index:idx_work_board_list_order,priority:2" json:"-"`
	Name      string    `gorm:"type:varchar(120);not null" json:"name"`
	Status    string    `gorm:"type:varchar(20);not null" json:"status"`
	Color     string    `gorm:"type:varchar(20);not null;default:''" json:"color"`
	Position  int       `gorm:"not null;default:0;index:idx_work_board_list_order,priority:3" json:"position"`
	CreatedBy string    `gorm:"type:char(36);not null;default:''" json:"-"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}

// InternalWorkBoardRank orders a work card inside one board list and is
// shared by everyone in the tenant. A card keeps one rank per list it was
// ordered in. At most one of them is pinned: the list a person put the card
// in. The pin only counts while the list's status equals the work's status;
// otherwise the card shows in the first list of its status.
type InternalWorkBoardRank struct {
	TenantID  string    `gorm:"type:char(36);primaryKey;index:idx_work_board_rank_list,priority:1" json:"-"`
	CaseKind  string    `gorm:"type:varchar(20);not null;default:'internal_work';index:idx_work_board_rank_list,priority:2" json:"-"`
	CaseID    string    `gorm:"type:char(36);primaryKey" json:"case_id"`
	ListID    string    `gorm:"type:char(36);primaryKey;index:idx_work_board_rank_list,priority:3" json:"list_id"`
	Position  float64   `gorm:"type:double;not null;default:0" json:"position"`
	Pinned    bool      `gorm:"not null;default:false" json:"pinned"`
	UpdatedBy string    `gorm:"type:char(36);not null;default:''" json:"-"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}
