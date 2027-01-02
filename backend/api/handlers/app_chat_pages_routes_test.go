package handlers_test

import (
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
)

func init() {
	handlers.AppRoutes = func(cfg *config.Config) http.Handler { return api.SetupRouter(cfg) }
}

func appRoutes(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	middleware.SetJWTSecret("test-secret-for-the-pages-of-the-app-chat")
	return api.SetupRouter(&config.Config{RateLimitPerIP: 500})
}

// appPageNotHere are the writing routes of a workspace that the in-app chat
// does not press, and why. A route is "METHOD path", either may hold *.
var appPageNotHere = []struct {
	why    string
	routes []string
}{
	{"the chat has a tool of its own for it", []string{
		"* /internal-work/:caseId", "* /managed-internal-work*", "* /agent-memories*", "POST /agent-tasks", "POST /agent-tasks/:taskId/*",
		"POST /my-assistants", "PUT /my-assistants/:assistantId", "PUT /dropship/shipments/:id/identity", "PATCH /dropship/shipments/:id/identity"}},
	{"a note drafted on Zalo is agreed to by whoever reads it on its own card", []string{"POST /second-brain/drafts/:draftId/*"}},
	{"it is the chat itself", []string{"* /app-chat/*"}},
	{"keys, passwords, sign-ins and connections: a secret never goes through a model", []string{
		"* /ai-agents/sepay*", "* /facebook/connect*", "POST /channels", "POST /channels/:channelId/reauth", "* /channels/:channelId/personal-zalo-gateway/*",
		"POST /cloudify-orders/webhook-secret", "* /dropship/connections/*", "* /knowledge/drive*", "* /knowledge/firecrawl*", "* /knowledge/parser*",
		"* /pancake-labels/:channelId/token", "* /pancake-labels/connection", "PUT /settings", "* /settings/ai", "* /settings/ai/*", "* /settings/ai-engines*", "* /settings/erp*",
		"* /settings/kiotviet*", "* /settings/password", "* /settings/sepay", "* /settings/sepay/secret", "* /settings/notification-routes", "PUT /settings/notification-routes/:routeId"}},
	{"who may do what, and who is who: people decide it on the page", []string{
		"PUT ", "* /users/*", "* /zalo-whitelist*", "* /channels/:channelId/account-owners", "* /channels/:channelId/internal-work-assignees",
		"* /channels/:channelId/personal-zalo/identity-links*", "* /channels/:channelId/sales-assignment-session", "* /crm/groups/:id/erp/*", "* /crm/groups/management*"}},
	{"it cannot be taken back, or clears much at once", []string{
		"DELETE ", "DELETE /activity-logs", "* /agent-sessions*", "DELETE /agent-tasks/:taskId", "DELETE /channels/:channelId", "DELETE /channels/:channelId/conversations",
		"* /chat-memory/*", "DELETE /crm/groups/:id", "POST /crm/groups/:id/clear-session", "DELETE /demo/reset", "DELETE /jobs/:jobId/*", "DELETE /knowledge/:docId",
		"DELETE /notification-logs", "DELETE /settings/sepay/transactions/:txId", "* /erp/*/import", "* /knowledge/import-astra"}},
	{"files and pictures are sent on the page", []string{
		"POST /crm/campaigns/upload", "POST /crm/order-tracking/:id/evidence", "* /knowledge/:docId/images*", "POST /knowledge/upload", "* /product-advisory*", "* /banners*"}},
	{"a test, a preview or a search of its page", []string{
		"POST /ai-agents/*", "POST /channels/:channelId/test", "POST /cloudify-orders/debt-hold/test", "POST /cloudify-orders/vietqr-preview", "* /crm/campaigns/offer/*", "POST /erp/query",
		"POST /jobs/:jobId/customer-debt/reminder/preview", "POST /jobs/:jobId/ops-report", "POST /jobs/:jobId/sepay/test", "POST /jobs/:jobId/test-run",
		"POST /jobs/reconciliation-send/*", "POST /knowledge/chat-preview", "POST /knowledge/search", "POST /recommendations/test", "* /sales-console/*", "POST /sales-missions/lot-check",
		"POST /service-quality/product-groups", "POST /settings/notification-routes/:routeId/test", "POST /test-output", "POST /dropship/quotes/:provider"}},
	{"a form of many steps, or one whose choices need the page to be seen", []string{
		"* /ai-agents", "* /ai-agents/:agentId", "* /ai-teams", "* /ai-teams/:teamId", "POST /jobs", "POST /jobs/product-grouping", "PUT /jobs/:jobId/product-grouping-prompt",
		"POST /jobs/:jobId/reanalyse-stale", "POST /jobs/:jobId/customer-debt/reminder/send", "POST /jobs/:jobId/sepay/deliveries/:deliveryId/resend",
		"POST /jobs/:jobId/sepay/transactions/:txId/notify", "POST /sales-missions", "PUT /sales-missions/:missionId", "POST /sales-missions/:missionId/opening",
		"POST /crm/groups", "PUT /crm/groups/:id/bot", "* /crm/groups/:id/*-invite", "POST /crm/groups/:id/invite-customer", "* /crm/groups/personal-zalo-*", "PUT /crm/customers/:id/kiotviet",
		"POST /crm/customers/:id/ai-analysis", "POST /knowledge/:docId/summary", "POST /dropship/shipments", "POST /dropship/shipments/:id/accounting/refresh",
		"POST /dropship/shipments/:id/paid", "* /messenger-labels/*", "* /pancake-labels/:channelId/*"}},
	{"the words of a schedule must be the member's own (agents.NoteOwnLinks)", []string{"POST /my-assistants/schedules", "POST /my-assistants/chats/:chatId/confirm"}},
	{"the settings of the whole company", []string{
		"PUT /agent-tasks/limits", "PUT /cloudify-orders", "PUT /cloudify-orders/debt-hold", "PUT /crm/promotions/config", "PUT /dropship/accounting", "PUT /erp/*/exclusions",
		"* /recommendations/job", "* /recommendations/s*", "PUT /service-quality/policy", "* /settings/ai-agents*", "* /settings/ai-prompt*", "PUT /settings/analysis", "PUT /settings/chat-intake",
		"PUT /settings/delivery-geography", "PUT /settings/general", "PUT /settings/work-calendar",
		"PUT /settings/work-deadlines", "PUT /work-suggestion-settings"}},
	{"how far the member has read is theirs to say", []string{"POST /conversations/:conversationId/read"}},
	{"where a card or a list stands on a board", []string{"* /customer-cases/board/*", "* /internal-work-board/*"}},
}

// like reports whether route fits pattern, whose * stands for anything.
func like(pattern, route string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == route
	}
	if !strings.HasPrefix(route, parts[0]) || !strings.HasSuffix(route[len(parts[0]):], parts[len(parts)-1]) {
		return false
	}
	route = route[len(parts[0]):]
	for _, part := range parts[1:] {
		at := strings.Index(route, part)
		if at < 0 {
			return false
		}
		route = route[at+len(part):]
	}
	return true
}

// A new button of the app is either one the in-app chat can press, or left
// out for a reason someone wrote down.
func TestAppChatKnowsEveryButton(t *testing.T) {
	left := map[string]bool{}
	for _, action := range handlers.AppPageActions() {
		left[action.Method+" "+action.Path] = true
	}
	actions, used := len(left), map[string]bool{}
	known := map[string]bool{}
	for route := range left {
		known[route] = true
	}
	for _, r := range appRoutes(t).Routes() {
		at, ok := strings.CutPrefix(r.Path, "/api/v1/tenants/:tenantId")
		if !ok || r.Method == http.MethodGet {
			continue
		}
		route, why := r.Method+" "+at, ""
		for _, group := range appPageNotHere {
			for _, pattern := range group.routes {
				if like(pattern, route) {
					used[pattern], why = true, group.why
				}
			}
		}
		if known[route] == (why != "") {
			t.Errorf("%s: an action = %v, left out because %q: want one of the two", route, known[route], why)
		}
		delete(left, route)
	}
	if len(left) > 0 || actions < 40 {
		t.Errorf("actions with no route: %v (%d actions)", left, actions)
	}
	for _, group := range appPageNotHere {
		for _, pattern := range group.routes {
			if !used[pattern] {
				t.Errorf("%q names no route any more", pattern)
			}
		}
	}
}

// The guards of the routes say who is offered what: nothing here names a
// permission but the test.
func TestAppChatOffersWhatTheRoutesAllow(t *testing.T) {
	routes := appRoutes(t)
	all, modules := handlers.AppPageOffers(routes, "owner", "{}")
	if len(all) != len(handlers.AppPageActions()) {
		t.Errorf("the owner is offered %d of %d actions", len(all), len(handlers.AppPageActions()))
	}
	if len(modules) < 15 {
		t.Errorf("the owner can look into %v", modules)
	}
	for _, test := range []struct {
		permissions  string
		offered, not []string
	}{
		{`{}`, nil, []string{"campaign_create", "group_edit", "customer_delete", "channel_on", "job_run", "complaint_edit", "document_add_text", "orders_poll", "zalo_approval", "ai_team_default", "notification_route_on"}},
		{`{"crm":"r"}`, nil, []string{"campaign_create", "campaign_send_now", "group_edit", "customer_approve"}},
		{`{"crm":"rw"}`, []string{"campaign_create", "group_edit"}, []string{"job_run", "document_add_text", "channel_on"}},
		{`{"knowledge":"rw"}`, []string{"document_add_text", "document_edit"}, []string{"campaign_create", "job_edit"}},
	} {
		got, _ := handlers.AppPageOffers(routes, "member", test.permissions)
		for _, name := range test.offered {
			if !slices.Contains(got, name) {
				t.Errorf("%s: %s is not offered: %v", test.permissions, name, got)
			}
		}
		for _, name := range test.not {
			if slices.Contains(got, name) {
				t.Errorf("%s: %s is offered", test.permissions, name)
			}
		}
	}
	none, _ := handlers.AppPageOffers(routes, "member", "{}")
	t.Logf("offered with no grant: %v", none)
}

// Every action and field has its words in both languages of the app.
func TestAppChatPageWords(t *testing.T) {
	for _, file := range []string{"app-chat-vi.ts", "app-chat-en.ts"} {
		source, err := os.ReadFile(path.Join("../../../frontend/src/i18n", file))
		if err != nil {
			t.Fatal(err)
		}
		want := func(key string) {
			if !strings.Contains(string(source), " "+key+": '") {
				t.Errorf("%s has no %s", file, key)
			}
		}
		// What a card says beyond the fields.
		actions, err := os.ReadFile("app_chat_page_actions.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range regexp.MustCompile(`card\.(?:add|code)\("(\w+)"`).FindAllStringSubmatch(string(actions), -1) {
			want("apc_f_" + key[1])
		}
		for _, action := range handlers.AppPageActions() {
			want("apc_a_" + action.Name)
			want("apc_m_" + action.Module)
			for _, field := range action.Fields {
				want("apc_f_" + field.Name)
				for _, value := range field.Of {
					if key := "apc_v_" + field.Name + "_" + value; !strings.Contains(string(source), " "+key+": '") {
						want("apc_v_" + value)
					}
				}
			}
		}
	}
}
