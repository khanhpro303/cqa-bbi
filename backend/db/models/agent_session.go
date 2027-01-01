package models

import "time"

// AgentSession is one run of an AI agent that package agentsession recorded:
// a chat turn an agent answered (native runtime or Langflow), a test-console
// turn. The run's tool calls, reasoning notes and answer are its
// AgentSessionEvents. Browser tasks keep their own tables and are shown next
// to these sessions through an agentsession provider.
//
// ID is derived from the tenant and the turn's signed permission token, so
// the runtime that starts the run and the MCP server that serves its tools
// (another HTTP request for Langflow) write to the same session.
type AgentSession struct {
	ID       string `gorm:"type:char(32);primaryKey"`
	TenantID string `gorm:"type:char(36);not null;index:idx_agent_session_recent,priority:1;index:idx_agent_session_steps,priority:1"`
	// Source: chat | console (open set: a new kind of run adds its own).
	Source  string `gorm:"type:varchar(24);not null;default:''"`
	Runtime string `gorm:"type:varchar(24);not null;default:''"`
	AgentID string `gorm:"type:char(36);not null;default:''"`
	// AgentKey is the specialist agent; empty for the retired AI Engine bot.
	AgentKey string `gorm:"type:varchar(64);not null;default:''"`
	Tier     string `gorm:"type:varchar(16);not null;default:''"`
	Model    string `gorm:"type:varchar(160);not null;default:''"`
	FlowID   string `gorm:"type:varchar(64);not null;default:''"`
	// SetupID is the AgentSetup the run started with; empty when not kept.
	SetupID string `gorm:"type:char(32);not null;default:'';index"`
	// Status: running | succeeded | failed.
	Status string `gorm:"type:varchar(16);not null;default:''"`
	Title  string `gorm:"type:varchar(255);not null;default:''"`
	Brief  string `gorm:"type:text"`
	// Ask is what the person wrote, which the page's search reads: Brief may
	// be composed around it. Empty on runs recorded before it was kept, which
	// are listed by the start of their request.
	Ask    string `gorm:"type:text"`
	Answer string `gorm:"type:text"`
	Error  string `gorm:"type:varchar(255);not null;default:''"`
	// Where the request came from and who asked.
	ChannelID       string `gorm:"type:char(36);not null;default:''"`
	ConversationKey string `gorm:"type:varchar(191);not null;default:''"`
	TurnID          string `gorm:"type:varchar(64);not null;default:''"`
	RequesterID     string `gorm:"type:varchar(128);not null;default:''"`
	RequesterName   string `gorm:"type:varchar(255);not null;default:''"`
	CustomerCode    string `gorm:"type:varchar(64);not null;default:''"`
	GroupID         string `gorm:"type:varchar(64);not null;default:''"`
	GroupName       string `gorm:"type:varchar(255);not null;default:''"`
	ZaloGroupID     string `gorm:"type:varchar(128);not null;default:''"`
	ToolCalls       int    `gorm:"not null;default:0"`
	ToolErrors      int    `gorm:"not null;default:0"`
	InputTokens     int    `gorm:"not null;default:0"`
	OutputTokens    int    `gorm:"not null;default:0"`
	CostUSD         *float64
	StartedAt       time.Time  `gorm:"type:datetime(3);not null"`
	EndedAt         *time.Time `gorm:"type:datetime(3)"`
	UpdatedAt       time.Time  `gorm:"type:datetime(3);not null;index:idx_agent_session_recent,priority:2;index:idx_agent_session_prune;index:idx_agent_session_steps,priority:3"`
	// StepsPrunedAt is when retention dropped the run's steps (its events);
	// the run itself stays for the longer runs tier (agentsession.Policy).
	StepsPrunedAt *time.Time `gorm:"type:datetime(3);index:idx_agent_session_steps,priority:2"`
}

// AgentSetup is what an agent was given for the runs that name it: role,
// team voice, rules, guides, tools and model, as one text. Its id comes from
// the text, so an unchanged setup is stored once however many runs use it.
// It holds configuration only, nothing from a chat.
type AgentSetup struct {
	ID        string    `gorm:"type:char(32);primaryKey"`
	TenantID  string    `gorm:"type:char(36);not null;index"`
	Body      string    `gorm:"type:mediumtext;not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}

// AgentSessionEvent is one readable step of an AgentSession: the request,
// a reasoning note, a tool call with its arguments and result preview, the
// answer. It is not a system log: texts are bounded and secrets redacted.
type AgentSessionEvent struct {
	ID         uint64    `gorm:"primaryKey"`
	TenantID   string    `gorm:"type:char(36);not null;index:idx_agent_session_events,priority:1"`
	SessionID  string    `gorm:"type:char(32);not null;index:idx_agent_session_events,priority:2"`
	At         time.Time `gorm:"type:datetime(3);not null;index:idx_agent_session_events,priority:3;index:idx_agent_session_event_prune"`
	Kind       string    `gorm:"type:varchar(16);not null"`
	Name       string    `gorm:"type:varchar(64);not null;default:''"`
	Tool       string    `gorm:"type:varchar(96);not null;default:''"`
	Status     string    `gorm:"type:varchar(16);not null;default:''"`
	DurationMS int       `gorm:"not null;default:0"`
	Text       string    `gorm:"type:text"`
	Input      string    `gorm:"type:text"`
	Output     string    `gorm:"type:text"`
}

// AgentSessionLink ties a session to work it touched: a complaint or an
// internal work item (customer_cases) its tools recorded or updated.
type AgentSessionLink struct {
	TenantID  string    `gorm:"type:char(36);primaryKey"`
	SessionID string    `gorm:"type:char(32);primaryKey"`
	Kind      string    `gorm:"type:varchar(24);primaryKey"`
	RefID     string    `gorm:"type:varchar(64);primaryKey"`
	CreatedAt time.Time `gorm:"not null;index:idx_agent_session_link_prune"`
}
