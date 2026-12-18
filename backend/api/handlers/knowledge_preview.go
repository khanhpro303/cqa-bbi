package handlers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

const knowledgePreviewTokenPrefix = engine.KnowledgePreviewTokenPrefix

type knowledgePreviewChannel struct {
	ChannelType string `json:"channel_type"`
	ID          string `json:"id"`
	Name        string `json:"name"`
}

func knowledgePreviewChannelsQuery(ctx context.Context, tenantID string) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.Channel{}).
		Where("tenant_id = ? AND channel_type IN ? AND is_active = ?", tenantID, agents.ChatChannelTypes, true)
}

// ListKnowledgePreviewChannels lists the Zalo channel names available to this tenant's sandbox.
func ListKnowledgePreviewChannels(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channels := []knowledgePreviewChannel{}
	if tenantID == "" || db.DB == nil || knowledgePreviewChannelsQuery(c.Request.Context(), tenantID).
		Select("id", "name", "channel_type").Order("name, id").Find(&channels).Error != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "preview_unavailable"})
		return
	}
	c.JSON(http.StatusOK, channels)
}

func NewKnowledgeChatPreview(cfg *config.Config) gin.HandlerFunc {
	client := engine.NewLangflowPreviewClient(cfg)
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		var req struct {
			Question  string `json:"question"`
			AgentType string `json:"agent_type"`
			SessionID string `json:"session_id"`
			ChannelID string `json:"channel_id"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_preview_request"})
			return
		}
		question := strings.TrimSpace(req.Question)
		if question == "" || utf8.RuneCountInString(question) > 2000 || !validKnowledgePreviewAgent(req.AgentType) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_preview_request"})
			return
		}

		tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
		role := middleware.GetTenantRole(c)
		if tenantID == "" || userID == "" || (req.AgentType == "private" && role != "owner" && role != "admin") {
			c.JSON(http.StatusForbidden, gin.H{"error": "preview_forbidden"})
			return
		}
		channelID := strings.TrimSpace(req.ChannelID)
		session, err := knowledgePreviewSession(tenantID, userID, req.AgentType+"/"+channelID, req.SessionID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_preview_session"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
		defer cancel()
		// Test-console turns read as console runs on the agent session page.
		ctx = agentsession.WithSource(ctx, agentsession.SourceConsole)

		var channel knowledgePreviewChannel
		if channelID != "" {
			if db.DB == nil || knowledgePreviewChannelsQuery(ctx, tenantID).Select("id", "channel_type").
				Where("id = ?", channelID).Take(&channel).Error != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "preview_channel_unavailable"})
				return
			}
		}
		plan, err := agents.PlanTurn(ctx, tenantID, channelID, req.AgentType)
		if err != nil {
			log.Printf("[knowledge-preview] tenant=%s failed to select agent (%T)", tenantID, err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "preview_unavailable"})
			return
		}
		if plan.Mode == agents.ModeSilent || (req.AgentType == agents.TierPublic && !plan.KeepGuestCandidates(false)) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "preview_agent_unavailable"})
			return
		}
		if plan.NeedsRouting() {
			plan.Stick(ctx, session.flowSessionID)
			plan.Route(ctx, tenantID, agentRouterAsk(cfg, tenantID), agents.RouterInput(question))
			plan.Remember(ctx, session.flowSessionID, time.Duration(cfg.ChatbotSessionTimeout)*time.Minute)
		}
		reply, err := runKnowledgePreview(ctx, cfg, client, plan, tenantID, channel, req.AgentType, session.flowSessionID, question)
		if errors.Is(err, errAgentConsoleFlow) || errors.Is(err, engine.ErrGuestKnowledgeNotConfigured) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "preview_flow_not_configured"})
			return
		}
		if err != nil {
			log.Printf("[knowledge-preview] tenant=%s tier=%s agent=%s reply failed (%T)", tenantID, req.AgentType, plan.AgentKey(), err)
			c.JSON(http.StatusBadGateway, gin.H{"error": "preview_unavailable"})
			return
		}
		answer, imageIDs := engine.ParseKnowledgeImageReply(reply, engine.MaxKnowledgeReplyImages)
		answer = strings.TrimSpace(answer)
		if answer == "" || strings.Contains(answer, "[RICH_MESSAGE_SENT]") {
			c.JSON(http.StatusBadGateway, gin.H{"error": "preview_empty_reply"})
			return
		}
		var images []models.KnowledgeDocumentImage
		if len(imageIDs) > 0 {
			images, err = engine.LoadDeliverableKnowledgeReplyImageMetadata(ctx, tenantID, req.AgentType, imageIDs[0])
			if err != nil {
				log.Printf("[knowledge-preview] tenant=%s failed to load reply image: %v", tenantID, err)
			}
		}
		c.JSON(http.StatusOK, gin.H{"answer": answer, "session_id": session.id, "images": knowledgeDocumentImageDTOs(tenantID, images)})
	}
}

func runKnowledgePreview(ctx context.Context, cfg *config.Config, client *engine.LangflowClient, plan agents.Plan, tenantID string, channel knowledgePreviewChannel, tier, sessionID, question string) (string, error) {
	if cfg.EncryptionKey == "" {
		return "", errAgentConsoleFlow
	}
	channelID := channel.ID
	scope := engine.GroupPermissionContext{TenantID: tenantID, ChannelID: channelID, PersonalZalo: channel.ChannelType == "personal_zalo_import", ZaloUserID: sessionID, AgentType: tier, DryRun: true}
	plan.Sign(&scope)
	scope.RestrictToKnowledge()
	permission, err := engine.SignPermissionToken(scope, cfg.EncryptionKey)
	if err != nil {
		return "", err
	}
	var runner engine.FlowRunner = client
	var flow engine.LangflowConfig
	if rt, ok := plan.NativeRuntime(); ok {
		runner = agents.NativeTurn{Runtime: rt, Agent: plan.Selection.Agent, Tier: tier, UserText: question}
	} else {
		// The sandbox only uses credentials saved for this tenant, even when
		// a deployment-wide default is present.
		flow = engine.ResolveTenantLangflowConfig(engine.LoadLangflowTenantSettings(tenantID), cfg)
		if flow.APIKeySource != engine.LangflowSourceTenant || flow.APIURL == "" {
			return "", errAgentConsoleFlow
		}
	}
	if tier == agents.TierPublic {
		if !engine.RunsWithoutLangflow(runner) && (flow.PublicFlowIDSource != engine.LangflowSourceTenant || strings.EqualFold(flow.PublicFlowID, flow.FlowID)) {
			return "", errAgentConsoleFlow
		}
		result, err := engine.PreviewOAGuestKnowledge(ctx, runner, flow, cfg.EncryptionKey, tenantID, sessionID, question, permission, plan.BasePrompt(""), plan.GuestKnowledgeRules())
		return result.Text, err
	}

	flowID, ownFlow := plan.Flow(flow.FlowID)
	if !engine.RunsWithoutLangflow(runner) && (flowID == "" || (!ownFlow && flow.FlowIDSource != engine.LangflowSourceTenant)) {
		return "", errAgentConsoleFlow
	}
	var saved models.AppSetting
	if plan.Mode == agents.ModeLegacy {
		err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenantID, agents.LegacyInternalPromptKey).Take(&saved).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", err
		}
	}
	token, err := signKnowledgePreviewToken(cfg.EncryptionKey, tenantID, tier)
	if err != nil {
		return "", err
	}
	input, prompt := engine.AddZaloReplyGuide(question, plan.BasePrompt(saved.ValuePlain), engine.KnowledgeGrounding(tenantID))
	if scope.ToolAllowed(knowledgeMCPToolName) {
		input, prompt = engine.AddKnowledgeImageInstruction(tenantID, input, prompt)
	}
	result, err := runner.RunFlowWithCustomerUsage(ctx, sessionID, sessionID, input,
		flow.APIURL, flow.APIKey, flowID, "", permission, token, prompt)
	return result.Text, err
}

type previewSession struct {
	id            string
	flowSessionID string
}

func knowledgePreviewSession(tenantID, userID, agentType, rawID string) (previewSession, error) {
	id := uuid.New()
	if rawID != "" {
		parsed, err := uuid.Parse(rawID)
		if err != nil || parsed.String() != rawID || parsed.Version() != 4 {
			return previewSession{}, fmt.Errorf("invalid preview session ID")
		}
		id = parsed
	}
	digest := sha256.Sum256([]byte(tenantID + "\x00" + userID + "\x00" + agentType + "\x00" + id.String()))
	return previewSession{id: id.String(), flowSessionID: "kb-preview-" + fmt.Sprintf("%x", digest)}, nil
}

func validKnowledgePreviewAgent(agentType string) bool {
	return agentType == "public" || agentType == "private"
}

func signKnowledgePreviewToken(key, tenantID, agentType string) (string, error) {
	return engine.SignKnowledgePreviewToken(key, tenantID, agentType)
}

func resolveKnowledgePreviewAgent(key, tenantID, token string) string {
	signed, ok := strings.CutPrefix(token, knowledgePreviewTokenPrefix)
	if !ok || key == "" || tenantID == "" {
		return ""
	}
	claims := &jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(signed, claims, func(*jwt.Token) (any, error) {
		return []byte(key), nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("cqa-knowledge-preview"),
		jwt.WithAudience(tenantID), jwt.WithExpirationRequired())
	if err != nil || !validKnowledgePreviewAgent(claims.Subject) {
		return ""
	}
	return claims.Subject
}
