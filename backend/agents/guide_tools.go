package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Who chose the tools of a playbook (Playbook.ToolsSource).
const (
	// GuideToolsAI: the tenant's AI picked them (PromptAgentGuideToolMapper)
	// and picks again when the topic or the agent's tools change. A
	// playbook saved without a source is treated the same way.
	GuideToolsAI = "ai"
	// GuideToolsManual: an administrator picked them; the AI leaves them.
	GuideToolsManual = "manual"
)

// ToolDescriptions returns the description the MCP server gives each tool
// it serves to tier, by name. The API package sets it, since it owns the
// tool definitions; without it the mapping reads tool names only.
var ToolDescriptions func(tenantID, tier string) map[string]string

var guideMapper struct {
	sync.RWMutex
	ask func(tenantID string) AskFunc
}

// RegisterGuideMapper sets how the tenant's AI is asked to map guide topics
// to tools. Without it guides keep the tools they have and none are mapped.
func RegisterGuideMapper(ask func(tenantID string) AskFunc) {
	guideMapper.Lock()
	defer guideMapper.Unlock()
	guideMapper.ask = ask
}

func guideAsk(tenantID string) AskFunc {
	guideMapper.RLock()
	defer guideMapper.RUnlock()
	if guideMapper.ask == nil {
		return nil
	}
	return guideMapper.ask(tenantID)
}

// GuideMapperAsk asks the model the tenant set for the guide tool mapping
// task (AI Engine, per-task models), else the tenant's default model.
func GuideMapperAsk(cfg *config.Config, tenantID string) AskFunc {
	return func(ctx context.Context, systemPrompt, input string) (string, error) {
		resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.PromptAgentGuideToolMapper)
		if err != nil {
			return "", err
		}
		if resolved.Client == nil {
			return "", errGuideMapperOff
		}
		resp, err := resolved.Client.AnalyzeChat(ctx, systemPrompt, input)
		engine.RecordAITask(ctx, tenantID, engine.PromptAgentGuideToolMapper, resolved, resp, err)
		if err != nil {
			return "", err
		}
		return resp.Content, nil
	}
}

var errGuideMapperOff = errors.New("no AI model for the guide tool mapping")

// guideTool is one tool a guide may be attached to, as the mapping reads it.
type guideTool struct{ Name, Description string }

// GuideTopic is what the mapping reads of one guide: its key, its summary
// (a playbook's description, a section rule's title) and its text.
type GuideTopic struct{ Key, Description, Content string }

// noGuideTools are never what a guide is attached to. All but the first work in
// given tasks alone: a chat, which never lists them, would lose the rule on how
// to take an order, or answer a customer, to one of them.
var noGuideTools = []string{ToolReadAgentPlaybook, ToolReadConversations, ToolProposeReply,
	ToolProposeOrder, ToolProposeComplaint, ToolProposeCustomerMessage, ToolSearchWeb}

// agentGuideTools are the tools an agent's playbooks may be attached to:
// the agent's own tools, described as its tier sees them.
func agentGuideTools(tenantID string, a Agent) []guideTool {
	tier := TierPublic
	if a.Audience == AudienceStaff {
		tier = TierPrivate
	}
	descriptions := toolDescriptions(tenantID, tier)
	var out []guideTool
	for _, name := range a.Tools {
		if slices.Contains(noGuideTools, name) || slices.ContainsFunc(out, func(t guideTool) bool { return t.Name == name }) {
			continue
		}
		if _, ok := LookupTool(name); ok {
			out = append(out, guideTool{Name: name, Description: descriptions[name]})
		}
	}
	slices.SortFunc(out, func(a, b guideTool) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// sectionGuideTools are the tools a tenant's section rules may be attached
// to: every tool an agent can be given, but for search_drive and search_law.
// Those rules are the customer agents' too, who never have them.
func sectionGuideTools(tenantID string) []guideTool {
	public, private := toolDescriptions(tenantID, TierPublic), toolDescriptions(tenantID, TierPrivate)
	var out []guideTool
	for _, info := range Catalog() {
		if info.Hidden || info.Name == ToolSearchDrive || info.Name == ToolSearchLaw || slices.Contains(noGuideTools, info.Name) {
			continue
		}
		description := public[info.Name]
		if description == "" {
			description = private[info.Name]
		}
		out = append(out, guideTool{Name: info.Name, Description: description})
	}
	slices.SortFunc(out, func(a, b guideTool) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// toolDescriptions caches ToolDescriptions for a short while: guides are
// checked for a stale mapping on every turn, and some descriptions are
// tenant settings read from the database.
func toolDescriptions(tenantID, tier string) map[string]string {
	describe := ToolDescriptions
	if describe == nil {
		return nil
	}
	key := tenantID + "\x00" + tier
	now := time.Now()
	descriptionCache.Lock()
	if entry, ok := descriptionCache.entries[key]; ok && now.Sub(entry.at) < descriptionCacheTTL {
		descriptionCache.Unlock()
		return entry.descriptions
	}
	descriptionCache.Unlock()
	descriptions := describe(tenantID, tier)
	descriptionCache.Lock()
	if len(descriptionCache.entries) > 1000 {
		descriptionCache.entries = map[string]descriptionEntry{}
	}
	descriptionCache.entries[key] = descriptionEntry{at: now, descriptions: descriptions}
	descriptionCache.Unlock()
	return descriptions
}

const descriptionCacheTTL = 2 * time.Minute

type descriptionEntry struct {
	at           time.Time
	descriptions map[string]string
}

var descriptionCache = struct {
	sync.Mutex
	entries map[string]descriptionEntry
}{entries: map[string]descriptionEntry{}}

// guideMapperVersion changes the fingerprint of every mapping when the way
// topics are mapped changes, so they are mapped again.
const guideMapperVersion = "1"

// guideToolsFingerprint names what a mapping read: the topic and the tools
// with their descriptions. Another value means the mapping is stale.
func guideToolsFingerprint(topic GuideTopic, tools []guideTool) string {
	h := sha256.New()
	for _, part := range []string{guideMapperVersion, strings.TrimSpace(topic.Description), strings.TrimSpace(topic.Content)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	for _, t := range tools {
		h.Write([]byte(t.Name))
		h.Write([]byte{1})
		h.Write([]byte(t.Description))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

const (
	guideMapTimeout = 45 * time.Second
	// guideMapContentRunes is how much of a topic the mapping reads: the
	// start of a guide says what work it is about.
	guideMapContentRunes = 4000
	// guideMapDescriptionRunes bounds each tool description in the prompt.
	guideMapDescriptionRunes = 700
)

// mapGuideTools asks the tenant's AI which of tools each topic is about,
// in one call. Topics the answer leaves out are not in the result; an
// answer with none of them is an error.
func mapGuideTools(ctx context.Context, ask AskFunc, tenantID string, topics []GuideTopic, tools []guideTool) (map[string][]string, error) {
	if len(topics) == 0 {
		return map[string][]string{}, nil
	}
	if len(tools) == 0 {
		out := map[string][]string{}
		for _, topic := range topics {
			out[topic.Key] = []string{}
		}
		return out, nil
	}
	if ask == nil {
		return nil, errGuideMapperOff
	}
	var list strings.Builder
	for _, t := range tools {
		list.WriteString("- ")
		list.WriteString(t.Name)
		if d := clipRunes(oneLine(t.Description), guideMapDescriptionRunes); d != "" {
			list.WriteString(": ")
			list.WriteString(d)
		}
		list.WriteByte('\n')
	}
	p, _ := engine.LookupTaskPrompt(engine.PromptAgentGuideToolMapper)
	prompt := engine.ComposeTaskPrompt(engine.TaskPromptInstructions(tenantID, engine.PromptAgentGuideToolMapper), p.Format,
		map[string]string{"tools": strings.TrimRight(list.String(), "\n")})
	var input strings.Builder
	keys := make([]string, 0, len(topics))
	for _, topic := range topics {
		keys = append(keys, topic.Key)
		fmt.Fprintf(&input, "<chu_de ma=\"%s\">\nMô tả: %s\nNội dung: %s\n</chu_de>\n", topic.Key,
			engine.UntrustedText(topic.Description), engine.UntrustedText(clipRunes(topic.Content, guideMapContentRunes)))
	}
	mapCtx, cancel := context.WithTimeout(ctx, guideMapTimeout)
	defer cancel()
	answer, err := ask(mapCtx, prompt, strings.TrimSpace(input.String()))
	if err != nil {
		return nil, err
	}
	return parseGuideToolMap(answer, keys, tools)
}

// parseGuideToolMap reads the mapping's JSON answer, possibly inside a code
// fence, keeping only the asked topics and tools that are in tools.
func parseGuideToolMap(answer string, keys []string, tools []guideTool) (map[string][]string, error) {
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("guide tool mapping: no JSON in the answer")
	}
	var parsed struct {
		Topics map[string][]string `json:"topics"`
	}
	if err := json.Unmarshal([]byte(answer[start:end+1]), &parsed); err != nil {
		return nil, fmt.Errorf("guide tool mapping: %w", err)
	}
	out := map[string][]string{}
	for _, key := range keys {
		picked, ok := parsed.Topics[key]
		if !ok {
			continue
		}
		kept := []string{}
		for _, name := range picked {
			name = strings.TrimSpace(name)
			if slices.ContainsFunc(tools, func(t guideTool) bool { return t.Name == name }) && !slices.Contains(kept, name) {
				kept = append(kept, name)
			}
		}
		slices.Sort(kept)
		out[key] = kept
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("guide tool mapping: the answer names none of the topics")
	}
	return out, nil
}

// playbookTopic is what the mapping reads of a playbook.
func playbookTopic(key string, book Playbook) GuideTopic {
	return GuideTopic{Key: key, Description: book.Description, Content: book.Content}
}

// staleGuideTopics lists the playbooks the AI should map again: those
// whose tools were not picked by hand and whose fingerprint is not what
// tools give now, in key order, with the fingerprint each would get.
func staleGuideTopics(books map[string]Playbook, tools []guideTool) ([]GuideTopic, map[string]string) {
	var stale []GuideTopic
	fingerprints := map[string]string{}
	for key, book := range books {
		if book.ToolsSource == GuideToolsManual {
			continue
		}
		topic := playbookTopic(key, book)
		fp := guideToolsFingerprint(topic, tools)
		if book.ToolsFingerprint == fp {
			continue
		}
		fingerprints[key] = fp
		stale = append(stale, topic)
	}
	slices.SortFunc(stale, func(a, b GuideTopic) int { return strings.Compare(a.Key, b.Key) })
	return stale, fingerprints
}

// PrepareAgentGuideTools maps, before an agent is saved, the playbooks whose
// tools were not picked by hand and whose mapping is missing or stale (the
// topic or the agent's tools changed). Saving never waits on a failure: the
// playbook keeps what it had, stays in the guide index and is mapped again
// in the background (Plan.Guides).
func PrepareAgentGuideTools(ctx context.Context, tenantID string, a Agent) Agent {
	if len(a.Options.Playbooks) == 0 || !guideMappingEnabled(tenantID) {
		return a
	}
	normal, err := Normalize(a)
	if err != nil {
		return a // the save reports the error
	}
	tools := agentGuideTools(tenantID, normal)
	books := maps.Clone(a.Options.Playbooks)
	a.Options.Playbooks = books
	stale, fingerprints := staleGuideTopics(books, tools)
	if len(stale) == 0 {
		return a
	}
	mapped, err := mapGuideTools(ctx, guideAsk(tenantID), tenantID, stale, tools)
	if err != nil {
		log.Printf("[agents] map guide tools tenant=%s agent=%s: %v", tenantID, a.Key, err)
		return a
	}
	for key, picked := range mapped {
		book := books[key]
		book.Tools, book.ToolsSource, book.ToolsFingerprint = picked, GuideToolsAI, fingerprints[key]
		books[key] = book
	}
	return a
}

// SuggestGuideTools maps the named playbooks of a draft agent with the
// tenant's AI, whatever their current mapping, for the agent editor. Each
// result carries the tools, GuideToolsAI and the fingerprint, so saving
// the draft keeps them without asking again.
func SuggestGuideTools(ctx context.Context, tenantID string, a Agent, keys []string) (map[string]Playbook, error) {
	normal, err := Normalize(a)
	if err != nil {
		return nil, err
	}
	tools := agentGuideTools(tenantID, normal)
	var topics []GuideTopic
	fingerprints := map[string]string{}
	for _, key := range keys {
		book, ok := normal.Options.Playbooks[key]
		if !ok || slices.ContainsFunc(topics, func(t GuideTopic) bool { return t.Key == key }) {
			continue
		}
		topic := playbookTopic(key, book)
		topics = append(topics, topic)
		fingerprints[key] = guideToolsFingerprint(topic, tools)
	}
	if len(topics) == 0 {
		return map[string]Playbook{}, nil
	}
	mapped, err := mapGuideTools(ctx, guideAsk(tenantID), tenantID, topics, tools)
	if err != nil {
		return nil, err
	}
	out := map[string]Playbook{}
	for key, picked := range mapped {
		out[key] = Playbook{Tools: picked, ToolsSource: GuideToolsAI, ToolsFingerprint: fingerprints[key]}
	}
	return out, nil
}

// PrepareSectionRuleTools maps, before a section rule is saved, a rule
// without tools of its own to the tools it is about (AITools). A rule with
// tools, or a task rule, carries no AI mapping. The client never sets one:
// the mapping of previous (the stored rule) is kept while still current,
// and on a failure, so a stale one is mapped again in the background.
func PrepareSectionRuleTools(ctx context.Context, tenantID string, rule, previous engine.TaskPromptRule) engine.TaskPromptRule {
	rule.AITools, rule.AIToolsFingerprint = nil, ""
	if !rule.IsSection() || len(strings.Join(rule.Tools, "")) > 0 {
		return rule
	}
	// A rule the save refuses costs no AI call.
	if strings.TrimSpace(rule.Title) == "" || strings.TrimSpace(rule.Value) == "" || !validSectionRule(strings.TrimSpace(rule.Group), nil) {
		return rule
	}
	if previous.IsSection() && len(previous.Tools) == 0 {
		rule.AITools, rule.AIToolsFingerprint = previous.AITools, previous.AIToolsFingerprint
	}
	if !guideMappingEnabled(tenantID) {
		return rule
	}
	tools := sectionGuideTools(tenantID)
	topic := sectionRuleTopic(rule)
	fp := guideToolsFingerprint(topic, tools)
	if rule.AIToolsFingerprint == fp {
		return rule
	}
	mapped, err := mapGuideTools(ctx, guideAsk(tenantID), tenantID, []GuideTopic{topic}, tools)
	if err != nil {
		log.Printf("[agents] map section rule tools tenant=%s rule=%s: %v", tenantID, rule.ID, err)
		return rule
	}
	if picked, ok := mapped[topic.Key]; ok {
		rule.AITools, rule.AIToolsFingerprint = picked, fp
	}
	return rule
}

func sectionRuleTopic(rule engine.TaskPromptRule) GuideTopic {
	return GuideTopic{Key: "quy-tac", Description: rule.Title, Content: rule.Value}
}

// sectionRuleGuideTools are the tools a section rule is a guide about: the
// administrator's when set (they also decide which agents get the rule),
// else the AI's (which never narrow who gets it).
func sectionRuleGuideTools(rule engine.TaskPromptRule) []string {
	if len(rule.Tools) > 0 {
		return rule.Tools
	}
	return rule.AITools
}

// guideRefresh runs at most one background mapping per agent or tenant at
// a time, and tries each again only after guideRefreshEvery, so a mapping
// that keeps failing costs one AI call per period.
var guideRefresh = &refresher{last: map[string]time.Time{}, running: map[string]bool{}}

const guideRefreshEvery = 10 * time.Minute

type refresher struct {
	mu      sync.Mutex
	last    map[string]time.Time
	running map[string]bool
}

// startGuideRefresh starts run in the background for key unless it ran
// recently or is running. Tests replace it.
var startGuideRefresh = func(key string, run func(context.Context)) bool {
	return guideRefresh.start(key, run)
}

func (r *refresher) start(key string, run func(context.Context)) bool {
	now := time.Now()
	r.mu.Lock()
	if r.running[key] || now.Sub(r.last[key]) < guideRefreshEvery {
		r.mu.Unlock()
		return false
	}
	if len(r.last) > 10000 {
		r.last = map[string]time.Time{}
	}
	r.running[key], r.last[key] = true, now
	r.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			delete(r.running, key)
			r.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		run(ctx)
	}()
	return true
}

func guideMappingEnabled(tenantID string) bool {
	guideMapper.RLock()
	defer guideMapper.RUnlock()
	return guideMapper.ask != nil && tenantID != ""
}

// refreshStaleGuides maps again, in the background, the playbooks of the
// turn's agent and the tenant's section rules whose mapping is stale: a
// tool was added or removed, or its description changed. The turn uses the
// mapping it has.
func (p Plan) refreshStaleGuides(tenantID string, rules []engine.TaskPromptRule) {
	if !guideMappingEnabled(tenantID) {
		return
	}
	a := p.Selection.Agent
	if a.ID != "" && len(a.Options.Playbooks) > 0 {
		if stale, _ := staleGuideTopics(a.Options.Playbooks, agentGuideTools(tenantID, a)); len(stale) > 0 {
			startGuideRefresh("agent:"+a.ID, func(ctx context.Context) {
				if err := RefreshAgentGuideTools(ctx, tenantID, a.ID); err != nil {
					log.Printf("[agents] refresh guide tools tenant=%s agent=%s: %v", tenantID, a.Key, err)
				}
			})
		}
	}
	var tools []guideTool
	for _, rule := range rules {
		if len(rule.Tools) > 0 {
			continue
		}
		if tools == nil {
			tools = sectionGuideTools(tenantID)
		}
		if rule.AIToolsFingerprint != guideToolsFingerprint(sectionRuleTopic(rule), tools) {
			startGuideRefresh("rules:"+tenantID, func(ctx context.Context) {
				if err := RefreshSectionRuleTools(ctx, tenantID); err != nil {
					log.Printf("[agents] refresh section rule tools tenant=%s: %v", tenantID, err)
				}
			})
			return
		}
	}
}

// RefreshAgentGuideTools maps the agent's stale playbooks (see
// PrepareAgentGuideTools) and stores the result. Only the mapping is
// written, and only for a playbook still as it was read: an edit saved in
// the meantime wins.
func RefreshAgentGuideTools(ctx context.Context, tenantID, agentID string) error {
	a, err := GetAgent(ctx, tenantID, agentID)
	if err != nil {
		return err
	}
	tools := agentGuideTools(tenantID, a)
	stale, fingerprints := staleGuideTopics(a.Options.Playbooks, tools)
	if len(stale) == 0 {
		return nil
	}
	mapped, err := mapGuideTools(ctx, guideAsk(tenantID), tenantID, stale, tools)
	if err != nil {
		return err
	}
	d, err := database(ctx)
	if err != nil {
		return err
	}
	return d.Transaction(func(tx *gorm.DB) error {
		var row models.AIAgent
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, agentID).First(&row).Error; err != nil {
			return err
		}
		current := FromModel(row)
		now := agentGuideTools(tenantID, current)
		changed := false
		for key, picked := range mapped {
			book, ok := current.Options.Playbooks[key]
			if !ok || book.ToolsSource == GuideToolsManual || guideToolsFingerprint(playbookTopic(key, book), now) != fingerprints[key] {
				continue
			}
			book.Tools, book.ToolsSource, book.ToolsFingerprint = picked, GuideToolsAI, fingerprints[key]
			current.Options.Playbooks[key] = book
			changed = true
		}
		if !changed {
			return nil
		}
		return tx.Model(&row).Update("options", mustJSON(current.Options)).Error
	})
}

// RefreshSectionRuleTools maps the tenant's section rules without tools of
// their own whose mapping is stale, one AI call per rule.
func RefreshSectionRuleTools(ctx context.Context, tenantID string) error {
	rules, err := engine.SectionRules(ctx, tenantID)
	if err != nil {
		return err
	}
	tools := sectionGuideTools(tenantID)
	ask := guideAsk(tenantID)
	var failed error
	for _, rule := range rules {
		if len(rule.Tools) > 0 {
			continue
		}
		topic := sectionRuleTopic(rule)
		fp := guideToolsFingerprint(topic, tools)
		if rule.AIToolsFingerprint == fp {
			continue
		}
		mapped, err := mapGuideTools(ctx, ask, tenantID, []GuideTopic{topic}, tools)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("rule %s: %w", rule.ID, err))
			continue
		}
		if picked, ok := mapped[topic.Key]; ok {
			if _, err := engine.SetSectionRuleAITools(ctx, tenantID, rule, picked, fp); err != nil {
				failed = errors.Join(failed, fmt.Errorf("rule %s: %w", rule.ID, err))
			}
		}
	}
	return failed
}
