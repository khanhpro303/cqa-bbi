package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// LangflowResult reads a runtime's answer as the Langflow result the rest of
// a turn (reply parsing, cost logs) works with.
func (r RunResult) LangflowResult() engine.LangflowResult {
	return engine.LangflowResult{
		Text: r.Text, Provider: r.Usage.Provider, Model: r.Usage.Model, SePayReportPNG: r.SePayReportPNG,
		InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens,
		HasUsage: r.Usage.HasUsage, ReportedCostUSD: r.Usage.ReportedCostUSD,
	}
}

// NativeTurn runs a turn on an agent runtime (the native runtime) where the
// caller would run a Langflow flow: it is an engine.FlowRunner, so the
// caller composes the prompt, signs the tokens and reads the answer as it
// does for Langflow. The Langflow address, key and flow are ignored.
//
// Langflow keeps each session's conversation in the flow's memory; a native
// agent keeps none, so NativeTurn keeps it: the customer's messages and the
// agent's answers, per session (the Langflow session id the caller passes),
// in Redis (see transcript limits). Callers that read the chat elsewhere
// (the Zalo OA worker reads chat memory) set History instead.
type NativeTurn struct {
	Runtime Runtime
	Agent   Agent
	// Tier is the sender's security tier ("public" | "private").
	Tier string
	// UserText is what the sender wrote, kept in the session transcript in
	// place of the composed input (which carries the turn's guides). Empty
	// keeps the input.
	UserText string
	// MessageID is the sender's message id: a retried turn replaces its
	// own transcript entry instead of adding another.
	MessageID string
	// History, when set, is the conversation the agent reads; the session
	// transcript is then neither read nor written.
	History []chatmemory.RecentTurn
	// Forget leaves this turn out of the session transcript: an Internbot
	// draft goes to the supervisor group, not to the customer.
	Forget bool
	// Deadline bounds the turn (zero: the runtime's default and ctx's).
	Deadline time.Time
}

var _ engine.FlowRunner = NativeTurn{}

// RunsWithoutLangflow: a native turn needs no Langflow flow.
func (NativeTurn) RunsWithoutLangflow() bool { return true }

// RunFlowWithCustomerUsage runs the turn on the agent's runtime with the
// caller's prompt, tokens and session; the cost is logged where ctx asks for
// flow runs to be logged (engine.WithLangflowUsageLog).
func (n NativeTurn) RunFlowWithCustomerUsage(ctx context.Context, sessionID, zaloUserID, message, _, _, _, customerCode, permissionToken, agentToken, systemPrompt string) (engine.LangflowResult, error) {
	history := n.History
	remember := history == nil && !n.Forget
	key := transcriptKey(n.Agent.TenantID, sessionID)
	if history == nil {
		history = readTranscript(ctx, key, n.MessageID)
	}
	res, err := n.Runtime.Run(ctx, RunInput{
		Agent: n.Agent, Tier: n.Tier, SessionID: sessionID, SenderID: zaloUserID,
		Input: message, SystemPrompt: systemPrompt, History: history,
		PermissionToken: permissionToken, AgentToken: agentToken, CustomerCode: customerCode,
		Deadline: n.Deadline,
	})
	out := res.LangflowResult()
	if err != nil {
		return out, err
	}
	engine.RecordTurnUsage(ctx, n.Agent.Key, systemPrompt+"\n"+message, out)
	if remember {
		user := strings.TrimSpace(n.UserText)
		if user == "" {
			user = message
		}
		writeTranscript(context.WithoutCancel(ctx), key, transcriptEntry{ID: n.MessageID, User: user, Bot: res.Text})
	}
	return out, nil
}

// Transcript limits: about what a Langflow memory component reads back,
// and what chatmemory.ConversationTurns gives the OA worker.
const (
	transcriptPairs    = 10
	transcriptTurnRune = 1200
	transcriptMaxRunes = 10000
	transcriptTTL      = 24 * time.Hour
	transcriptTimeout  = time.Second
)

// transcriptEntry is one exchange: the sender's message and the answer.
type transcriptEntry struct {
	ID   string `json:"id,omitempty"`
	User string `json:"u"`
	Bot  string `json:"b"`
}

func transcriptKey(tenantID, sessionID string) string {
	if tenantID == "" || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(tenantID + "\x00" + sessionID))
	return "agents:native_transcript:" + hex.EncodeToString(sum[:])
}

// readTranscript returns the session's earlier exchanges, oldest first,
// without currentID's own (a retried turn).
func readTranscript(ctx context.Context, key, currentID string) []chatmemory.RecentTurn {
	if key == "" || db.RedisClient == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, transcriptTimeout)
	defer cancel()
	raw, err := db.RedisClient.LRange(ctx, key, -transcriptPairs, -1).Result()
	if err != nil {
		log.Printf("[agents/native] read transcript: %v", err)
		return nil
	}
	var entries []transcriptEntry
	for _, item := range raw {
		var e transcriptEntry
		if json.Unmarshal([]byte(item), &e) != nil || (currentID != "" && e.ID == currentID) {
			continue
		}
		entries = append(entries, e)
	}
	// Newest first until the budget is spent, then back in order.
	var turns []chatmemory.RecentTurn
	total := 0
	for i := len(entries) - 1; i >= 0; i-- {
		pair := []chatmemory.RecentTurn{
			{Speaker: "Khách", Text: clipRunes(entries[i].User, transcriptTurnRune)},
			{Speaker: "Bot", Text: clipRunes(entries[i].Bot, transcriptTurnRune)},
		}
		size := len([]rune(pair[0].Text)) + len([]rune(pair[1].Text))
		if total+size > transcriptMaxRunes {
			break
		}
		total += size
		turns = append(pair, turns...)
	}
	return turns
}

func writeTranscript(ctx context.Context, key string, e transcriptEntry) {
	e.User, e.Bot = strings.TrimSpace(e.User), strings.TrimSpace(e.Bot)
	if key == "" || db.RedisClient == nil || e.User == "" || e.Bot == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, transcriptTimeout)
	defer cancel()
	item, _ := json.Marshal(e)
	if e.ID != "" {
		if last, err := db.RedisClient.LIndex(ctx, key, -1).Result(); err == nil {
			var prev transcriptEntry
			if json.Unmarshal([]byte(last), &prev) == nil && prev.ID == e.ID {
				db.RedisClient.LSet(ctx, key, -1, item)
				db.RedisClient.Expire(ctx, key, transcriptTTL)
				return
			}
		}
	}
	pipe := db.RedisClient.TxPipeline()
	pipe.RPush(ctx, key, item)
	pipe.LTrim(ctx, key, -transcriptPairs, -1)
	pipe.Expire(ctx, key, transcriptTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("[agents/native] write transcript: %v", err)
	}
}

func clipRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
