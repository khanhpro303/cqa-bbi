package handlers

import (
	"net/http"

	"github.com/vietbui/chat-quality-agent/config"
)

// What the tests that need the app's real routes see of the pages of the
// in-app chat. Package api imports this one, so the routes come from the
// external tests (app_chat_pages_routes_test.go).

// AppRoutes builds the app's router.
var AppRoutes func(cfg *config.Config) http.Handler

type AppPageAction = appPageAction

func AppPageActions() []AppPageAction { return appPageActions }

// AppPageOffers names the actions a member with role and permissions is
// offered, and the modules they can look into.
func AppPageOffers(routes http.Handler, role, permissions string) (actions, modules []string) {
	pages, person := newAppPages(routes), workspacePerson{tenantID: "t", userID: "u", agentTaskGrant: agentTaskGrant{role: role, permissions: permissions}}
	for _, action := range pages.offers(person) {
		actions = append(actions, action.Name)
	}
	for _, module := range pages.readable(person) {
		modules = append(modules, module.Name)
	}
	return actions, modules
}
