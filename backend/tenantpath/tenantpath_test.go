package tenantpath

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestOfPrefersTheSlugUnlessTheAddressIsTaken(t *testing.T) {
	const id = "0a8b810e-331e-11f1-a848-0242c0a87002"
	for slug, want := range map[string]string{
		"bbi":                                  "bbi",
		"login-shop":                           "login-shop",
		"":                                     id,
		"login":                                id,
		"mcp":                                  id,
		"api-shop":                             id,
		"30753255-b6b4-4f67-a682-9bf944a0ea3e": id,
	} {
		if got := Of(models.Tenant{ID: id, Slug: slug}); got != want {
			t.Errorf("slug %q: got %q, want %q", slug, got, want)
		}
	}
}
