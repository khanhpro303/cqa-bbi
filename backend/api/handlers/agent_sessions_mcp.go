package handlers

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/engine"
)

// mcpSessionCall records one ERP MCP tool call in the agent session of the
// turn that made it. Native and Langflow agents both reach this server
// with the turn's signed permission token, so every agent's tool calls are
// recorded here, once, in the same shape.
type mcpSessionCall struct {
	run     *agentsession.Run
	tool    string
	args    map[string]json.RawMessage
	started time.Time
}

// startMCPSessionCall joins the call to its turn's run and makes the run the
// context of the work the tool does, so work it records (a complaint, an
// internal work item) links to the run. Calls without a verified turn
// (discovery, expired tokens) belong to no run.
func startMCPSessionCall(c *gin.Context, tenantID, agentType, permissionToken string, p *engine.GroupPermissionContext, name string, args map[string]json.RawMessage, started time.Time) *mcpSessionCall {
	ctx := c.Request.Context()
	if p == nil || p.TenantID != tenantID || p.SePayLangflowTurnID != "" || agentsession.RecordingSuppressed(ctx) {
		return nil
	}
	run := agentsession.FromContext(ctx) // a native turn served in-process
	if run == nil {
		run = agentsession.Attach(tenantID, agentsession.TokenKey(permissionToken),
			engine.PermissionRunMeta(p, agentsession.Meta{Tier: agentType}))
	}
	if run == nil {
		return nil
	}
	c.Request = c.Request.WithContext(agentsession.WithRun(ctx, run))
	return &mcpSessionCall{run: run, tool: name, args: args, started: started}
}

func (s *mcpSessionCall) done(status string, result gin.H) {
	if s == nil {
		return
	}
	text, failed := mcpResultText(result)
	switch {
	case status == "blocked":
	case failed:
		status = agentsession.StatusError
	default:
		status = agentsession.StatusOK
	}
	code := ""
	if status != agentsession.StatusOK {
		code = mcpRefusalCode(text)
	}
	s.record(status, code, text)
	if status == agentsession.StatusOK {
		// A tool that made a report or a sheet names it in its result.
		s.run.RecordArtifact(s.tool, text)
	}
}

func (s *mcpSessionCall) failed(message string) {
	if s == nil {
		return
	}
	s.record(agentsession.StatusError, "invalid_request", message)
}

func (s *mcpSessionCall) record(status, name, output string) {
	var input any
	if args := agents.LoggedToolArgs(s.tool, s.args); len(args) > 0 {
		input = args
	}
	if agents.IsSecondBrainTool(s.tool) || (status == agentsession.StatusOK && !agents.ToolResultShareable(s.tool)) {
		output = "" // staff-only data stays where it was asked for
	}
	s.run.Event(agentsession.Event{
		Kind: agentsession.KindTool, Tool: s.tool, Name: name, Status: status,
		Duration: time.Since(s.started), Input: input, Output: output,
	})
}

// mcpResultText is the text a tool answered and whether it is an error.
func mcpResultText(result gin.H) (string, bool) {
	failed, _ := result["isError"].(bool)
	var parts []string
	add := func(item map[string]any) {
		if text, ok := item["text"].(string); ok && strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	switch content := result["content"].(type) {
	case []gin.H:
		for _, item := range content {
			add(item)
		}
	case []map[string]any:
		for _, item := range content {
			add(item)
		}
	case []any:
		for _, item := range content {
			if m, ok := item.(map[string]any); ok {
				add(m)
			} else if m, ok := item.(gin.H); ok {
				add(m)
			}
		}
	}
	return strings.Join(parts, "\n"), failed
}

// mcpRefusalCode is the error code of a tool's JSON error answer.
func mcpRefusalCode(text string) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &body) != nil {
		return ""
	}
	return body.Error
}
