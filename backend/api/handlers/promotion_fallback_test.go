package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPromotionFailuresForEachBotModeAndAgentState(t *testing.T) {
	const tenantID = "promotion-fallback-fixture"
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousSource, previousWebDealer := db.DB, promotionService, webDealerPromotionService
	db.DB = database
	SetPromotionService(promotions.New(database, promotionFixtureSource(func(context.Context, []string) ([]promotions.Program, error) {
		return nil, errors.New("fixture: live source should never be called by a chatbot lookup")
	})).ForTenant(tenantID))
	SetWebDealerPromotionService(nil)
	t.Cleanup(func() {
		db.DB, promotionService, webDealerPromotionService = previousDB, previousSource, previousWebDealer
		_ = pool.Close()
	})
	if err := database.Callback().Query().After("gorm:query").Register("test:promotion-fallback", func(q *gorm.DB) {
		switch row := q.Statement.Dest.(type) {
		case *[]models.AppSetting:
			*row = []models.AppSetting{{SettingKey: "erp_integration_active", ValuePlain: "true"}}
		case *models.PromotionSync:
			_ = q.AddError(errors.New("fixture: promotion snapshot unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"zalo_oa", "personal_zalo", "internbot"} {
		for _, agentEnabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/agents=%t", mode, agentEnabled), func(t *testing.T) {
				p := engine.GroupPermissionContext{
					TenantID: tenantID, AgentType: agents.TierPublic, PersonalZalo: mode != "zalo_oa",
					Groups: []engine.GroupPermission{{Resources: []engine.ResourcePermission{
						{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
					}}},
				}
				if mode == "internbot" {
					p.TurnID = internbotERPReadPrefix + "fixture-turn"
				}
				if agentEnabled {
					p.AgentKey = "fixture-agent"
					p.AgentTools = []string{agents.ToolB2BPromotions}
				}
				for _, scenario := range []struct {
					name, state, promptPart, replyPart string
					codes                              []string
					failed                             bool
				}{
					{"missing code", "customer_code_required", "xác minh hoặc liên kết mã đại lý", "mã đại lý đã xác minh", nil, true},
					{"multiple codes", "customer_code_required", "nhiều mã đã liên kết", "mã đại lý nào", []string{"S900001", "S900002"}, true},
					{"source error", "unavailable", "chưa xác nhận được chương trình của nguồn này", "nhân viên kiểm tra", []string{"S900001"}, false},
				} {
					t.Run(scenario.name, func(t *testing.T) {
						p.CustomerCodes = scenario.codes
						token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
						if err != nil {
							t.Fatal(err)
						}
						permission, err := engine.VerifyPermissionToken(token, stockFixtureSigningKey)
						if err != nil {
							t.Fatal(err)
						}
						guide := PromotionPromptForTurn(t.Context(), permission)
						input, prompt := engine.AddERPLookupInstructions("", "Prompt nền", permission, mode == "internbot", guide.Lookup)
						_, prompt = guide.AddFallback("", input, prompt)
						if !strings.Contains(prompt, scenario.promptPart) || guide.MissingDealerCode != (scenario.name == "missing code") {
							t.Fatalf("wrong B2B guidance for %s: %q", scenario.name, prompt)
						}
						result := handlePromotionTool(t.Context(), permission, nil)
						body := result["content"].([]gin.H)[0]["text"].(string)
						var data struct {
							State        string            `json:"state"`
							Message      string            `json:"message"`
							Programs     []json.RawMessage `json:"programs"`
							SourceStates map[string]string `json:"source_states"`
						}
						if err := json.Unmarshal([]byte(body), &data); err != nil {
							t.Fatal(err)
						}
						if result["isError"] != scenario.failed || data.State != scenario.state ||
							!strings.Contains(data.Message, scenario.replyPart) || len(data.Programs) != 0 {
							t.Fatalf("unexpected B2B result: %v", result)
						}
						if scenario.name == "source error" && data.SourceStates[promotions.SourceMiniApp] != promotions.StateUnavailable {
							t.Fatalf("source status: %v", data.SourceStates)
						}
					})
				}
			})
		}
	}
}
