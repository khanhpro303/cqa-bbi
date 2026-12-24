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
	// LotMode is how the lot was picked: "sku" (one SKU, SKU above) or
	// "line" (a whole product line, LineCode, narrowed by colour and size;
	// SKU then holds the line code and LotItems every SKU with its
	// quantity, which add up to Quantity).
	LotMode   string   `gorm:"type:varchar(8);not null;default:'sku'" json:"lot_mode"`
	LineCode  string   `gorm:"type:varchar(128);not null;default:''" json:"line_code"`
	LotColors []string `gorm:"type:json;serializer:json" json:"lot_colors"`
	LotSizes  []string `gorm:"type:json;serializer:json" json:"lot_sizes"`
	// LotWarehouses are the warehouses whose available stock (tồn khả
	// dụng) the lot may use. Empty: the main warehouse only.
	LotWarehouses []string       `gorm:"type:json;serializer:json" json:"lot_warehouses"`
	LotItems      []SalesLotItem `gorm:"type:json;serializer:json" json:"lot_items"`
	// ListPrice is the usual wholesale price, shown to the customer as the
	// reference. OpeningPrice is the first offer and the target.
	ListPrice    float64 `gorm:"not null;default:0" json:"list_price"`
	OpeningPrice float64 `gorm:"not null" json:"opening_price"`
	// FloorPrice is the lowest price the company accepts. Never sent to an AI.
	FloorPrice float64 `gorm:"not null" json:"floor_price"`
	// MaxStep bounds one concession (0 = no bound).
	MaxStep float64 `gorm:"not null;default:0" json:"max_step"`
	// ListPriceCustom: the manager typed ListPrice instead of taking the ERP
	// selling price (Dùng giá khác).
	ListPriceCustom bool `gorm:"not null;default:false" json:"list_price_custom"`
	// CustomerLast*: what the customer last paid for this SKU (sales
	// history at save time), shown to the bot to compare. 0/nil = none.
	CustomerLastPrice    float64    `gorm:"not null;default:0" json:"customer_last_price"`
	CustomerLastQuantity float64    `gorm:"not null;default:0" json:"customer_last_quantity"`
	CustomerLastAt       *time.Time `json:"customer_last_at"`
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
	// OwnerUserID is the person in charge (the one who assigned the mission
	// unless another is chosen): the bot asks them for direction and reports
	// progress to them in a Zalo OA private message.
	OwnerUserID string `gorm:"type:char(36);not null;default:'';index" json:"owner_user_id"`
	// ManagerPrice is a price the person in charge approved in a reply to the
	// bot, possibly below FloorPrice. 0 = none. The bot may offer and close
	// at it.
	ManagerPrice float64 `gorm:"not null;default:0" json:"manager_price"`
	// LastInstruction is the latest direction from the person in charge,
	// shown to the bot in the mission brief.
	LastInstruction string     `gorm:"type:text" json:"last_instruction"`
	InstructionAt   *time.Time `json:"instruction_at"`
	// StartAt: the mission waits (status scheduled) until this time, then
	// runs and, with OpenFirst, the bot writes first. nil = from saving.
	StartAt *time.Time `json:"start_at"`
	// ChatScope is where the sales agent takes the customer's messages:
	// all, private (1:1 chats) or group (Zalo groups of the customer).
	ChatScope string `gorm:"type:varchar(8);not null;default:'all'" json:"chat_scope"`
	// OpenFirst: the bot writes to the customer first when the mission
	// starts ("Bot nhắn chào hàng trước"). OpeningContact is the chat picked
	// for it ("" = the reachable chat the customer wrote in last).
	OpenFirst      bool   `gorm:"not null;default:false" json:"open_first"`
	OpeningContact string `gorm:"type:varchar(80);not null;default:''" json:"opening_contact"`
	// What became of the opening message: sending | sent | failed |
	// no_contact ("" = not tried). OpeningVia names the chat it went to.
	OpeningStatus string     `gorm:"type:varchar(16);not null;default:''" json:"opening_status"`
	OpeningText   string     `gorm:"type:text" json:"opening_text"`
	OpeningVia    string     `gorm:"type:varchar(255);not null;default:''" json:"opening_via"`
	OpeningError  string     `gorm:"type:varchar(500);not null;default:''" json:"opening_error"`
	OpeningAt     *time.Time `json:"opening_at"`
	// An automatic opening waits while the chat is busy (status waiting):
	// it is tried again at OpeningNextAt, and given up two hours after
	// OpeningWaitSince.
	OpeningNextAt    *time.Time `json:"opening_next_at"`
	OpeningWaitSince *time.Time `json:"opening_wait_since"`
	// Sandbox marks a mission made in the sales test console (Agents AI ›
	// Thử Sales agent): only that console sees it; real chats, lists,
	// reports and the person in charge never do.
	Sandbox  bool       `gorm:"not null;default:false;index" json:"sandbox"`
	Status   string     `gorm:"type:varchar(24);not null;index" json:"status"`
	Deadline *time.Time `json:"deadline"`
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
	// AgreedItems are the SKUs a line-lot deal takes (nil for a SKU lot).
	AgreedItems   []SalesLotItem `gorm:"type:json;serializer:json" json:"agreed_items"`
	OrderActionID string         `gorm:"type:char(36);not null;default:''" json:"order_action_id"`
	OrderCode     string         `gorm:"type:varchar(64);not null;default:''" json:"order_code"`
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

// SalesLotItem is one SKU of a sales lot picked by product line.
type SalesLotItem struct {
	SKU      string `json:"sku"`
	Name     string `json:"name,omitempty"`
	Color    string `json:"color,omitempty"`
	Size     string `json:"size,omitempty"`
	Quantity int    `json:"quantity"`
	// Price is the ERP selling price when the lot was saved.
	Price float64 `json:"price,omitempty"`
}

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

// SalesMissionQuestion is the bot asking the person in charge of a mission
// for direction ("khách trả 1tr45 cho cả lô, có bán không?"). The person
// answers in Zalo; the answer becomes an instruction (and possibly an
// approved price) and the bot follows up with the customer.
type SalesMissionQuestion struct {
	ID        string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID  string `gorm:"type:char(36);not null;index:idx_sales_question_owner,priority:1" json:"tenant_id"`
	MissionID string `gorm:"type:char(36);not null;index" json:"mission_id"`
	// Code is short and unique among open questions ("NV4K7Q"): the person
	// in charge quotes it when several questions are waiting.
	Code        string `gorm:"type:varchar(16);not null" json:"code"`
	OwnerUserID string `gorm:"type:char(36);not null;index:idx_sales_question_owner,priority:2" json:"owner_user_id"`
	// Status: pending | answered | expired | cancelled.
	Status   string `gorm:"type:varchar(16);not null;index:idx_sales_question_owner,priority:3" json:"status"`
	Question string `gorm:"type:text" json:"question"`
	// Price is the price the bot asks approval for (usually the customer's
	// bid). 0 = a question without a price.
	Price  float64 `gorm:"not null;default:0" json:"price"`
	Answer string  `gorm:"type:text" json:"answer"`
	// ApprovedPrice is the price the answer allows (0 = none).
	ApprovedPrice float64 `gorm:"not null;default:0" json:"approved_price"`
	// Where the customer is, so the bot can follow up after the answer.
	ChatChannelID string `gorm:"type:char(36);not null;default:''" json:"chat_channel_id"`
	ChatUserID    string `gorm:"type:varchar(128);not null;default:''" json:"-"`
	ChatGroupID   string `gorm:"type:varchar(128);not null;default:''" json:"-"`
	PersonalZalo  bool   `gorm:"not null;default:false" json:"personal_zalo"`
	AgentKey      string `gorm:"type:varchar(64);not null;default:''" json:"agent_key"`
	// Kind: "" (a negotiation question from the bot) or "opening" (the bot
	// could not write to the customer first and asks where to). Options are
	// the choices the question listed.
	Kind    string                `gorm:"type:varchar(16);not null;default:''" json:"kind"`
	Options []SalesQuestionOption `gorm:"type:json;serializer:json" json:"options"`
	// Sandbox: asked in the sales test console; never delivered, and real
	// replies of the person in charge never answer it.
	Sandbox bool `gorm:"not null;default:false" json:"sandbox"`
	// NeedsCode: only an answer with the code counts, as an "ok" without it may
	// be for an assistant of the person's own. A question starts with it, and
	// loses it when it goes out to someone no assistant asked or told anything.
	NeedsCode bool `gorm:"not null;default:false" json:"-"`
	// SentVia says how the question reached the person: oa_dm,
	// personal_zalo, group, console or "" (not delivered).
	SentVia string `gorm:"type:varchar(16);not null;default:''" json:"sent_via"`
	// FollowUp: sent | skipped | failed | "" (not yet).
	FollowUp   string     `gorm:"type:varchar(16);not null;default:''" json:"follow_up"`
	AskedAt    time.Time  `json:"asked_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AnsweredAt *time.Time `json:"answered_at"`
}

func (SalesMissionQuestion) TableName() string { return "sales_mission_questions" }

// SalesQuestionOption is one choice a question to the person in charge
// listed: its number in the message, what it does (a chat's key, "wait",
// "pause") and how it was put.
type SalesQuestionOption struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Label string `json:"label"`
}
