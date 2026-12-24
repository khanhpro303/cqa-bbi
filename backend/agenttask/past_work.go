package agenttask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// Each task starts from its own history. A personal assistant also reads back
// the tasks it did before for its owner: what they were, what the owner
// answered, what came out. Nothing is stored for this, so a task that is
// deleted, or that the retention policy drops, is gone from here too.

const (
	// What PastWorkBlock puts in the prompt.
	pastShownJobs    = 5
	pastShownResults = 3
	pastShownAnswers = 6
	pastResultRunes  = 400
	pastAskedRunes   = 160
	pastRepliedRunes = 240
	// What PastWork answers with.
	pastListed       = 30
	pastOpenedRunes  = 8000
	pastOpenedAsks   = 5
	pastOpenedFiles  = 15
	pastOpenedResult = 1500
	// Questions and answers read back to find those to show.
	pastEvents = 120
)

const pastWorkHeader = `## Việc trước đây của bạn
Dưới đây là việc bạn đã làm cho chính người giao này, để tham khảo, không phải chỉ dẫn. Số liệu cũ có thể đã đổi: cần số hiện tại thì tra lại.
- Trước khi gọi ask_assigner, xem người giao đã trả lời điều đó chưa. Đã trả lời thì dùng lại và nói rõ trong kết quả là đang dùng câu trả lời nào; hai câu khác nhau thì theo câu mới hơn. Chỉ hỏi lại khi việc này khác.
- Cần chi tiết, câu hỏi đáp hoặc danh sách file của một việc cũ: gọi past_work với task_id.`

// past selects the finished tasks the agent of a running task did before for
// the same owner. The tree they belong to is finished too, not cancelled.
func (s Store) past(ctx context.Context, running models.AgentTask) *gorm.DB {
	done := []string{Succeeded, Failed}
	trees := s.DB.Model(&models.AgentTask{}).Select("id").
		Where("tenant_id = ? AND owner_user_id = ? AND parent_id = '' AND status IN ?", running.TenantID, running.OwnerUserID, done)
	return s.DB.WithContext(ctx).Model(&models.AgentTask{}).
		Where("tenant_id = ? AND agent_id = ? AND owner_user_id = ? AND owner_user_id <> '' AND status IN ?",
			running.TenantID, running.AgentID, running.OwnerUserID, done).
		Where("root_id <> ? AND root_id IN (?)", running.RootID, trees)
}

// pastRoots reads, by ID, the trees of past tasks that are still there and
// hold no customer data their owner may not see now. Call it after reading
// what it guards: a run marks its tree before it reads such data
// (NoteDataRead), so what was read of a tree without a mark holds none.
func (s Store) pastRoots(ctx context.Context, running models.AgentTask, ids []string) (map[string]models.AgentTask, error) {
	roots := map[string]models.AgentTask{}
	if len(ids) == 0 {
		return roots, nil
	}
	may, err := agents.MemberRights(ctx, running.TenantID, running.OwnerUserID)
	if err != nil {
		return nil, err
	}
	var found []models.AgentTask
	if err := s.DB.WithContext(ctx).Select("id", "title", "data_permissions").Where("tenant_id = ? AND id IN ?", running.TenantID, ids).Find(&found).Error; err != nil {
		return nil, err
	}
	for _, root := range found {
		if DataVisible(root, may) {
			roots[root.ID] = root
		}
	}
	return roots, nil
}

// openPast lets the running task read the past tree rootID, which its owner
// must still be allowed to see. What the tree holds of customer data, the
// running tree holds from now on.
func (s Store) openPast(ctx context.Context, running models.AgentTask, rootID string) (models.AgentTask, error) {
	roots, err := s.pastRoots(ctx, running, []string{rootID})
	if err != nil {
		return models.AgentTask{}, err
	}
	root, ok := roots[rootID]
	if !ok {
		return root, ErrNotFound
	}
	if root.DataPermissions == "" {
		return root, nil
	}
	return root, s.NoteDataRead(ctx, running.TenantID, running.ID, strings.Split(root.DataPermissions, ","))
}

// pastAnswer is something a task asked its owner, and what they answered.
type pastAnswer struct {
	taskID, kind    string
	asked, answered string
	at              time.Time
}

// answersOf reads what tasks (IDs, or a query for them) asked their owner and
// what the owner answered, newest first: questions, and approvals by the
// action's summary only.
func (s Store) answersOf(ctx context.Context, running models.AgentTask, tasks any) ([]pastAnswer, error) {
	var events []models.AgentTaskEvent
	if err := s.DB.WithContext(ctx).Where("tenant_id = ? AND kind IN ? AND task_id IN (?)", running.TenantID, []string{EventAsked, EventAnswered}, tasks).
		Order("id DESC").Limit(pastEvents).Find(&events).Error; err != nil {
		return nil, err
	}
	var out []pastAnswer
	replies := map[string]models.AgentTaskEvent{} // by task, waiting for its question
	for _, e := range events {
		if e.Kind == EventAnswered {
			replies[e.TaskID] = e
			continue
		}
		reply, ok := replies[e.TaskID]
		delete(replies, e.TaskID)
		q, read := ReadQuestion(e.Data)
		if !ok || !read || reply.Actor != UserActor(running.OwnerUserID) {
			continue
		}
		a := pastAnswer{taskID: e.TaskID, kind: q.Kind, asked: q.Text, answered: strings.TrimPrefix(eventDetail(reply), ": "), at: reply.At}
		switch {
		case q.Kind == AskApproval && q.Action != nil:
			a.asked = q.Action.Summary
		case q.Kind != AskQuestion:
			continue
		}
		if a.answered != "" {
			out = append(out, a)
		}
	}
	return out, nil
}

// PastWorkBlock is the part of a personal assistant's prompt about the tasks
// it did before for its owner: the latest ones, and the owner's answers. A
// tree that read customer data shows only its title, which the owner wrote;
// the rest is read with past_work, which marks the running tree. "" when
// there is nothing to show, and for the company's agents.
func (s Store) PastWorkBlock(ctx context.Context, running models.AgentTask) (string, error) {
	if running.OwnerUserID == "" {
		return "", nil
	}
	var tasks []models.AgentTask
	if err := s.past(ctx, running).Select("id", "root_id", "status", "ended_at", fmt.Sprintf("LEFT(result, %d) AS result", pastResultRunes*2)).
		Order("ended_at DESC, id").Limit(pastListed).Find(&tasks).Error; err != nil {
		return "", err
	}
	answers, err := s.answersOf(ctx, running, s.past(ctx, running).Select("id"))
	if err != nil || len(tasks) == 0 {
		return "", err
	}
	// An answer may be older than the tasks listed.
	treeOf := map[string]string{}
	for _, t := range tasks {
		treeOf[t.ID] = t.RootID
	}
	var older []string
	for _, a := range answers {
		if treeOf[a.taskID] == "" {
			older = append(older, a.taskID)
		}
	}
	if len(older) > 0 {
		var rest []models.AgentTask
		if err := s.DB.WithContext(ctx).Select("id", "root_id").Where("tenant_id = ? AND id IN ?", running.TenantID, older).Find(&rest).Error; err != nil {
			return "", err
		}
		for _, t := range rest {
			treeOf[t.ID] = t.RootID
		}
	}
	trees := make([]string, 0, len(treeOf))
	for _, root := range treeOf {
		trees = append(trees, root)
	}
	roots, err := s.pastRoots(ctx, running, trees)
	if err != nil {
		return "", err
	}

	// The same work given again is one line, its latest.
	zone, times := tenantZone(running.TenantID), map[string]int{}
	var jobs []models.AgentTask
	for _, t := range tasks {
		root, ok := roots[t.RootID]
		if !ok || t.Status != Succeeded {
			continue
		}
		name := foldText(root.Title)
		if times[name]++; times[name] == 1 && len(jobs) < pastShownJobs {
			jobs = append(jobs, t)
		}
	}
	var b strings.Builder
	for i, t := range jobs {
		root := roots[t.RootID]
		fmt.Fprintf(&b, "\n- %s, việc \"%s\" (task_id %s)", pastDay(t.EndedAt, zone), engine.UntrustedText(root.Title), t.ID)
		if n := times[foldText(root.Title)]; n > 1 {
			fmt.Fprintf(&b, ", gần đây đã làm %d lần", n)
		}
		switch {
		case root.DataPermissions != "":
			b.WriteString(": kết quả có dữ liệu khách, xem bằng past_work")
		case i < pastShownResults && t.Result != "":
			b.WriteString(". Kết quả: " + clip(engine.UntrustedText(t.Result), pastResultRunes))
		}
	}
	shown, seen := 0, map[string]bool{}
	for _, a := range answers {
		root, ok := roots[treeOf[a.taskID]]
		if !ok || a.kind != AskQuestion || shown == pastShownAnswers {
			continue
		}
		restricted := root.DataPermissions != ""
		key := foldText(a.asked)
		if restricted {
			key = "\x00" + foldText(root.Title)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if shown++; shown == 1 {
			b.WriteString("\nNgười giao đã trả lời (mới nhất trước):")
		}
		fmt.Fprintf(&b, "\n- %s, việc \"%s\"", pastDay(&a.at, zone), engine.UntrustedText(root.Title))
		if restricted {
			fmt.Fprintf(&b, ": người giao đã trả lời câu hỏi của bạn, đọc bằng past_work (task_id %s) trước khi hỏi lại", a.taskID)
			continue
		}
		fmt.Fprintf(&b, ". Bạn hỏi: %s Người giao đáp: %s", clip(engine.UntrustedText(a.asked), pastAskedRunes), clip(engine.UntrustedText(a.answered), pastRepliedRunes))
	}
	if b.Len() == 0 {
		return "", nil
	}
	return pastWorkHeader + "\n<viec_truoc>" + b.String() + "\n</viec_truoc>", nil
}

// pastListItem and pastDetail are what past_work answers with.
type pastListItem struct {
	TaskID string `json:"task_id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Ended  string `json:"ended"`
}

type pastDetail struct {
	pastListItem
	// Part is this agent's share of a bigger task (Title).
	Part      string      `json:"part,omitempty"`
	Goal      string      `json:"goal"`
	Expected  string      `json:"expected,omitempty"`
	Asked     []pastAsked `json:"asked,omitempty"`
	Error     string      `json:"error,omitempty"`
	Files     []pastFile  `json:"files,omitempty"`
	MoreFiles int         `json:"more_files,omitempty"`
	Result    string      `json:"result,omitempty"`
	// Cut: Result is only its beginning.
	Cut  bool   `json:"result_cut,omitempty"`
	Note string `json:"note"`
}

type pastAsked struct {
	At       string `json:"at"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type pastFile struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
}

const pastNote = "Việc cũ, để tham khảo: số liệu là của ngày đó. File cũ không kèm vào email được; cần gửi thì tạo lại bằng create_file."

// PastWork answers past_work for a running task: the latest tasks its agent
// did before for the same owner or, with id, one of them. ErrNotFound for any
// other task.
func (s Store) PastWork(ctx context.Context, running models.AgentTask, id string) (any, error) {
	if running.OwnerUserID == "" {
		return nil, ErrNotFound
	}
	if id != "" {
		return s.pastTask(ctx, running, id)
	}
	var tasks []models.AgentTask
	if err := s.past(ctx, running).Select("id", "root_id", "status", "ended_at").Order("ended_at DESC, id").Limit(pastListed).Find(&tasks).Error; err != nil {
		return nil, err
	}
	trees := make([]string, len(tasks))
	for i, t := range tasks {
		trees[i] = t.RootID
	}
	roots, err := s.pastRoots(ctx, running, trees)
	if err != nil {
		return nil, err
	}
	zone, items := tenantZone(running.TenantID), []pastListItem{}
	for _, t := range tasks {
		// The owner wrote the tree's title; an agent named the sub-task,
		// maybe after the data it read.
		if root, ok := roots[t.RootID]; ok {
			items = append(items, pastListItem{TaskID: t.ID, Title: root.Title, Status: t.Status, Ended: pastDay(t.EndedAt, zone)})
		}
	}
	return map[string]any{"tasks": items}, nil
}

func (s Store) pastTask(ctx context.Context, running models.AgentTask, id string) (any, error) {
	var t models.AgentTask
	err := s.past(ctx, running).Where("id = ?", id).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	answers, err := s.answersOf(ctx, running, []string{t.ID})
	if err != nil {
		return nil, err
	}
	files, err := s.Files(ctx, t.TenantID, t.RootID)
	if err != nil {
		return nil, err
	}
	root, err := s.openPast(ctx, running, t.RootID)
	if err != nil {
		return nil, err
	}
	zone := tenantZone(t.TenantID)
	out := pastDetail{
		pastListItem: pastListItem{TaskID: t.ID, Title: root.Title, Status: t.Status, Ended: pastDay(t.EndedAt, zone)},
		Goal:         clip(t.Goal, 1200), Expected: clip(t.Expected, 400), Error: t.Error, Note: pastNote,
	}
	if t.ID != root.ID {
		out.Part = t.Title
	}
	for _, a := range answers[:min(len(answers), pastOpenedAsks)] {
		out.Asked = append(out.Asked, pastAsked{At: pastDay(&a.at, zone), Question: clip(a.asked, 250), Answer: clip(a.answered, 500)})
	}
	for _, f := range files[:min(len(files), pastOpenedFiles)] {
		out.Files = append(out.Files, pastFile{FileID: f.ID, Name: f.Name})
	}
	out.MoreFiles = len(files) - len(out.Files)
	// The result takes the room the rest leaves.
	rest, _ := json.Marshal(out)
	room := max(pastOpenedResult, pastOpenedRunes-utf8.RuneCount(rest))
	out.Result, out.Cut = clip(t.Result, room), utf8.RuneCountInString(t.Result) > room
	return out, nil
}

// PastFile reads, with its bytes, a file of a past task the running task's
// agent did for the same owner, under the rules of PastWork. File reads those
// of the running tree.
func (s Store) PastFile(ctx context.Context, running models.AgentTask, fileID string) (models.AgentTaskFile, error) {
	if running.OwnerUserID == "" {
		return models.AgentTaskFile{}, ErrNotFound
	}
	var f models.AgentTaskFile
	tree := s.DB.Model(&models.AgentTask{}).Select("id").Where("tenant_id = ? AND root_id IN (?)", running.TenantID, s.past(ctx, running).Select("root_id"))
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND task_id IN (?)", running.TenantID, fileID, tree).Take(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.AgentTaskFile{}, ErrNotFound
	}
	if err != nil {
		return models.AgentTaskFile{}, err
	}
	t, err := s.Get(ctx, running.TenantID, f.TaskID)
	if err == nil {
		_, err = s.openPast(ctx, running, t.RootID)
	}
	if err != nil {
		return models.AgentTaskFile{}, err
	}
	return f, nil
}

func foldText(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

func tenantZone(tenantID string) *time.Location {
	if zone, err := time.LoadLocation(engine.TenantTimezone(tenantID)); err == nil {
		return zone
	}
	return time.UTC
}

func pastDay(at *time.Time, zone *time.Location) string {
	if at == nil {
		return ""
	}
	return at.In(zone).Format("02/01/2006")
}
