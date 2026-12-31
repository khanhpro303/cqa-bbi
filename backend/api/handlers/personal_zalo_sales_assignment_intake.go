package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	salesAssignmentDeliveryRole = "sales_assignment"
	salesAssignmentAITask       = "sales_assignment_intake"
)

var (
	errSalesAssignmentStale   = errors.New("sales assignment turn is stale")
	errSalesAssignmentRevoked = errors.New("sales assignment permission was revoked")
)

type personalZaloSalesAssignmentScope struct {
	channel models.Channel
	agent   agents.Agent
	config  personalZaloSalesAssignmentConfig
	binding string
}

// The intake toggle is independent of ordinary chatbot and Internbot modes.
func loadPersonalZaloSalesAssignmentScope(ctx context.Context, req personalZaloChatbotRequest) (personalZaloSalesAssignmentScope, bool, error) {
	var scope personalZaloSalesAssignmentScope
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND external_id = ?",
		req.ChannelID, req.TenantID, "personal_zalo_import", true, req.AccountExternalID).Take(&scope.channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return scope, false, nil
	}
	if err != nil || !personalZaloIdentityAccountMatches(scope.channel, req) {
		return scope, false, err
	}
	options, err := parsePersonalZaloSalesAssignmentConfig(scope.channel)
	if err != nil || !options.Enabled {
		return scope, false, err
	}
	var available bool
	scope.config, scope.agent, available, err = resolvePersonalZaloSalesAssignment(ctx, req.TenantID, scope.channel)
	if err != nil || !available || !scope.config.Enabled {
		return scope, false, err
	}
	scope.binding = personalZaloIdentityDigest(strings.Join([]string{scope.agent.ID, scope.config.TriggerPhrase,
		strconv.Itoa(scope.config.SessionTimeoutMinutes), scope.config.Version}, "\x00"))
	return scope, true, nil
}

func personalZaloSalesAssignmentSessionID(req personalZaloChatbotRequest) string {
	return personalZaloIdentityDigest(strings.Join([]string{"sales_assignment", req.TenantID, req.ChannelID, req.AccountExternalID, req.SenderID}, "\x00"))
}

// A real tenant member must be linked by this channel's staff whitelist or a
// verified staff identity link, or write from their own Zalo. Multiple distinct
// mappings fail closed.
func personalZaloSalesAssignmentUser(database *gorm.DB, channel models.Channel, sender string, lock bool) (string, error) {
	lockRows := func(query *gorm.DB) *gorm.DB {
		if lock {
			return query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		return query
	}
	var staff []models.ZaloWhitelist
	err := lockRows(database.Model(&models.ZaloWhitelist{})).Select("id", "user_id").
		Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND status = ?",
			channel.TenantID, channel.ID, sender, "active").Find(&staff).Error
	if err != nil {
		return "", err
	}
	if len(staff) == 0 {
		var targetIDs []string
		err = lockRows(personalZaloIdentityLinks(database, channel)).
			Where("kind = ? AND sender_id = ? AND verified_at IS NOT NULL", personalZaloStaffIdentity, sender).
			Pluck("target_id", &targetIDs).Error
		if err != nil {
			return "", err
		}
		if len(targetIDs) > 0 {
			err = lockRows(personalZaloStaffOptions(database, channel)).Select("zalo_whitelist.id", "zalo_whitelist.user_id").
				Where("zalo_whitelist.id IN ?", targetIDs).Find(&staff).Error
			if err != nil {
				return "", err
			}
		}
		if len(staff) == 0 {
			if staff, err = ownZaloStaff(database, channel, sender, lock); err != nil || len(staff) == 0 {
				return "", err
			}
		}
	}
	userID := staff[0].UserID
	if userID == "" {
		return "", nil
	}
	for _, row := range staff[1:] {
		if row.UserID != userID {
			return "", nil
		}
	}
	var member models.UserTenant
	err = lockRows(database.Model(&models.UserTenant{})).Joins("JOIN users ON users.id = user_tenants.user_id").
		Where("user_tenants.tenant_id = ? AND user_tenants.user_id = ?", channel.TenantID, userID).
		Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil || !middleware.HasPermission(member.Role, member.Permissions, "sales_missions", "w") {
		return "", err
	}
	return member.UserID, nil
}

func handlePersonalZaloSalesAssignment(c *gin.Context, ctx context.Context, cfg *config.Config,
	req personalZaloChatbotRequest, text string, now time.Time) bool {
	scope, enabled, err := loadPersonalZaloSalesAssignmentScope(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !enabled {
		return false
	}
	database := db.DB.WithContext(ctx)
	id := personalZaloSalesAssignmentSessionID(req)
	var row models.SalesAssignmentSession
	err = database.Where("id = ?", id).Take(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	trigger := salesmissions.MatchAssignmentTrigger(text, scope.config.TriggerPhrase)
	sameBinding := row.Binding == scope.binding
	active := sameBinding && row.Draft != "" && now.Before(row.ExpiresAt)
	replay := sameBinding && now.Before(row.ExpiresAt) && req.MessageID == row.LastMessageID
	if !trigger && !active && !replay {
		return false
	}

	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !approved {
		c.Status(http.StatusNoContent)
		return true
	}
	userID, err := personalZaloSalesAssignmentUser(database, scope.channel, req.SenderID, false)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if userID == "" || (row.UserID != userID && !trigger) {
		c.Status(http.StatusNoContent)
		return true
	}
	if replay && row.UserID == userID {
		writePersonalZaloSalesAssignmentReply(c, cfg.EncryptionKey, req, scope.binding, userID, row.LastReply)
		return true
	}
	if req.SentAt.Truncate(time.Millisecond).Before(row.LastSentAt) {
		c.Status(http.StatusNoContent)
		return true
	}

	var result salesmissions.AssignmentIntakeResult
	var session salesmissions.AssignmentIntakeSession
	if trigger {
		result = salesmissions.BeginAssignmentIntake(scope.agent.Key)
	} else {
		if err := json.Unmarshal([]byte(row.Draft), &session); err != nil {
			c.Status(http.StatusServiceUnavailable)
			return true
		}
		// Keep pairing codes out of the intake model and close any active draft.
		if _, verify := personalZaloVerificationCommand(text); verify {
			text = "hủy"
		}
		var extraction *salesmissions.AssignmentIntakeExtraction
		if salesmissions.AssignmentIntakeNeedsExtraction(session, text) {
			extraction = extractPersonalZaloSalesAssignment(ctx, cfg, req.TenantID, session, text)
		}
		result = salesmissions.AdvanceAssignmentIntake(session, text, extraction)
	}

	next := models.SalesAssignmentSession{
		ID: id, TenantID: req.TenantID, UserID: userID, Binding: scope.binding, Revision: row.Revision + 1,
		LastMessageID: req.MessageID, LastSentAt: req.SentAt.Truncate(time.Millisecond),
		ExpiresAt: now.Add(time.Duration(scope.config.SessionTimeoutMinutes) * time.Minute),
	}
	if result.Action == salesmissions.AssignmentIntakeCreate {
		next.LastReply = "Đã giao nhiệm vụ cho Sales Agent. Bạn có thể xem trong Agents AI → Nhiệm vụ bán hàng."
		mission, err := salesmissions.CreateFromAssignment(ctx, req.TenantID, userID, *result.Input, func(tx *gorm.DB) error {
			if err := checkSalesAssignmentCreateAccess(tx, req, scope, userID); err != nil {
				return err
			}
			return saveSalesAssignmentTurn(tx, row.Revision, next)
		})
		if err == nil {
			eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			realtime.Publish(eventCtx, req.TenantID, realtime.EventSalesMissionsUpdated)
			db.LogActivity(req.TenantID, userID, "", "sales_mission.create", "sales_mission", mission.ID, mission.Title, "", "")
			writePersonalZaloSalesAssignmentReply(c, cfg.EncryptionKey, req, scope.binding, userID, next.LastReply)
			return true
		}
		var field *salesmissions.FieldError
		if errors.As(err, &field) {
			result = salesmissions.RecoverAssignmentIntake(session, field)
		} else {
			salesAssignmentTurnError(c, err)
			return true
		}
	}

	if result.Action != salesmissions.AssignmentIntakeEnd {
		data, err := json.Marshal(result.Session)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return true
		}
		next.Draft = string(data)
	}
	next.LastReply = result.Message[:personalZaloTextBoundary(result.Message, personalZaloTextLimit)]
	if err := saveSalesAssignmentTurn(database, row.Revision, next); err != nil {
		salesAssignmentTurnError(c, err)
		return true
	}
	writePersonalZaloSalesAssignmentReply(c, cfg.EncryptionKey, req, scope.binding, userID, next.LastReply)
	return true
}

func salesAssignmentTurnError(c *gin.Context, err error) {
	if errors.Is(err, errSalesAssignmentRevoked) {
		c.Status(http.StatusNoContent)
		return
	}
	if !errors.Is(err, errSalesAssignmentStale) {
		log.Printf("[sales-assignment] unable to advance turn: %T", err)
	}
	c.Status(http.StatusServiceUnavailable)
}

func saveSalesAssignmentTurn(database *gorm.DB, previous uint64, row models.SalesAssignmentSession) error {
	var saved *gorm.DB
	if previous == 0 {
		saved = database.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
	} else {
		saved = database.Model(&models.SalesAssignmentSession{}).Where("id = ? AND revision = ?", row.ID, previous).
			Select("binding", "user_id", "revision", "expires_at", "last_message_id", "last_sent_at", "draft", "last_reply").Updates(&row)
	}
	if saved.Error != nil {
		return saved.Error
	}
	if saved.RowsAffected != 1 {
		return errSalesAssignmentStale
	}
	return nil
}

func checkSalesAssignmentCreateAccess(tx *gorm.DB, req personalZaloChatbotRequest, scope personalZaloSalesAssignmentScope, userID string) error {
	lock := clause.Locking{Strength: "UPDATE"}
	var tenant models.Tenant
	err := tx.Clauses(lock).Select("id").Where("id = ?", req.TenantID).Take(&tenant).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}

	var channel models.Channel
	err = tx.Clauses(lock).
		Where("id = ? AND tenant_id = ? AND is_active = ? AND external_id = ?", req.ChannelID, req.TenantID, true, req.AccountExternalID).
		Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}
	currentConfig, err := parsePersonalZaloSalesAssignmentConfig(channel)
	if err != nil || currentConfig != scope.config {
		return errSalesAssignmentRevoked
	}
	var approval models.PersonalZaloThreadApproval
	err = tx.Clauses(lock).Where(
		"channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ? AND status = ? AND present = ?",
		req.ChannelID, req.AccountExternalID, req.ThreadType, req.ThreadID, personalZaloApproved, true).
		Take(&approval).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil &&
		(req.SentAt.Before(approval.FirstSeenAt) || (approval.DecidedAt != nil && req.SentAt.Before(*approval.DecidedAt)))) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}
	var agent models.AIAgent
	err = tx.Clauses(lock).
		Where("id = ? AND tenant_id = ? AND kind = ? AND is_active = ?", scope.agent.ID, req.TenantID, agents.KindSales, true).Take(&agent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && agents.FromModel(agent).Options.AssignmentChannelID != req.ChannelID) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}
	enabled, err := agentswitch.Enabled(tx.Clauses(lock), req.TenantID)
	if err != nil {
		return err
	}
	if !enabled {
		return errSalesAssignmentRevoked
	}
	var team models.AITeam
	err = tx.Clauses(lock).Where("tenant_id = ? AND kind = ?", req.TenantID, agents.KindSales).Order("created_at, id").First(&team).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !team.IsActive) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}
	var member models.AITeamMember
	err = tx.Clauses(lock).Where("tenant_id = ? AND team_id = ? AND agent_id = ? AND enabled = ?", req.TenantID, team.ID, agent.ID, true).Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errSalesAssignmentRevoked
	}
	if err != nil {
		return err
	}
	currentID, err := personalZaloSalesAssignmentUser(tx, channel, req.SenderID, true)
	if err == nil && currentID != userID {
		return errSalesAssignmentRevoked
	}
	return err
}

func extractPersonalZaloSalesAssignment(ctx context.Context, cfg *config.Config, tenantID string,
	session salesmissions.AssignmentIntakeSession, text string) *salesmissions.AssignmentIntakeExtraction {
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, salesAssignmentAITask)
	if err != nil || resolved.Client == nil {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	analyze := resolved.Client.AnalyzeChat
	if jsonProvider, ok := resolved.Client.(ai.JSONProvider); ok {
		analyze = jsonProvider.AnalyzeJSON
	}
	input, _ := json.Marshal(struct {
		Message string `json:"message"`
	}{Message: text})
	reply, err := analyze(callCtx, salesmissions.AssignmentIntakeExtractionPrompt(session), string(input))
	engine.RecordAITask(ctx, tenantID, salesAssignmentAITask, resolved, reply, err)
	if err != nil {
		return nil
	}
	extraction, err := salesmissions.DecodeAssignmentIntakeExtraction(reply.Content)
	if err != nil {
		return nil
	}
	return &extraction
}

func writePersonalZaloSalesAssignmentReply(c *gin.Context, key string, req personalZaloChatbotRequest, binding, userID, reply string) {
	if reply == "" {
		c.Status(http.StatusNoContent)
		return
	}
	if key == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	claims := personalZaloDeliveryClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: personalZaloDeliveryBinding(req), ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute))},
		Role:             salesAssignmentDeliveryRole, IdentityID: userID, Permissions: binding, TextDigest: personalZaloIdentityDigest(reply),
	}
	token, err := signPersonalZaloDeliveryClaims(key, claims)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reply": reply, "delivery_token": token})
}

func checkPersonalZaloSalesAssignmentDelivery(c *gin.Context, ctx context.Context, key string, req personalZaloChatbotRequest) bool {
	var claims personalZaloDeliveryClaims
	_, err := jwt.ParseWithClaims(req.DeliveryToken, &claims, func(*jwt.Token) (any, error) {
		return personalZaloDeliveryKey(key), nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloDeliveryBinding(req)))
	if claims.Role != salesAssignmentDeliveryRole {
		return false
	}
	if key == "" || err != nil || req.DeliveryPart != "text" || req.DeliveryDigest != claims.TextDigest {
		c.Status(http.StatusNoContent)
		return true
	}
	scope, enabled, err := loadPersonalZaloSalesAssignmentScope(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !enabled || scope.binding != claims.Permissions {
		c.Status(http.StatusNoContent)
		return true
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil || !approved {
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
		} else {
			c.Status(http.StatusNoContent)
		}
		return true
	}
	userID, err := personalZaloSalesAssignmentUser(db.DB.WithContext(ctx), scope.channel, req.SenderID, false)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if userID == "" || userID != claims.IdentityID {
		c.Status(http.StatusNoContent)
		return true
	}
	var row models.SalesAssignmentSession
	err = db.DB.WithContext(ctx).Select("last_reply").
		Where("id = ? AND binding = ? AND user_id = ? AND last_message_id = ? AND expires_at > ?",
			personalZaloSalesAssignmentSessionID(req), scope.binding, userID, req.MessageID, time.Now()).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && personalZaloIdentityDigest(row.LastReply) != claims.TextDigest) {
		c.Status(http.StatusNoContent)
		return true
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	c.JSON(http.StatusOK, gin.H{"allowed": true})
	return true
}
