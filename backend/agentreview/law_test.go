package agentreview

import (
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
)

// The reviewer hears of search_law only where the server has the store of law.
func TestReviewerKnowsTheLawToolWhenServed(t *testing.T) {
	for _, url := range []string{"", "http://legal-rag:8000"} {
		t.Setenv("LEGAL_RAG_URL", url)
		t.Setenv("LEGAL_RAG_KEY", "khoa")
		if got := slices.ContainsFunc(describeTools("fixture"), func(tool toolInput) bool { return tool.Name == agents.ToolSearchLaw }); got != (url != "") {
			t.Errorf("with the store at %q = %t", url, got)
		}
	}
}
