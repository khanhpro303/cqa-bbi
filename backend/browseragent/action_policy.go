package browseragent

import "github.com/vietbui/chat-quality-agent/db/models"

// ActionPolicy allows selected interaction tools on a configured page. Allowed
// interactions still require human confirmation.
type ActionPolicy func(task models.BrowserTask, pageURL, tool string) bool

func interactionTool(name string) bool {
	switch name {
	case "browser_click", "browser_type", "browser_fill_form", "browser_select_option", "browser_press_key":
		return true
	default:
		return false
	}
}

func (r Runner) actionAllowed(task models.BrowserTask, page Snapshot, name string) bool {
	location := page.location
	if location == "" {
		location = page.URL
	}
	return interactionTool(name) && page.URL != "" && page.Text != "" &&
		r.ActionPolicy != nil && r.ActionPolicy(task, location, name)
}
