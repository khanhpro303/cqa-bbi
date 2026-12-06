package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestListSalesTemplatesOffersConsultativePromptSeparately(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)

	ListSalesTemplates(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("sales templates returned %d", recorder.Code)
	}
	var response struct {
		Templates []struct {
			Key   string `json:"key"`
			Field string `json:"field"`
			Text  string `json:"text"`
		} `json:"templates"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	agentTemplates := make(map[string]string)
	for _, template := range response.Templates {
		if template.Field == "agent_prompt" {
			if _, exists := agentTemplates[template.Key]; exists {
				t.Fatalf("duplicate agent template %q", template.Key)
			}
			agentTemplates[template.Key] = template.Text
		}
	}
	for _, key := range []string{
		engine.PromptSalesAgentTemplate,
		engine.PromptSalesAgentClearanceTemplate,
		engine.PromptSalesAgentConsultativeTemplate,
	} {
		if strings.TrimSpace(agentTemplates[key]) == "" {
			t.Fatalf("agent template %q missing or empty", key)
		}
	}
	prompt := agentTemplates[engine.PromptSalesAgentConsultativeTemplate]
	if !strings.Contains(prompt, "người phụ trách") || strings.Contains(prompt, "S062") {
		t.Fatal("expected reusable sales guidance without the example customer")
	}
}
