package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	personalZaloSalesAssignmentKey            = "sales_assignment_session"
	defaultSalesAssignmentTriggerPhrase       = "Bạn ơi, thời sales tới rồi"
	defaultSalesAssignmentSessionTimeout      = 15
	maxSalesAssignmentTriggerPhraseCharacters = 200
)

var errPersonalZaloSalesAssignmentUnavailable = errors.New("sales assignment session unavailable")

func containsPersonalZaloSalesAssignmentMetadata(raw string) (bool, error) {
	metadata, err := decodeMetadataObject(raw)
	if err != nil {
		return false, err
	}
	_, exists := metadata[personalZaloSalesAssignmentKey]
	return exists, nil
}

func redactPersonalZaloSalesAssignmentMetadata(raw string) string {
	metadata, err := decodeMetadataObject(raw)
	if err != nil {
		return "{}"
	}
	delete(metadata, personalZaloSalesAssignmentKey)
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func canReadPersonalZaloSalesAssignment(c *gin.Context) bool {
	return middleware.HasTenantPermission(c, "sales_missions", "r") ||
		middleware.HasTenantPermission(c, models.PermSalesAgentManagement, "r")
}

type personalZaloSalesAssignmentConfig struct {
	Version               string `json:"version,omitempty"`
	Enabled               bool   `json:"enabled"`
	TriggerPhrase         string `json:"trigger_phrase"`
	SessionTimeoutMinutes int    `json:"session_timeout_minutes"`
}

type personalZaloSalesAssignmentResponse struct {
	Available             bool                            `json:"available"`
	SalesAgent            *personalZaloSalesAgentResponse `json:"sales_agent,omitempty"`
	Enabled               bool                            `json:"enabled"`
	TriggerPhrase         string                          `json:"trigger_phrase"`
	SessionTimeoutMinutes int                             `json:"session_timeout_minutes"`
}

type personalZaloSalesAgentResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func defaultPersonalZaloSalesAssignmentConfig() personalZaloSalesAssignmentConfig {
	return personalZaloSalesAssignmentConfig{
		TriggerPhrase:         defaultSalesAssignmentTriggerPhrase,
		SessionTimeoutMinutes: defaultSalesAssignmentSessionTimeout,
	}
}

// parsePersonalZaloSalesAssignmentConfig reads only channel metadata. The
// direct-message hot path uses it to skip all Sales-agent queries when the
// workflow is disabled.
func parsePersonalZaloSalesAssignmentConfig(channel models.Channel) (personalZaloSalesAssignmentConfig, error) {
	config := defaultPersonalZaloSalesAssignmentConfig()
	metadata, err := decodeMetadataObject(channel.Metadata)
	if err != nil {
		return config, err
	}
	value, ok := metadata[personalZaloSalesAssignmentKey]
	if !ok || value == nil {
		return config, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return config, err
	}
	if err := json.Unmarshal(encoded, &config); err != nil {
		return config, err
	}
	return normalizePersonalZaloSalesAssignmentConfig(config)
}

func encodePersonalZaloSalesAssignmentConfig(channel models.Channel, config personalZaloSalesAssignmentConfig) (string, error) {
	metadata, err := decodeMetadataObject(channel.Metadata)
	if err != nil {
		return "", err
	}
	metadata[personalZaloSalesAssignmentKey] = config
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func normalizePersonalZaloSalesAssignmentConfig(config personalZaloSalesAssignmentConfig) (personalZaloSalesAssignmentConfig, error) {
	config.TriggerPhrase = strings.TrimSpace(config.TriggerPhrase)
	if len([]rune(config.TriggerPhrase)) < 3 || len([]rune(config.TriggerPhrase)) > maxSalesAssignmentTriggerPhraseCharacters {
		return config, errors.New("trigger_phrase must contain 3 to 200 characters")
	}
	if strings.IndexFunc(config.TriggerPhrase, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r)
	}) < 0 {
		return config, errors.New("trigger_phrase must contain a letter or number")
	}
	if _, verification := personalZaloVerificationCommand(config.TriggerPhrase); verification {
		return config, errors.New("trigger_phrase cannot be a Zalo verification command")
	}
	if config.SessionTimeoutMinutes < 1 || config.SessionTimeoutMinutes > 120 {
		return config, errors.New("session_timeout_minutes must be between 1 and 120")
	}
	return config, nil
}

// resolvePersonalZaloSalesAssignment returns the one active Sales agent whose
// explicit frontier is this personal Zalo channel. Duplicate bindings fail
// closed even if one of the duplicate agents is inactive.
func resolvePersonalZaloSalesAssignment(ctx context.Context, tenantID string, channel models.Channel) (personalZaloSalesAssignmentConfig, agents.Agent, bool, error) {
	config, err := parsePersonalZaloSalesAssignmentConfig(channel)
	if err != nil {
		return config, agents.Agent{}, false, err
	}
	// No agent works on a staff member's own Zalo.
	if !channel.IsActive || channel.ChannelType != "personal_zalo_import" || channel.StaffZalo() {
		return config, agents.Agent{}, false, nil
	}
	agent, unique, err := personalZaloSalesAssignmentAgent(ctx, tenantID, channel.ID)
	if err != nil || !unique || !agent.IsActive {
		return config, agents.Agent{}, false, err
	}
	enabled, err := agents.Enabled(ctx, tenantID)
	if err != nil || !enabled {
		return config, agents.Agent{}, false, err
	}
	team, ok, err := agents.SalesTeam(ctx, tenantID)
	if err != nil || !ok || !team.IsActive {
		return config, agents.Agent{}, false, err
	}
	for _, member := range team.Members {
		if member.ID == agent.ID && member.IsActive && member.IsSales() {
			return config, member, true, nil
		}
	}
	return config, agents.Agent{}, false, nil
}

func personalZaloSalesAssignmentAgent(ctx context.Context, tenantID, channelID string) (agents.Agent, bool, error) {
	list, err := agents.ListAgents(ctx, tenantID)
	if err != nil {
		return agents.Agent{}, false, err
	}
	var match agents.Agent
	matches := 0
	for _, agent := range list {
		if agent.IsSales() && agent.Options.AssignmentChannelID == channelID {
			match = agent
			matches++
		}
	}
	return match, matches == 1, nil
}

func personalZaloSalesAssignmentResponseFor(ctx context.Context, channel models.Channel) (personalZaloSalesAssignmentResponse, error) {
	config, err := parsePersonalZaloSalesAssignmentConfig(channel)
	if err != nil {
		return personalZaloSalesAssignmentResponse{}, err
	}
	agent, available, err := personalZaloSalesAssignmentAgent(ctx, channel.TenantID, channel.ID)
	available = available && channel.IsActive && channel.ChannelType == "personal_zalo_import" && !channel.StaffZalo()
	response := personalZaloSalesAssignmentResponse{
		Available:             available,
		Enabled:               config.Enabled,
		TriggerPhrase:         config.TriggerPhrase,
		SessionTimeoutMinutes: config.SessionTimeoutMinutes,
	}
	if available {
		response.SalesAgent = &personalZaloSalesAgentResponse{ID: agent.ID, Name: agent.Name}
	}
	return response, err
}

func GetPersonalZaloSalesAssignmentSession(c *gin.Context) {
	channel, ok := loadSalesAssignmentChannel(c)
	if !ok {
		return
	}
	response, err := personalZaloSalesAssignmentResponseFor(c.Request.Context(), channel)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "sales_assignment_session_unavailable"})
		return
	}
	c.JSON(http.StatusOK, response)
}

func PatchPersonalZaloSalesAssignmentSession(c *gin.Context) {
	channel, ok := loadSalesAssignmentChannel(c)
	if !ok {
		return
	}
	var request personalZaloSalesAssignmentConfig
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	request, err := normalizePersonalZaloSalesAssignmentConfig(request)
	if err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "invalid_sales_assignment_session", "details": err.Error()})
		return
	}
	response, err := personalZaloSalesAssignmentResponseFor(c.Request.Context(), channel)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "sales_assignment_session_unavailable"})
		return
	}
	if !response.Available {
		c.JSON(http.StatusConflict, gin.H{"error": "sales_assignment_session_not_available"})
		return
	}

	err = db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var tenant models.Tenant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("id = ?", channel.TenantID).First(&tenant).Error; err != nil {
			return err
		}
		var bindings int64
		if err := tx.Model(&models.AIAgent{}).
			Where("tenant_id = ? AND kind = ? AND JSON_UNQUOTE(JSON_EXTRACT(options, '$.assignment_channel_id')) = ?", channel.TenantID, agents.KindSales, channel.ID).
			Count(&bindings).Error; err != nil {
			return err
		}
		if bindings != 1 {
			return errPersonalZaloSalesAssignmentUnavailable
		}
		var latest models.Channel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND channel_type = ?", channel.ID, channel.TenantID, "personal_zalo_import").
			First(&latest).Error; err != nil {
			return err
		}
		if latest.StaffZalo() {
			return errPersonalZaloSalesAssignmentUnavailable
		}
		previous, err := parsePersonalZaloSalesAssignmentConfig(latest)
		if err != nil {
			return err
		}
		request.Version = previous.Version
		if request != previous {
			request.Version = uuid.NewString()
		}
		updated, err := encodePersonalZaloSalesAssignmentConfig(latest, request)
		if err != nil {
			return err
		}
		return tx.Model(&latest).Update("metadata", updated).Error
	})
	if err != nil {
		if errors.Is(err, errPersonalZaloSalesAssignmentUnavailable) {
			c.JSON(http.StatusConflict, gin.H{"error": "sales_assignment_session_not_available"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update_sales_assignment_session_failed"})
		return
	}

	response.Enabled = request.Enabled
	response.TriggerPhrase = request.TriggerPhrase
	response.SessionTimeoutMinutes = request.SessionTimeoutMinutes
	db.LogActivity(channel.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c),
		"channel.personal_zalo_sales_assignment.update", "channel", channel.ID, "Updated personal Zalo sales assignment session", "", c.ClientIP())
	c.JSON(http.StatusOK, response)
}

func loadSalesAssignmentChannel(c *gin.Context) (models.Channel, bool) {
	var channel models.Channel
	err := db.DB.WithContext(c.Request.Context()).
		Where("id = ? AND tenant_id = ?", c.Param("channelId"), middleware.GetTenantID(c)).First(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return models.Channel{}, false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "channel_unavailable"})
		return models.Channel{}, false
	}
	return channel, true
}
