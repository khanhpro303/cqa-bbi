package agenttask

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// What the block shows of the work waiting for the person: the rest is a
// tool call away.
const (
	promptMaxWaiting    = 5
	promptMaxAskRunes   = 500
	promptMaxAboutRunes = 200
	// Work the bot reported within reportedFor may be what the person
	// talks about.
	promptMaxReported = 3
	reportedFor       = 24 * time.Hour
	promptMaxFileName = 120
)

// AssistantsPrompt is the block a turn that may run the sender's personal
// assistants reads (engine.PromptMyAssistants): who they are, what waits for
// the sender's answer, so a bare "ừ gửi đi" finds its task, the work the bot
// just told them of, and the files they sent lately. "" on every other turn.
func AssistantsPrompt(ctx context.Context, p *engine.GroupPermissionContext) string {
	if p == nil || !p.ToolAllowed(agents.ToolMyAssistants) {
		return ""
	}
	block := assistantsBlock(ctx, p.TenantID, p.Assistants, engine.PromptMyAssistants)
	if block != "" && p.ToolAllowed(agents.ToolSaveMyAssistantSchedule) {
		// The day, for schedules. The time is in my_assistants: here it would
		// make every turn's prompt a new one to the model's cache.
		now, _ := engine.DongNghiepNow(p.TenantID, time.Now())
		block += "\n\n" + strings.TrimSpace(engine.TaskPromptText(p.TenantID, engine.PromptMyAssistantSchedules)) +
			"\n<hom_nay>" + now[:strings.LastIndexByte(now, ' ')] + "</hom_nay>"
	}
	return block
}

// AssistantsIntentRule tells the 1:1 classifier the same about the sender
// (engine.PromptMyAssistantsIntent), so that work for an assistant reaches the
// agent; "" on every other turn.
func AssistantsIntentRule(ctx context.Context, tenantID string, grant *engine.AssistantsGrant) string {
	return assistantsBlock(ctx, tenantID, grant, engine.PromptMyAssistantsIntent)
}

func assistantsBlock(ctx context.Context, tenantID string, grant *engine.AssistantsGrant, promptKey string) string {
	if grant == nil {
		return ""
	}
	if grant.ChatID == "" {
		return strings.TrimSpace(engine.TaskPromptText(tenantID, promptKey)) + "\n<tro_ly_rieng>\n(Zalo này chưa được xác nhận)\n</tro_ly_rieng>"
	}
	own, err := agents.ListAgentsOf(ctx, tenantID, grant.UserID)
	if err != nil {
		log.Printf("[my-assistants] prompt: list assistants: %v", err)
		return ""
	}
	waiting, err := waitingFor(ctx, tenantID, grant.UserID)
	if err != nil {
		log.Printf("[my-assistants] prompt: list waiting work: %v", err)
		return ""
	}
	reported, err := (Store{DB: db.DB}).reported(ctx, grant.ChatID, reportedFor, promptMaxReported)
	if err != nil {
		log.Printf("[my-assistants] prompt: list reported work: %v", err)
		return ""
	}
	guide := strings.TrimSpace(engine.TaskPromptText(tenantID, promptKey))
	var sent []agents.SentFile
	if chat, ok, err := agents.ConfirmedChat(ctx, tenantID, grant.ChatID); err != nil {
		log.Printf("[my-assistants] prompt: read the chat: %v", err)
	} else if ok {
		if sent, err = chat.SentFiles(ctx); err != nil {
			log.Printf("[my-assistants] prompt: list sent files: %v", err)
		}
		if !grant.SentAt.IsZero() {
			// Files of one turn are listed milliseconds apart.
			end := grant.SentAt.Add(50 * time.Millisecond)
			sent = slices.DeleteFunc(sent, func(f agents.SentFile) bool { return f.SentAt.After(end) })
		}
		if promptKey == engine.PromptMyAssistants {
			guide += "\n\n" + strings.TrimSpace(engine.TaskPromptText(tenantID, engine.PromptMyAssistantFiles))
		}
	}
	var b strings.Builder
	b.WriteString(guide)
	b.WriteString("\n<tro_ly_rieng>")
	names := map[string]string{}
	for _, a := range own {
		names[a.ID] = engine.UntrustedText(a.Name)
		b.WriteString("\n- " + names[a.ID])
		if about := engine.UntrustedText(a.Description); about != "" {
			b.WriteString(": " + clip(about, promptMaxAboutRunes))
		}
		if !a.IsActive {
			b.WriteString(" (đang tắt)")
		}
	}
	if len(own) == 0 {
		b.WriteString("\n(chưa có trợ lý nào)")
	}
	b.WriteString("\n</tro_ly_rieng>")
	if len(reported) > 0 {
		b.WriteString("\n<viec_vua_bao>")
		for _, t := range reported {
			who, outcome := names[t.AgentID], "đã xong"
			if who == "" {
				who = "đã xóa"
			}
			if t.Status != Succeeded {
				outcome = "không làm được"
			}
			fmt.Fprintf(&b, "\n- task_id %s, trợ lý %s, việc \"%s\": %s", t.ID, who, engine.UntrustedText(t.Title), outcome)
		}
		b.WriteString("\n</viec_vua_bao>")
	}
	if len(sent) > 0 {
		zone := tenantZone(tenantID)
		b.WriteString("\n<file_vua_gui>")
		if !grant.SentAt.IsZero() {
			// One that did not get here in time is not to be taken for an older one.
			fmt.Fprintf(&b, "\nTin đang trả lời gửi lúc %s.", grant.SentAt.In(zone).Format("15:04 02/01"))
		}
		for _, f := range sent {
			what := "ảnh"
			if !f.Photo {
				what = "file \"" + clip(engine.UntrustedText(f.Name), promptMaxFileName) + "\""
			}
			fmt.Fprintf(&b, "\n- file_id %s, %s, gửi lúc %s", f.ID, what, f.SentAt.In(zone).Format("15:04 02/01"))
		}
		b.WriteString("\n</file_vua_gui>")
	}
	if len(waiting) == 0 {
		return b.String()
	}
	b.WriteString("\n<viec_cho_tra_loi>")
	for i, t := range waiting {
		if i == promptMaxWaiting {
			fmt.Fprintf(&b, "\n(còn %d việc khác)", len(waiting)-i)
			break
		}
		q, _ := ReadQuestion(t.Question)
		fmt.Fprintf(&b, "\n- task_id %s, trợ lý %s, việc \"%s\", chờ %s: %s", t.ID, names[t.AgentID], engine.UntrustedText(t.Title),
			waitsFor[q.Kind], clip(engine.UntrustedText(q.Text), promptMaxAskRunes))
		if len(q.Options) > 0 {
			b.WriteString(" (chọn: " + engine.UntrustedText(strings.Join(q.Options, " / ")) + ")")
		}
	}
	b.WriteString("\n</viec_cho_tra_loi>")
	return b.String()
}

// waitingFor lists what the assistants of userID wait for from them, but for
// what they may no longer read: they cannot answer that either.
func waitingFor(ctx context.Context, tenantID, userID string) ([]models.AgentTask, error) {
	store := Store{DB: db.DB}
	waiting, err := store.Waiting(ctx, tenantID, Scope{OwnerUserID: userID})
	if err != nil || len(waiting) == 0 {
		return nil, err
	}
	may, err := agents.MemberRights(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	hidden, err := store.DataHidden(ctx, tenantID, waiting, may)
	return slices.DeleteFunc(waiting, func(t models.AgentTask) bool { return hidden[t.RootID] }), err
}

// waitsFor names what a question needs, for the prompt.
var waitsFor = map[string]string{
	AskQuestion: "trả lời",
	AskApproval: "duyệt trên trang",
	AskBudget:   "thêm ngân sách",
}
