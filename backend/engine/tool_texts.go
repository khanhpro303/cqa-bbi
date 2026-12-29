package engine

import (
	"context"
	"log"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// What a bot reads about its MCP tools (when to call one, how to answer from
// it) is a TaskPrompt of kind TaskKindTool, so a company words it on the AI
// Engine page like every other prompt. The code keeps only what it acts on:
// argument values, result fields, limits and safety rules. Each stands in the
// text as a {name} placeholder whose Example is the exact wording the bot
// reads, so an edit can move it but never make the description promise
// something the tool does not do.

// TaskKindTool marks a TaskPrompt that words an MCP tool for the bot.
const TaskKindTool = "tool"

// toolPromptPrefix starts the key of every TaskKindTool prompt, so one query
// reads all the edits a tool list needs.
const toolPromptPrefix = "tool_"

// GroupBotTools is the AI Engine section of the tool texts.
const GroupBotTools = "bot_tools"

// toolText declares a tool text. text is what the company edits; fixed are
// the parts the code owns.
func toolText(key, tool, title, description, text string, fixed ...TaskPlaceholder) TaskPrompt {
	p := TaskPrompt{
		Key: key, Group: GroupBotTools, Kind: TaskKindTool, Title: title, Description: description,
		Instructions: text, Placeholders: fixed, DescribesTools: strings.Fields(tool),
	}
	for _, f := range fixed {
		p.Required = append(p.Required, f.token())
	}
	return p
}

// fixedText is a part of a tool text the code owns: about says what it is on
// the AI Engine page, text is what the bot reads.
func fixedText(name, about, text string) TaskPlaceholder {
	return TaskPlaceholder{Name: name, Description: about, Example: text}
}

func (h TaskPlaceholder) token() string { return "{" + h.Name + "}" }

// toolRuleSlot is where a tool text stands in the Format of another prompt.
func toolRuleSlot(key string) string { return "{{" + key + "}}" }

// toolRuleSlots finds them.
var toolRuleSlots = regexp.MustCompile(`\{\{(` + toolPromptPrefix + `\w+)\}\}`)

// ToolRules are the tool texts that stand in the fixed part of p. The AI
// Engine page fills them in the same way and leads to them.
func (p TaskPrompt) ToolRules() []string {
	var keys []string
	for _, slot := range toolRuleSlots.FindAllStringSubmatch(p.Format, -1) {
		keys = append(keys, slot[1])
	}
	return keys
}

// readToolRules reads the company's edits when p holds tool texts.
func (p TaskPrompt) readToolRules(ctx context.Context, tenantID string) (ToolTexts, error) {
	if len(p.ToolRules()) == 0 {
		return nil, nil
	}
	return readToolTexts(ctx, tenantID)
}

// withToolRules adds the tool texts that stand in the fixed part of p to the
// values that fill it. All go in together, so a company's words are never read
// as a template.
func (t ToolTexts) withToolRules(p TaskPrompt, vars map[string]string) map[string]string {
	keys := p.ToolRules()
	if len(keys) == 0 {
		return vars
	}
	out := maps.Clone(vars)
	if out == nil {
		out = map[string]string{}
	}
	for _, key := range keys {
		out[key] = t.Text(key, nil)
	}
	return out
}

// ToolTexts is a company's edits of the tool texts, by prompt key. The zero
// value reads every default.
type ToolTexts map[string]string

// ToolTextKey is the key of a tool that has one text of its own name.
func ToolTextKey(tool string) string { return toolPromptPrefix + tool }

// LoadToolTexts reads every tool text the company edited. A failed read serves
// the defaults, as TaskPromptInstructions does.
func LoadToolTexts(ctx context.Context, tenantID string) ToolTexts {
	texts, err := readToolTexts(ctx, tenantID)
	if err != nil {
		log.Printf("[task-prompts] tool texts tenant=%s: %v; using the defaults", tenantID, err)
	}
	return texts
}

// toolTextsFor is LoadToolTexts for the company of a signed turn.
func toolTextsFor(permissions *GroupPermissionContext) ToolTexts {
	if permissions == nil {
		return nil
	}
	return LoadToolTexts(context.Background(), permissions.TenantID)
}

// readToolTexts reads them all in one query: a tool list needs dozens.
func readToolTexts(ctx context.Context, tenantID string) (ToolTexts, error) {
	if tenantID == "" || db.DB == nil {
		return nil, nil
	}
	var settings []models.AppSetting
	err := db.DB.WithContext(ctx).Select("id", "setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key LIKE ? ESCAPE '!'", tenantID, "ai!_prompt!_tool!_%").Find(&settings).Error
	if err != nil {
		return nil, err
	}
	texts := make(ToolTexts, len(settings))
	for _, s := range settings {
		if text := strings.TrimSpace(s.ValuePlain); text != "" {
			texts[strings.TrimPrefix(s.SettingKey, TaskPrompt{}.SettingKey())] = text
		}
	}
	return texts, nil
}

// Text is what the bot reads for the tool text key: the company's edit or the
// default, with the code's parts filled in. fill replaces the wording of a
// part that depends on the turn (a limit, a list the person may see).
func (t ToolTexts) Text(key string, fill map[string]string) string {
	p, ok := toolPrompts[key]
	if !ok {
		return ""
	}
	text := p.Instructions
	if edit := t[key]; edit != "" {
		text = edit
	}
	return p.fillToolText(text, fill)
}

// DefaultToolText is Text without a company's edits.
func DefaultToolText(key string, fill map[string]string) string {
	return ToolTexts(nil).Text(key, fill)
}

// TenantToolText is Text for one key, for a prompt that carries a single tool
// text. A tool list loads its texts once with LoadToolTexts.
func TenantToolText(ctx context.Context, tenantID, key string, fill map[string]string) string {
	return LoadToolTexts(ctx, tenantID).Text(key, fill)
}

// ToolWords is how one tool's description reads with a company's edits. A tool
// keeps it beside its default description, so a list worded for a company says
// the same thing in the same order.
type ToolWords func(ToolTexts) string

// ToolTextWords words a tool with one tool text.
func ToolTextWords(key string, fill map[string]string) ToolWords {
	return func(t ToolTexts) string { return t.Text(key, fill) }
}

// IncomingStockGuide is what a bot that may look incoming stock up reads about
// it, in the tool's description and in the prompt of the turn.
func IncomingStockGuide(t ToolTexts) string { return t.Text(PromptToolIncomingStock, nil) }

// fillToolText puts the code's parts into text. A part an edit does not hold
// (the code gained it after the edit was saved) is added at the end, after
// what it is about: the bot must still learn how the tool works today. The AI
// Engine page shows the same in its preview (TaskPromptsCard.vue).
func (p TaskPrompt) fillToolText(text string, fill map[string]string) string {
	pairs := make([]string, 0, len(p.Placeholders)*2)
	var missing []string
	for _, h := range p.Placeholders {
		value, ok := fill[h.Name]
		if !ok {
			value = h.Example
		}
		if !strings.Contains(text, h.token()) {
			if value != "" {
				missing = append(missing, h.Description+": "+value)
			}
			continue
		}
		pairs = append(pairs, h.token(), value)
	}
	return strings.Join(slices.Concat([]string{strings.NewReplacer(pairs...).Replace(text)}, missing), "\n")
}

// toolPrompts indexes the tool texts: a tool list reads dozens of them.
var toolPrompts = func() map[string]TaskPrompt {
	out := map[string]TaskPrompt{}
	for _, p := range taskPrompts {
		if p.Kind == TaskKindTool {
			out[p.Key] = p
		}
	}
	return out
}()
