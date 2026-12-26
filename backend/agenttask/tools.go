package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// ToolSpec is a tool as the MCP server lists it.
type ToolSpec struct {
	Name        string
	Description string
	Schema      map[string]any
}

func field(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

func schema(required []string, properties map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var stringList = func(description string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": description}
}

// Specs lists every tool of a task run. The guide (Guide) says when to use
// them; the descriptions document arguments and results.
func Specs() []ToolSpec {
	return append([]ToolSpec{
		{agents.ToolFinishTask, "Kết thúc việc đang làm và trả kết quả cho người (hoặc agent) đã giao. Sau khi gọi, dừng lượt.",
			schema([]string{"result"}, map[string]any{
				"result": field("string", "Kết quả đầy đủ: tóm tắt, số liệu chính, tên file đã tạo. Khi status=failed: lý do không làm được."),
				"status": map[string]any{"type": "string", "enum": []string{Succeeded, Failed}, "description": "succeeded (mặc định) hoặc failed."},
			})},
		{agents.ToolAskAssigner, "Hỏi người giao việc khi thiếu thông tin hoặc cần quyết định. Việc tạm dừng tới khi có trả lời; sau khi gọi, dừng lượt.",
			schema([]string{"question"}, map[string]any{
				"question": field("string", "Câu hỏi ngắn, đủ ý."),
				"options":  stringList("Các lựa chọn gợi ý (tối đa 4), nếu có."),
			})},
		{agents.ToolCheckTask, "Xem trạng thái và kết quả các việc con bạn đã giao.",
			schema(nil, map[string]any{"task_id": field("string", "Mã một việc con. Để trống để xem tất cả.")})},
		{agents.ToolWaitForTasks, "Tạm dừng việc tới khi mọi việc con đang mở kết thúc; bạn sẽ được gọi lại với kết quả. Sau khi gọi, dừng lượt.",
			schema(nil, map[string]any{})},
		{agents.ToolListTeammates, "Danh sách đồng nghiệp (agent) bạn được giao việc, kèm mô tả việc họ làm.",
			schema(nil, map[string]any{})},
		{agents.ToolDelegateTask, "Giao một việc con cho một đồng nghiệp trong list_teammates. Trả mã việc con; việc chạy nền.",
			schema([]string{"agent", "goal"}, map[string]any{
				"agent":    field("string", "key của đồng nghiệp."),
				"title":    field("string", "Tên việc ngắn."),
				"goal":     field("string", "Mục tiêu cụ thể, đủ để làm mà không cần hỏi lại."),
				"expected": field("string", "Kết quả cần trả về (dạng, nội dung)."),
				"inputs":   map[string]any{"type": "object", "description": "Dữ liệu đồng nghiệp cần (JSON)."},
			})},
		{agents.ToolCreateFile, "Tạo artifact: file kết quả lưu vào việc, người giao mở xem ngay trên app (khung xem bên phải) và tải về. " +
			"Bảng số liệu: xlsx hoặc csv (columns + rows). Báo cáo, biên bản, kế hoạch: md. Báo cáo cần trình bày (bố cục, màu, biểu đồ SVG): html tự chứa, CSS inline, không script, không tải tài nguyên ngoài. " +
			"Trả file_id (gửi kèm email) và artifact.",
			schema([]string{"name", "format"}, map[string]any{
				"name":    field("string", "Tên file ngắn, rõ nội dung và kỳ, ví dụ Doi-soat-cong-no-thang-12."),
				"format":  map[string]any{"type": "string", "enum": []string{"xlsx", "csv", "md", "html", "txt"}},
				"sheet":   field("string", "Tên sheet (xlsx)."),
				"columns": stringList("Tên cột (csv, xlsx)."),
				"rows":    map[string]any{"type": "array", "items": map[string]any{"type": "array"}, "description": "Các dòng, mỗi dòng là mảng giá trị theo thứ tự cột (csv, xlsx). Số để dạng số."},
				"content": field("string", "Nội dung (md, html, txt). md: tiêu đề #, bảng |, danh sách -. html: một trang đầy đủ."),
			})},
		{agents.ToolFindPeople, "Tìm người trong công ty (tên, email, vai trò) để gửi email.",
			schema(nil, map[string]any{"query": field("string", "Tên hoặc email, một phần cũng được. Để trống để xem tất cả.")})},
		{agents.ToolSendEmail, "Soạn email gửi người trong công ty (lấy email bằng find_people), có thể kèm file của việc. Email chỉ gửi sau khi người giao việc duyệt; sau khi gọi, dừng lượt.",
			schema([]string{"to", "subject", "body"}, map[string]any{
				"to":       stringList("Email người nhận (1-10), phải là người trong công ty."),
				"subject":  field("string", "Tiêu đề."),
				"body":     field("string", "Nội dung (văn bản thường, xuống dòng giữ nguyên)."),
				"file_ids": stringList("file_id do create_file trả (tối đa 5)."),
			})},
		{agents.ToolReadFile, "Đọc file của việc: file người giao gửi, file bạn hoặc trợ lý khác đã tạo, file của việc cũ mà past_work cho thấy (pdf, docx, xlsx, csv, txt, md, html, ảnh jpg, png, webp). " +
			"Không có file_id: danh sách file. Có file_id: một trang nội dung; mỗi dòng là [số dòng, các ô] (bảng) hoặc [số dòng, chữ] (văn bản). " +
			"Còn next_from thì gọi lại với from=next_from; total là số dòng có nội dung của sheet hoặc file, matched là số dòng khớp find. partial: file quá dài, chỉ đọc và đếm được phần đầu. " +
			"Trong xlsx, ô gộp chỉ có giá trị ở ô đầu, formulas_without_results là true thì ô trống hoặc số 0 có thể là công thức chưa được tính: nói rõ, đừng dùng làm số liệu. " +
			"Mỗi trang pdf mở đầu bằng [trang N]; docx không có đầu trang, chân trang, chú thích và số thứ tự tự động của điều khoản. " +
			"Ảnh và pdf scan được một model AI nhìn rồi chép lại trong pages (xem page). Chưa đọc hết thì nói rõ phần đã đọc, không suy ra tổng.",
			schema(nil, map[string]any{
				"file_id": field("string", "Mã file. Để trống để xem danh sách file của việc này."),
				"sheet":   field("string", "Tên sheet (xlsx). Để trống là sheet đầu không bị ẩn."),
				"find": field("string", "Chỉ lấy dòng có một ô chứa chữ này (không phân biệt hoa thường): bảng dài thì lọc thay vì đọc hết. "+
					"Trong xlsx, ngày đã ghi dạng năm-tháng-ngày và số không có dấu phân cách: 2026-03-05, 1500000. Trong pdf và docx, một câu có thể xuống dòng nên tìm cụm ngắn."),
				"from": field("integer", "Đọc từ dòng số mấy."),
				"page": field("integer", "Trang của ảnh hoặc pdf để AI nhìn rồi chép lại, mỗi lần tối đa 3 trang kể từ trang này; còn next_page thì gọi lại với page=next_page. "+
					"Trang có error thì chưa đọc được: error bảo thử lại sau thì gọi lại một lần với page là trang đó, còn lại thì nói rõ với người giao. cut là true: trang quá dài, chỉ chép được phần đầu. "+
					"Pdf có chữ mà cần xem hình, biểu đồ, con dấu, chữ ký, hoặc trang ghi là không có chữ: gọi với page. "+
					"Mỗi trang xem kiểu này tốn chi phí của việc: chỉ xem trang cần. AI có thể đọc nhầm số và mã trên ảnh: số quan trọng thì nói rõ là đọc từ ảnh."),
				"question": field("string", "Đi với page hoặc với ảnh: điều cần tìm mà bản chép đầy đủ còn thiếu. Lần đầu để trống để chép đầy đủ."),
			})},
		{agents.ToolSearchDrive, "Tìm và đọc kho ghi chú nội bộ của công ty trên Google Drive (quy trình, quy định, giá nội bộ, hướng dẫn...), chỉ trong phần người giao việc được xem. " +
			"Khác search_knowledge (tài liệu của chatbot) và read_file (file của việc này). " +
			"Có query: các đoạn gần nghĩa nhất, chưa chắc có câu trả lời; không đoạn nào trả lời đúng thì nói kho chưa có, đừng suy đoán. " +
			"Đoạn chưa đủ ý hoặc là một phần của bảng: gọi lại với note_id và from là số nhỏ hơn position của đoạn đó để đọc cả phần quanh nó; còn next_from thì gọi tiếp với from=next_from. " +
			"outdated là true: ghi chú đã sửa trên Drive mà app chưa nạp lại, đoạn này là bản cũ: nói rõ. Dùng nội dung nào thì ghi tên ghi chú và link.",
			schema(nil, map[string]any{
				"query":   field("string", "Điều cần tìm, viết đủ ý như một câu hỏi. Không ra thì thử thêm một lần với cách gọi khác."),
				"exact":   field("string", "Chữ phải có nguyên văn, như mã hàng, số văn bản, tên riêng. Dùng kèm query."),
				"note_id": field("string", "Mã hoặc link của ghi chú: đọc theo thứ tự, thay vì tìm."),
				"from":    field("integer", "Đi với note_id: đọc từ đoạn số mấy (từ 0)."),
			})},
		{agents.ToolSearchWeb, "Tìm trên web và đọc trang web công khai (giá thị trường, đối thủ, quy định, thông số, tin tức...). Dữ liệu của công ty thì dùng công cụ khác, đừng tìm ở đây. " +
			"Có query: các trang khớp nhất kèm đoạn trích. Đoạn trích chưa đủ thì gọi lại với page là page_id của trang đó để đọc cả trang. " +
			"query được gửi ra ngoài công ty: tuyệt đối không đưa vào đó tên, số điện thoại, công nợ của khách, giá nội bộ hay nội dung file. " +
			"Cần cả web lẫn dữ liệu khách hàng thì tìm web trước: việc đã đọc dữ liệu khách hàng thì không ra web được nữa. Cả việc chỉ được tìm và đọc tổng cộng 10 lần.",
			schema(nil, map[string]any{
				"query": field("string", "Điều cần tìm, như gõ vào Google; thêm tên hãng, năm, nơi chốn cho đúng ý."),
				"page":  field("string", "page_id trong kết quả tìm, hoặc link do chính người giao việc gửi: đọc trang đó, thay vì tìm."),
			})},
		{agents.ToolPastWork, "Xem lại việc bạn đã làm trước đây cho chính người giao này (chỉ đọc). Không có task_id: các việc gần nhất, việc lặp lại chỉ có 3 lần mới nhất. Có task_id: mục tiêu, câu hỏi đáp, kết quả và file của việc đó (mở bằng read_file).",
			schema(nil, map[string]any{"task_id": field("string", "Mã một việc cũ. Để trống để xem danh sách.")})},
	}, proposalSpecs()...)
}

// IsTool reports whether name is a task tool.
func IsTool(name string) bool {
	return slices.ContainsFunc(Specs(), func(s ToolSpec) bool { return s.Name == name })
}

// Mail is an email an approved send_email sends.
type Mail struct {
	To      []string
	Subject string
	HTML    string
	Files   []models.AgentTaskFile
}

// Mailer sends task emails (the tenant's email notification route).
type Mailer interface {
	Ready(ctx context.Context, tenantID string) error
	Send(ctx context.Context, tenantID string, m Mail) error
}

// Toolbox serves the task tools of one run.
type Toolbox struct {
	Store  Store
	Mailer Mailer
	// Look reads pictures for read_file; without it they are refused.
	Look Look
	// Drive holds the company's notes for search_drive; nil: refused.
	Drive *drivekb.Service
	// Web serves search_web; nil: refused.
	Web Web
	// Proposer serves the tools that propose a change; nil: refused.
	Proposer Proposer
}

// Caller is the run that calls: from the signed permission token.
type Caller struct {
	TenantID string
	TaskID   string
	AgentKey string
}

// Result is a tool's answer (JSON text) to the model.
type Result struct {
	Text    string
	IsError bool
}

func ok(v any) Result {
	raw, _ := json.Marshal(v)
	return Result{Text: string(raw)}
}

func refuse(code string, err error) Result {
	raw, _ := json.Marshal(map[string]string{"error": code, "message": err.Error()})
	return Result{Text: string(raw), IsError: true}
}

// running loads the caller's task: running, of the caller's agent.
func (b Toolbox) running(ctx context.Context, c Caller) (models.AgentTask, agents.Agent, error) {
	t, err := b.Store.Get(ctx, c.TenantID, c.TaskID)
	if err != nil {
		return t, agents.Agent{}, err
	}
	agent, err := agents.GetAnyAgent(ctx, c.TenantID, t.AgentID)
	if err != nil || agent.Key != c.AgentKey {
		return t, agent, ErrNotFound
	}
	if t.Status != Running {
		return t, agent, ErrNotRunning
	}
	return t, agent, nil
}

// Call runs tool name for the caller's task.
func (b Toolbox) Call(ctx context.Context, c Caller, name string, args map[string]json.RawMessage) Result {
	t, agent, err := b.running(ctx, c)
	if err != nil {
		return refuse("task_unavailable", err)
	}
	actor := AgentActor(agent.ID)
	str := func(key string) string {
		var v string
		_ = json.Unmarshal(args[key], &v)
		return strings.TrimSpace(v)
	}
	list := func(key string) []string {
		var v []string
		_ = json.Unmarshal(args[key], &v)
		return v
	}
	switch name {
	case agents.ToolFinishTask:
		status := str("status")
		if status == "" {
			status = Succeeded
		}
		result := str("result")
		if result == "" {
			return refuse("invalid_arguments", errors.New("result trống"))
		}
		children, err := b.Store.Children(ctx, t.TenantID, t.ID)
		if err != nil {
			return refuse("task_unavailable", err)
		}
		if open := slices.IndexFunc(children, func(x models.AgentTask) bool { return !IsEnded(x.Status) }); open >= 0 {
			return refuse("children_open", fmt.Errorf("việc con %s còn đang mở: gọi wait_for_tasks rồi dừng lượt", children[open].ID))
		}
		if _, err := b.Store.Finish(ctx, t.TenantID, t.ID, status, result, actor); err != nil {
			return refuse("task_unavailable", err)
		}
		return ok(map[string]string{"status": status, "next": "Đã ghi kết quả. Dừng lượt."})
	case agents.ToolAskAssigner:
		q := Question{Kind: AskQuestion, Text: str("question"), Options: list("options")}
		if q.Text == "" || utf8.RuneCountInString(q.Text) > 2000 || len(q.Options) > 4 {
			return refuse("invalid_arguments", errors.New("cần question (tối đa 2000 ký tự) và tối đa 4 lựa chọn"))
		}
		limits, _, _ := LoadLimits(ctx, b.Store.DB, t.TenantID)
		if _, err := b.Store.Ask(ctx, t.TenantID, t.ID, actor, q, limits.HumanWait()); err != nil {
			return refuse("task_unavailable", err)
		}
		return ok(map[string]string{"status": WaitingHuman, "next": "Đã gửi câu hỏi. Dừng lượt; bạn sẽ được gọi lại khi có trả lời."})
	case agents.ToolCheckTask:
		children, err := b.Store.Children(ctx, t.TenantID, t.ID)
		if err != nil {
			return refuse("task_unavailable", err)
		}
		id := str("task_id")
		out := []map[string]any{}
		for _, x := range children {
			if id != "" && x.ID != id {
				continue
			}
			item := map[string]any{"task_id": x.ID, "title": x.Title, "status": x.Status}
			if x.Result != "" {
				item["result"] = clip(x.Result, 6000)
			}
			if x.Error != "" {
				item["error"] = x.Error
			}
			out = append(out, item)
		}
		if id != "" && len(out) == 0 {
			return refuse("not_found", ErrNotFound)
		}
		return ok(map[string]any{"tasks": out})
	case agents.ToolWaitForTasks:
		waiting, err := b.Store.WaitChildren(ctx, t.TenantID, t.ID, actor)
		if err != nil {
			return refuse("task_unavailable", err)
		}
		if !waiting {
			return ok(map[string]string{"status": Running, "next": "Không còn việc con nào đang mở. Dùng check_task xem kết quả rồi làm tiếp."})
		}
		return ok(map[string]string{"status": WaitingChildren, "next": "Đã tạm dừng chờ việc con. Dừng lượt."})
	case agents.ToolListTeammates:
		mates, err := teammates(ctx, agent)
		if err != nil {
			return refuse("task_unavailable", err)
		}
		out := make([]map[string]string, 0, len(mates))
		for _, m := range mates {
			out = append(out, map[string]string{"agent": m.Key, "name": m.Name, "description": m.Description})
		}
		return ok(map[string]any{"teammates": out})
	case agents.ToolDelegateTask:
		mates, err := teammates(ctx, agent)
		if err != nil {
			return refuse("task_unavailable", err)
		}
		key := str("agent")
		i := slices.IndexFunc(mates, func(m agents.Agent) bool { return m.Key == key })
		if i < 0 {
			return refuse("not_a_teammate", ErrAgentRefused)
		}
		limits, _, _ := LoadLimits(ctx, b.Store.DB, t.TenantID)
		child, err := b.Store.Delegate(ctx, t.ID, NewTask{
			TenantID: t.TenantID, AgentID: mates[i].ID, Title: str("title"), Goal: str("goal"), Expected: str("expected"), Inputs: args["inputs"],
		}, limits)
		if err != nil {
			return refuse("delegate_refused", err)
		}
		return ok(map[string]string{"task_id": child.ID, "status": child.Status, "next": "Việc con chạy nền. Gọi wait_for_tasks khi cần kết quả để làm tiếp."})
	case agents.ToolCreateFile:
		var spec FileSpec
		raw, _ := json.Marshal(args)
		if json.Unmarshal(raw, &spec) != nil {
			return refuse("invalid_arguments", ErrFile)
		}
		fileName, contentType, data, err := spec.Render()
		if err != nil {
			return refuse("invalid_arguments", err)
		}
		f, err := b.Store.SaveFile(ctx, t, fileName, contentType, data)
		if err != nil {
			return refuse("file_refused", err)
		}
		// "artifact" puts the file in the run's session, where the app opens it.
		return ok(map[string]any{"file_id": f.ID, "name": f.Name, "size": f.Size, "artifact": agentsession.Artifact{
			ID: f.ID, Name: f.Name, ContentType: f.ContentType, Size: f.Size, Href: FileHref(t.ID, f.ID),
		}})
	case agents.ToolFindPeople:
		people, err := People(ctx, b.Store, t.TenantID, str("query"))
		if err != nil {
			return refuse("unavailable", err)
		}
		return ok(map[string]any{"people": people})
	case agents.ToolSendEmail:
		return b.draftEmail(ctx, t, actor, str("subject"), str("body"), list("to"), list("file_ids"))
	case agents.ToolReadFile:
		from, _ := strconv.Atoi(strings.Trim(string(args["from"]), `"`))
		var sheet string // as it is: "Tháng 1" and "Tháng 1 " may both be there
		if str("sheet") != "" {
			_ = json.Unmarshal(args["sheet"], &sheet)
		}
		page, _ := strconv.Atoi(strings.Trim(string(args["page"]), `"`))
		return b.readFile(ctx, t, c, str("file_id"), fileread.Query{Sheet: sheet, Find: str("find"), From: from}, page, str("question"))
	case agents.ToolSearchDrive:
		from, _ := strconv.Atoi(strings.Trim(string(args["from"]), `"`))
		exact := str("exact")
		if exact == "" { // a code of digits may come as a number
			var number json.Number
			_ = json.Unmarshal(args["exact"], &number)
			exact = number.String()
		}
		return b.searchDrive(ctx, t, str("query"), exact, str("note_id"), from)
	case agents.ToolSearchWeb:
		return b.searchWeb(ctx, t, str("query"), str("page"))
	case agents.ToolPastWork:
		past, err := b.Store.PastWork(ctx, t, str("task_id"))
		if errors.Is(err, ErrNotFound) {
			return refuse("not_found", err)
		}
		if err != nil {
			return refuse("task_unavailable", err)
		}
		return ok(past)
	}
	if proposes(name) {
		return b.propose(ctx, t, actor, name, args)
	}
	return refuse("unknown_tool", errors.New("công cụ không thuộc việc được giao"))
}

// teammates are the agent's delegates that can take tasks now: agents of the
// company for its own, the owner's other assistants for a personal one.
func teammates(ctx context.Context, agent agents.Agent) ([]agents.Agent, error) {
	if len(agent.Options.Delegates) == 0 {
		return nil, nil
	}
	all, err := agents.ListAgentsOf(ctx, agent.TenantID, agent.OwnerUserID)
	if err != nil {
		return nil, err
	}
	out := []agents.Agent{}
	for _, a := range all {
		if a.ID != agent.ID && slices.Contains(agent.Options.Delegates, a.ID) && a.CanRunTasks() {
			out = append(out, a)
		}
	}
	return out, nil
}

// Person is someone of the company an agent may email.
type Person struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// People lists the tenant's members matching query.
func People(ctx context.Context, s Store, tenantID, query string) ([]Person, error) {
	q := s.DB.WithContext(ctx).Table("users").Select("users.name, users.email, user_tenants.role").
		Joins("JOIN user_tenants ON user_tenants.user_id = users.id").Where("user_tenants.tenant_id = ?", tenantID)
	if query = strings.TrimSpace(query); query != "" {
		like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(query) + "%"
		q = q.Where("users.name LIKE ? ESCAPE '!' OR users.email LIKE ? ESCAPE '!'", like, like)
	}
	var people []Person
	err := q.Order("users.name").Limit(30).Scan(&people).Error
	return people, err
}

// memberEmails maps each of addresses (lower case) that belongs to a
// member of the tenant to the member's email as stored.
func memberEmails(ctx context.Context, s Store, tenantID string, addresses []string) (map[string]string, error) {
	lower := make([]string, len(addresses))
	for i, a := range addresses {
		lower[i] = strings.ToLower(a)
	}
	var found []string
	err := s.DB.WithContext(ctx).Table("users").Joins("JOIN user_tenants ON user_tenants.user_id = users.id").
		Where("user_tenants.tenant_id = ? AND LOWER(users.email) IN ?", tenantID, lower).Pluck("users.email", &found).Error
	out := make(map[string]string, len(found))
	for _, f := range found {
		out[strings.ToLower(f)] = f
	}
	return out, err
}

// emailDraft is a send_email held for approval.
type emailDraft struct {
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	FileIDs []string `json:"file_ids,omitempty"`
}

// draftEmail checks an email (members only, the tree's files) and parks
// the task until a person approves it.
func (b Toolbox) draftEmail(ctx context.Context, t models.AgentTask, actor, subject, body string, to, fileIDs []string) Result {
	if b.Mailer == nil {
		return refuse("email_unavailable", errors.New("chưa cấu hình kênh email"))
	}
	if err := b.Mailer.Ready(ctx, t.TenantID); err != nil {
		return refuse("email_unavailable", err)
	}
	if len(to) == 0 || len(to) > 10 || subject == "" || body == "" || utf8.RuneCountInString(subject) > 200 ||
		utf8.RuneCountInString(body) > 20000 || len(fileIDs) > 5 {
		return refuse("invalid_arguments", errors.New("cần 1-10 người nhận, tiêu đề (tối đa 200 ký tự), nội dung và tối đa 5 file"))
	}
	for i, address := range to {
		parsed, err := mail.ParseAddress(strings.TrimSpace(address))
		if err != nil {
			return refuse("recipient_refused", fmt.Errorf("%s không phải địa chỉ email", address))
		}
		to[i] = parsed.Address
	}
	members, err := memberEmails(ctx, b.Store, t.TenantID, to)
	if err != nil {
		return refuse("unavailable", err)
	}
	for i, address := range to {
		known, ok := members[strings.ToLower(address)]
		if !ok {
			return refuse("recipient_refused", fmt.Errorf("%s không phải email của người trong công ty (dùng find_people)", address))
		}
		to[i] = known
	}
	var names []string
	for _, id := range fileIDs {
		f, err := b.Store.File(ctx, t.TenantID, t.RootID, id)
		if err != nil {
			return refuse("file_not_found", fmt.Errorf("không có file %s trong việc này", id))
		}
		name := f.Name
		if f.UploadedBy != "" {
			// The original, and what an assistant made of it, may share a name.
			name += " (file gốc bạn đã gửi)"
		}
		names = append(names, name)
	}
	draft, _ := json.Marshal(emailDraft{To: to, Subject: subject, Body: body, FileIDs: fileIDs})
	summary := fmt.Sprintf("Gửi email \"%s\" tới %s", subject, strings.Join(to, ", "))
	if len(names) > 0 {
		summary += " kèm " + strings.Join(names, ", ")
	}
	limits, _, _ := LoadLimits(ctx, b.Store.DB, t.TenantID)
	q := Question{Kind: AskApproval, Text: summary + "\n\n" + body, Action: &Action{Tool: agents.ToolSendEmail, Args: draft, Summary: summary}}
	if _, err := b.Store.Ask(ctx, t.TenantID, t.ID, actor, q, limits.HumanWait()); err != nil {
		return refuse("task_unavailable", err)
	}
	return ok(map[string]string{"status": WaitingHuman, "next": "Email chờ người giao việc duyệt. Dừng lượt; bạn sẽ được gọi lại với kết quả gửi."})
}

// RunAction runs an approved action of task t and says what it did.
func (b Toolbox) RunAction(ctx context.Context, t models.AgentTask, a Action) (string, error) {
	switch a.Tool {
	case agents.ToolSendEmail:
		var d emailDraft
		if json.Unmarshal(a.Args, &d) != nil || b.Mailer == nil {
			return "", errors.New("email không hợp lệ")
		}
		members, err := memberEmails(ctx, b.Store, t.TenantID, d.To)
		if err != nil {
			return "", err
		}
		for _, address := range d.To {
			if _, ok := members[strings.ToLower(address)]; !ok {
				return "", errors.New("người nhận không còn thuộc công ty")
			}
		}
		m := Mail{To: d.To, Subject: d.Subject, HTML: "<div style=\"white-space:pre-wrap\">" + html.EscapeString(d.Body) + "</div>"}
		for _, id := range d.FileIDs {
			f, err := b.Store.File(ctx, t.TenantID, t.RootID, id)
			if err != nil {
				return "", err
			}
			m.Files = append(m.Files, f)
		}
		if err := b.Mailer.Send(ctx, t.TenantID, m); err != nil {
			return "", err
		}
		return "Đã gửi email tới " + strings.Join(d.To, ", "), nil
	}
	if proposes(a.Tool) {
		return b.carry(ctx, t, a)
	}
	return "", errors.New("thao tác không hỗ trợ")
}
