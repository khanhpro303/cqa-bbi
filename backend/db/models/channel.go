package models

import (
	"encoding/json"
	"strings"
	"time"
)

type Channel struct {
	ID                   string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID             string     `gorm:"type:char(36);not null;index:idx_channel_tenant_active" json:"tenant_id"`
	ChannelType          string     `gorm:"type:varchar(32);not null" json:"channel_type"` // zalo_oa | facebook | personal_zalo_import
	Name                 string     `gorm:"type:varchar(255);not null" json:"name"`
	ExternalID           string     `gorm:"type:varchar(255)" json:"external_id"`
	CredentialsEncrypted []byte     `gorm:"type:varbinary(2048);not null" json:"-"`
	IsActive             bool       `gorm:"default:true;index:idx_channel_tenant_active" json:"is_active"`
	AutoReplyEnabled     bool       `gorm:"column:auto_reply_enabled;not null;default:true" json:"auto_reply_enabled"` // per-channel chatbot auto-reply switch, orthogonal to IsActive
	LastSyncAt           *time.Time `json:"last_sync_at"`
	LastSyncStatus       string     `gorm:"type:varchar(20)" json:"last_sync_status"`
	LastSyncError        string     `gorm:"type:text" json:"last_sync_error,omitempty"`
	Metadata             string     `gorm:"type:json" json:"metadata"`
	// SyncRetryState holds the conversations whose last sync failed, keyed by
	// external conversation id, with the window to re-read and the attempt
	// count. It lets last_sync_at advance past a run with a few failed
	// conversations without dropping them (see engine.SyncChannel).
	SyncRetryState *string   `gorm:"type:json" json:"-"`
	CreatedAt      time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt      time.Time `gorm:"not null" json:"updated_at"`

	// Personal Zalo channels require a separate opt-in because legacy rows
	// already have auto_reply_enabled=true from the Zalo OA default.
	PersonalZaloAutoReplyEnabled bool `gorm:"not null;default:false" json:"-"`

	// AITeamID is the agent team ("Bộ điều phối") that answers through this
	// channel when the tenant runs agents. NULL uses the tenant's default
	// team. See backend/agents.
	AITeamID *string `gorm:"type:char(36);index" json:"ai_team_id"`

	Tenant Tenant `gorm:"foreignKey:TenantID" json:"tenant,omitempty"`
}

func (Channel) TableName() string {
	return "channels"
}

// StaffZaloKey marks, in its metadata, a personal Zalo channel whose account is
// a staff member's own and not the company's: only the account's owner
// (account_owners) writes with it from CQA, and no bot runs on it. Nothing else
// tells the two apart, so without the mark the account is the company's.
const StaffZaloKey = "staff_account"

// StaffZalo reports whether the channel, read with its metadata, has the mark
// StaffZaloKey.
func (c Channel) StaffZalo() bool {
	if !strings.Contains(c.Metadata, StaffZaloKey) {
		return false
	}
	// By the exact key: a struct field also takes its case-folded spellings.
	var metadata map[string]json.RawMessage
	_ = json.Unmarshal([]byte(c.Metadata), &metadata)
	return string(metadata[StaffZaloKey]) == "true"
}

// Unique constraint: tenant + type + external_id
// Added via migration hook
