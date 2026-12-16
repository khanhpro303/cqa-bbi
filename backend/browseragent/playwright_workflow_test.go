package browseragent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
)

func TestPlaywrightRunnerSnapshotAndReattach(t *testing.T) {
	endpoint, target := os.Getenv("BROWSER_MCP_TEST_RUNNER_URL"), os.Getenv("BROWSER_MCP_TEST_FIXTURE_URL")
	if endpoint == "" || target == "" {
		t.Skip("requires runner and fixture URLs")
	}
	client, err := playwright.NewClient(endpoint, os.Getenv("BROWSER_MCP_TEST_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	lease := playwright.Lease{TenantID: "fixture", TaskID: uuid.NewString(), LeaseID: "1"}
	s, err := client.Open(t.Context(), lease)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListTools(t.Context()); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]string{"url": target})
	result, err := s.CallTool(t.Context(), "browser_navigate", input)
	if err != nil || result.IsError {
		t.Fatalf("navigate: %+v %v", result, err)
	}
	if err := s.Park(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Detach()
	resumed, err := client.Open(t.Context(), lease)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	tools, err := resumed.ListTools(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateToolArguments(tools, "browser_click", json.RawMessage(`{"target":"e1"}`)); err != nil {
		t.Fatal(err)
	}
	if ValidateToolArguments(tools, "browser_click", json.RawMessage(`{"ref":"e1"}`)) == nil {
		t.Fatal("legacy ref accepted")
	}
	snap, err := resumed.CallTool(t.Context(), "browser_snapshot", json.RawMessage(`{}`))
	if err != nil || snap.IsError {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	page := ReadSnapshot(snap.Text)
	if page.URL != target || !strings.Contains(page.Text, "Browser MCP fixture") {
		t.Fatalf("snapshot parser or browser reattach: page=%+v raw=%s", page, snap.Text)
	}
}
