package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	appPageTextLimit = 500
	appPageLongLimit = 20_000
	appPageListLimit = 200
	// appPageRunTime is how long the member's confirmation waits for a route,
	// appPageSlowTime for one that sends messages one by one. Both end before
	// the store takes the action for lost (appchat.ActionStatus).
	appPageRunTime  = 2 * time.Minute
	appPageSlowTime = 4 * time.Minute
)

// appPageStored is what a card holds until it is confirmed.
type appPageStored struct {
	Action string         `json:"action"`
	ID     string         `json:"id,omitempty"`
	Fields map[string]any `json:"fields,omitempty"`
	State  string         `json:"state,omitempty"` // of the row when the card was made
}

func readAppPageStored(raw json.RawMessage) (stored appPageStored, action appPageAction, ok bool) {
	if !decodeAppPage(raw, &stored) {
		return stored, action, false
	}
	action, ok = findAppPageAction(stored.Action)
	return stored, action, ok
}

func decodeAppPage(raw []byte, out any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(out) == nil
}

// appPageFields checks the fields given for an action and gives each its type.
func appPageFields(action appPageAction, given map[string]any, loc *time.Location) (map[string]any, error) {
	wrong := func(why string) error {
		about := why
		if len(action.Fields) > 0 {
			about += " Các trường của " + action.Name + ": " + strings.Join(describeAppPageFields(action), "; ") + "."
		}
		return appChatRefusal{"invalid_fields", about}
	}
	for name := range given {
		if !slices.ContainsFunc(action.Fields, func(f appPageField) bool { return f.Name == name }) {
			return nil, wrong("Không có trường " + name + ".")
		}
	}
	out := map[string]any{}
	for _, field := range action.Fields {
		value, ok := given[field.Name]
		if !ok || value == nil {
			if field.Need {
				return nil, wrong("Thiếu trường " + field.Name + ".")
			}
			continue
		}
		read, ok := field.read(value, loc)
		if !ok {
			return nil, wrong("Trường " + field.Name + " không hợp lệ.")
		}
		if text, isText := read.(string); field.Need && isText && text == "" {
			return nil, wrong("Trường " + field.Name + " đang trống.")
		}
		out[field.Name] = read
	}
	if action.Some && len(out) == 0 {
		return nil, wrong("Chưa có gì để sửa.")
	}
	return out, nil
}

func (f appPageField) read(value any, loc *time.Location) (any, bool) {
	if f.Kind == "list" {
		items, ok := value.([]any)
		if !ok || len(items) > appPageListLimit {
			return nil, false
		}
		out := []string{}
		for _, item := range items {
			text, ok := item.(string)
			if text = strings.TrimSpace(text); !ok || text == "" || utf8.RuneCountInString(text) > appPageTextLimit {
				return nil, false
			}
			if !slices.Contains(out, text) {
				out = append(out, text)
			}
		}
		return out, true
	}
	if f.Kind == "bool" {
		on, ok := value.(bool)
		return on, ok
	}
	if f.Kind == "number" {
		number, ok := value.(json.Number)
		n, err := strconv.Atoi(number.String())
		return number, ok && err == nil && n > 0
	}
	text, ok := value.(string)
	if !ok {
		return nil, false
	}
	text = strings.TrimSpace(text)
	switch f.Kind {
	case "enum":
		return text, slices.Contains(f.Of, text)
	case "long":
		return text, utf8.RuneCountInString(text) <= appPageLongLimit
	case "date":
		_, err := time.Parse(time.DateOnly, text)
		return text, err == nil
	case "cron":
		return text, nextCronRun(text, loc) != nil
	case "time":
		for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", time.RFC3339} {
			if at, err := time.ParseInLocation(layout, text, loc); err == nil {
				return at.UTC().Format(time.RFC3339), true
			}
		}
		return nil, false
	}
	return text, utf8.RuneCountInString(text) <= appPageTextLimit && !strings.ContainsAny(text, "\r\n")
}

// prepareAppPageAction checks what an action would do and puts it on a card.
func (p *appPages) prepareAppPageAction(ctx context.Context, person workspacePerson, chatID string, args map[string]json.RawMessage) (appChatDraft, error) {
	var none appChatDraft
	var in struct {
		Action string `json:"action"`
		ID     string `json:"id"`
	}
	if !decodeToolArgs(map[string]json.RawMessage{"action": args["action"], "id": orAppPageNull(args["id"])}, &in) {
		return none, appChatRefusal{"invalid_arguments", "Tham số không hợp lệ."}
	}
	offers := p.offers(person)
	at := slices.IndexFunc(offers, func(a appPageAction) bool { return a.Name == in.Action })
	if at < 0 {
		return none, appChatRefusal{"tool_not_allowed", "Tài khoản này không làm được thao tác đó trong ứng dụng, hoặc không có thao tác tên này."}
	}
	action, given := offers[at], map[string]any{}
	if raw := bytes.TrimSpace(args["fields"]); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		var text string // the fields come as JSON in a string, or as they are
		if json.Unmarshal(raw, &text) == nil {
			raw = []byte(text)
		}
		if len(bytes.TrimSpace(raw)) > 0 && !decodeAppPage(raw, &given) {
			return none, appChatRefusal{"invalid_fields", "fields phải là một object JSON."}
		}
	}
	loc := tenantLocation(person.tenantID)
	fields, err := appPageFields(action, given, loc)
	if err != nil {
		return none, err
	}
	stored := appPageStored{Action: action.Name, Fields: fields}
	if !action.New {
		stored.ID = strings.TrimSpace(in.ID)
		if stored.ID == "" {
			return none, appChatRefusal{"invalid_arguments", "Thiếu id. Tìm id bằng app_find module=" + action.Module + "."}
		}
	}
	call, err := p.appPageCall(ctx, person, chatID, action, stored)
	if err != nil {
		return none, appPageRefusal(err)
	}
	if why := action.confirmedInApp(call); why != "" {
		return none, appChatRefusal{"only_in_app", why}
	}
	if action.Fits != nil {
		if why := action.Fits(call); why != "" {
			return none, appChatRefusal{"not_possible", why}
		}
	}
	if len(action.Watch) > 0 {
		stored.State = call.Row.digest(action.Watch)
	}
	module, _ := findAppPageModule(action.Module)
	card := appChatCard{Action: action.Name}
	if !action.New {
		card.Subject = dongNghiepShort(engine.UntrustedText(module.title(call.Row)), 160)
	}
	if err := showAppPageFields(ctx, action, call, &card, loc); err != nil {
		return none, err
	}
	if action.Show != nil {
		action.Show(ctx, call, &card)
	}
	draft := appChatDraft{Card: card}
	if action.Until != nil {
		if until := action.Until(call); !until.IsZero() && until.Before(call.Now.Add(appchat.ActionTTL)) {
			draft.ExpiresAt = until
		}
	}
	draft.Arguments, err = json.Marshal(stored)
	return draft, err
}

func orAppPageNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

// appPageCall reads what an action is about: the row as it is now, and the
// things its fields refer to, which the member must be able to see.
func (p *appPages) appPageCall(ctx context.Context, person workspacePerson, chatID string, action appPageAction, stored appPageStored) (appPageCall, error) {
	call := appPageCall{Person: person, ChatID: chatID, ID: stored.ID, In: stored.Fields, Refs: map[string]appPageRow{}, Row: appPageRow{}, Now: time.Now()}
	if customers, ok := findAppPageModule("customers"); ok {
		call.Names = p.allows(person, http.MethodGet, customers.Path)
	}
	if call.In == nil {
		call.In = map[string]any{}
	}
	if !action.New {
		module, _ := findAppPageModule(action.Module)
		row, err := p.one(ctx, person, module, stored.ID, action.Archived)
		if err != nil {
			return call, err
		}
		call.Row = row
	}
	for _, field := range action.Fields {
		ids := call.list(field.Name)
		if text := call.text(field.Name); text != "" {
			ids = []string{text}
		}
		if field.Ref == "" || len(ids) == 0 {
			continue
		}
		module, _ := findAppPageModule(field.Ref)
		rows, err := p.rows(ctx, person, module, appPageLook{})
		if err != nil {
			return call, err
		}
		for _, id := range ids {
			at := slices.IndexFunc(rows, func(row appPageRow) bool { return module.id(row) == id })
			if at < 0 {
				return call, appChatRefusal{"not_found", field.Name + ": không có mục nào mang id " + dongNghiepShort(id, 60) + ". Tìm lại bằng app_find module=" + field.Ref + "."}
			}
			call.Refs[id] = rows[at]
		}
	}
	if action.Load != nil {
		return call, action.Load(ctx, call)
	}
	return call, nil
}

// showAppPageFields puts every field on the card, by the names of what it
// refers to, and beside what it replaces.
func showAppPageFields(ctx context.Context, action appPageAction, call appPageCall, card *appChatCard, loc *time.Location) error {
	for _, field := range action.Fields {
		value, ok := call.In[field.Name]
		if !ok {
			continue
		}
		values, isList := value.([]string)
		if text, isText := value.(string); isText {
			values = []string{text}
		}
		switch {
		case field.Kind == "bool":
			card.code(field.Name, map[bool]string{true: "on", false: "off"}[value == true])
			continue
		case field.Kind == "enum":
			card.code(field.Name, values[0])
			continue
		case field.Kind == "number":
			card.add(field.Name, value.(json.Number).String())
			continue
		case field.Kind == "time":
			at, _ := time.Parse(time.RFC3339, values[0])
			card.add(field.Name, at.In(loc).Format("15:04 02/01/2006"))
			continue
		case isList && len(values) == 0:
			card.code(field.Name, "none")
			continue
		}
		shown := slices.Clone(values)
		if field.Ref != "" {
			module, _ := findAppPageModule(field.Ref)
			for i, id := range values {
				row := call.Refs[id]
				shown[i] = strings.Join(strings.Fields(module.title(row)+" "+row.text("phone_number")), " ")
			}
		}
		if field.Code && call.Names {
			if err := nameAppPageCodes(ctx, call.Person.tenantID, shown); err != nil {
				return err
			}
		}
		text := strings.Join(shown, "\n")
		if field.Ref == "" && !field.Code && isList {
			text = strings.Join(shown, ", ")
		}
		if text == "" {
			card.code(field.Name, "none") // it is emptied
			continue
		}
		if was := call.Row.text(field.Was); field.Was != "" && was != "" && was != text {
			text = was + " → " + text
		}
		card.add(field.Name, text)
	}
	return nil
}

// nameAppPageCodes puts the ERP's name beside each customer code, so that a
// code meant for another company shows.
func nameAppPageCodes(ctx context.Context, tenantID string, codes []string) error {
	var rows []models.CachedCustomer
	if err := db.DB.WithContext(ctx).Select("ma", "ho_va_ten").Where("tenant_id = ? AND ma IN ?", tenantID, codes).Find(&rows).Error; err != nil {
		return err
	}
	for i, code := range codes {
		name := "không có trong danh sách khách ERP"
		for _, row := range rows {
			if strings.EqualFold(row.MA, code) {
				name = row.HO_VA_TEN
			}
		}
		codes[i] = code + " (" + name + ")"
	}
	return nil
}

// appChatRunTime is how long a confirmed action may take.
func appChatRunTime(action models.AppChatAction) time.Duration {
	if action.Tool == agents.ToolAppDo {
		if _, does, ok := readAppPageStored(action.Arguments); ok && does.Slow {
			return appPageSlowTime
		}
	}
	return appPageRunTime
}

const (
	appPageChanged = "Dữ liệu đã thay đổi từ lúc thẻ được soạn nên chưa làm gì. Nhờ trợ lý soạn lại để xem nội dung mới."
	appPageUnsure  = "Chưa biết chắc thao tác đã xong hay chưa. Mở trang trong ứng dụng để xem lại trước khi làm lại."
)

// runAppPageAction presses the button: the route checks the member's rights
// and the data once more, and writes the activity log.
func (p *appPages) runAppPageAction(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	stored, does, ok := readAppPageStored(action.Arguments)
	if p == nil || !ok {
		return appChatRefused("Thao tác này không còn được hỗ trợ.")
	}
	fields, err := appPageFields(does, stored.Fields, time.UTC) // read back with their types
	if err != nil {
		return appChatRefused("Thao tác này không còn được hỗ trợ.")
	}
	stored.Fields = fields
	call, err := p.appPageCall(ctx, person, action.ChatID, does, stored)
	var refused appChatRefusal
	switch {
	case errors.Is(err, errAppPageClosed):
		return appChatRefused(appPageNoRight)
	case errors.Is(err, errAppPageGone), errors.As(err, &refused):
		return appChatRefused(does.gone(call))
	case err != nil:
		log.Printf("[app-chat] action %s: read %s: %v", action.ID, does.Module, err)
		return appChatAgain()
	}
	if len(does.Watch) > 0 && call.Row.digest(does.Watch) != stored.State {
		return appChatRefused(appPageChanged)
	}
	if why := does.confirmedInApp(call); why != "" {
		return appChatRefused(why)
	}
	if does.Fits != nil {
		if why := does.Fits(call); why != "" {
			return appChatRefused(why)
		}
	}
	var body any
	if does.Body != nil {
		if body, err = does.Body(call); err != nil {
			log.Printf("[app-chat] action %s: %v", action.ID, err)
			return appChatAgain()
		}
	} else if len(call.In) > 0 {
		body = call.In
	}
	var query url.Values
	if does.Query != nil {
		query = does.Query(call)
	}
	params := map[string]string{}
	if does.Route != nil {
		params = does.Route(call)
	}
	path := appPageParam.ReplaceAllStringFunc(does.Path, func(param string) string {
		return url.PathEscape(cmp.Or(params[param[1:]], call.ID))
	})
	answer, err := p.do(ctx, person, does.Method, path, query, body)
	if err != nil { // the request was never made
		log.Printf("[app-chat] action %s: %v", action.ID, err)
		return appChatAgain()
	}
	if answer.status >= 400 {
		log.Printf("[app-chat] action %s: %s answered %d", action.ID, does.Name, answer.status)
	}
	return appPageOutcome(does, answer)
}

const appPageNoRight = "Tài khoản này hiện không có quyền làm việc này trong ứng dụng. Dữ liệu chưa thay đổi."

// appPageOutcome words what the route answered.
func appPageOutcome(does appPageAction, answer appPageAnswer) appChatOutcome {
	said := appPageRow{}
	_ = decodeAppPage(answer.body, &said) // a list or nothing says no more than the status
	switch {
	case answer.status == http.StatusAccepted && does.Done == nil:
		return appChatDone("Đã bắt đầu. Việc này chạy nền, xem kết quả ở trang của nó trong ứng dụng.")
	case answer.status < 300 && does.Done != nil:
		return appChatDone(does.Done(said))
	case answer.status < 300:
		return appChatDone("Đã xong.")
	case answer.status == http.StatusTooManyRequests:
		return appChatAgain()
	case answer.status >= 500:
		return appChatOutcome{Status: appchat.Unknown, Text: appPageUnsure}
	}
	return appChatRefused(appPageProblem(said))
}

// appPageProblems are words for the codes routes answer with.
var appPageProblems = map[string]string{
	"permission_denied": appPageNoRight, "insufficient_role": appPageNoRight, "tenant_access_denied": appPageNoRight,
	"channel_not_found": "Không tìm thấy kênh.", "channel_inactive": "Kênh gửi đang tắt. Bật kênh rồi thử lại.",
	"sync_managed_externally": "Kênh này tự đồng bộ, không cần đồng bộ tay.", "auto_reply_not_supported": "Kênh này không có bot tự trả lời.",
	"broadcast_personal_group_unavailable": "Có nhóm chưa gửi được từ kênh Zalo cá nhân này: nhóm phải thuộc kênh, đã nối Zalo và có mã khách.",
	"offer_invalid_schedule":               "Lịch gửi của chiến dịch đã qua hoặc chưa hợp lệ. Sửa lịch rồi thử lại.",
	"follow_up_watch_disabled":             "Công ty chưa bật theo dõi đơn Cloudify nên chiến dịch này chưa chạy được.",
	"internal_group_has_customers":         "Gỡ hết khách và chủ nhóm trước khi chuyển sang nhóm nội bộ.", "internal_group_customers_forbidden": "Nhóm nội bộ không thêm khách được.",
	"customer_group_codes_required": "Nhóm chưa có mã khách nên chưa thêm khách được.", "customer_missing_group_codes": "Khách phải được xác thực cho mọi mã khách của nhóm.",
	"content_not_editable": "Nội dung tài liệu này không sửa trực tiếp được.", "archived": "Tài liệu đang ở kho lưu trữ. Khôi phục trước.",
	"invalid_url": "Địa chỉ trang web không hợp lệ.", "ai_agents_off": "Agents AI của công ty đang tắt.",
	"personal_zalo_approval_changed": appPageChanged,
	"cannot_send":                    "Hội thoại này hiện chưa gửi tin từ ứng dụng được. Mở trang Tin nhắn để xem lý do.",
	"invalid_message":                "Tin trống hoặc dài quá mức kênh này cho gửi.",
	"invalid_send_at":                "Giờ hẹn đã qua hoặc quá xa nên chưa hẹn tin này. Nhờ trợ lý soạn lại với giờ khác.",
	"too_late":                       appPageMessageGone,
}

func appPageProblem(said appPageRow) string {
	code := said.text("error")
	if words, ok := appPageProblems[code]; ok {
		return words
	}
	for _, text := range []string{said.text("message"), said.text("details"), code} {
		// Some answers carry what the form library says, which helps nobody.
		if strings.Contains(text, " ") && !strings.HasPrefix(text, "Key: ") && !strings.Contains(text, "json:") {
			return dongNghiepShort(strings.Join(strings.Fields(text), " "), 400) + " Dữ liệu chưa thay đổi."
		}
	}
	if strings.HasSuffix(code, "not_found") {
		return "Mục này không còn trong ứng dụng."
	}
	return "Ứng dụng từ chối thao tác này" + map[bool]string{true: " (" + dongNghiepShort(code, 80) + ")", false: ""}[code != ""] + ". Dữ liệu chưa thay đổi."
}

// supersede takes back the member's earlier cards for the same action on the
// same thing: one press must not be followed by another of an older wish. The
// messages one answer schedules for different times ("9h gửi A, 15h gửi B") are
// one wish.
func (s *appChatTools) supersede(ctx context.Context, person workspacePerson, action models.AppChatAction) {
	same := db.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ? AND tool = ? AND status = ? AND id <> ?", person.tenantID, person.userID, action.Tool, appchat.Pending, action.ID)
	switch stored, _, ok := readAppPageStored(action.Arguments); {
	case action.Tool == agents.ToolSecondBrainDraft:
		same = same.Where("ref_id IN (?)", db.DB.Model(&models.DriveNoteDraft{}).Select("id").
			Where("tenant_id = ? AND user_id = ? AND status = ?", person.tenantID, person.userID, models.NoteReplaced))
	case action.Tool != agents.ToolAppDo || !ok || stored.ID == "":
		return
	default:
		same = same.Where("JSON_UNQUOTE(JSON_EXTRACT(arguments, '$.action')) = ? AND JSON_UNQUOTE(JSON_EXTRACT(arguments, '$.id')) = ?", stored.Action, stored.ID)
		if at, _ := stored.Fields["send_at"].(string); stored.Action == "message_send" && at != "" {
			same = same.Where("NOT (message_id = ? AND COALESCE(JSON_UNQUOTE(JSON_EXTRACT(arguments, '$.fields.send_at')), ?) <> ?)", action.MessageID, at, at)
		}
	}
	var older []models.AppChatAction
	if err := same.Find(&older).Error; err != nil {
		log.Printf("[app-chat] earlier cards of %s: %v", action.ID, err)
		return
	}
	for _, old := range older {
		gone, err := (appchat.Store{DB: db.DB}).Dismiss(ctx, appChatOwner(person), old.ID)
		if err == nil && gone.ChatID == s.chatID {
			s.emit("action", appChatActionView(gone, time.Now()))
		}
	}
}

// appPageFindWords are the modules, in the words of app_find, for a chat that
// can read conversations or not.
func appPageFindWords(modules []appPageModule, reads bool) map[string]string {
	about := make([]string, len(modules))
	for i, module := range modules {
		more := module.Without
		if reads {
			more = module.With
		}
		about[i] = module.Name + ": " + module.What + more
	}
	return map[string]string{"phan_he": "Các phân hệ: " + strings.Join(about, "; ") + "."}
}

func appPageFindTool(texts engine.ToolTexts, modules []appPageModule) ai.ToolSpec {
	names := make([]string, len(modules))
	for i, module := range modules {
		names[i] = module.Name
	}
	return ai.ToolSpec{
		Name:        agents.ToolAppFind,
		Description: texts.Text(engine.PromptToolAppFind, appPageFindWords(modules, true)),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"module":   map[string]any{"type": "string", "enum": names},
				"query":    map[string]any{"type": "string", "description": "Từ cần tìm: tên, mã, số điện thoại. Để trống để xem các mục mới nhất."},
				"id":       map[string]any{"type": "string", "description": "Đọc đầy đủ đúng một mục theo id."},
				"status":   map[string]any{"type": "string", "description": "Chỉ các mục ở trạng thái này."},
				"archived": map[string]any{"type": "boolean", "description": "Xem các mục đã lưu trữ."},
			},
			"required": []string{"module"}, "additionalProperties": false,
		},
	}
}

func appPageDoTool(texts engine.ToolTexts, offers []appPageAction) ai.ToolSpec {
	names := make([]string, len(offers))
	for i, action := range offers {
		names[i] = action.Name
	}
	return ai.ToolSpec{
		Name:        agents.ToolAppDo,
		Description: texts.Text(engine.PromptToolAppDo, nil),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": names},
				"id":     map[string]any{"type": "string", "description": "id của mục, lấy từ app_find. Bỏ trống khi thao tác không cần id."},
				"fields": map[string]any{"type": "string", "description": `Các trường của thao tác, viết thành một object JSON, ví dụ {"status":"paused"}.`},
			},
			"required": []string{"action"}, "additionalProperties": false,
		},
	}
}
