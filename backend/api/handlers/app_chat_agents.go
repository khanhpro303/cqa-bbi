package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Work for an agent, given in the in-app chat: the member's own assistants and
// the company's agents they may give work to. The work is what the pages "Trợ
// lý của tôi" and "Giao việc" give (giveAgentTask); the chat it was given in
// hears of it (app_chat_reports.go).

// appChatAgent is an agent the member can tag.
type appChatAgent struct {
	appchat.Mention
	Description string `json:"description"`
}

// appChatAgents are the agents the member may give work to now, their own
// assistants first.
func appChatAgents(ctx context.Context, person workspacePerson) ([]appChatAgent, error) {
	out := []appChatAgent{}
	if on, err := agentswitch.Enabled(db.DB.WithContext(ctx), person.tenantID); err != nil || !on {
		return out, err
	}
	for _, owner := range []string{person.userID, ""} {
		if !person.may(agents.TaskPermission(owner), "w") {
			continue
		}
		list, err := agents.ListAgentsOf(ctx, person.tenantID, owner)
		if err != nil {
			return nil, err
		}
		for _, agent := range list {
			if agent.CanRunTasks() {
				out = append(out, appChatAgent{Mention: appchat.Mention{ID: agent.ID, Name: agent.Name, Personal: owner != ""}, Description: agent.Description})
			}
		}
	}
	return out, nil
}

func (a *AppChatAPI) agents(c *gin.Context) {
	list, err := appChatAgents(c.Request.Context(), requestPerson(c))
	if err != nil {
		appChatFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"agents": list})
}

// appChatMentions are the agents of ids the member may give work to. The page
// may show one that is gone by now: the text still names it.
func appChatMentions(ctx context.Context, person workspacePerson, ids []string) ([]appchat.Mention, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := appChatAgents(ctx, person)
	var out []appchat.Mention
	for _, agent := range list {
		if slices.Contains(ids, agent.ID) {
			out = append(out, agent.Mention)
		}
	}
	return out, err
}

// appChatMentionNote tells the model whom the member tagged, and what gives
// each of them work.
func appChatMentionNote(raw []byte) string {
	var mentions []appchat.Mention
	if len(raw) == 0 || json.Unmarshal(raw, &mentions) != nil || len(mentions) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<tro_ly_duoc_gan_the>")
	for _, m := range mentions {
		name := engine.UntrustedText(m.Name)
		if m.Personal {
			fmt.Fprintf(&b, "\n- %s: trợ lý riêng của người dùng, giao việc bằng my_assistant_work (action=give, assistant=\"%s\")", name, name)
		} else {
			fmt.Fprintf(&b, "\n- %s: agent của công ty, giao việc bằng give_agent_work (agent=\"%s\")", name, name)
		}
	}
	b.WriteString("\n</tro_ly_duoc_gan_the>")
	return b.String()
}

func appChatGiveMCPTool(texts engine.ToolTexts) ai.ToolSpec {
	text := func(description string) gin.H { return gin.H{"type": "string", "description": description} }
	return ai.ToolSpec{
		Name:        agents.ToolGiveAgentWork,
		Description: texts.Text(engine.PromptToolGiveAgentWork, nil),
		Parameters: gin.H{
			"type": "object",
			"properties": gin.H{
				"agent":      text("Tên agent của công ty."),
				"title":      text("Tên việc ngắn."),
				"goal":       text("Việc cần làm, đủ dữ kiện để làm mà không đọc đoạn chat này."),
				"expected":   text("Kết quả cần trả về (nội dung, dạng bảng hay file)."),
				"budget_usd": gin.H{"type": "number", "description": "Trần chi phí AI riêng cho việc này, USD. Để trống thì theo agent."},
			},
			"required": []string{"agent", "goal"}, "additionalProperties": false,
		},
	}
}

func prepareAppChatAgentWork(ctx context.Context, person workspacePerson, chatID string, args map[string]json.RawMessage) (appChatDraft, error) {
	var in struct {
		Agent     string  `json:"agent"`
		Title     string  `json:"title,omitempty"`
		Goal      string  `json:"goal"`
		Expected  string  `json:"expected,omitempty"`
		BudgetUSD float64 `json:"budget_usd,omitempty"`
		// ConversationID is the conversation the work is about.
		ConversationID string `json:"conversation_id,omitempty"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, errAssistantArguments
	}
	if err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID); err != nil {
		return appChatDraft{}, err
	}
	list, err := appChatAgents(ctx, person)
	if err != nil {
		return appChatDraft{}, err
	}
	list = slices.DeleteFunc(list, func(agent appChatAgent) bool { return agent.Personal })
	at := slices.IndexFunc(list, func(agent appChatAgent) bool { return agent.ID == in.Agent || sameAssistantName(agent.Name, in.Agent) })
	if at < 0 {
		names := make([]string, len(list))
		for i, agent := range list {
			names[i] = agent.Name
		}
		return appChatDraft{}, assistantRefusal{"agent_not_found", "Công ty không có agent nhận việc tên \"" + in.Agent + "\". Đang có: " + cmp.Or(strings.Join(names, ", "), "chưa có agent nào") + "."}
	}
	if strings.TrimSpace(in.Goal) == "" {
		return appChatDraft{}, assistantRefusal{"invalid_request", "Cần nói rõ việc giao cho agent."}
	}
	conversation, err := appChatWorkConversation(ctx, person, chatID, in.ConversationID, list[at].Mention)
	if err != nil {
		return appChatDraft{}, err
	}
	in.Agent, in.ConversationID = list[at].ID, conversation.ID
	card := appChatCard{Subject: list[at].Name}
	card.add("agent", list[at].Name)
	card.add("title", in.Title)
	card.addConversation(conversation)
	card.add("goal", in.Goal)
	card.add("expected", in.Expected)
	if in.BudgetUSD > 0 {
		card.add("budget", appChatUSD(in.BudgetUSD))
	}
	card.add("readers", "agents")
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, err
}

// appChatGiven is confirmed work for an agent, from the card of either tool.
type appChatGiven struct {
	Action    string   `json:"action"`
	Assistant string   `json:"assistant"`
	Agent     string   `json:"agent"`
	Title     string   `json:"title"`
	Goal      string   `json:"goal"`
	Expected  string   `json:"expected"`
	BudgetUSD float64  `json:"budget_usd"`
	Files     []string `json:"files"`

	ConversationID string `json:"conversation_id"`
}

// appChatGives reports whether action gives an agent work.
func appChatGives(action models.AppChatAction) (appChatGiven, bool) {
	var work appChatGiven
	if json.Unmarshal(action.Arguments, &work) != nil {
		return work, false
	}
	return work, action.Tool == agents.ToolGiveAgentWork || action.Tool == agents.ToolMyAssistantWork && work.Action == "give"
}

// runAppChatGive gives the work of a card, and has the chat hear of it.
func runAppChatGive(ctx context.Context, person workspacePerson, action models.AppChatAction, work appChatGiven) appChatOutcome {
	return giveAppChatWork(ctx, person, action.ChatID, "app:"+action.ID, work, appChatDone("Đã giao việc. Khi xong hoặc cần hỏi, agent tự báo vào cuộc chat này."))
}

// giveAppChatWork gives the work confirmed as once, once however often it is
// confirmed, and has the in-app chat chatID hear of it: a new one, when there
// is news, for work given elsewhere ("").
func giveAppChatWork(ctx context.Context, person workspacePerson, chatID, once string, work appChatGiven, given appChatOutcome) appChatOutcome {
	agentID := cmp.Or(work.Agent, work.Assistant)
	id := uuid.NewSHA1(assistantTaskNamespace, []byte(strings.Join([]string{person.tenantID, person.userID, once, agentID}, "\x00"))).String()
	if _, err := AgentTaskStore().Get(ctx, person.tenantID, id); err == nil {
		return given // an earlier try gave it, and nobody heard
	} else if !errors.Is(err, agenttask.ErrNotFound) {
		log.Printf("[app-chat] action %s: %v", once, err)
		return appChatAgain()
	}
	files, err := appChatGivenFiles(ctx, person, chatID, work.Files, true)
	if err == nil {
		in := agentTaskInput{AgentID: agentID, Title: work.Title, Goal: work.Goal, Expected: work.Expected, BudgetUSD: work.BudgetUSD, ConversationID: work.ConversationID, once: id}
		for _, f := range files {
			in.files = append(in.files, agenttask.GivenFile{Name: f.Name, Data: f.Data})
		}
		store := appchat.Store{DB: db.DB}
		if err = store.Follow(ctx, appChatOwner(person), chatID, id); err == nil {
			if _, err = giveAgentTask(ctx, person, in); errors.Is(err, agenttask.ErrGiven) {
				err = nil
			}
			if err != nil {
				// It may be there all the same, when only the word of it was lost.
				after := context.WithoutCancel(ctx)
				_, gone := AgentTaskStore().Get(after, person.tenantID, id)
				if errors.Is(gone, agenttask.ErrNotFound) {
					gone = store.Unfollow(after, person.tenantID, id)
				}
				if gone != nil {
					log.Printf("[app-chat] action %s: %v", once, gone)
				}
			}
		}
	}
	if err == nil {
		return given
	}
	if refused := (appChatRefusal{}); errors.As(err, &refused) {
		return appChatRefused(refused.message)
	}
	body := assistantToolError(person.tenantID, err)
	switch body["error"] { // the others speak to the member already
	case "assistants_unavailable":
		return appChatAgain()
	case "assistant_off":
		return appChatRefused("Agent này đang tắt hoặc không còn nhận việc.")
	}
	return appChatRefused(fmt.Sprint(body["message"]))
}
