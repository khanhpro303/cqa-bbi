package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// externalAccess is the workspace permission that lets a person's outside AI
// read that workspace: the one that opens the "Kết nối MCP" page.
const externalAccess = models.PermSettings + ":r"

// caller is the person a tool runs for, in one workspace. Tools get nothing
// else about the request.
type caller struct {
	UserID, TenantID, Role, Permissions string
	// reach is what of the chats it reads; the zero one is all of them.
	reach db.Reach
}

// can reports whether the caller holds a grant such as "messages:r".
// "jobs:r|logs:r" asks for any one of them.
func (by caller) can(grant string) bool {
	for one := range strings.SplitSeq(grant, "|") {
		resource, action, _ := strings.Cut(one, ":")
		if middleware.HasPermission(by.Role, by.Permissions, resource, action) {
			return true
		}
	}
	return false
}

// tool is one thing an outside AI can do. Every tool only reads: the AI also
// reads text written by customers, and nobody confirms what it does here.
type tool struct {
	name, title, description string
	params                   []param
	required                 []string
	// needs are the grants the web asks for the same data; all must hold.
	needs []string
	// anyWorkspace: the tool takes no tenant_id.
	anyWorkspace bool
	// page is where the app shows the same, after the company in its address.
	page string
	// customers: what customers wrote is in the answer, or told from it.
	customers bool
	// run returns fields picked one by one, never a database model: those
	// hold keys, provider payloads and recipients.
	run func(ctx context.Context, by caller, args arguments) (any, error)
}

type param struct{ name, kind, description string }

// refusal is an error the AI can act on. Any other error is only logged.
type refusal string

func (r refusal) Error() string { return string(r) }

func handleToolsList() interface{} {
	list := make([]gin.H, 0, len(tools))
	for _, t := range tools {
		properties, required := gin.H{}, []string{}
		if !t.anyWorkspace {
			properties["tenant_id"] = gin.H{"type": "string", "description": "Company id from cqa_list_tenants"}
			required = append(required, "tenant_id")
		}
		for _, p := range t.params {
			properties[p.name] = gin.H{"type": p.kind, "description": p.description}
		}
		list = append(list, gin.H{
			"name": t.name, "title": t.title, "description": t.description,
			"inputSchema": gin.H{"type": "object", "properties": properties, "required": append(required, t.required...)},
			"annotations": gin.H{"title": t.title, "readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
		})
	}
	return gin.H{"tools": list}
}

func findTool(name string) (tool, bool) {
	for _, t := range tools {
		if t.name == name {
			return t, true
		}
	}
	return tool{}, false
}

func handleToolsCall(c *gin.Context, raw json.RawMessage) (interface{}, *RPCError) {
	var call struct {
		Name      string    `json:"name"`
		Arguments arguments `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &call); err != nil {
		return nil, &RPCError{Code: -32602, Message: "Invalid params"}
	}
	t, ok := findTool(call.Name)
	if !ok {
		return nil, &RPCError{Code: -32602, Message: "Unknown tool: " + call.Name}
	}

	started := time.Now()
	by := caller{UserID: middleware.GetUserID(c), TenantID: call.Arguments.text("tenant_id")}
	out, err := runTool(c.Request.Context(), t, by, call.Arguments)
	status, refused := explain(t.name, err)
	log.Printf("[mcp] tool=%s user=%s connection=%s tenant=%q status=%s ms=%d",
		t.name, by.UserID, c.GetString("mcp_connection"), by.TenantID, status, time.Since(started).Milliseconds())
	if err != nil {
		return toolText(string(refused), true), nil
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, &RPCError{Code: -32603, Message: "Internal error"}
	}
	return toolText(string(encoded), false), nil
}

// explain turns an error of a tool into a status for the log and a text the
// AI can act on; any error but a refusal is only logged.
func explain(name string, err error) (status string, refused refusal) {
	var stopped *mysqldriver.MySQLError
	switch {
	case err == nil:
		return "ok", ""
	case errors.As(err, &refused):
		return "refused", refused
	case errors.As(err, &stopped) && stopped.Number == 3024: // MAX_EXECUTION_TIME
		return "too_slow", "This took too long. Ask for a shorter period."
	}
	log.Printf("[mcp] tool=%s: %v", name, err)
	return "failed", "The data could not be read right now. Try again later."
}

func toolText(text string, failed bool) gin.H {
	return gin.H{"content": []gin.H{{"type": "text", "text": text}}, "isError": failed}
}

// running bounds the tools at work: AI apps ask for many at once, on the
// database the chatbots answer from.
var running = make(chan struct{}, 4)

// runTool checks what the caller may read, as stored now, then runs the tool.
func runTool(ctx context.Context, t tool, by caller, args arguments) (any, error) {
	return runToolIn(ctx, running, externalAccess, t, by, args)
}

// runToolIn runs t in one of slots. entry is the grant that opens this way in,
// asked for besides what the tool needs; "" asks for nothing more.
func runToolIn(ctx context.Context, slots chan struct{}, entry string, t tool, by caller, args arguments) (any, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-time.After(5 * time.Second):
		return nil, refusal("too many requests are running, try again in a few seconds")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if t.anyWorkspace {
		return t.run(ctx, by, args)
	}
	if by.TenantID == "" {
		return nil, refusal("tenant_id is required")
	}
	var membership models.UserTenant
	found := db.DB.WithContext(ctx).Where("user_id = ? AND tenant_id = ?", by.UserID, by.TenantID).Limit(1).Find(&membership)
	if found.Error != nil {
		return nil, found.Error
	}
	if found.RowsAffected == 0 {
		return nil, refusal("access denied: you don't have access to this tenant")
	}
	by.Role, by.Permissions = membership.Role, membership.Permissions
	grants := t.needs
	if entry != "" {
		grants = append([]string{entry}, t.needs...)
	}
	for _, grant := range grants {
		if !by.can(grant) {
			return nil, refusal("access denied: missing permission " + grant)
		}
	}
	return t.run(ctx, by, args)
}

type workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// openWorkspaces are the companies a person's outside AI may read.
func openWorkspaces(ctx context.Context, userID string) ([]workspace, error) {
	var rows []struct {
		Workspace         workspace `gorm:"embedded"`
		Role, Permissions string
	}
	if err := db.DB.WithContext(ctx).Model(&models.UserTenant{}).
		Select("tenants.id, tenants.name, tenants.slug, user_tenants.role, user_tenants.permissions").
		Joins("JOIN tenants ON tenants.id = user_tenants.tenant_id").
		Where("user_tenants.user_id = ?", userID).Order("tenants.name").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := []workspace{}
	for _, row := range rows {
		if (caller{Role: row.Role, Permissions: row.Permissions}).can(externalAccess) {
			out = append(out, row.Workspace)
		}
	}
	return out, nil
}

// arguments are the tool's arguments as sent. Some clients send every value as text.
type arguments map[string]any

func (a arguments) text(name string) string {
	s, _ := a[name].(string)
	return strings.TrimSpace(s)
}

func (a arguments) flag(name string) bool {
	switch v := a[name].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}

// number is between 1 and highest; missing or unreadable gives def.
func (a arguments) number(name string, def, highest int) int {
	n := 0
	switch v := a[name].(type) {
	case float64:
		n = int(math.Min(v, float64(highest)))
	case string:
		n, _ = strconv.Atoi(strings.TrimSpace(v))
	}
	if n < 1 {
		return def
	}
	return min(n, highest)
}

// since reads a day (Vietnam time) or a full RFC 3339 time; missing is the zero time.
func (a arguments) since() (time.Time, error) {
	v := a.text("since")
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.ParseInLocation(time.DateOnly, v, pkg.VNLocation); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, refusal("since must be a date such as 2026-01-31, or an RFC 3339 time")
}

// oneOf returns the argument, or def when missing, if it is one of allowed.
func (a arguments) oneOf(name, def string, allowed ...string) (string, error) {
	v := a.text(name)
	if v == "" {
		return def, nil
	}
	for _, one := range append(allowed, def) {
		if v == one {
			return v, nil
		}
	}
	return "", refusal(fmt.Sprintf("%s must be one of: %s", name, strings.Join(allowed, ", ")))
}

// containing makes text literal for LIKE ? ESCAPE '!'.
func containing(text string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(text) + "%"
}

// clip keeps an answer within what AI apps accept.
func clip(text string, runes int) string {
	if utf8.RuneCountInString(text) <= runes {
		return text
	}
	return string([]rune(text)[:runes]) + "…"
}

// quote is text people typed: clipped, and without the passwords and codes
// they sometimes send, as for the app's own AI.
func quote(text string, runes int) string {
	return clip(engine.RedactPersonalZaloSecrets(text), runes)
}

// inVN shows times as the app's screens do.
func inVN(times ...*time.Time) {
	for _, t := range times {
		if t != nil {
			*t = pkg.ToVN(*t)
		}
	}
}

// firstPage cuts the one row read past the limit and says whether there are
// more. Lists of big tables sort by time and id both descending: MySQL then
// reads the page from the index instead of sorting all of the company's rows.
func firstPage[T any](rows []T, limit int) ([]T, bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}
