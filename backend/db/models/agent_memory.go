package models

import "time"

// AgentMemory is one thing the AI was taught to remember (long-term memory,
// package agentmemory). It is separate from the chat memory summaries: a
// person asked for it ("Em nhớ giúp anh..."), or wrote it in the app.
//
// Scope "personal" belongs to the staff member who taught it: the AI uses it
// only when it works with that person (their chats, and automated jobs for
// the customers they look after). Scope "company" applies to everyone; only
// an owner or admin may teach it.
//
// The memory is placed where the AI works with it: CustomerCodes put it with
// those customers (it rides along whenever a tool reads them), Topics put it
// in those guides of the agents (read_agent_playbook), and neither puts it in
// every chat with its owner.
type AgentMemory struct {
	ID       string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_agent_memory_tenant,priority:1" json:"tenant_id"`
	// Scope: personal | company.
	Scope string `gorm:"type:varchar(16);not null;index:idx_agent_memory_tenant,priority:3" json:"scope"`
	// Status: active | archived.
	Status string `gorm:"type:varchar(16);not null;default:'active';index:idx_agent_memory_tenant,priority:2" json:"status"`
	// The owner of a personal memory: the app user, and the Zalo staff record
	// it was taught from when that staff member has no app account. Company
	// memories keep both empty.
	OwnerUserID  string `gorm:"type:char(36);not null;default:'';index" json:"owner_user_id"`
	OwnerStaffID string `gorm:"type:char(36);not null;default:'';index" json:"owner_staff_id"`
	// Content is the memory as the AI reads it: one clear statement.
	Content string `gorm:"type:text;not null" json:"content"`
	// SourceText is what the person said when teaching it, for review.
	SourceText    string   `gorm:"type:text" json:"source_text,omitempty"`
	CustomerCodes []string `gorm:"type:json;serializer:json" json:"customer_codes"`
	Topics        []string `gorm:"type:json;serializer:json" json:"topics"`
	// GuardsActions: the memory limits what the system may do on its own
	// (when, how or whether to message, remind, offer...). The action guard
	// reads these even when they name no customer.
	GuardsActions bool `gorm:"not null;default:false" json:"guards_actions"`
	// Origin: ai (the AI wrote it from a chat) | manual (a person wrote it in
	// the app). The app highlights what the AI wrote.
	Origin string `gorm:"type:varchar(16);not null;default:'ai'" json:"origin"`
	// Channel names where it was taught: zalo_oa, personal_zalo, app...
	Channel      string `gorm:"type:varchar(32);not null;default:''" json:"channel"`
	AuthorUserID string `gorm:"type:char(36);not null;default:''" json:"author_user_id"`
	AuthorName   string `gorm:"type:varchar(255);not null;default:''" json:"author_name"`
	// ReplacedBy is the memory that superseded this one (archived).
	ReplacedBy string    `gorm:"type:char(36);not null;default:''" json:"replaced_by,omitempty"`
	CreatedAt  time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt  time.Time `gorm:"not null" json:"updated_at"`
}

func (AgentMemory) TableName() string { return "agent_memories" }

// Agent memory scopes, statuses and origins.
const (
	AgentMemoryPersonal = "personal"
	AgentMemoryCompany  = "company"

	AgentMemoryActive   = "active"
	AgentMemoryArchived = "archived"

	AgentMemoryOriginAI     = "ai"
	AgentMemoryOriginManual = "manual"
)

// AgentGuardDecision records what the action guard decided about one
// automated action that had memories about it: the app lists what the AI
// held back, and why.
type AgentGuardDecision struct {
	ID       string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_agent_guard_tenant,priority:1" json:"tenant_id"`
	// Kind is the action: campaign_debt, campaign_offer, campaign_broadcast...
	Kind  string `gorm:"type:varchar(40);not null" json:"kind"`
	Label string `gorm:"type:varchar(255);not null;default:''" json:"label"`
	// RefID points at what ran (a campaign).
	RefID         string   `gorm:"type:char(36);not null;default:'';index:idx_agent_guard_ref" json:"ref_id"`
	ChannelID     string   `gorm:"type:char(36);not null;default:''" json:"channel_id"`
	CustomerCodes []string `gorm:"type:json;serializer:json" json:"customer_codes"`
	// Decision: allow | hold.
	Decision  string   `gorm:"type:varchar(16);not null" json:"decision"`
	Reason    string   `gorm:"type:text" json:"reason"`
	Advice    string   `gorm:"type:text" json:"advice,omitempty"`
	MemoryIDs []string `gorm:"type:json;serializer:json" json:"memory_ids"`
	// Preview is the start of the message the action would have sent.
	Preview string `gorm:"type:text" json:"preview,omitempty"`
	Model   string `gorm:"type:varchar(128);not null;default:''" json:"model"`
	// Notified: staff were warned on Zalo about a hold.
	Notified  bool      `gorm:"not null;default:false" json:"notified"`
	CreatedAt time.Time `gorm:"not null;index:idx_agent_guard_tenant,priority:2" json:"created_at"`
}

func (AgentGuardDecision) TableName() string { return "agent_guard_decisions" }
