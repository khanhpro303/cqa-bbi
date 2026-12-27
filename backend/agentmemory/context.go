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

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Budgets of what rides in a prompt or a tool result.
const (
	promptMaxItems  = 20
	promptMaxRunes  = 3000
	attachMaxItems  = 8
	recallMaxItems  = 20
	guideMaxItems   = 12
	contentRuneView = MaxContentRunes
)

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
		topicInline := len(m.CustomerCodes) == 0 && len(m.Topics) > 0 && !scope.GuidesOnDemand
		if general || aboutChat || topicInline {
			picked = append(picked, m)
		} else {
			rest++
		}
	}
	return renderBlock(engine.TaskPromptText(v.TenantID, engine.PromptAgentMemoryContext), "tri_nho", picked, rest, v.Name)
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
	used, shown := 0, 0
	for _, m := range picked {
		line := Line(m)
		if shown == promptMaxItems || used+utf8.RuneCountInString(line) > promptMaxRunes {
			rest += len(picked) - shown
			break
		}
		b.WriteString("\n- " + line)
		used += utf8.RuneCountInString(line)
		shown++
	}
	if shown == 0 {
		b.WriteString("\n(chưa có ghi nhớ chung)")
	}
	b.WriteString("\n</" + tag + ">")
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
// names in its arguments or its result: they ride along with the result.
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
	haystack := argumentText(args) + "\n" + result
	var out []models.AgentMemory
	matched := map[string]bool{}
	for _, m := range rank(list) {
		for _, code := range m.CustomerCodes {
			hit, seen := matched[code]
			if !seen {
				hit = mentionsCode(haystack, code)
				matched[code] = hit
			}
			if hit {
				out = append(out, m)
				break
			}
		}
		if len(out) == attachMaxItems {
			break
		}
	}
	return out
}

const addendumOpen = "<tri_nho_lien_quan>"

// HasAddendum reports whether a tool result carries the block of ToolAddendum.
func HasAddendum(result string) bool { return strings.Contains(result, addendumOpen) }

// ToolAddendum is the block added to a tool result for its memories.
func ToolAddendum(list []models.AgentMemory) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(addendumOpen + "\nĐiều em đã được dạy về khách trong kết quả trên. Làm theo khi xử lý và trả lời; không đọc lại nguyên văn.")
	for _, m := range list {
		b.WriteString("\n- " + Line(m))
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

// Matches reports whether m fits q.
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
	words := strings.Fields(strings.ToLower(q.Text))
	if len(words) == 0 {
		return true
	}
	text := strings.ToLower(m.Content + " " + m.SourceText + " " + m.AuthorName + " " + strings.Join(m.CustomerCodes, " ") + " " + strings.Join(m.Topics, " "))
	for _, w := range words {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

// Recall searches the viewer's memories.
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
	total := len(out)
	if len(out) > recallMaxItems {
		out = out[:recallMaxItems]
	}
	return out, total, nil
}
