package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// Staff report on the group's work in an internal group that takes work
// updates (casework.WorkGroup), on Zalo OA and personal Zalo alike: they reply
// to what the bot sent about a work, or call the bot with a work code. Such a
// message goes to the channel's Đồng nghiệp agent for one turn, with only the
// tools of group_work_mcp.go. Every other message in the group goes where it
// always went.

const (
	groupWorkNoAccountReply = "Zalo của bạn chưa gắn với tài khoản CQA nên mình chưa ghi được gì vào việc. Bạn nhờ quản trị viên gắn tài khoản rồi nhắn lại nhé."
	groupWorkRestReply      = "Phần còn lại không về việc này thì bạn gọi mình lại bằng một tin riêng nhé."
	groupWorkFailedReply    = "Mình chưa trả lời được lúc này. Bạn xem lại %s ở trang Việc nội bộ giúp nhé, hoặc nhắn lại sau ít phút."
)

var groupWorkCode = regexp.MustCompile(`(?i)\bT\d{12}\b`)

// groupWorkMessage is one message of the turn, with what it quotes.
type groupWorkMessage struct {
	casework.AlertReply
	quotedText string
	quotedBot  bool // the bot wrote the quoted message
}

type groupWorkTurn struct {
	channel              models.Channel
	access               engine.ZaloGroupAccess
	groupID              string
	senderID, senderName string
	turnID               string    // stable when the same message is processed again
	text                 string    // all of the turn, without the tag that calls the bot
	quotes               string    // the quoted messages, for the agent
	called               bool      // the message calls the bot
	retry                bool      // an earlier attempt at this message may have written
	lastTry              bool      // nobody tries again when the agent fails
	deadline             time.Time // for the agent; zero leaves it the usual time
	messages             []groupWorkMessage
}

// codes are the work codes that message m names, else those of the message it
// quotes: one of the bot is about its work; what people write to each other
// names one for the bot only when they call it.
func (t groupWorkTurn) codes(m groupWorkMessage) []string {
	if !t.called && !m.quotedBot {
		return nil
	}
	if own := groupWorkCodes(m.Text); len(own) > 0 {
		return own
	}
	return groupWorkCodes(m.quotedText)
}

func groupWorkCodes(text string) []string {
	var codes []string
	for _, code := range groupWorkCode.FindAllString(text, -1) {
		if code = strings.ToUpper(code); !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes
}

// answerGroupWork answers a staff member's message in an internal group when it
// is about a work of that group. handled is false for any other message, and in
// a group that takes no updates; an empty reply then means the bot stays quiet.
// The message can be processed again after an error.
func answerGroupWork(ctx context.Context, cfg *config.Config, turn groupWorkTurn) (reply string, handled bool, err error) {
	if !turn.access.Internal || !turn.access.Staff || turn.groupID == "" || turn.senderID == "" || turn.turnID == "" {
		return "", false, nil
	}
	all := turn.messages
	turn.messages = slices.DeleteFunc(slices.Clone(all), func(m groupWorkMessage) bool { return m.QuotedID == "" && len(turn.codes(m)) == 0 })
	if len(turn.messages) == 0 {
		return "", false, nil
	}
	group, err := casework.OpenWorkGroup(db.DB.WithContext(ctx), turn.channel.TenantID, turn.channel.ID, turn.groupID, false)
	if err != nil || group == nil {
		return "", false, err
	}
	aboutWork := 0
	for i := range turn.messages {
		turn.messages[i].Group = group
		linked, err := casework.AlertedWork(ctx, turn.messages[i].AlertReply)
		if err != nil {
			return "", false, err
		}
		if linked != "" || len(turn.codes(turn.messages[i])) > 0 {
			aboutWork++
		}
	}
	if aboutWork == 0 {
		return "", false, nil
	}
	// The agent reads the whole turn. An answer without it says that the rest
	// of what the sender asked the bot is still open.
	rest := ""
	if turn.called && aboutWork < len(all) {
		rest = "\n" + groupWorkRestReply
	}
	scope, plan, runtime, err := groupWorkAgent(ctx, turn.channel)
	if err != nil {
		return "", false, err
	}
	if runtime == nil {
		reply, handled, err := noteGroupWork(ctx, turn)
		if reply != "" {
			reply += rest
		}
		return reply, handled, err
	}
	userID, err := groupWorkUser(db.DB.WithContext(ctx), turn.channel, turn.senderID, false)
	if err != nil {
		return "", false, err
	}
	if userID == "" {
		return groupWorkNoAccountReply + rest, true, nil
	}
	works, missing, err := readGroupWorks(ctx, turn, userID)
	if err != nil {
		return "", false, err
	}
	if len(works) == 0 {
		if missing == "" {
			return "", false, nil
		}
		return fmt.Sprintf("Mình không thấy việc %s trong nhóm này. Việc của nhóm khác thì bạn nhắn riêng cho mình, hoặc xem trang Việc nội bộ nhé.", missing) + rest, true, nil
	}
	turn.senderName = firstNonEmpty(dongNghiepStaffName(ctx, turn.channel.TenantID, turn.access.StaffID), turn.senderName)
	reply, err = runGroupWorkAgent(ctx, cfg, turn, group, scope, plan, runtime, works)
	switch {
	case err == nil && engine.IsZaloQuietReply(reply):
		return "", true, nil
	case err == nil:
		return withQuotedWorkStatus(reply, engine.QuotedWorkStatus(ctx, turn.channel.TenantID, works),
			turn.channel.ChannelType == "personal_zalo_import", false), true, nil
	case !turn.lastTry && !errors.Is(err, agents.ErrPermanent):
		return "", false, fmt.Errorf("answer about the work of a group: %w", err)
	}
	engine.ReportAIFailure(ctx, engine.AIFailure{
		TenantID: turn.channel.TenantID, ChannelID: turn.channel.ID, Task: engine.AIFailureBotTask,
		Provider: scope.agent.Provider, Model: scope.agent.Model, Err: err, Urgent: true,
		Customer: firstNonEmpty(turn.senderName, turn.senderID), SourceGroupID: turn.groupID,
	})
	if reply = engine.QuotedWorkNoted(works); reply != "" {
		return reply + rest, true, nil
	}
	var refs []string
	for _, work := range works {
		if ref := "việc #" + work.Work.DisplayRef(); !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return fmt.Sprintf(groupWorkFailedReply, strings.Join(refs, ", ")) + rest, true, nil
}

// withQuotedWorkStatus puts status, how the cards of the quoted works stand
// (engine.QuotedWorkStatus), under what the agent said about them. oneMessage: the
// chat takes one message of limited length, so a long answer gives way to it.
// draftBelow: a draft to approve goes under both, and what gives way to that is
// the end of the answer, so the status comes first.
func withQuotedWorkStatus(reply, status string, oneMessage, draftBelow bool) string {
	switch {
	case status == "" || strings.TrimSpace(reply) == "":
		return reply
	case draftBelow:
		return status + "\n\n" + strings.TrimSpace(reply)
	case oneMessage:
		return agents.AddNoteDraft(reply, status)
	}
	return strings.TrimSpace(reply) + "\n\n" + status
}

// groupWorkAgent is the channel's Đồng nghiệp agent with nothing but the tools
// of a group turn. runtime is nil where no such agent can answer: none or
// several serve the channel, it may not report progress, or it runs on Langflow,
// whose flow does not take a turn's tools away.
func groupWorkAgent(ctx context.Context, channel models.Channel) (dongNghiepScope, agents.Plan, agents.Runtime, error) {
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled {
		return scope, agents.Plan{}, nil, err
	}
	plan, err := agents.PlanTurn(ctx, channel.TenantID, channel.ID, agents.TierPrivate)
	if err != nil {
		return scope, plan, nil, err
	}
	if !plan.TakeTurn(agents.ToolInternalWorkCommit) || plan.Selection.Agent.Key != scope.agent.Key {
		return scope, plan, nil, nil
	}
	runtime, ok := plan.NativeRuntime()
	if !ok || !plan.Allows(agents.ToolInternalWorkProgress) {
		return scope, plan, nil, nil
	}
	plan.Selection.Agent.Tools = slices.DeleteFunc(slices.Clone(groupWorkTools), func(tool string) bool { return !plan.Allows(tool) })
	return scope, plan, runtime, nil
}

// noteGroupWork notes the quoted messages on their works, where no agent can
// change a status. Someone not in charge hears so only when they call the bot:
// a remark to colleagues under the bot's message is not for it.
func noteGroupWork(ctx context.Context, turn groupWorkTurn) (string, bool, error) {
	var replies []string
	noted := false
	for _, m := range turn.messages {
		if m.QuotedID == "" {
			continue
		}
		reply, handled, err := engine.AnswerInternalWorkAlert(ctx, m.AlertReply, !turn.called)
		if err != nil {
			return "", false, err
		}
		if handled {
			noted = true
			replies = append(replies, reply)
		}
	}
	return strings.Join(replies, "\n"), noted, nil
}

// readGroupWorks finds the works that the turn is about. missing are the codes
// that the sender gave the bot and that are no work of the group.
func readGroupWorks(ctx context.Context, turn groupWorkTurn, userID string) (works []engine.QuotedWork, missing string, err error) {
	var unknown []string
	for _, m := range turn.messages {
		var linked string
		if m.QuotedID != "" {
			work, err := engine.ReadQuotedWork(ctx, m.AlertReply, userID)
			if err != nil {
				return nil, "", err
			}
			if work != nil {
				works, linked = append(works, *work), work.Work.DisplayRef()
			}
		}
		codes := slices.DeleteFunc(turn.codes(m), func(code string) bool { return code == linked })
		named := m.AlertReply
		if linked != "" || len(codes) > 1 {
			named.Attachments = nil // which of the works they are for is not known
		}
		for _, code := range codes {
			work, err := engine.ReadNamedWork(ctx, named, userID, code)
			if err != nil {
				return nil, "", err
			}
			if work != nil {
				work.Unkept = work.Unkept || linked == "" && len(codes) > 1 && len(m.Attachments) > 0
				works = append(works, *work)
			} else if turn.called && !slices.Contains(unknown, "#"+code) {
				unknown = append(unknown, "#"+code)
			}
		}
	}
	return works, strings.Join(unknown, ", "), nil
}

// runGroupWorkAgent is one turn of the agent about works. It keeps no memory:
// the next message about a work brings that work along again.
func runGroupWorkAgent(ctx context.Context, cfg *config.Config, turn groupWorkTurn, group *casework.WorkGroup,
	scope dongNghiepScope, plan agents.Plan, runtime agents.Runtime, works []engine.QuotedWork) (string, error) {
	tenantID, personal := turn.channel.TenantID, turn.channel.ChannelType == "personal_zalo_import"
	refs := make([]string, len(works))
	for i, work := range works {
		refs[i] = work.Work.DisplayRef()
	}
	permission := engine.GroupPermissionContext{
		TenantID: tenantID, ChannelID: turn.channel.ID, ZaloUserID: turn.senderID, ZaloGroupID: turn.groupID, GroupChat: true,
		AgentType: agents.TierPublic, PersonalZalo: personal, AgentKey: scope.agent.Key, AgentTools: plan.Selection.Agent.Tools,
		GroupWorkID: group.ID, GroupWorkRefs: refs, InternalWorkTurnID: turn.turnID, Retry: turn.retry,
	}
	token, err := engine.SignPermissionToken(permission, cfg.EncryptionKey)
	if err != nil {
		return "", fmt.Errorf("sign the group work grant: %w", err)
	}
	agentToken, err := signKnowledgePreviewToken(cfg.EncryptionKey, tenantID, agents.TierPublic)
	if err != nil {
		return "", fmt.Errorf("sign the group work credential: %w", err)
	}
	guide := plan.ForGrant(&permission).ReplyGuideParts(tenantID, true, personal)
	prompt := joinPersonalZaloPrompt(plan.BasePrompt(), agents.JoinReplyGuide(guide), turn.quotes)
	prompt = engine.AppendGroupWorkGuide(prompt, tenantID, turn.senderName, works, time.Now())

	usage := engine.AIUsageScope{ChannelID: turn.channel.ID, SenderExternalID: turn.senderID, SenderName: turn.senderName,
		AgentType: agents.TierPublic, GroupID: group.ID, AgentKey: scope.agent.Key}
	ctx = engine.WithLangflowUsageLog(engine.WithAIUsageScope(ctx, usage), tenantID, usage)
	ctx = agents.WithSetup(ctx, plan.Setup(agents.TierPublic, true, personal, guide))
	text := strings.TrimSpace(turn.text)
	if text == "" {
		text = "Nhân viên gửi ảnh hoặc tệp đính kèm."
	}
	log.Printf("[dong-nghiep] channel %s: agent %s answers about %d works of group %s", turn.channel.ID, scope.agent.Key, len(works), group.ID)
	session := personalZaloIdentityDigest(strings.Join([]string{"group_work", tenantID, turn.channel.ID, turn.groupID, turn.senderID}, "\x00"))
	result, err := agents.NativeTurn{
		Runtime: runtime, Agent: plan.Selection.Agent, Tier: agents.TierPublic, UserText: text, MessageID: turn.turnID,
		History: []chatmemory.RecentTurn{}, Forget: true, Deadline: turn.deadline,
	}.RunFlowWithCustomerUsage(ctx, session, turn.senderID, text, "", "", "", "", token, agentToken, prompt)
	if err != nil {
		return "", err
	}
	if reply := strings.TrimSpace(result.Text); reply != "" {
		return channels.ZaloPlainText(reply), nil
	}
	return "", errors.New("the agent answered nothing")
}

// HandleZaloOAGroupWork is answerGroupWork for a message on a Zalo OA.
func HandleZaloOAGroupWork(cfg *config.Config) workers.ZaloOAGroupWorkAction {
	return func(ctx context.Context, turn workers.ZaloOAGroupWorkTurn) (string, bool, error) {
		return answerGroupWork(ctx, cfg, groupWorkTurn{
			channel: turn.Channel, access: turn.Access, groupID: turn.GroupID, senderID: turn.SenderID, senderName: turn.SenderName,
			turnID: turn.TurnID, text: turn.Text, quotes: turn.Quotes, called: turn.Called, retry: turn.Retry, lastTry: turn.LastTry,
			messages: []groupWorkMessage{{
				AlertReply: casework.AlertReply{
					TenantID: turn.Channel.TenantID, ChannelID: turn.Channel.ID, SenderID: turn.SenderID,
					QuotedID: turn.QuotedID, TurnID: turn.MessageID, Text: turn.Text, Attachments: turn.Attachments, At: turn.SentAt,
				},
				quotedText: turn.QuotedText, quotedBot: turn.QuotedBot,
			}},
		})
	}
}
