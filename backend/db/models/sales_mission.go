package models

import "time"

// SalesMission is a negotiation task a manager gives the chatbot agents: sell
// a lot of one product to one customer (mã KH) between an opening price and a
// floor price. The floor price never leaves the backend: the agent asks the
// MCP server whether a price is allowed and is told yes or no. See package
// salesmissions.
type SalesMission struct {
	ID       string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_sales_mission_customer,priority:1" json:"tenant_id"`
	Title    string `gorm:"type:varchar(255);not null;default:''" json:"title"`
	// CustomerCode is the mã KH the mission sells to. Only chats whose signed
	// customer codes include it see the mission.
	CustomerCode string `gorm:"type:varchar(64);not null;index:idx_sales_mission_customer,priority:2" json:"customer_code"`
	CustomerName string `gorm:"type:varchar(255);not null;default:''" json:"customer_name"`
	SKU          string `gorm:"type:varchar(128);not null" json:"sku"`
	ProductName  string `gorm:"type:varchar(500);not null;default:''" json:"product_name"`
	Unit         string `gorm:"type:varchar(64);not null;default:''" json:"unit"`
	// Quantity is the lot. WholeLot: the deal must take all of it.
	Quantity int  `gorm:"not null" json:"quantity"`
	WholeLot bool `gorm:"not null;default:true" json:"whole_lot"`
	// ListPrice is the usual wholesale price, shown to the customer as the
	// reference. OpeningPrice is the first offer and the target.
	ListPrice    float64 `gorm:"not null;default:0" json:"list_price"`
	OpeningPrice float64 `gorm:"not null" json:"opening_price"`
	// FloorPrice is the lowest price the company accepts. Never sent to an AI.
	FloorPrice float64 `gorm:"not null" json:"floor_price"`
	// MaxStep bounds one concession (0 = no bound).
	MaxStep float64 `gorm:"not null;default:0" json:"max_step"`
	// Brief is what the manager tells the agent about the deal: selling
	// points, why the price is low, what the customer cares about.
	Brief string `gorm:"type:text" json:"brief"`
	// AgentKey limits the mission to one specialist agent ("" = any agent
	// that has the mission tools).
	AgentKey string `gorm:"type:varchar(64);not null;default:''" json:"agent_key"`
	// CloseMode: customer_confirm (the bot sends the order confirmation and
	// the customer answers XÁC NHẬN) or manager (the bot reports the deal and
	// staff create the order).
	CloseMode string `gorm:"type:varchar(24);not null;default:'customer_confirm'" json:"close_mode"`
	// AlertGroupID is the internal CRM group (linked to a Zalo OA) told about
	// the outcome. Empty: nobody is alerted, the page still shows it.
	AlertGroupID string `gorm:"type:char(36);not null;default:''" json:"alert_group_id"`
	Status       string `gorm:"type:varchar(24);not null;index" json:"status"`
	Deadline     *time.Time `json:"deadline"`
	// CurrentOffer is the lowest price the bot has offered so far (starts at
	// OpeningPrice). Concessions are measured from it.
	CurrentOffer float64 `gorm:"not null;default:0" json:"current_offer"`
	// LastConcessionTurn is the chat turn of the last concession: one per
	// customer message.
	LastConcessionTurn string  `gorm:"type:varchar(191);not null;default:''" json:"-"`
	CustomerBid        float64 `gorm:"not null;default:0" json:"customer_bid"`
	Offers             int     `gorm:"not null;default:0" json:"offers"`
	AgreedPrice        float64 `gorm:"not null;default:0" json:"agreed_price"`
	AgreedQuantity     int     `gorm:"not null;default:0" json:"agreed_quantity"`
	OrderActionID      string  `gorm:"type:char(36);not null;default:''" json:"order_action_id"`
	OrderCode          string  `gorm:"type:varchar(64);not null;default:''" json:"order_code"`
	// Outcome is the bot's (or a manager's) closing note.
	Outcome   string     `gorm:"type:text" json:"outcome"`
	ChannelID string     `gorm:"type:char(36);not null;default:''" json:"channel_id"`
	CreatedBy string     `gorm:"type:char(36);not null;default:''" json:"created_by"`
	UpdatedBy string     `gorm:"type:char(36);not null;default:''" json:"updated_by"`
	ClosedAt  *time.Time `json:"closed_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (SalesMission) TableName() string { return "sales_missions" }

// SalesMissionEvent is one step of a mission: an offer, a refused price, the
// customer's counter, the close, a manager edit.
type SalesMissionEvent struct {
	ID        string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID  string    `gorm:"type:char(36);not null" json:"tenant_id"`
	MissionID string    `gorm:"type:char(36);not null;index" json:"mission_id"`
	Kind      string    `gorm:"type:varchar(32);not null" json:"kind"`
	Actor     string    `gorm:"type:varchar(16);not null;default:''" json:"actor"` // bot | manager | system
	Price     float64   `gorm:"not null;default:0" json:"price"`
	Quantity  int       `gorm:"not null;default:0" json:"quantity"`
	Text      string    `gorm:"type:text" json:"text"`
	AgentKey  string    `gorm:"type:varchar(64);not null;default:''" json:"agent_key"`
	ChannelID string    `gorm:"type:char(36);not null;default:''" json:"channel_id"`
	TurnID    string    `gorm:"type:varchar(191);not null;default:''" json:"turn_id"`
	UserID    string    `gorm:"type:char(36);not null;default:''" json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (SalesMissionEvent) TableName() string { return "sales_mission_events" }
