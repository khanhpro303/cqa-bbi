package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type taskPromptRuleAudit struct {
	action, resourceType, resourceID, detail string
}

func TestListTaskPromptsIncludesCustomRules(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(127.0.0.1:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := database.DB()
	t.Cleanup(func() { _ = pool.Close() })
	_ = database.Callback().Query().Replace("gorm:query", func(*gorm.DB) {})
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previousDB })

	previousList := listTaskPromptRules
	listTaskPromptRules = func(_ context.Context, tenantID string) ([]engine.TaskPromptRule, error) {
		if tenantID != "tenant-a" {
			t.Fatalf("tenant = %q", tenantID)
		}
		return []engine.TaskPromptRule{{ID: "rule-1", Group: "chatbot", TaskKey: "chatbot_order_request", Title: "VIP", Value: "Ưu tiên"}}, nil
	}
	t.Cleanup(func() { listTaskPromptRules = previousList })

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant-a"); c.Next() })
	router.GET("/prompts", ListTaskPrompts)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/prompts", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"rules":[{"id":"rule-1"`) || !strings.Contains(response.Body.String(), `"data":[`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func taskPromptRuleTestRouter(t *testing.T) (*gin.Engine, *[]taskPromptRuleAudit) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	audits := []taskPromptRuleAudit{}
	previousAudit := logTaskPromptRuleActivity
	logTaskPromptRuleActivity = func(tenantID, userID, userEmail, action, resourceType, resourceID, detail, errMsg, ip string) {
		if tenantID != "tenant-a" || userID != "user-a" || userEmail != "a@example.com" {
			t.Errorf("unexpected audit actor: tenant=%q user=%q email=%q", tenantID, userID, userEmail)
		}
		audits = append(audits, taskPromptRuleAudit{action: action, resourceType: resourceType, resourceID: resourceID, detail: detail})
	}
	t.Cleanup(func() { logTaskPromptRuleActivity = previousAudit })
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "user-a")
		c.Set("user_email", "a@example.com")
		c.Next()
	})
	router.POST("/rules", SaveTaskPromptRule)
	router.PUT("/rules/:id", SaveTaskPromptRule)
	router.DELETE("/rules/:id", DeleteTaskPromptRule)
	return router, &audits
}

func TestSaveTaskPromptRuleCreatesAndUpdatesWithoutAuditingPromptBody(t *testing.T) {
	router, audits := taskPromptRuleTestRouter(t)
	previousSave := saveTaskPromptRule
	defer func() { saveTaskPromptRule = previousSave }()
	saveTaskPromptRule = func(_ context.Context, tenantID, id string, rule engine.TaskPromptRule) (engine.TaskPromptRule, error) {
		if tenantID != "tenant-a" || rule.TaskKey != "chatbot_order_request" || rule.Title != "Ưu tiên khách VIP" || rule.Value != "secret instructions" {
			t.Fatalf("unexpected save input: tenant=%q id=%q rule=%+v", tenantID, id, rule)
		}
		rule.ID, rule.Group = "rule-1", "chatbot"
		return rule, nil
	}

	for _, tc := range []struct {
		method, path, action string
		status               int
	}{
		{http.MethodPost, "/rules", "ai.task_prompt_rule_created", http.StatusCreated},
		{http.MethodPut, "/rules/rule-1", "ai.task_prompt_rule_updated", http.StatusOK},
	} {
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"task_key":"chatbot_order_request","title":"Ưu tiên khách VIP","value":"secret instructions"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != tc.status || !strings.Contains(response.Body.String(), `"id":"rule-1"`) {
			t.Fatalf("%s %s: status=%d body=%s", tc.method, tc.path, response.Code, response.Body.String())
		}
		last := (*audits)[len(*audits)-1]
		if last.action != tc.action || last.resourceType != "ai_prompt_rule" || last.resourceID != "rule-1" || last.detail != "" {
			t.Fatalf("unexpected audit: %+v", last)
		}
	}
}

func TestSaveTaskPromptRuleMapsValidationAndStorageErrors(t *testing.T) {
	router, audits := taskPromptRuleTestRouter(t)
	previousSave := saveTaskPromptRule
	defer func() { saveTaskPromptRule = previousSave }()

	cases := []struct {
		name, path, body, wantError string
		err                         error
		status                      int
	}{
		{"invalid json", "/rules", `{`, "invalid_prompt_rule", nil, http.StatusBadRequest},
		{"invalid rule", "/rules", `{}`, "invalid_prompt_rule", engine.ErrInvalidTaskPromptRule, http.StatusBadRequest},
		{"too long", "/rules", `{}`, "prompt_too_long", engine.ErrTaskPromptRuleTooLong, http.StatusBadRequest},
		{"missing update", "/rules/missing", `{}`, "prompt_rule_not_found", gorm.ErrRecordNotFound, http.StatusNotFound},
		{"storage failure", "/rules", `{}`, "prompt_rule_save_failed", errors.New("storage unavailable"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			saveTaskPromptRule = func(context.Context, string, string, engine.TaskPromptRule) (engine.TaskPromptRule, error) {
				called = true
				return engine.TaskPromptRule{}, tc.err
			}
			request := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			if tc.path != "/rules" {
				request.Method = http.MethodPut
			}
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status || !strings.Contains(response.Body.String(), `"error":"`+tc.wantError+`"`) {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if tc.name == "invalid json" && called {
				t.Fatal("invalid JSON reached storage")
			}
		})
	}
	if len(*audits) != 0 {
		t.Fatalf("failed saves were audited: %+v", *audits)
	}
}

func TestDeleteTaskPromptRuleMapsResults(t *testing.T) {
	router, audits := taskPromptRuleTestRouter(t)
	previousDelete := deleteTaskPromptRule
	defer func() { deleteTaskPromptRule = previousDelete }()

	var nextErr error
	deleteTaskPromptRule = func(_ context.Context, tenantID, id string) error {
		if tenantID != "tenant-a" || id == "" {
			t.Fatalf("unexpected delete input: tenant=%q id=%q", tenantID, id)
		}
		return nextErr
	}
	for _, tc := range []struct {
		id, wantError string
		err           error
		status        int
	}{
		{"rule-1", "", nil, http.StatusNoContent},
		{"missing", "prompt_rule_not_found", gorm.ErrRecordNotFound, http.StatusNotFound},
		{"broken", "prompt_rule_delete_failed", errors.New("storage unavailable"), http.StatusInternalServerError},
	} {
		nextErr = tc.err
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/rules/"+tc.id, nil))
		if response.Code != tc.status || (tc.wantError != "" && !strings.Contains(response.Body.String(), `"error":"`+tc.wantError+`"`)) {
			t.Fatalf("id=%s status=%d body=%s", tc.id, response.Code, response.Body.String())
		}
	}
	if len(*audits) != 1 || (*audits)[0].action != "ai.task_prompt_rule_deleted" || (*audits)[0].resourceID != "rule-1" || (*audits)[0].detail != "" {
		t.Fatalf("unexpected delete audits: %+v", *audits)
	}
}
