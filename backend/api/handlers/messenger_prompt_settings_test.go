package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Intercept GORM operations to inject storage failures without an external DB.
func TestMessengerPromptSaveFailureIsNotReportedAsSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{`{"system_prompt_messenger_insights":"custom prompt"}`, `{"system_prompt_messenger_insights":""}`} {
		t.Run(body, func(t *testing.T) {
			database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(127.0.0.1:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{
				DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent),
			})
			if err != nil {
				t.Fatal(err)
			}
			pool, _ := database.DB()
			t.Cleanup(func() { _ = pool.Close() })
			previous := db.DB
			db.DB = database
			t.Cleanup(func() { db.DB = previous })
			_ = database.Callback().Query().Replace("gorm:query", func(tx *gorm.DB) { tx.AddError(gorm.ErrRecordNotFound) })
			saveAttempted := false
			audited := false
			_ = database.Callback().Create().Replace("gorm:create", func(tx *gorm.DB) {
				if setting, ok := tx.Statement.Dest.(*models.AppSetting); ok && setting.SettingKey == ai.MessengerInsightsPromptSettingKey {
					saveAttempted = true
					tx.AddError(errors.New("storage unavailable"))
				}
				if tx.Statement.Table == "activity_logs" {
					audited = true
				}
			})
			_ = database.Callback().Delete().Replace("gorm:delete", func(tx *gorm.DB) {
				// Only the new prompt's delete should fail; preceding unrelated settings
				// mutations remain successful so the handler reaches this branch.
				where, _ := tx.Statement.Clauses["WHERE"].Expression.(clause.Where)
				for _, expression := range where.Exprs {
					if expr, ok := expression.(clause.Expr); ok {
						for _, value := range expr.Vars {
							if value == ai.MessengerInsightsPromptSettingKey {
								saveAttempted = true
								tx.AddError(errors.New("storage unavailable"))
							}
						}
					}
				}
			})
			r := gin.New()
			r.PUT("/settings", SaveAIEnginesSettings)
			request := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			r.ServeHTTP(response, request)
			if !saveAttempted || response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "messenger_insights_prompt_save_failed") || audited {
				t.Fatalf("failed persistence was accepted: attempted=%v, status=%d, audit=%v, body=%s", saveAttempted, response.Code, audited, response.Body.String())
			}
		})
	}
}

func TestPatchAIEngineSettingsOnlyMutatesPresentFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body, operation string
	}{
		{"update one field", `{"system_prompt_crm_analysis":"new CRM prompt"}`, "create"},
		{"clear one field", `{"system_prompt_crm_analysis":""}`, "delete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(127.0.0.1:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{
				DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent),
			})
			if err != nil {
				t.Fatal(err)
			}
			pool, _ := database.DB()
			t.Cleanup(func() { _ = pool.Close() })
			previous := db.DB
			db.DB = database
			t.Cleanup(func() { db.DB = previous })

			_ = database.Callback().Query().Replace("gorm:query", func(tx *gorm.DB) { tx.AddError(gorm.ErrRecordNotFound) })
			mutations := []string{}
			_ = database.Callback().Create().Replace("gorm:create", func(tx *gorm.DB) {
				if setting, ok := tx.Statement.Dest.(*models.AppSetting); ok {
					mutations = append(mutations, "create:"+setting.SettingKey)
				}
			})
			_ = database.Callback().Delete().Replace("gorm:delete", func(tx *gorm.DB) {
				where, _ := tx.Statement.Clauses["WHERE"].Expression.(clause.Where)
				for _, expression := range where.Exprs {
					if expr, ok := expression.(clause.Expr); ok {
						for i, value := range expr.Vars {
							key, ok := value.(string)
							if ok && (i > 0 || strings.Contains(key, "_")) {
								mutations = append(mutations, "delete:"+key)
							}
						}
					}
				}
			})

			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("tenant_id", "tenant-1")
				c.Set("tenant_role", "admin")
			})
			r.PATCH("/settings", SaveAIEnginesSettings)
			request := httptest.NewRequest(http.MethodPatch, "/settings", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			r.ServeHTTP(response, request)

			want := tc.operation + ":ai_engine_system_prompt_crm_analysis"
			if response.Code != http.StatusOK || len(mutations) != 1 || mutations[0] != want {
				t.Fatalf("PATCH mutated omitted fields: status=%d mutations=%v body=%s", response.Code, mutations, response.Body.String())
			}
		})
	}
}

func TestPatchAIEngineSettingsRejectsAgentManagedChatbotPrompt(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{DSN: "test:test@tcp(127.0.0.1:1)/test", SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := database.DB()
	t.Cleanup(func() { _ = pool.Close() })
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })
	mutated := false
	_ = database.Callback().Query().Replace("gorm:query", func(tx *gorm.DB) {
		where := fmt.Sprint(tx.Statement.Clauses["WHERE"].Expression)
		if strings.Contains(where, agents.EnabledSettingKey) {
			tx.Statement.ReflectValue.FieldByName("ValuePlain").SetString("true")
			return
		}
		tx.AddError(gorm.ErrRecordNotFound)
	})
	_ = database.Callback().Create().Replace("gorm:create", func(tx *gorm.DB) { mutated = true })
	_ = database.Callback().Delete().Replace("gorm:delete", func(tx *gorm.DB) { mutated = true })

	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant-1"); c.Set("tenant_role", "admin") })
	r.PATCH("/settings", SaveAIEnginesSettings)
	request := httptest.NewRequest(http.MethodPatch, "/settings", strings.NewReader(`{"system_prompt":"stale"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "chatbot_prompt_managed_by_agents") || mutated {
		t.Fatalf("agent-managed prompt accepted: status=%d mutated=%v body=%s", response.Code, mutated, response.Body.String())
	}
}
