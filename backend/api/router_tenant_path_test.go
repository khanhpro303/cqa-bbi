package api

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

// A company whose slug equals a page or endpoint would open that page instead
// of its own, so every top-level route must be reserved in tenantpath.
func TestReservedCoversEveryRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	segments := map[string]bool{}
	add := func(path string) { segments[strings.Split(strings.TrimPrefix(path, "/"), "/")[0]] = true }

	for _, route := range SetupRouter(&config.Config{RateLimitPerIP: 500}).Routes() {
		add(route.Path)
	}
	// Production-only file routes and the pages of the web app.
	for file, pattern := range map[string]string{
		"router.go":                          `(?:r|router)\.(?:Static|StaticFile|GET|POST)\("(/[^"]+)"`,
		"../../frontend/src/router/index.ts": `(?m)^ {6}path: '(/[^':]+)'`,
	} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		matches := regexp.MustCompile(pattern).FindAllStringSubmatch(string(source), -1)
		if len(matches) == 0 {
			t.Fatalf("no routes found in %s", file)
		}
		for _, match := range matches {
			add(match[1])
		}
	}

	slug := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)
	for segment := range segments {
		if slug.MatchString(segment) && tenantpath.Usable(segment) {
			t.Errorf("route /%s must be reserved in tenantpath", segment)
		}
	}
}
