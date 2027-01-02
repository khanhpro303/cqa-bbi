package handlers

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
)

// appPageModule is a page of the app as the in-app chat finds things on it.
type appPageModule struct {
	Name string
	What string // for the model
	// With and Without are added to it: in a chat that has the tools reading
	// conversations (mcp.AppTools), and in one that has not.
	With, Without string
	// Path is the route that lists the page: its guards say who may read it.
	// Empty for a module that only has actions.
	Path string
	// Rows is where the list is in the route's answer, "" when it is the answer.
	Rows string
	Ask  func(look appPageLook) url.Values
	// Read reads the list in place of the route, once its guards let the
	// member through: where the route does more than read (it asks Zalo for
	// profiles, it brings missions up to date), or has no search.
	Read func(ctx context.Context, tenantID string, look appPageLook) (any, error)
	// One does the same for one ID the route cannot be asked for.
	One func(ctx context.Context, tenantID string, look appPageLook) (any, error)
	// Next is where the answer has the cursor of its next part.
	Next string
	// Finds: the list is already the answer to look.Query.
	Finds bool

	ID    func(row appPageRow) string // default: "id"
	Title string                      // default: "name"
	State string                      // what status filters by, default: "status"
	// Shows are the fields the model gets, and no others: a route also gives
	// what only the page needs, secrets of a channel among it.
	Shows []string
	More  func(row appPageRow) gin.H
}

func (m appPageModule) id(row appPageRow) string {
	if m.ID != nil {
		return m.ID(row)
	}
	return row.text("id")
}

func (m appPageModule) title(row appPageRow) string { return row.text(cmp.Or(m.Title, "name")) }
func (m appPageModule) status() string              { return cmp.Or(m.State, "status") }

func findAppPageModule(name string) (appPageModule, bool) {
	at := slices.IndexFunc(appPageModules, func(m appPageModule) bool { return m.Name == name })
	if at < 0 {
		return appPageModule{}, false
	}
	return appPageModules[at], true
}

// appPagePeople lists people by ID and name.
func appPagePeople(rows []appPageRow) []gin.H {
	out := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		out = append(out, gin.H{"id": row.text("id"), "name": row.text("name")})
	}
	return out
}

var appPageModules = []appPageModule{
	{
		Name: "campaigns", What: "chiến dịch gửi tin CRM", Path: "/crm/campaigns",
		Shows: []string{"name", "description", "status", "channelId", "message.text", "message.link", "segments", "sentThisMonth", "nextFollowUpAt"},
		More: func(row appPageRow) gin.H {
			return gin.H{"kind": campaignRowKind(row), "images": len(row.list("message.images"))}
		},
	},
	{
		Name: "crm_groups", What: "nhóm Zalo trong CRM (archived=true để xem nhóm đã lưu trữ)", Path: "/crm/groups",
		Ask: func(look appPageLook) url.Values {
			if look.Archived {
				return url.Values{"archived": {"1"}}
			}
			return nil
		},
		Shows: []string{"name", "description", "customer_code", "customer_codes", "channel_id", "channel.name", "bot_internal", "bot_work_updates", "owner_count", "archived_at"},
		More: func(row appPageRow) gin.H {
			return gin.H{"employees": appPagePeople(row.rows("employees")), "customers": appPagePeople(row.rows("customers"))}
		},
	},
	{
		Name: "customers", What: "khách hàng Zalo trong CRM", Path: "/crm/customers", Read: readAppPageCustomers,
		Shows: []string{"name", "phone_number", "status", "customer_code", "customer_codes", "created_at"},
	},
	{
		Name: "staff", What: "nhân viên có Zalo (để lấy id khi thêm vào nhóm)", Path: "/zalo-whitelist",
		Shows: []string{"name", "status", "channel_id", "channel.name"},
	},
	{
		Name: "channels", What: "kênh chat", Path: "/channels", Read: readAppPageChannels,
		Shows: []string{"name", "channel_type", "is_active", "supports_auto_reply", "staff_account", "auto_reply_enabled", "last_sync_at", "last_sync_status"},
	},
	{
		Name: "jobs", What: "tác vụ AI", Path: "/jobs", State: "last_run_status",
		Shows: []string{"name", "description", "job_type", "schedule_type", "schedule_cron", "is_active", "last_run_at", "last_run_status"},
	},
	{
		Name: "complaints", What: "khiếu nại của khách", Path: "/customer-cases", Rows: "data", Title: "title", Finds: true, State: appPageAsked,
		Ask: func(look appPageLook) url.Values {
			if look.ID != "" {
				return url.Values{"q": {look.ID}, "status": {"all"}}
			}
			return url.Values{"q": {look.Query}, "status": {cmp.Or(look.Status, "active")}}
		},
		Shows: []string{"title", "detail", "status", "severity", "type", "stream", "receipt_code", "customer_name", "customer_code", "assignee_name",
			"complaint_due_at", "customer_update", "resolution", "created_at"},
	},
	{
		Name: "conversations", What: "hội thoại với khách ở trang Tin nhắn, mới nhất trước (query: tên khách hoặc tên nhóm; status: unread là chưa đọc, waiting là khách nhắn sau cùng và đang chờ trả lời, không tính sticker, lời cảm ơn và hội thoại đã xử lý, internal là nhóm Zalo nội bộ, crm là nhóm Zalo đã gắn mã khách trong CRM, other là nhóm Zalo chưa phân loại trong CRM)",
		With: ". Đọc nội dung bằng công cụ tra cứu tin nhắn", Without: ". Không đọc được nội dung cuộc trò chuyện ở đây: cần đọc thì mời họ mở trang Tin nhắn hoặc nhờ Hỏi CQA trong ứng dụng",
		Path: "/conversations", Rows: "data", Title: "customer_name", Finds: true, State: appPageAsked,
		Ask: func(look appPageLook) url.Values {
			ask := url.Values{"conversation_id": {look.ID}, "search": {look.Query}}
			switch look.Status {
			case inboxGroupInternal, inboxGroupCRM, inboxGroupOther:
				ask.Set("group", look.Status)
			default:
				ask.Set("view", look.Status)
			}
			return ask
		},
		Shows: []string{"customer_name", "channel_name", "channel_type", "thread_type", "last_message_at", "last_message.sender_type", "last_message.sender_name", "last_message.content_type", "last_message.text", "unread_count"},
	},
	{
		Name: "scheduled_messages", What: "tin nhắn người dùng đã hẹn giờ gửi cho khách và chưa gửi, tin gần giờ nhất trước", Path: "/scheduled-messages", Rows: "messages", Title: "title",
		Shows: []string{"when", "customer_name", "text", "channel_name", "conversation_id"},
	},
	{
		Name: "service_quality", What: "hội thoại Messenger đang chờ trả lời (Chất lượng CSKH)", Path: "/service-quality", Rows: "rows", Next: "next_cursor", Title: "customer_name",
		Ask: func(look appPageLook) url.Values {
			if look.ID != "" {
				return url.Values{"conversation_id": {look.ID}}
			}
			return url.Values{"batch": {"1"}}
		},
		ID:    func(row appPageRow) string { return row.text("conversation_id") },
		Shows: []string{"customer_name", "channel_name", "status", "last_message_at", "waiting.started_at", "waiting.status", "waiting.customer_messages", "resolution_note"},
	},
	{
		Name: "bank_transactions", What: "giao dịch ngân hàng SePay (status: confirmed, unconfirmed hoặc not_customer)", Path: "/ops-reports/sepay/transactions", Rows: "transactions",
		Title: "content", Finds: true, State: appPageAsked,
		Ask: func(look appPageLook) url.Values {
			return url.Values{"q": {look.Query}, "customer": {look.Status}}
		},
		One: readAppPageTransaction,
		Shows: []string{"content", "transfer_type", "transfer_amount", "transaction_date", "gateway", "customer_code", "customer_name", "not_customer_reason",
			"suggested_customer_code", "suggested_customer_name"},
	},
	{
		Name: "documents", What: "tài liệu trong Kho tri thức (archived=true để xem tài liệu đã lưu trữ)", Path: "/knowledge", Rows: "documents", Title: "title",
		Ask: func(look appPageLook) url.Values {
			if look.Archived {
				return url.Values{"view": {"archived"}}
			}
			return nil
		},
		Shows: []string{"title", "file_name", "source", "source_url", "audience", "enabled", "tags", "status", "updated_at"},
	},
	{
		Name: "sales_missions", What: "nhiệm vụ đàm phán bán hàng", Path: "/sales-missions", Title: "title", Read: readAppPageMissions,
		Shows: []string{"title", "customer_name", "customer_code", "product_name", "quantity", "status", "start_at", "deadline"},
	},
	{
		Name: "shipments", What: "vận đơn (query là đúng mã đơn hoặc mã vận đơn)", Path: "/dropship/shipments", Rows: "shipments", Title: "display_code", Finds: true, State: "phase",
		Ask:   func(look appPageLook) url.Values { return url.Values{"q": {look.Query}} },
		One:   readAppPageShipment,
		Shows: []string{"display_code", "order_code", "carrier_name", "phase", "status_label", "status_at", "customer_code"},
	},
	{
		Name: "ai_teams", What: "đội agent trả lời khách", Path: "/ai-teams", Rows: "teams",
		Shows: []string{"name", "kind", "is_default", "is_active"},
	},
	{
		Name: "zalo_approvals", What: "người và nhóm mới trên Zalo cá nhân chờ duyệt cho bot trả lời", Path: "/channels/:channelId/personal-zalo/approvals", Title: "display_name",
		Read:  readAppPageApprovals,
		Shows: []string{"display_name", "thread_type", "status", "channel_id", "channel_name"},
	},
	{
		Name: "notification_routes", What: "nơi nhận thông báo (Telegram, email)", Path: "/settings/notification-routes", Rows: "routes",
		Shows: []string{"name", "provider", "enabled", "configured"},
	},
	{
		Name: "work_suggestions", What: "đề xuất hôm nay: việc nên làm AI thấy trong nhóm Zalo nội bộ, kèm tin làm căn cứ (status: open là còn mở, mặc định; closed là đã xong hoặc đã bỏ). " +
			"Người dùng muốn làm một đề xuất thì dùng đúng công cụ ghi ở tool với nội dung ở todo; không có tool thì nói rõ ở đây chưa làm thay được. Làm xong thì work_suggestion_mark mark=done",
		Path: "/work-suggestions", Rows: "suggestions", Title: "title", State: appPageAsked,
		Ask:   func(look appPageLook) url.Values { return url.Values{"state": {look.Status}, "id": {look.ID}} },
		Shows: []string{"title", "todo", "reason", "tool", "at", "past", "unsure", "group.name", "conversation_id", "same_work.title", "taken_by", "mark", "done", "done_by", "seen_at"},
		More: func(row appPageRow) gin.H {
			because := []gin.H{}
			for _, e := range row.rows("evidence") {
				because = append(because, gin.H{"from": e.text("from"), "at": e.at("at"), "text": e.text("text"), "files": e.at("files")})
			}
			more := gin.H{"evidence": because}
			if row.at("same_work") != nil { // also of work the person may not see
				more["may_be_done_already"] = true
			}
			return more
		},
	},
	{
		Name: "my_assistants", What: "trợ lý riêng của người dùng", Path: "/my-assistants", Rows: "assistants",
		Shows: []string{"name", "description"},
	},
	{
		Name: "my_schedules", What: "lịch chạy của trợ lý riêng", Path: "/my-assistants/schedules", Rows: "schedules", Title: "title",
		Shows: []string{"title", "goal", "expected", "on", "when", "next_run_at", "last_run_at", "last_status"},
	},
	{Name: "company", What: "việc chung của công ty: làm mới gợi ý bán hàng, kiểm tra đơn Cloudify, đồng bộ khuyến mãi"},
}

// appPageAsked is a State the rows do not have: the route has filtered.
const appPageAsked = "-"

func readAppPageCustomers(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	codes := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if look.ID != "" {
		query, codes = query.Where("id = ?", look.ID), codes.Where("zalo_customer_id = ?", look.ID)
	}
	rows := []models.ZaloCustomer{}
	if err := query.Order("created_at DESC, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	var linked []models.ZaloCustomerCode
	if err := codes.Order("is_primary DESC, customer_code").Find(&linked).Error; err != nil {
		return nil, err
	}
	of := map[string][]string{}
	for _, code := range linked {
		of[code.ZaloCustomerID] = append(of[code.ZaloCustomerID], code.CustomerCode)
	}
	for i := range rows {
		rows[i].CustomerCodes, rows[i].VerifyToken = of[rows[i].ID], ""
		if len(rows[i].CustomerCodes) == 0 && rows[i].CustomerCode != "" {
			rows[i].CustomerCodes = []string{rows[i].CustomerCode}
		}
	}
	return rows, nil
}

func readAppPageChannels(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if look.ID != "" {
		query = query.Where("id = ?", look.ID)
	}
	var channels []models.Channel
	if err := query.Order("created_at DESC").Find(&channels).Error; err != nil {
		return nil, err
	}
	rows := make([]gin.H, len(channels))
	for i, channel := range channels {
		view := channelToResponse(channel)
		rows[i] = gin.H{"id": view.ID, "name": view.Name, "channel_type": view.ChannelType, "is_active": view.IsActive,
			"supports_auto_reply": view.SupportsAutoReply, "staff_account": view.StaffAccount, "auto_reply_enabled": view.AutoReplyEnabled,
			"last_sync_at": view.LastSyncAt, "last_sync_status": view.LastSyncStatus}
	}
	return rows, nil
}

// readAppPageMissions reads the missions with neither their floor price nor
// the refresh of the page's route, which writes.
func readAppPageMissions(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	rows := []struct {
		ID           string `json:"id"`
		Title        string `json:"title"`
		CustomerName string `json:"customer_name"`
		CustomerCode string `json:"customer_code"`
		ProductName  string `json:"product_name"`
		Quantity     int    `json:"quantity"`
		Status       string `json:"status"`

		Deadline      *time.Time `json:"deadline"`
		StartAt       *time.Time `json:"start_at"`
		OpenFirst     bool       `json:"open_first"`
		OpeningStatus string     `json:"opening_status"`
	}{}
	query := db.DB.WithContext(ctx).Model(&models.SalesMission{}).Where("tenant_id = ? AND sandbox = ?", tenantID, false)
	if look.ID != "" {
		query = query.Where("id = ?", look.ID)
	}
	err := query.Select("id", "title", "customer_name", "customer_code", "product_name", "quantity", "status", "deadline", "start_at", "open_first", "opening_status").Order("created_at DESC, id").Limit(500).Scan(&rows).Error
	return rows, err
}

func readAppPageTransaction(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	rows := []sepayJournalTransaction{}
	err := db.DB.WithContext(ctx).Model(&models.SePayTransaction{}).Where("tenant_id = ? AND id = ?", tenantID, look.ID).
		Select(sepayJournalColumns).Scan(&rows).Error
	return rows, err
}

func readAppPageShipment(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	var row models.DropshipShipment
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, look.ID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return []any{}, nil
	}
	return []dropship.ShipmentView{dropship.ViewOf(row)}, err
}

// readAppPageApprovals reads what waits on every personal Zalo channel; the
// page asks for one channel at a time.
func readAppPageApprovals(ctx context.Context, tenantID string, look appPageLook) (any, error) {
	rows := []struct {
		ID          string `json:"id" gorm:"-"`
		ChannelID   string `json:"channel_id"`
		ChannelName string `json:"channel_name"`
		ThreadType  string `json:"thread_type"`
		ThreadID    string `json:"thread_id"`
		DisplayName string `json:"display_name"`
		Status      string `json:"status"`
	}{}
	query := db.DB.WithContext(ctx).Table("personal_zalo_thread_approvals AS a").
		Joins("JOIN channels AS c ON c.id = a.channel_id AND c.external_id = a.account_external_id").
		Where("c.tenant_id = ? AND c.channel_type = ? AND a.present = ?", tenantID, "personal_zalo_import", true)
	if look.ID == "" {
		query = query.Where("a.status = ?", cmp.Or(look.Status, personalZaloPending))
	}
	if err := query.Select("a.channel_id, c.name AS channel_name, a.thread_type, a.thread_id, a.display_name, a.status").
		Order("a.first_seen_at DESC, a.thread_type, a.thread_id").Limit(500).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].ID = rows[i].ChannelID + "/" + rows[i].ThreadType + "/" + rows[i].ThreadID
	}
	return rows, nil
}
