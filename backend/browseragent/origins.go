package browseragent

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// MaxTaskOrigins bounds the websites one task may reach, including its entry.
// The runner applies the same limit when it starts Chromium.
const MaxTaskOrigins = 16

var errTaskOrigins = errors.New("browser task website limit reached")

// PageOrigin returns the HTTPS origin of a page a task may open. It refuses
// credentials, tokens in the address, IP literals and local names, so a person
// or a model can't point the browser at internal services.
func PageOrigin(raw string) (string, bool) {
	u, ok := configuredPage(raw)
	if !ok {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if net.ParseIP(host) != nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
		return "", false
	}
	if port := u.Port(); port != "" && port != "443" {
		return "https://" + host + ":" + port, true
	}
	return "https://" + host, true
}

// TaskOrigins lists the websites a task may open without asking: its entry
// page's website and any website a person approved during the task.
func TaskOrigins(task models.BrowserTask) []string {
	var origins []string
	if origin, ok := PageOrigin(task.EntryURL); ok {
		origins = append(origins, origin)
	}
	var approved []string
	if len(task.Origins) > 0 && json.Unmarshal(task.Origins, &approved) == nil {
		for _, origin := range approved {
			if !slices.Contains(origins, origin) && len(origins) < MaxTaskOrigins {
				origins = append(origins, origin)
			}
		}
	}
	return origins
}

func taskAllowsPage(task models.BrowserTask, page string) bool {
	origin, ok := PageOrigin(page)
	return ok && slices.Contains(TaskOrigins(task), origin)
}

func addTaskOrigin(t *models.BrowserTask, origin string) error {
	current := TaskOrigins(*t)
	if slices.Contains(current, origin) {
		return nil
	}
	if len(current) >= MaxTaskOrigins {
		return errTaskOrigins
	}
	var approved []string
	if len(t.Origins) > 0 {
		if err := json.Unmarshal(t.Origins, &approved); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(append(approved, origin))
	if err == nil {
		t.Origins = raw
	}
	return err
}

func navigationTarget(args json.RawMessage) (string, error) {
	var request struct {
		URL string `json:"url"`
	}
	if decodeObject(string(args), &request) != nil {
		return "", errors.New("invalid browser navigation")
	}
	if _, err := url.Parse(request.URL); err != nil {
		return "", errors.New("invalid browser navigation")
	}
	return request.URL, nil
}
