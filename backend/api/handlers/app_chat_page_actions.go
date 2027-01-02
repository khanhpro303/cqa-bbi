package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/recommend"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/sepay"
	"github.com/vietbui/chat-quality-agent/worksuggest"
)

// appPageAction is a button of a page the in-app chat can press for the
// member, once they confirm the card.
type appPageAction struct {
	Name   string // in the app's words: apc_a_<name>
	Module string
	Method string
	Path   string
	Does   string // for the model
	Fields []appPageField
	// New: it is not done to something already on the page.
	New      bool
	Archived bool // it is done to something in the archive
	// Some: at least one field must be given.
	Some bool
	// Fits says why it cannot be done to row with what was given, "" when it can.
	Fits func(call appPageCall) string
	// Body is what the route is sent: call.In as it is by default.
	Body  func(call appPageCall) (any, error)
	Query func(call appPageCall) url.Values
	// Route fills the path's parameters; default: every one is the ID.
	Route func(call appPageCall) map[string]string
	// Watch are the fields the action depends on: when one of them changed
	// after the card was shown, the card no longer says what would happen.
	Watch []string
	// Load adds to the row what the page's list does not say but the action
	// depends on, for Watch and Show.
	Load func(ctx context.Context, call appPageCall) error
	// Show adds to the card what the fields alone do not say.
	Show func(ctx context.Context, call appPageCall, card *appChatCard)
	// Slow: the route may take minutes (it sends messages one by one).
	Slow bool
	// Until is when the card stops being true by itself, zero for never.
	Until func(call appPageCall) time.Time
	Done  func(answer appPageRow) string
	// Gone says what became of what it is about, once that is not there any
	// more; "" or nil: appPageChanged.
	Gone func(call appPageCall) string
	// InApp keeps it, or some uses of it, out of a chat without cards.
	InApp appPageInApp
	// Suggested marks the ones a suggestion of the day may be done with: they
	// stay inside the company and can be undone or do no harm twice. Closed
	// unless it is said here, as in the tool catalog (agents.ToolInfo.Suggested).
	Suggested bool
}

// appPageInApp is what the company wants confirmed on a card of the app and
// not with a word in a Zalo chat: deleting, and writing to many customers at
// once. A test asks for it on every route that deletes. The zero value keeps
// nothing out: what is new can be done in both chats.
type appPageInApp struct {
	Why string // for the member
	// When says whether this use is meant, nil for every one; Uses names those
	// uses for the model.
	When func(call appPageCall) bool
	Uses string
}

const (
	appPageDeletes   = "Xóa và gỡ khỏi danh sách thì không làm qua Zalo: nhờ Hỏi CQA trong ứng dụng, hoặc làm ngay trên trang."
	appPageSendsMany = "Gửi cho nhiều khách cùng lúc thì không làm qua Zalo: nhờ Hỏi CQA trong ứng dụng, hoặc làm ngay trên trang."
)

// keeps reports whether the use of call stays in the app.
func (a appPageInApp) keeps(call appPageCall) bool {
	return a.Why != "" && (a.When == nil || a.When(call))
}

// confirmedInApp is the refusal of an action that person asks for in a chat
// without cards, "" when it can be done there.
func (a appPageAction) confirmedInApp(call appPageCall) string {
	if call.Person.from == fromZalo && a.InApp.keeps(call) {
		return a.InApp.Why
	}
	return ""
}

// fromZalo is workspacePerson.from of a staff member in their own Zalo chat.
const fromZalo = "zalo"

// appPageField is a field of the form.
type appPageField struct {
	Name string
	Kind string // text, long, bool, enum, list, number, time, date or cron
	Need bool
	Help string
	Of   []string // the values of an enum
	// Ref is the module the IDs of a text or list are from.
	Ref string
	// Code: a customer code of the ERP, or a list of them.
	Code bool
	// Was is the row's field with the present value, for "old → new".
	Was string
}

// appPageCall is an action with what it is done to and with.
type appPageCall struct {
	Person workspacePerson
	ChatID string // where the card is
	ID     string
	Row    appPageRow // for a new thing, only what Load adds
	// Names: the member may see who a customer code is.
	Names bool
	In    map[string]any
	// Refs are the things the fields refer to, by ID.
	Refs map[string]appPageRow
	Now  time.Time
}

func (c appPageCall) has(field string) bool { _, ok := c.In[field]; return ok }
func (c appPageCall) text(field string) string {
	v, _ := c.In[field].(string)
	return v
}
func (c appPageCall) list(field string) []string {
	v, _ := c.In[field].([]string)
	return v
}

// or is the field as given, else the row's own.
func (c appPageCall) or(field, was string) any {
	if v, ok := c.In[field]; ok {
		return v
	}
	return c.Row.at(was)
}

func findAppPageAction(name string) (appPageAction, bool) {
	at := slices.IndexFunc(appPageActions, func(a appPageAction) bool { return a.Name == name })
	if at < 0 {
		return appPageAction{}, false
	}
	return appPageActions[at], true
}

func describeAppPageActions(offers []appPageAction, module string) []gin.H {
	out := []gin.H{}
	for _, action := range offers {
		if action.Module != module {
			continue
		}
		about := gin.H{"action": action.Name, "does": action.Does, "needs_id": !action.New}
		if len(action.Fields) > 0 {
			about["fields"] = describeAppPageFields(action)
		}
		out = append(out, about)
	}
	return out
}

func describeAppPageFields(action appPageAction) []string {
	fields := make([]string, len(action.Fields))
	for i, field := range action.Fields {
		text := field.Name + " (" + map[string]string{"text": "chữ", "long": "chữ dài", "bool": "true/false", "enum": strings.Join(field.Of, "|"), "list": "danh sách chữ",
			"number": "số", "time": "ngày giờ YYYY-MM-DD HH:MM", "date": "ngày YYYY-MM-DD", "cron": "cron 5 phần"}[field.Kind]
		if field.Need {
			text += ", bắt buộc"
		}
		text += ")"
		if field.Ref != "" {
			text += ", id lấy từ app_find module=" + field.Ref
		}
		if field.Help != "" {
			text += ": " + field.Help
		}
		fields[i] = text
	}
	return fields
}

func appPageEnabled(name string) func(appPageCall) (any, error) {
	return func(call appPageCall) (any, error) { return gin.H{name: call.In["on"]}, nil }
}

var appPageOn = []appPageField{{Name: "on", Kind: "bool", Need: true, Help: "true là bật, false là tắt"}}

// campaignRowKind names the kind of a campaign as its page gives it.
func campaignRowKind(row appPageRow) string {
	switch {
	case row.at("offer") != nil:
		return "offer"
	case row.at("debt") != nil:
		return "debt"
	case row.at("followUp") != nil:
		return "follow_up"
	}
	return "broadcast"
}

func showAppPageCampaign(_ context.Context, call appPageCall, card *appChatCard) {
	card.code("campaign_kind", campaignRowKind(call.Row))
	var groups []string
	for _, segment := range call.Row.rows("segments") {
		groups = append(groups, segment.text("groupName"))
	}
	card.add("groups", strings.Join(groups, ", "))
	card.add("link", call.Row.text("message.link"))
	if n := len(call.Row.list("message.images")); n > 0 {
		card.add("images", strconv.Itoa(n))
	}
	for _, segment := range call.Row.rows("segments") {
		if mode := segment.text("mentionMode"); mode != "" && mode != "none" {
			card.code("mention", mode)
			break
		}
	}
	card.Body = call.Row.text("message.text")
	if reminder := call.Row.text("message.reminderText"); reminder != "" { // groups that had the message get this one
		card.add("reminder_text", reminder)
	}
}

// appPageCampaignWhen reads the schedule given for the groups of a campaign.
func appPageCampaignWhen(call appPageCall) (gin.H, string) {
	switch {
	case call.has("run_at") && call.has("cron"):
		return nil, "Chỉ chọn một: run_at (gửi một lần) hoặc cron (gửi lặp lại)."
	case call.has("run_at"):
		if at := parseISO(call.text("run_at")); at == nil || !at.After(call.Now) {
			return nil, "run_at phải ở tương lai."
		}
		return gin.H{"scheduleKind": "once", "runAt": call.text("run_at")}, ""
	case call.has("cron"):
		return gin.H{"scheduleKind": "recurring", "cron": call.text("cron")}, ""
	}
	return nil, ""
}

// appPageCampaignGroups checks that a campaign can reach its groups.
func appPageCampaignGroups(call appPageCall, channelID string) string {
	for _, id := range call.list("group_ids") {
		if group := call.Refs[id]; group.text("channel_id") != "" && group.text("channel_id") != channelID {
			return "Nhóm " + group.text("name") + " không thuộc kênh gửi của chiến dịch."
		}
	}
	return ""
}

func createAppPageCampaign(call appPageCall) (any, error) {
	when, _ := appPageCampaignWhen(call)
	segments := []gin.H{}
	for _, id := range call.list("group_ids") {
		segment := gin.H{"groupId": id, "groupName": call.Refs[id].text("name"), "mentionMode": "none"}
		for key, value := range when {
			segment[key] = value
		}
		segments = append(segments, segment)
	}
	return gin.H{"name": call.In["name"], "description": call.text("description"), "channelId": call.In["channel_id"],
		"message": gin.H{"text": call.In["text"], "link": call.text("link")}, "segments": segments}, nil
}

func fitsAppPageCampaignEdit(call appPageCall) string {
	when, problem := appPageCampaignWhen(call)
	if problem != "" {
		return problem
	}
	about := slices.ContainsFunc([]string{"text", "link", "group_ids", "run_at", "cron"}, call.has)
	if about && campaignRowKind(call.Row) != "broadcast" {
		return "Ở chat chỉ sửa được tên và mô tả của loại chiến dịch này. Phần còn lại sửa ở trang Chiến dịch."
	}
	if problem := appPageCampaignGroups(call, call.Row.text("channelId")); problem != "" {
		return problem
	}
	if when != nil {
		return ""
	}
	// Saving a campaign sets its one-time groups to be sent again.
	for _, segment := range call.Row.rows("segments") {
		if segment.text("scheduleKind") != "once" {
			continue
		}
		if at := parseISO(segment.text("runAt")); segment.text("nextRunAt") == "" || at == nil || !at.After(call.Now) {
			return "Chiến dịch này có lần gửi một lần đã qua giờ, lưu lại có thể gửi lại tin. Chọn giờ gửi mới (run_at hoặc cron) hoặc sửa ở trang Chiến dịch."
		}
	}
	if call.has("group_ids") && len(call.Row.rows("segments")) == 0 {
		return "Chiến dịch chưa có lịch gửi: thêm run_at hoặc cron."
	}
	return ""
}

// editAppPageCampaign is the whole form, as the page saves it.
func editAppPageCampaign(call appPageCall) (any, error) {
	message := gin.H{}
	if old, ok := call.Row.at("message").(map[string]any); ok {
		for key, value := range old {
			message[key] = value
		}
	}
	for field, key := range map[string]string{"text": "text", "link": "link"} {
		if call.has(field) {
			message[key] = call.In[field]
		}
	}
	when, _ := appPageCampaignWhen(call)
	old := call.Row.rows("segments")
	segments := []any{}
	keep := func(segment appPageRow) {
		out := gin.H{}
		for key, value := range segment {
			out[key] = value
		}
		if when != nil {
			delete(out, "cron")
			delete(out, "runAt")
			delete(out, "nextRunAt")
			for key, value := range when {
				out[key] = value
			}
		}
		segments = append(segments, out)
	}
	if !call.has("group_ids") {
		for _, segment := range old {
			keep(segment)
		}
	}
	for _, id := range call.list("group_ids") {
		if at := slices.IndexFunc(old, func(s appPageRow) bool { return s.text("groupId") == id }); at >= 0 {
			keep(old[at])
			continue
		}
		added := appPageRow{"groupId": id, "groupName": call.Refs[id].text("name"), "mentionMode": "none"}
		if len(old) > 0 { // on the schedule of the others
			added["scheduleKind"], added["cron"], added["runAt"] = old[0].text("scheduleKind"), old[0].text("cron"), old[0].text("runAt")
		}
		keep(added)
	}
	return gin.H{"name": call.or("name", "name"), "description": call.or("description", "description"), "channelId": call.Row.at("channelId"),
		"message": message, "segments": segments, "offer": call.Row.at("offer"), "debt": call.Row.at("debt"), "followUp": call.Row.at("followUp")}, nil
}

// appPageGroupCodes are the customer codes of a group, the primary one first.
func appPageGroupCodes(row appPageRow) []string {
	return mergeRequestCustomerCodes(row.text("customer_code"), row.texts("customer_codes"))
}

func editAppPageGroup(call appPageCall) (any, error) {
	codes := appPageGroupCodes(call.Row)
	if call.has("customer_codes") {
		codes = mergeRequestCustomerCodes("", call.list("customer_codes"))
	}
	primary := ""
	if len(codes) > 0 {
		primary = codes[0]
	}
	body := gin.H{"name": call.or("name", "name"), "description": call.or("description", "description"), "customer_code": primary,
		"customer_codes": codes, "bot_internal": call.or("internal", "bot_internal")}
	if call.has("work_updates") {
		body["bot_work_updates"] = call.In["work_updates"]
	}
	return body, nil
}

var appPageGroupState = []string{"name", "description", "customer_code", "customer_codes", "bot_internal", "bot_work_updates"}

func fitsAppPageGroup(call appPageCall) string {
	if !call.has("work_updates") {
		return ""
	}
	if call.Person.role != "owner" && call.Person.role != "admin" {
		return "Chỉ chủ đơn vị và quản trị viên được đổi work_updates."
	}
	if internal, _ := call.or("internal", "bot_internal").(bool); !internal && call.In["work_updates"] == true {
		return "Chỉ nhóm nội bộ mới bật work_updates được."
	}
	return ""
}

var appPageMembers = []appPageField{
	{Name: "employee_ids", Kind: "list", Ref: "staff"},
	{Name: "customer_ids", Kind: "list", Ref: "customers"},
	{Name: "crm_only", Kind: "bool", Help: "true: chỉ đổi danh sách trong CRM, không thêm hay mời ra trên Zalo"},
}

func needsAppPageMembers(call appPageCall) string {
	if len(call.list("employee_ids"))+len(call.list("customer_ids")) == 0 {
		return "Cần employee_ids hoặc customer_ids."
	}
	return ""
}

func ofJobType(why string, types ...string) func(appPageCall) string {
	return func(call appPageCall) string {
		if !slices.Contains(types, call.Row.text("job_type")) {
			return why
		}
		return ""
	}
}

func notWhileArchived(call appPageCall) string {
	if call.Row.text("status") == knowledge.StatusArchived {
		return "Tài liệu đang ở kho lưu trữ. Khôi phục trước."
	}
	return ""
}

// loadAppPagePhoneOwner reads whom a customer code already names in the CRM:
// the route writes over the name and phone of that record.
func loadAppPagePhoneOwner(ctx context.Context, call appPageCall) error {
	var rows []models.ZaloCustomer
	err := db.DB.WithContext(ctx).Select("name", "phone_number").Where("tenant_id = ? AND customer_code = ?", call.Person.tenantID, call.text("customer_code")).
		Order("id").Limit(1).Find(&rows).Error
	if len(rows) == 1 {
		call.Row["owner"] = strings.TrimSpace(rows[0].Name + " " + rows[0].PhoneNumber)
	}
	return err
}

func loadAppPageOwners(ctx context.Context, call appPageCall) error {
	var rows []struct{ ID, Name string }
	if err := db.DB.WithContext(ctx).Table("crm_group_owners AS o").Joins("JOIN zalo_customers AS c ON c.id = o.zalo_customer_id").
		Where("o.tenant_id = ? AND o.group_id = ?", call.Person.tenantID, call.ID).Select("c.id, c.name").Order("c.id").Scan(&rows).Error; err != nil {
		return err
	}
	owners := make([]any, len(rows))
	for i, row := range rows {
		owners[i] = map[string]any{"id": row.ID, "name": row.Name}
	}
	call.Row["owners"] = owners
	return nil
}

// showAppPageOnZalo says that the change reaches the real group, when the
// fields do not.
func showAppPageOnZalo(_ context.Context, call appPageCall, card *appChatCard) {
	if !call.has("crm_only") {
		card.code("crm_only", "off")
	}
}

// showAppPageAudience says who a new document is for when nobody chose.
func showAppPageAudience(_ context.Context, call appPageCall, card *appChatCard) {
	if !call.has("audience") {
		card.code("audience", knowledge.NormalizeAudience(""))
	}
}

var appPageDocumentFields = []appPageField{
	{Name: "title", Kind: "text", Was: "title"},
	{Name: "audience", Kind: "enum", Of: []string{knowledge.AudiencePublic, knowledge.AudienceInternal}, Was: "audience", Help: "public: bot trả lời khách cũng dùng; internal: chỉ bot nội bộ"},
	{Name: "tags", Kind: "list"},
}

// appPageMissionFrom are the states a mission can leave for another, as the
// buttons of its page (SalesMissionsPanel.vue).
var appPageMissionFrom = map[string][]string{
	salesmissions.StatusActive:    {salesmissions.StatusScheduled, salesmissions.StatusPaused, salesmissions.StatusNeedsManager, salesmissions.StatusLost, salesmissions.StatusExpired},
	salesmissions.StatusPaused:    {salesmissions.StatusActive, salesmissions.StatusScheduled},
	salesmissions.StatusWon:       {salesmissions.StatusNeedsManager, salesmissions.StatusAwaitingConfirm},
	salesmissions.StatusLost:      {salesmissions.StatusNeedsManager},
	salesmissions.StatusCancelled: {salesmissions.StatusScheduled, salesmissions.StatusActive, salesmissions.StatusPaused, salesmissions.StatusNeedsManager},
}

// appPageActions is every button the in-app chat can press. A test asks every
// writing route of a workspace to be here or in appPageNotHere, with a reason.
var appPageActions = []appPageAction{
	{
		Name: "campaign_create", Module: "campaigns", Method: http.MethodPost, Path: "/crm/campaigns", New: true,
		Does: "Tạo chiến dịch gửi tin cho nhóm, ở trạng thái nháp. Muốn chạy thì dùng campaign_status sau đó.",
		Fields: []appPageField{
			{Name: "name", Kind: "text", Need: true}, {Name: "description", Kind: "text"}, {Name: "channel_id", Kind: "text", Need: true, Ref: "channels"},
			{Name: "text", Kind: "long", Need: true, Help: "nội dung tin gửi"}, {Name: "link", Kind: "text"},
			{Name: "group_ids", Kind: "list", Need: true, Ref: "crm_groups"},
			{Name: "run_at", Kind: "time", Help: "gửi một lần"}, {Name: "cron", Kind: "cron", Help: "gửi lặp lại"},
		},
		Fits: func(call appPageCall) string {
			when, problem := appPageCampaignWhen(call)
			if problem == "" && when == nil {
				problem = "Cần run_at (gửi một lần) hoặc cron (gửi lặp lại)."
			}
			return cmp.Or(problem, appPageCampaignGroups(call, call.text("channel_id")))
		},
		Body: createAppPageCampaign,
	},
	{
		Name: "campaign_edit", Module: "campaigns", Method: http.MethodPut, Path: "/crm/campaigns/:id", Some: true, InApp: appPageInApp{Why: appPageSendsMany, Uses: "sửa nội dung, nhóm nhận hoặc lịch của chiến dịch đang chạy",
			When: func(call appPageCall) bool {
				return call.Row.text("status") == "active" && slices.ContainsFunc([]string{"text", "link", "group_ids", "run_at", "cron"}, call.has)
			}},
		Does: "Sửa chiến dịch.",
		Fields: []appPageField{
			{Name: "name", Kind: "text", Was: "name"}, {Name: "description", Kind: "text", Was: "description"}, {Name: "text", Kind: "long", Help: "toàn bộ nội dung tin mới"},
			{Name: "link", Kind: "text", Was: "message.link"}, {Name: "group_ids", Kind: "list", Ref: "crm_groups", Help: "danh sách nhóm mới, thay cho danh sách cũ"},
			{Name: "run_at", Kind: "time", Help: "gửi một lần, cho mọi nhóm"}, {Name: "cron", Kind: "cron", Help: "gửi lặp lại, cho mọi nhóm"},
		},
		Fits: fitsAppPageCampaignEdit, Body: editAppPageCampaign,
		Watch: []string{"name", "description", "channelId", "status", "message", "segments", "offer", "debt", "followUp"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.code("campaign_status", call.Row.text("status"))
		},
	},
	{
		Name: "campaign_status", Module: "campaigns", Method: http.MethodPost, Path: "/crm/campaigns/:id/status", InApp: appPageInApp{Why: appPageSendsMany, Uses: "cho chiến dịch chạy (status=active)",
			When: func(call appPageCall) bool { return call.text("status") == "active" }},
		Does:   "Cho chiến dịch chạy, tạm dừng hoặc kết thúc.",
		Fields: []appPageField{{Name: "status", Kind: "enum", Need: true, Of: []string{"active", "paused", "done"}}},
		Watch:  []string{"channelId", "status", "message", "segments", "offer", "debt", "followUp"}, Show: showAppPageCampaign,
	},
	{
		Name: "campaign_send_now", Module: "campaigns", Method: http.MethodPost, Path: "/crm/campaigns/:id/send-now", Slow: true,
		InApp: appPageInApp{Why: appPageSendsMany},
		Does:  "Gửi tin của chiến dịch ngay cho mọi nhóm trong đó, trừ khách AI giữ lại theo điều đã được dạy.",
		Fits: func(call appPageCall) string {
			if campaignRowKind(call.Row) == "follow_up" {
				return "Chiến dịch chăm sóc sau đơn tự gửi theo đơn, không gửi ngay được."
			}
			return ""
		},
		Watch: []string{"channelId", "status", "message", "segments", "offer", "debt", "followUp", "sentThisMonth"},
		Show: func(ctx context.Context, call appPageCall, card *appChatCard) {
			card.code("campaign_status", call.Row.text("status"))
			showAppPageCampaign(ctx, call, card)
		},
		Done: func(answer appPageRow) string {
			done := "Đã gửi " + cmp.Or(answer.text("sent"), "0") + " tin, lỗi " + cmp.Or(answer.text("fail"), "0") + " tin."
			if held := cmp.Or(answer.text("held"), "0"); held != "0" {
				done += " AI giữ lại " + held + " tin vì trái với điều đã được dạy hoặc AI chưa kiểm tra được. Lịch một lần thì gửi lại ở trang Chiến dịch, lịch lặp thì lượt sau hỏi lại."
			}
			return done
		},
	},
	{Name: "campaign_delete", Module: "campaigns", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/crm/campaigns/:id", Does: "Xóa chiến dịch.", Watch: []string{"name", "status"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.code("campaign_status", call.Row.text("status"))
		}},

	{
		Name: "group_edit", Module: "crm_groups", Method: http.MethodPut, Path: "/crm/groups/:id", Some: true, Does: "Sửa tên, mô tả, mã khách, loại nhóm, hoặc cho báo tiến độ việc trong nhóm.",
		Fields: []appPageField{
			{Name: "name", Kind: "text", Was: "name"}, {Name: "description", Kind: "text", Was: "description"},
			{Name: "customer_codes", Kind: "list", Code: true, Help: "danh sách mã mới, thay cho danh sách cũ; mã đầu là mã chính"},
			{Name: "internal", Kind: "bool", Help: "true: nhóm nội bộ, không gắn khách"},
			{Name: "work_updates", Kind: "bool", Help: "true: nhân viên trả lời tin việc hoặc gọi bot kèm mã việc ngay trong nhóm để báo tiến độ. Chỉ nhóm nội bộ, chỉ chủ đơn vị và quản trị viên đổi được"},
		},
		Fits: fitsAppPageGroup, Body: editAppPageGroup, Watch: appPageGroupState,
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			if call.has("customer_codes") {
				card.add("current_codes", strings.Join(appPageGroupCodes(call.Row), ", "))
			}
		},
	},
	{Name: "group_archive", Module: "crm_groups", Method: http.MethodPost, Path: "/crm/groups/:id/archive", Does: "Lưu trữ nhóm.", Watch: []string{"name"}},
	{Name: "group_restore", Module: "crm_groups", Method: http.MethodPost, Path: "/crm/groups/:id/restore", Does: "Khôi phục nhóm đã lưu trữ.", Archived: true, Watch: []string{"name"}},
	{
		Name: "group_owners", Module: "crm_groups", Method: http.MethodPut, Path: "/crm/groups/:id/owners", InApp: appPageInApp{Why: appPageDeletes, Uses: "bỏ bớt chủ nhóm đang có",
			When: func(call appPageCall) bool {
				return slices.ContainsFunc(call.Row.rows("owners"), func(owner appPageRow) bool { return !slices.Contains(call.list("customer_ids"), owner.text("id")) })
			}}, Does: "Đặt chủ nhóm: người nhận riêng đơn có giá.",
		Fields: []appPageField{{Name: "customer_ids", Kind: "list", Need: true, Ref: "customers", Help: "danh sách mới, thay cho danh sách cũ; rỗng là bỏ hết. Muốn thêm một người thì gửi cả những chủ nhóm đang có"}},
		Load:   loadAppPageOwners, Watch: []string{"name", "customer_codes", "owners"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			var names []string
			for _, owner := range call.Row.rows("owners") {
				names = append(names, owner.text("name"))
			}
			card.add("current_owners", strings.Join(names, ", "))
		},
	},
	{Name: "group_add_members", Module: "crm_groups", Method: http.MethodPost, Path: "/crm/groups/:id/members", Does: "Thêm nhân viên hoặc khách vào nhóm.",
		Fields: appPageMembers, Fits: needsAppPageMembers, Watch: []string{"name", "customer_codes"}, Show: showAppPageOnZalo},
	{Name: "group_remove_members", Module: "crm_groups", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/crm/groups/:id/members", Does: "Đưa nhân viên hoặc khách ra khỏi nhóm.",
		Fields: appPageMembers, Fits: needsAppPageMembers, Watch: []string{"name"}, Show: showAppPageOnZalo},

	{
		Name: "customer_invite", Module: "customers", Method: http.MethodPost, Path: "/crm/customers/invite", New: true, Does: "Thêm khách Zalo mới để mời xác thực.",
		Fields: []appPageField{{Name: "name", Kind: "text", Need: true}, {Name: "phone_number", Kind: "text"}},
		Done: func(appPageRow) string {
			return "Đã thêm khách. Mã xác thực để gửi khách nằm ở trang Khách hàng."
		},
	},
	{
		Name: "customer_approve", Module: "customers", Method: http.MethodPost, Path: "/crm/customers/:id/approve", Does: "Duyệt khách và gắn mã khách ERP. Khách sẽ xem được đơn, công nợ của các mã này.",
		Fields: []appPageField{
			{Name: "customer_codes", Kind: "list", Need: true, Code: true, Help: "danh sách mã mới, thay cho danh sách cũ; mã đầu là mã chính"},
			{Name: "group_ids", Kind: "list", Ref: "crm_groups", Help: "nhóm thêm khách vào"},
		},
		Watch: []string{"name", "phone_number", "status", "customer_codes"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("phone_number", call.Row.text("phone_number"))
			card.add("current_codes", strings.Join(call.Row.texts("customer_codes"), ", "))
		},
	},
	{
		Name: "customer_phone", Module: "customers", Method: http.MethodPost, Path: "/crm/cloudify-customers/assign-phone", New: true,
		Does: "Gán tên và số điện thoại Zalo cho một mã khách ERP. Mã đã có người thì ghi đè tên và số của người đó.",
		Fields: []appPageField{{Name: "customer_code", Kind: "text", Need: true, Code: true}, {Name: "phone_number", Kind: "text", Need: true},
			{Name: "name", Kind: "text", Need: true}},
		Load: loadAppPagePhoneOwner, Watch: []string{"owner"},
		Fits: func(call appPageCall) string {
			if !call.Names {
				return "Cần xem được khách hàng CRM để biết mã này đang gắn với ai."
			}
			return ""
		},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("replaces", call.Row.text("owner"))
		},
	},
	{
		Name: "customer_delete", Module: "customers", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/crm/customers/:id", Does: "Xóa khách Zalo khỏi CRM và khỏi các nhóm.",
		Watch: []string{"name", "phone_number", "status", "customer_codes"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("phone_number", call.Row.text("phone_number"))
			card.add("current_codes", strings.Join(call.Row.texts("customer_codes"), ", "))
		},
	},

	{Name: "channel_rename", Module: "channels", Method: http.MethodPut, Path: "/channels/:channelId", Does: "Đổi tên kênh.",
		Fields: []appPageField{{Name: "name", Kind: "text", Need: true, Was: "name"}}, Watch: []string{"name"}},
	{Name: "channel_on", Module: "channels", Method: http.MethodPut, Path: "/channels/:channelId", Does: "Bật hoặc tắt kênh. Tắt kênh thì bot của kênh cũng tắt trả lời.",
		Fields: appPageOn, Body: appPageEnabled("is_active"), Watch: []string{"name", "is_active"}},
	{
		Name: "channel_auto_reply", Module: "channels", Method: http.MethodPut, Path: "/channels/:channelId", Does: "Bật hoặc tắt bot tự trả lời của kênh. Zalo riêng của nhân viên không bật bot được.",
		Fields: appPageOn, Body: appPageEnabled("auto_reply_enabled"), Watch: []string{"name", "is_active", "auto_reply_enabled"},
		Fits: func(call appPageCall) string {
			switch {
			case call.Row.yes("staff_account"):
				return "Đây là Zalo riêng của nhân viên nên không bật bot được."
			case !call.Row.yes("supports_auto_reply"):
				return "Kênh này không có bot tự trả lời."
			case call.In["on"] == true && !call.Row.yes("is_active"):
				return "Kênh đang tắt. Bật kênh trước."
			}
			return ""
		},
	},
	{Name: "channel_sync", Suggested: true, Module: "channels", Method: http.MethodPost, Path: "/channels/:channelId/sync", Does: "Đồng bộ tin nhắn của kênh ngay.", Watch: []string{"name"}},
	{
		Name: "channel_ai_team", Module: "channels", Method: http.MethodPut, Path: "/channels/:channelId/ai-team", Does: "Chọn đội agent trả lời khách ở kênh.",
		Fields: []appPageField{{Name: "team_id", Kind: "text", Need: true, Ref: "ai_teams"}}, Watch: []string{"name"},
	},

	{
		Name: "job_run", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/trigger", Does: "Chạy tác vụ ngay.",
		Fields: []appPageField{
			{Name: "mode", Kind: "enum", Of: []string{"since_last", "unanalyzed", "conditional"},
				Help: "since_last: từ lần chạy trước (mặc định); unanalyzed: hội thoại chưa phân tích; conditional: theo from, to"},
			{Name: "from", Kind: "date"}, {Name: "to", Kind: "date"}, {Name: "limit", Kind: "number", Help: "số hội thoại tối đa"},
		},
		Fits: func(call appPageCall) string {
			switch call.Row.text("job_type") {
			case CustomerDebtJobType:
				return "Tác vụ công nợ chạy bằng job_run_debt."
			case reconciliationjob.JobType:
				return "Tác vụ đối soát chạy bằng job_run_reconciliation."
			case worksuggest.JobType:
				return "Tác vụ này chạy bằng work_suggestions_refresh ở phân hệ work_suggestions."
			case opsreport.JobType, sepay.JobType, productGroupingJobType, PromotionJobType, WebDealerPromotionJobType:
				return "Loại tác vụ này không chạy tay ở đây. Mở trang của tác vụ trong ứng dụng."
			}
			if (call.has("from") || call.has("to")) && call.text("mode") != "conditional" {
				return "from và to chỉ dùng với mode=conditional."
			}
			if call.text("mode") == "conditional" && (call.text("from") == "" || call.text("to") < call.text("from")) {
				return "mode=conditional cần cả from và to, from không sau to."
			}
			return ""
		},
		Body: func(appPageCall) (any, error) { return nil, nil },
		Query: func(call appPageCall) url.Values {
			query := url.Values{}
			for _, field := range []string{"mode", "from", "to"} {
				if call.has(field) {
					query.Set(field, call.text(field))
				}
			}
			if n, ok := call.In["limit"].(json.Number); ok {
				query.Set("limit", n.String())
			}
			return query
		},
		Watch: []string{"name", "job_type"},
	},
	{Name: "job_run_debt", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/customer-debt/run", Does: "Chạy tác vụ báo cáo công nợ khách hàng.",
		Fits: ofJobType("Đây không phải tác vụ báo cáo công nợ.", CustomerDebtJobType), Watch: []string{"name", "job_type"}},
	{
		Name: "job_run_reconciliation", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/reconciliation-send/run", InApp: appPageInApp{Why: appPageSendsMany, Uses: "gửi đối soát cho khách (mode=now)",
			When: func(call appPageCall) bool { return call.text("mode") == "now" }},
		Does: "Chạy tác vụ gửi đối soát.",
		Fields: []appPageField{
			{Name: "mode", Kind: "enum", Need: true, Of: []string{"now", "check"}, Help: "now: gửi cho khách; check: chỉ kiểm tra. Gửi lại các khách lỗi thì làm ở trang của tác vụ"},
			{Name: "codes", Kind: "list", Code: true, Help: "chỉ các mã khách này; bỏ trống là mọi khách của tác vụ"},
		},
		Fits: func(call appPageCall) string {
			if call.has("codes") && len(call.list("codes")) == 0 {
				return "codes đang rỗng. Bỏ hẳn trường này nếu muốn chạy cho mọi khách của tác vụ."
			}
			return ofJobType("Đây không phải tác vụ gửi đối soát.", reconciliationjob.JobType)(call)
		},
		Watch: []string{"name", "job_type", "rules_config", "last_run_at"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			if !call.has("codes") {
				card.code("codes", "all")
			}
		},
	},
	{Name: "job_reconciliation_on", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/reconciliation-send/active", InApp: appPageInApp{Why: appPageSendsMany, Uses: "bật lịch gửi đối soát (on=true)",
		When: func(call appPageCall) bool { return call.In["on"] == true }},
		Does:   "Bật hoặc tạm dừng lịch của tác vụ gửi đối soát.",
		Fields: appPageOn, Body: appPageEnabled("active"), Fits: ofJobType("Đây không phải tác vụ gửi đối soát.", reconciliationjob.JobType), Watch: []string{"name", "is_active", "rules_config"}},
	{Name: "job_sepay_on", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/sepay/active", Does: "Bật hoặc tạm dừng tác vụ báo tiền về SePay.",
		Fields: appPageOn, Body: appPageEnabled("active"), Fits: ofJobType("Đây không phải tác vụ báo tiền về SePay.", sepay.JobType), Watch: []string{"name", "is_active"}},
	{Name: "job_stop", Module: "jobs", Method: http.MethodPost, Path: "/jobs/:jobId/cancel", Does: "Dừng lần chạy đang diễn ra của tác vụ.", Watch: []string{"name"}},
	{
		Name: "job_edit", Suggested: true, Module: "jobs", Method: http.MethodPut, Path: "/jobs/:jobId", Some: true, Does: "Đổi tên, mô tả hoặc lịch chạy của tác vụ.",
		Fields: []appPageField{
			{Name: "name", Kind: "text", Was: "name"}, {Name: "description", Kind: "text", Was: "description"},
			{Name: "schedule_type", Kind: "enum", Of: []string{"cron", "after_sync", "manual"}, Was: "schedule_type", Help: "manual: không tự chạy"},
			{Name: "schedule_cron", Kind: "cron", Was: "schedule_cron"},
		},
		Fits: func(call appPageCall) string {
			if why := jobManagedElsewhere(call.Row.text("job_type")); why != "" {
				return why
			}
			if !call.has("schedule_type") && !call.has("schedule_cron") {
				return ""
			}
			switch call.Row.text("job_type") {
			case reconciliationjob.JobType, sepay.JobType, opsreport.JobType, recommend.JobType:
				return "Lịch của loại tác vụ này sửa ở trang của tác vụ."
			}
			cron, _ := call.or("schedule_cron", "schedule_cron").(string)
			switch kind, _ := call.or("schedule_type", "schedule_type").(string); {
			case kind == "cron" && cron == "":
				return "schedule_type=cron cần schedule_cron."
			case kind != "cron" && call.has("schedule_cron"):
				return "schedule_cron chỉ dùng với schedule_type=cron."
			}
			return ""
		},
		Watch: []string{"name", "description", "job_type", "schedule_type", "schedule_cron"},
	},
	{Name: "job_delete", Module: "jobs", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/jobs/:jobId", Does: "Xóa tác vụ cùng kết quả của nó.",
		Fits: func(call appPageCall) string { return jobManagedElsewhere(call.Row.text("job_type")) }, Watch: []string{"name", "job_type"}},

	{
		Name: "complaint_edit", Module: "complaints", Method: http.MethodPatch, Path: "/customer-cases/:caseId", Some: true, Does: "Cập nhật khiếu nại.",
		Fields: []appPageField{
			{Name: "status", Kind: "enum", Of: customercases.Statuses}, {Name: "severity", Kind: "enum", Of: []string{"low", "medium", "high"}},
			{Name: "type", Kind: "enum", Of: customercases.Types}, {Name: "title", Kind: "text", Was: "title"},
			{Name: "assignee_name", Kind: "text", Was: "assignee_name", Help: "tên người phụ trách; để rỗng là bỏ"},
			{Name: "complaint_due_at", Kind: "time", Help: "hạn xử lý"},
			{Name: "customer_update", Kind: "long", Help: "điều bot được nói với khách về tiến độ"},
			{Name: "resolution", Kind: "long", Help: "cách đã xử lý"}, {Name: "note", Kind: "long", Help: "ghi chú nội bộ"},
		},
		Body: func(call appPageCall) (any, error) {
			body := maps.Clone(call.In)
			if call.has("assignee_name") { // a name alone would keep the account of the one before
				body["assignee_id"] = ""
			}
			return body, nil
		},
		Watch: []string{"title", "status", "severity", "type", "assignee_name", "customer_update", "resolution", "complaint_due_at"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("customer", strings.TrimSpace(call.Row.text("customer_name")+" "+call.Row.text("customer_code")))
		},
	},
	{Name: "complaint_delete", Module: "complaints", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/customer-cases/:caseId", Does: "Xóa khiếu nại.", Watch: []string{"title", "status"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("customer", strings.TrimSpace(call.Row.text("customer_name")+" "+call.Row.text("customer_code")))
		}},

	{
		Name: "message_send", Module: "conversations", Method: http.MethodPost, Path: "/conversations/:conversationId/messages",
		Does: "Gửi tin nhắn cho khách vào hội thoại, ghi tên người đang chat. Khách thấy tin từ tài khoản của chính hội thoại đó: Zalo riêng của người đang chat, " +
			"Zalo công ty (bot Zalo và Zalo OA, cần thêm quyền Nhắn bằng Zalo công ty) hoặc trang của kênh khác. Không gửi được bằng Zalo riêng của đồng nghiệp. " +
			"Gửi ngay khi người dùng xác nhận, hoặc đúng giờ họ hẹn: họ nêu giờ gửi thì bắt buộc truyền send_at, không được bỏ qua; giờ chưa rõ (\"lát nữa\", \"chiều mai\") thì hỏi lại trước khi soạn. " +
			"Đến giờ ứng dụng tự gửi đúng nguyên văn, không cần ai duyệt nữa, kể cả khi khách đã nhắn thêm. " +
			"Họ nhờ gửi một tin đã có trong cuộc chat này (\"gửi tin này\", \"gửi câu trên\": câu trả lời của bạn, tin họ trích dẫn hay chuyển tiếp, tin mở luồng) thì truyền source_id, không chép lại: ứng dụng tự lấy đủ nguyên văn. Họ trích dẫn đúng tin đó thì gửi nguyên như vậy. Họ không trích dẫn mà câu trả lời của bạn có câu mở đầu hay câu hỏi dành cho chính họ thì bỏ source_id, chỉ viết phần cần gửi vào text; muốn sửa lời hay gửi một phần cũng vậy. Nhắc đồng nghiệp làm việc thì không phải thao tác này mà là việc nội bộ. " +
			"Không lặp lại được: việc tự làm mỗi ngày, mỗi tuần thì người dùng đặt lịch ở trang Trợ lý của tôi, gửi khách định kỳ thì là chiến dịch. " +
			"Đổi giờ hoặc nội dung tin đã hẹn: tìm nó ở module=scheduled_messages rồi truyền replaces cùng đúng phần cần đổi, phần không truyền giữ nguyên như tin cũ. Tin đã gửi không thu hồi được.",
		Fields: []appPageField{
			{Name: "send_at", Kind: "time", Help: "giờ gửi theo giờ công ty, trong 30 ngày tới; bỏ trống là gửi ngay khi xác nhận, có replaces thì là giữ giờ cũ"},
			{Name: "text", Kind: "long", Help: "đúng nguyên văn khách sẽ đọc; bắt buộc, trừ khi có source_id (khi đó chỉ là lời nhắn thêm đặt trước tin gốc, không có thì bỏ trống) hoặc có replaces mà nội dung không đổi thì bỏ trống, không chép lại"},
			{Name: "source_id", Kind: "text", Help: "tin trong cuộc chat này cần gửi tiếp nguyên văn, lấy từ sources của app_find module=conversations, hoặc là message_id trong <hoi_thoai_dang_mo>; chỉ gửi tiếp được chữ, không kèm file hay ảnh"},
			{Name: "replaces", Kind: "text", Ref: "scheduled_messages", Help: "tin đã hẹn mà tin này thay cho, cùng hội thoại; tin cũ được hủy khi xác nhận"},
			{Name: "send_now", Kind: "bool", Help: "true khi người dùng muốn tin đã hẹn (replaces) đi ngay thay vì chờ giờ"},
		},
		Load: loadAppPageMessage, Watch: []string{"customer_name", "account"},
		Fits: fitsAppPageMessage, Until: appPageCall.sendAt, Show: showAppPageMessage, Body: appPageMessageBody, Done: appPageMessageDone,
		Gone: func(call appPageCall) string {
			if call.has("replaces") {
				return appPageMessageGone
			}
			return ""
		},
	},
	{
		Name: "message_cancel", Module: "scheduled_messages", Method: http.MethodDelete, Path: "/conversations/:conversationId/outgoing/:outgoingId",
		Does: "Hủy một tin đã hẹn giờ gửi cho khách, trước giờ gửi. Chỉ hủy được tin do chính người đang chat hẹn. Chỉ đổi giờ hay nội dung thì không hủy mà dùng message_send với replaces.",
		Route: func(call appPageCall) map[string]string {
			return map[string]string{"conversationId": call.Row.text("conversation_id"), "outgoingId": call.ID}
		},
		Watch: []string{"send_at", "text"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("send_at", call.Row.text("when"))
			card.add("text", call.Row.text("text"))
			card.add("channel", call.Row.text("channel_name"))
		},
		Done: func(appPageRow) string { return "Đã hủy tin hẹn, khách sẽ không nhận tin này." },
		Gone: func(appPageCall) string { return appPageMessageGone },
	},
	{
		Name: "conversation_resolve", Module: "service_quality", Method: http.MethodPost, Path: "/service-quality/:conversationId/resolve", Does: "Đánh dấu hội thoại đang chờ là đã xử lý.",
		Fields: []appPageField{{Name: "note", Kind: "text", Need: true, Help: "lý do đã xử lý"}},
		Fits: func(call appPageCall) string {
			if call.Row.text("waiting.last_customer_id") == "" {
				return "Hội thoại này không còn chờ trả lời."
			}
			return ""
		},
		Body: func(call appPageCall) (any, error) {
			return gin.H{"through_message_id": call.Row.text("waiting.last_customer_id"), "note": call.In["note"]}, nil
		},
		Watch: []string{"waiting.last_customer_id"},
	},
	{Name: "conversation_reanalyse", Module: "service_quality", Method: http.MethodPost, Path: "/service-quality/:conversationId/reanalyse", Does: "Cho AI phân tích lại hội thoại.",
		Body: func(appPageCall) (any, error) { return gin.H{}, nil }, Watch: []string{"customer_name"}},

	{
		Name: "work_suggestion_mark", Module: "work_suggestions", Method: http.MethodPost, Path: "/work-suggestions/:suggestionId/mark",
		Does:   "Ghi lời người dùng về một đề xuất. Không làm việc được đề xuất.",
		Fields: []appPageField{{Name: "mark", Kind: "enum", Need: true, Of: worksuggest.Marks, Help: "done là đã làm (đóng cho mọi người), not_needed là không cần, wrong là AI đề xuất sai, open là mở lại"}},
		Watch:  []string{"title", "mark", "done"},
	},
	{Name: "work_suggestions_refresh", Module: "work_suggestions", Method: http.MethodPost, Path: "/work-suggestion-settings/run", New: true,
		Does: "Cho AI tự xem app và tin mới trong các nhóm nội bộ đã chọn rồi đề xuất ngay, không chờ đến giờ. Chạy trong nền, xong mà có đề xuất mới thì ứng dụng báo trong Hỏi CQA.",
		Done: func(appPageRow) string {
			return "AI đang xem app trong nền, có đề xuất mới sẽ hiện ở Đề xuất hôm nay trong Hỏi CQA."
		}},

	{
		Name: "transaction_customer", Module: "bank_transactions", Method: http.MethodPut, Path: "/ops-reports/sepay/transactions/:txId/customer", Does: "Xác nhận khoản tiền là của khách nào.",
		Fields: []appPageField{{Name: "customer_code", Kind: "text", Need: true, Code: true}},
		Watch:  []string{"customer_code", "not_customer_reason"}, Show: showAppPageTransaction,
	},
	{
		Name: "transaction_not_customer", Module: "bank_transactions", Method: http.MethodPut, Path: "/ops-reports/sepay/transactions/:txId/customer", Does: "Ghi khoản tiền không phải của khách.",
		Fields: []appPageField{{Name: "not_customer_reason", Kind: "text", Need: true, Help: "đây là tiền gì"}},
		Watch:  []string{"customer_code", "not_customer_reason"}, Show: showAppPageTransaction,
	},

	{
		Name: "document_add_text", Module: "documents", Method: http.MethodPost, Path: "/knowledge/text", New: true, Does: "Thêm tài liệu bằng nội dung chữ.",
		Fields: slices.Concat([]appPageField{{Name: "content", Kind: "long", Need: true}}, needsAppPageTitle(appPageDocumentFields)),
		Show:   showAppPageAudience,
	},
	{
		Name: "document_add_url", Module: "documents", Method: http.MethodPost, Path: "/knowledge/url", New: true, Slow: true, Does: "Thêm tài liệu từ một trang web.",
		Fields: slices.Concat([]appPageField{{Name: "url", Kind: "text", Need: true}}, appPageDocumentFields),
		Show:   showAppPageAudience,
	},
	{
		Name: "document_edit", Module: "documents", Method: http.MethodPatch, Path: "/knowledge/:docId", Some: true, Does: "Sửa tài liệu. content chỉ sửa được khi source=text.",
		Fields: slices.Concat(appPageDocumentFields, []appPageField{{Name: "content", Kind: "long", Help: "toàn bộ nội dung mới, thay hết nội dung cũ; không dùng để thêm hay sửa một đoạn"}}),
		Fits: func(call appPageCall) string {
			if call.has("content") && call.Row.text("source") != "text" {
				return "Nội dung tài liệu này lấy từ file hoặc trang web, không sửa trực tiếp được."
			}
			return notWhileArchived(call)
		},
		Watch: []string{"title", "audience", "tags", "status", "updated_at"},
	},
	{Name: "document_on", Module: "documents", Method: http.MethodPatch, Path: "/knowledge/:docId", Does: "Cho bot dùng hoặc ngừng dùng tài liệu.",
		Fields: appPageOn, Body: appPageEnabled("enabled"), Fits: notWhileArchived, Watch: []string{"title", "enabled", "audience"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.code("audience", call.Row.text("audience"))
		}},
	{Name: "document_archive", Module: "documents", Method: http.MethodPost, Path: "/knowledge/:docId/archive", Does: "Lưu trữ tài liệu.", Watch: []string{"title"}},
	{Name: "document_restore", Module: "documents", Method: http.MethodPost, Path: "/knowledge/:docId/restore", Archived: true, Does: "Khôi phục tài liệu đã lưu trữ.", Watch: []string{"title"}},
	{Name: "document_reindex", Suggested: true, Module: "documents", Method: http.MethodPost, Path: "/knowledge/:docId/reindex", Slow: true, Does: "Lập lại chỉ mục tìm kiếm của tài liệu.", Fits: notWhileArchived, Watch: []string{"title"}},

	{
		Name: "mission_status", Module: "sales_missions", Method: http.MethodPost, Path: "/sales-missions/:missionId/status", Does: "Cho nhiệm vụ bán hàng chạy, tạm dừng hoặc kết thúc.",
		Fields: []appPageField{
			{Name: "status", Kind: "enum", Need: true, Of: []string{salesmissions.StatusActive, salesmissions.StatusPaused, salesmissions.StatusCancelled, salesmissions.StatusWon, salesmissions.StatusLost}},
			{Name: "note", Kind: "text"},
		},
		Fits: func(call appPageCall) string {
			if !slices.Contains(appPageMissionFrom[call.text("status")], call.Row.text("status")) {
				return "Nhiệm vụ đang ở trạng thái " + salesmissions.StatusLabel(call.Row.text("status")) + " nên không chuyển sang trạng thái này được."
			}
			return ""
		},
		Watch: []string{"title", "status", "open_first", "opening_status", "start_at"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.add("customer", strings.TrimSpace(call.Row.text("customer_name")+" "+call.Row.text("customer_code")))
			if call.text("status") == salesmissions.StatusActive && call.Row.yes("open_first") && call.Row.text("opening_status") == "" {
				card.code("bot_opens", "on")
			}
		},
	},
	{Name: "shipment_refresh", Suggested: true, Module: "shipments", Method: http.MethodPost, Path: "/dropship/shipments/:id/refresh", Does: "Hỏi lại hãng vận chuyển về vận đơn.", Watch: []string{"display_code"}},
	{Name: "ai_team_default", Module: "ai_teams", Method: http.MethodPost, Path: "/ai-teams/:teamId/default", Does: "Đặt đội agent mặc định cho các kênh chưa chọn đội.", Watch: []string{"name", "is_default"}},
	{
		Name: "zalo_approval", Module: "zalo_approvals", Method: http.MethodPut, Path: "/channels/:channelId/personal-zalo/approvals/:threadType/:threadId",
		Does:   "Duyệt hoặc từ chối cho bot trả lời một người hay một nhóm trên Zalo cá nhân.",
		Fields: []appPageField{{Name: "status", Kind: "enum", Need: true, Of: []string{"approved", "rejected"}}},
		Fits: func(call appPageCall) string {
			if call.text("status") == call.Row.text("status") {
				return "Mục này đã ở trạng thái đó."
			}
			return ""
		},
		Body: func(call appPageCall) (any, error) {
			return gin.H{"status": call.In["status"], "expected_status": call.Row.text("status")}, nil
		},
		Route: func(call appPageCall) map[string]string {
			return map[string]string{"channelId": call.Row.text("channel_id"), "threadType": call.Row.text("thread_type"), "threadId": call.Row.text("thread_id")}
		},
		Watch: []string{"display_name", "status"},
		Show: func(_ context.Context, call appPageCall, card *appChatCard) {
			card.code("thread_type", call.Row.text("thread_type"))
			card.add("channel", call.Row.text("channel_name"))
			card.add("zalo_id", call.Row.text("thread_id"))
		},
	},
	{Name: "notification_route_on", Module: "notification_routes", Method: http.MethodPatch, Path: "/settings/notification-routes/:routeId", Does: "Bật hoặc tắt một nơi nhận thông báo.",
		Fields: appPageOn, Body: appPageEnabled("enabled"), Watch: []string{"name", "enabled"}},

	{Name: "my_assistant_delete", Module: "my_assistants", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/my-assistants/:assistantId", Does: "Xóa trợ lý riêng.", Watch: []string{"name"}},
	{
		Name: "my_schedule_on", Module: "my_schedules", Method: http.MethodPut, Path: "/my-assistants/schedules/:scheduleId", Does: "Bật hoặc tạm dừng lịch chạy của trợ lý riêng.",
		Fields: appPageOn,
		Body: func(call appPageCall) (any, error) { // its words stay as the member typed them
			body := gin.H{}
			for _, field := range []string{"assistant_id", "title", "goal", "expected", "budget_usd", "when", "chat_id", "updated_at"} {
				body[field] = call.Row.at(field)
			}
			body["on"] = call.In["on"]
			return body, nil
		},
		Watch: []string{"title", "goal", "expected", "when", "on", "assistant_id"},
	},
	{Name: "my_schedule_delete", Module: "my_schedules", Method: http.MethodDelete, InApp: appPageInApp{Why: appPageDeletes}, Path: "/my-assistants/schedules/:scheduleId", Does: "Xóa lịch chạy của trợ lý riêng.", Watch: []string{"title"}},

	{Name: "recommendations_refresh", Module: "company", Method: http.MethodPost, Path: "/recommendations/refresh", New: true, Does: "Tính lại gợi ý sản phẩm cho khách."},
	{Name: "orders_poll", Module: "company", Method: http.MethodPost, Path: "/cloudify-orders/poll", New: true, Slow: true, Does: "Kiểm tra đơn mới và thay đổi của đơn trên Cloudify ngay."},
	{Name: "promotions_sync", Module: "company", Method: http.MethodPost, Path: "/crm/promotions/sync", New: true, Does: "Đồng bộ khuyến mãi B2B ngay."},
}

func needsAppPageTitle(fields []appPageField) []appPageField {
	out := slices.Clone(fields)
	out[0].Need = true
	return out
}

func showAppPageTransaction(_ context.Context, call appPageCall, card *appChatCard) {
	amount := call.Row.text("transfer_amount")
	if n, err := strconv.ParseFloat(amount, 64); err == nil {
		amount = formatVNDPrice(n)
	}
	card.add("amount", amount)
	card.add("paid_at", call.Row.text("transaction_date"))
	card.add("current_customer", cmp.Or(strings.TrimSpace(call.Row.text("customer_code")+" "+call.Row.text("customer_name")), call.Row.text("not_customer_reason")))
}
