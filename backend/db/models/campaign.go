package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// JSONStringSlice persists a []string as a JSON column (MySQL `json`). It keeps
// the campaign image list inline on the campaigns row without a child table.
type JSONStringSlice []string

// Scan implements sql.Scanner — reads a JSON array from the DB into the slice.
func (s *JSONStringSlice) Scan(v any) error {
	if v == nil {
		*s = nil
		return nil
	}
	var raw []byte
	switch t := v.(type) {
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		return fmt.Errorf("JSONStringSlice: unsupported scan type %T", v)
	}
	if len(raw) == 0 {
		*s = nil
		return nil
	}
	return json.Unmarshal(raw, s)
}

// Value implements driver.Valuer — writes the slice as a JSON array string.
func (s JSONStringSlice) Value() (driver.Value, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Campaign is a CRM marketing campaign (Chiến dịch CRM) broadcast over a Zalo OA
// channel to one or more GMF groups (each group paired with its own schedule via
// CampaignSegment). Mirrors the frontend shape in
// frontend/src/components/crm-campaigns/types.ts.
type Campaign struct {
	ID          string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID    string `gorm:"type:char(36);not null;index" json:"tenant_id"`
	Name        string `gorm:"type:varchar(255);not null" json:"name"`
	Description string `gorm:"type:text" json:"description"`
	// ChannelID points at a Zalo OA channel (channels.id). When that channel is
	// is_active=false the campaign cannot run — the UI surfaces a warning bell.
	ChannelID string `gorm:"type:char(36);index" json:"channel_id"`
	// Status: draft | active | paused | done
	Status      string `gorm:"type:varchar(20);not null;default:draft" json:"status"`
	MessageText string `gorm:"type:text" json:"-"`
	MessageLink string `gorm:"type:text" json:"-"`
	// MessageReminderText is an optional text-only "nhắc lại" message. When set, the
	// first successful send to each segment's group uses the main message and every
	// later (recurring) send uses this reminder instead — see engine.fireSegment.
	MessageReminderText string `gorm:"type:text" json:"-"`
	// MessageImageName is the legacy single-image column, kept only so existing
	// rows can be backfilled into MessageImages. New writes leave it empty.
	MessageImageName string                  `gorm:"type:varchar(255)" json:"-"`
	MessageImages    JSONStringSlice         `gorm:"type:json" json:"-"`
	Offer            *CampaignOfferConfig    `gorm:"type:json;serializer:json" json:"-"`
	Debt             *CampaignDebtConfig     `gorm:"type:json;serializer:json" json:"-"`
	FollowUp         *CampaignFollowUpConfig `gorm:"type:json;serializer:json" json:"-"`
	// MentionPlacement controls WHERE a segment's selected mentions land in the
	// sent text: "prefix" prepends a "<greeting> <tags>," line; "inline" replaces
	// the literal {tag} token in the body. WHO is tagged is per-segment (see
	// CampaignSegment.MentionMode). See engine.applyMentions.
	MentionPlacement string `gorm:"type:varchar(20);not null;default:prefix" json:"-"` // prefix | inline
	// MentionGreeting is the lead-in used for prefix placement (e.g. "Xin chào").
	// Empty falls back to a default greeting at send time.
	MentionGreeting string    `gorm:"type:varchar(255)" json:"-"`
	CreatedAt       time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt       time.Time `gorm:"not null" json:"updated_at"`

	Segments []CampaignSegment `gorm:"foreignKey:CampaignID" json:"segments,omitempty"`
}

func (Campaign) TableName() string {
	return "campaigns"
}

// Personalized reports whether the campaign writes one message per customer
// (product offer or debt notice) instead of one broadcast per group.
func (c *Campaign) Personalized() bool {
	return c.Offer != nil || c.Debt != nil
}

// Images returns the effective image list for the campaign, falling back to the
// legacy single-image column for rows not yet backfilled.
func (c *Campaign) Images() []string {
	if len(c.MessageImages) > 0 {
		return c.MessageImages
	}
	if c.MessageImageName != "" {
		return []string{c.MessageImageName}
	}
	return nil
}

// CampaignSegment is one "lượt gửi": a GMF group (CRMGroup) paired with its schedule.
type CampaignSegment struct {
	ID         string `gorm:"type:char(36);primaryKey" json:"id"`
	CampaignID string `gorm:"type:char(36);not null;index" json:"campaign_id"`
	GroupID    string `gorm:"type:char(36);index" json:"group_id"` // -> crm_groups.id
	// ScheduleKind: recurring | once
	ScheduleKind string     `gorm:"type:varchar(20);not null;default:recurring" json:"schedule_kind"`
	Cron         string     `gorm:"type:varchar(120)" json:"cron,omitempty"` // when recurring
	RunAt        *time.Time `gorm:"" json:"run_at,omitempty"`                // when once
	NextRunAt    *time.Time `gorm:"" json:"next_run_at,omitempty"`           // computed
	// MentionMode controls whether/who this segment tags in the GMF group message:
	//   none     — no @mention (default)
	//   all      — tag every current group member (resolved live at send time)
	//   selected — tag only the Zalo user IDs in MentionUserIDs
	// Zalo user IDs are group-scoped, which is why the selection lives on the
	// segment (one segment = one group), not on the campaign. See engine.buildMentionTags.
	MentionMode string `gorm:"type:varchar(20);not null;default:none" json:"mention_mode"` // none | all | selected
	// HeldCount is how many sends of the last run the AI held because of what it
	// was taught (engine.CheckAction). A one-time segment has no later run to ask
	// again: its customers wait until somebody sends to them (SendHeldCampaign).
	HeldCount int `gorm:"not null;default:0" json:"held_count"`
	// HeldCodes are the customers of those sends.
	HeldCodes JSONStringSlice `gorm:"type:json" json:"held_codes,omitempty"`
	// MentionUserIDs holds the chosen Zalo user IDs when MentionMode is "selected".
	MentionUserIDs JSONStringSlice `gorm:"type:json" json:"mention_user_ids,omitempty"`
}

// Awaiting is how many customers of the segment wait for somebody to send to
// them. A recurring segment asks about its own again by itself.
func (s CampaignSegment) Awaiting() int {
	if s.ScheduleKind != "once" {
		return 0
	}
	return s.HeldCount
}

func (CampaignSegment) TableName() string {
	return "campaign_segments"
}

// CampaignRun logs a single broadcast attempt (one per segment per send). It is the
// real source of truth for the campaign dashboard stats.
type CampaignRun struct {
	ID           string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID     string     `gorm:"type:char(36);not null;index" json:"tenant_id"`
	CampaignID   string     `gorm:"type:char(36);not null;index" json:"campaign_id"`
	SegmentID    string     `gorm:"type:char(36);index" json:"segment_id"`
	StartedAt    time.Time  `gorm:"not null;index" json:"started_at"`
	FinishedAt   *time.Time `gorm:"" json:"finished_at,omitempty"`
	SentCount    int        `gorm:"not null;default:0" json:"sent_count"`
	FailCount    int        `gorm:"not null;default:0" json:"fail_count"`
	Status       string     `gorm:"type:varchar(20);not null;default:running" json:"status"` // running | success | error
	ErrorMessage string     `gorm:"type:text" json:"error_message,omitempty"`
	// HeldCount is how many sends of this run the AI held (CampaignSegment keeps it).
	HeldCount int `gorm:"-" json:"-"`
}

func (CampaignRun) TableName() string {
	return "campaign_runs"
}
