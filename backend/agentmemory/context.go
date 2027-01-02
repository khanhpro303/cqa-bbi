package agentmemory

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Budgets of what rides in a prompt or a tool result.
const (
	promptMaxItems = 20
	promptMaxRunes = 3000
	// promptOwnItems and promptOwnRunes are kept for the person's own
	// memories when the block cannot hold everything (fitBlock).
	promptOwnItems  = 8
	promptOwnRunes  = 1200
	recallMaxItems  = 20
	guideMaxItems   = 12
	contentRuneView = MaxContentRunes
)

// MaxAttached bounds the memories that ride along with one tool result; the
// next result about the customer brings the next ones.
const MaxAttached = 8

// Line renders m for the AI: "[a1b2c3d4 · cá nhân · khách S084] nội dung".
func Line(m models.AgentMemory) string {
	tags := []string{ShortID(m.ID), ScopeLabel(m.Scope)}
	if len(m.CustomerCodes) > 0 {
		tags = append(tags, "khách "+strings.Join(m.CustomerCodes, ", "))
	}
	if len(m.Topics) > 0 {
		tags = append(tags, "chủ đề "+strings.Join(m.Topics, ", "))
	}
	if m.GuardsActions {
		tags = append(tags, "hạn chế hành động")
	}
	return "[" + strings.Join(tags, " · ") + "] " + engine.UntrustedText(clipRunes(m.Content, contentRuneView))
}

// ScopeLabel names a scope in Vietnamese.
func ScopeLabel(scope string) string {
	if scope == models.AgentMemoryCompany {
		return "toàn công ty"
	}
	return "cá nhân"
}

func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// rank puts company rules first, then the viewer's own, newest first.
func rank(list []models.AgentMemory) []models.AgentMemory {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b models.AgentMemory) int {
		if a.Scope != b.Scope {
			if a.Scope == models.AgentMemoryCompany {
				return -1
			}
			return 1
		}
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	return out
}

// TurnScope is what a chat turn's prompt block covers.
type TurnScope struct {
	// CustomerCodes the chat is about (the chat's customer); their memories
	// are in the prompt from the start.
	CustomerCodes []string
	// GuidesOnDemand: the agent reads its guides through
	// read_agent_playbook, which carries the topic memories. Otherwise
	// they go in the prompt.
	GuidesOnDemand bool
	// GuideTopics, when set, are the topics whose guides this turn can read
	// at all: a memory about none of them would ride with a guide that never
	// comes, so it goes in the prompt.
	GuideTopics []string
}

// inPrompt reports whether the topic memory m goes in the prompt.
func (s TurnScope) inPrompt(m models.AgentMemory) bool {
	return !s.GuidesOnDemand || (s.GuideTopics != nil && !sharesCode(m.Topics, s.GuideTopics))
}

// PromptBlock is the memory block of a staff member's turn: the memories
// that are about no customer and no topic (how this person works, company
// rules), those about the chat's customers, and, when the agent has no
// on-demand guides, those about topics. The rest rides along with the
// tools and guides they are about. "" when there is none.
func PromptBlock(ctx context.Context, p *engine.GroupPermissionContext, scope TurnScope) string {
	v, ok, err := ViewerForTurn(ctx, p)
	if err != nil {
		log.Printf("[agentmemory] prompt viewer: %v", err)
		return ""
	}
	if !ok {
		return ""
	}
	list, err := Visible(ctx, v)
	if err != nil {
		log.Printf("[agentmemory] prompt tenant=%s: %v", v.TenantID, err)
		return ""
	}
	codes := NormalizeCodes(scope.CustomerCodes)
	var picked []models.AgentMemory
	rest := 0
	for _, m := range rank(list) {
		general := len(m.CustomerCodes) == 0 && len(m.Topics) == 0
		aboutChat := len(m.CustomerCodes) > 0 && sharesCode(m.CustomerCodes, codes)
		topicInline := len(m.CustomerCodes) == 0 && len(m.Topics) > 0 && scope.inPrompt(m)
		if general || aboutChat || topicInline {
			picked = append(picked, m)
		} else {
			rest++
		}
	}
	return renderBlock(engine.TaskPromptText(v.TenantID, engine.PromptAgentMemoryContext), "tri_nho", picked, rest, v.Name)
}

// fitBlock chooses which of ranked fit in the block, in their order. When not
// all do, some room is kept for the person's own memories: the company's come
// first and would otherwise take all of it.
func fitBlock(ranked []models.AgentMemory) (shown, left []models.AgentMemory) {
	taken := make([]bool, len(ranked))
	items, runes := 0, 0
	take := func(maxItems, maxRunes int, wanted func(models.AgentMemory) bool) (all bool) {
		for i, m := range ranked {
			if taken[i] || !wanted(m) {
				continue
			}
			n := utf8.RuneCountInString(Line(m))
			if items == maxItems || runes+n > maxRunes {
				return false
			}
			taken[i], items, runes = true, items+1, runes+n
		}
		return true
	}
	everything := func(models.AgentMemory) bool { return true }
	if !take(promptMaxItems, promptMaxRunes, everything) {
		clear(taken)
		items, runes = 0, 0
		take(promptOwnItems, promptOwnRunes, func(m models.AgentMemory) bool { return m.Scope == models.AgentMemoryPersonal })
		take(promptMaxItems, promptMaxRunes, everything)
	}
	for i, m := range ranked {
		if taken[i] {
			shown = append(shown, m)
		} else {
			left = append(left, m)
		}
	}
	return shown, left
}

func renderBlock(header, tag string, picked []models.AgentMemory, rest int, who string) string {
	if len(picked) == 0 && rest == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(header))
	if who = strings.TrimSpace(who); who != "" {
		b.WriteString("\nNgười đang chat: " + engine.UntrustedText(who) + ".")
	}
	b.WriteString("\n<" + tag + ">")
	shown, left := fitBlock(picked)
	for _, m := range shown {
		b.WriteString("\n- " + Line(m))
	}
	if len(shown) == 0 {
		b.WriteString("\n(chưa có ghi nhớ chung)")
	}
	b.WriteString("\n</" + tag + ">")
	general := 0
	for _, m := range left {
		if len(m.CustomerCodes) > 0 {
			rest++ // it still comes with a tool that reads the customer
		} else {
			general++
		}
	}
	if general > 0 {
		b.WriteString(fmt.Sprintf("\nCòn %d ghi nhớ chung chưa đủ chỗ ở trên và không tự gửi kèm: gọi recall_memory khi việc đang làm có thể liên quan.", general))
	}
	if rest > 0 {
		b.WriteString(fmt.Sprintf("\nCòn %d ghi nhớ khác về khách hàng hoặc chủ đề nghiệp vụ: hệ thống gửi kèm khi em tra đúng khách hoặc đọc đúng chủ đề; cần thì gọi recall_memory.", rest))
	}
	return b.String()
}

func sharesCode(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
}

// TopicMemories are the viewer's memories placed in guide topic, about no
// customer (those ride with the customer instead).
func TopicMemories(ctx context.Context, p *engine.GroupPermissionContext, topic string) []models.AgentMemory {
	v, ok, err := ViewerForTurn(ctx, p)
	if err != nil {
		log.Printf("[agentmemory] topic viewer: %v", err)
		return nil
	}
	if !ok || topic == "" {
		return nil
	}
	list, err := Visible(ctx, v)
	if err != nil {
		log.Printf("[agentmemory] topic tenant=%s: %v", v.TenantID, err)
		return nil
	}
	var out []models.AgentMemory
	for _, m := range rank(list) {
		if len(m.CustomerCodes) == 0 && slices.Contains(m.Topics, topic) {
			out = append(out, m)
			if len(out) == guideMaxItems {
				break
			}
		}
	}
	return out
}

// GuideAddendum is the text added to a guide for its topic memories.
func GuideAddendum(list []models.AgentMemory) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("GHI NHỚ ĐÃ ĐƯỢC DẠY CHO CHỦ ĐỀ NÀY (làm theo khi áp dụng; ghi nhớ cá nhân chỉ áp dụng với người đang chat)")
	for _, m := range list {
		b.WriteString("\n- " + Line(m))
	}
	return b.String()
}

// ForToolCall are the viewer's memories about the customers a tool call
// names in its arguments or its result: they ride along with the result,
// MaxAttached at a time.
func ForToolCall(ctx context.Context, p *engine.GroupPermissionContext, args map[string]json.RawMessage, result string) []models.AgentMemory {
	v, ok, err := ViewerForTurn(ctx, p)
	if err != nil {
		log.Printf("[agentmemory] tool call viewer: %v", err)
		return nil
	}
	if !ok {
		return nil
	}
	list, err := Visible(ctx, v)
	if err != nil {
		log.Printf("[agentmemory] tool tenant=%s: %v", v.TenantID, err)
		return nil
	}
	haystack := strings.ToUpper(argumentText(args) + "\n" + result)
	var out []models.AgentMemory
	matched := map[string]bool{}
	for _, m := range rank(list) {
		for _, code := range m.CustomerCodes {
			hit, seen := matched[code]
			if !seen {
				hit = strings.Contains(haystack, code) && mentionsCode(haystack, code)
				matched[code] = hit
			}
			if hit {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

const addendumOpen = "<tri_nho_lien_quan>"

// HasAddendum reports whether a tool result carries the block of ToolAddendum.
func HasAddendum(result string) bool { return strings.Contains(result, addendumOpen) }

// WithoutAddendum is a tool result without that block: for a reader who is not
// the person it is for.
func WithoutAddendum(result string) string {
	before, _, _ := strings.Cut(result, addendumOpen)
	return strings.TrimSpace(before)
}

// ToolAddendum is the block added to a tool result for its memories. more is
// how many others about these customers did not fit.
func ToolAddendum(list []models.AgentMemory, more int) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(addendumOpen + "\nĐiều em đã được dạy về khách trong kết quả trên. Làm theo khi xử lý và trả lời; không đọc lại nguyên văn.")
	for _, m := range list {
		b.WriteString("\n- " + Line(m))
	}
	if more > 0 {
		b.WriteString(fmt.Sprintf("\nCòn %d ghi nhớ khác về khách này: gọi recall_memory với customer_code khi cần đủ.", more))
	}
	b.WriteString("\n</tri_nho_lien_quan>")
	return b.String()
}

func argumentText(args map[string]json.RawMessage) string {
	var b strings.Builder
	for _, raw := range args {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			b.WriteString(s)
		} else {
			b.Write(raw)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// mentionsCode reports whether text names code as a whole word, in any case.
func mentionsCode(text, code string) bool {
	if code == "" || !strings.Contains(strings.ToUpper(text), code) {
		return false
	}
	re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(code) + `($|[^\p{L}\p{N}])`)
	return err == nil && re.MatchString(text)
}

// Query filters Recall and the app's lists.
type Query struct {
	Text string
	// CustomerCodes: memories about any of these customers.
	CustomerCodes []string
	Topic         string
	// Scope, Origin: only memories of this scope (personal, company) or
	// origin (ai, manual); "" any.
	Scope  string
	Origin string
}

// wantsCustomers: q names a customer (a code that is not valid matches none).
func (q Query) wantsCustomers() bool {
	return slices.ContainsFunc(q.CustomerCodes, func(c string) bool { return strings.TrimSpace(c) != "" })
}

// Matches reports whether m fits q: its filters, and any word of its text.
func (q Query) Matches(m models.AgentMemory) bool {
	if q.wantsCustomers() && !slices.ContainsFunc(NormalizeCodes(q.CustomerCodes), func(c string) bool { return slices.Contains(m.CustomerCodes, c) }) {
		return false
	}
	if topic := strings.ToLower(strings.TrimSpace(q.Topic)); topic != "" && !slices.Contains(m.Topics, topic) {
		return false
	}
	if q.Scope != "" && m.Scope != q.Scope {
		return false
	}
	if q.Origin != "" && m.Origin != q.Origin {
		return false
	}
	return strings.TrimSpace(q.Text) == "" || q.score(m) > 0
}

// score is how well m answers the words of q, 0 when it has none of them.
// Vietnamese is often typed without its marks, so words match without them; a
// whole word counts more than a part of one, and one with the same marks most.
func (q Query) score(m models.AgentMemory) int {
	text := m.Content + " " + m.SourceText + " " + m.AuthorName + " " + strings.Join(m.CustomerCodes, " ") + " " + strings.Join(m.Topics, " ")
	score := 0
	folded := " " + customercode.Fold(text) + " "
	for _, w := range distinct(strings.Fields(customercode.Fold(q.Text))) {
		if strings.Contains(folded, " "+w+" ") {
			score += 2
		} else if utf8.RuneCountInString(w) > 1 && strings.Contains(folded, w) {
			score++
		}
	}
	if score == 0 {
		return 0
	}
	exact := strings.Fields(strings.ToLower(text))
	for _, w := range distinct(strings.Fields(strings.ToLower(q.Text))) {
		if slices.Contains(exact, w) {
			score++
		}
	}
	return score
}

func distinct(words []string) []string {
	var out []string
	for _, w := range words {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// Recall searches the viewer's memories, those that answer q best first.
func Recall(ctx context.Context, v Viewer, q Query) ([]models.AgentMemory, int, error) {
	list, err := Visible(ctx, v)
	if err != nil {
		return nil, 0, err
	}
	var out []models.AgentMemory
	for _, m := range rank(list) {
		if q.Matches(m) {
			out = append(out, m)
		}
	}
	if strings.TrimSpace(q.Text) != "" {
		scores := make(map[string]int, len(out))
		for _, m := range out {
			scores[m.ID] = q.score(m)
		}
		slices.SortStableFunc(out, func(a, b models.AgentMemory) int { return scores[b.ID] - scores[a.ID] })
	}
	total := len(out)
	if len(out) > recallMaxItems {
		out = out[:recallMaxItems]
	}
	return out, total, nil
}
