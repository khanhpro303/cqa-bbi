package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

type personalZaloInternbotDelivery struct {
	GroupID          string                       `json:"group_id"`
	Text             string                       `json:"text"`
	Token            string                       `json:"token"`
	Images           []personalZaloKnowledgeImage `json:"images,omitempty"`
	WorkEventReceipt bool                         `json:"work_event_receipt,omitempty"`
}

type personalZaloInternbotClaims struct {
	jwt.RegisteredClaims
	GroupID           string   `json:"group_id"`
	Version           string   `json:"version"`
	IdentityID        string   `json:"identity,omitempty"`
	Permissions       string   `json:"permissions,omitempty"`
	Credential        string   `json:"credential,omitempty"`
	ComplaintCustomer string   `json:"complaint_customer,omitempty"`
	GroupAccess       string   `json:"group_access,omitempty"`
	Part              string   `json:"part"`
	Digest            string   `json:"hash"`
	ImageID           string   `json:"image_id,omitempty"`
	Product           bool     `json:"product,omitempty"`
	WorkEvents        []string `json:"work_events,omitempty"`
}

func personalZaloInternbotSigningKey(key string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("cqa-personal-zalo-internbot-delivery-v1"))
	return mac.Sum(nil)
}

func personalZaloInternbotBinding(req personalZaloChatbotRequest) string {
	return personalZaloIdentityDigest(req.ThreadType + "\x00" + personalZaloDeliveryBinding(req))
}

func buildPersonalZaloInternbotDelivery(key string, req personalZaloChatbotRequest, mode personalZaloInternbotConfig,
	identity personalZaloERPIdentity, grant personalZaloDirectGrant, text string, images []personalZaloKnowledgeImage, workEvents ...string) (personalZaloInternbotDelivery, error) {
	if key == "" {
		return personalZaloInternbotDelivery{}, errors.New("Internbot signing is unavailable")
	}
	delivery := personalZaloInternbotDelivery{GroupID: mode.SupervisorGroupID, Text: text, Images: images, WorkEventReceipt: len(workEvents) > 0}
	claims := personalZaloInternbotClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   personalZaloInternbotBinding(req),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
		},
		GroupID: mode.SupervisorGroupID, Version: mode.Version, IdentityID: identity.ID,
		Part: "text", Digest: personalZaloIdentityDigest(text), WorkEvents: workEvents,
	}
	if len(workEvents) != 0 {
		claims.ID = uuid.NewString()
	}
	if grant.complaintCRMCode != "" {
		claims.ComplaintCustomer = personalZaloIdentityDigest(grant.complaintCRMCode)
	}
	if req.ThreadType == personalZaloThreadGroup {
		// Every group draft signs the access its turn arrived under, as a
		// Chatbot group reply does (writePersonalZaloGroupReply).
		if req.groupAccess == nil {
			return personalZaloInternbotDelivery{}, errors.New("an Internbot group draft needs its turn's arrival access")
		}
		claims.GroupAccess = personalZaloGroupAccessHash(*req.groupAccess)
	}
	if grant.turnID != "" {
		claims.Permissions = grant.grantHash
		claims.Credential = personalZaloIdentityDigest(grant.agentToken)
	}
	signingKey := personalZaloInternbotSigningKey(key)
	sign := func(claims personalZaloInternbotClaims) (string, error) {
		return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(signingKey)
	}
	var err error
	delivery.Token, err = sign(claims)
	if err != nil {
		return personalZaloInternbotDelivery{}, err
	}
	claims.WorkEvents = nil
	for i, image := range images {
		digest := sha256.Sum256(image.Data)
		claims.Part, claims.Digest, claims.ImageID, claims.Product = "image", hex.EncodeToString(digest[:]), image.ID, image.product
		delivery.Images[i].DeliveryToken, err = sign(claims)
		if err != nil {
			return personalZaloInternbotDelivery{}, err
		}
	}
	return delivery, nil
}

func NewPersonalZaloInternbotDeliveryHandler(cfg *config.Config) gin.HandlerFunc {
	keys := append([]string{"chatbot_active", "ai_agent_erp_token_public"}, erpActivationKeys...)
	return func(c *gin.Context) {
		var body struct {
			personalZaloChatbotRequest
			SupervisorGroupID string `json:"supervisor_group_id" binding:"required"`
			ConfirmWorkEvents bool   `json:"confirm_work_events,omitempty"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		req := body.personalZaloChatbotRequest
		if req.RequestID != c.GetString("internal_request_id") {
			c.Status(http.StatusUnauthorized)
			return
		}
		if cfg.EncryptionKey == "" || req.DeliveryToken == "" || req.DeliveryPart == "" || req.DeliveryDigest == "" ||
			req.DeliveryReceipt != "" || !personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
			!personalZaloUIDPattern.MatchString(body.SupervisorGroupID) || !normalizePersonalZaloChatbotRequest(&req) ||
			(req.ThreadType == personalZaloThreadUser && req.SchemaVersion != personalZaloDirectProtocol) {
			c.Status(http.StatusNoContent)
			return
		}

		var claims personalZaloInternbotClaims
		options := []jwt.ParserOption{jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloInternbotBinding(req))}
		if body.ConfirmWorkEvents {
			// This request only acknowledges a send that already happened.
			// An authorization to send still expires after 15 minutes.
			options = append(options, jwt.WithLeeway(24*time.Hour))
		}
		_, err := jwt.ParseWithClaims(req.DeliveryToken, &claims,
			func(*jwt.Token) (any, error) { return personalZaloInternbotSigningKey(cfg.EncryptionKey), nil }, options...)
		if err != nil || claims.GroupID != body.SupervisorGroupID || claims.Part != req.DeliveryPart || claims.Digest != req.DeliveryDigest {
			c.Status(http.StatusNoContent)
			return
		}

		ctx := c.Request.Context()
		if body.ConfirmWorkEvents {
			if claims.Part != "text" || len(claims.WorkEvents) == 0 {
				c.Status(http.StatusNoContent)
				return
			}
			// The signed receipt is already bound to the exact original
			// account, message, text and supervisor group. A later policy
			// change can prevent sends but must not discard this receipt.
			confirmed, err := internbotWorkEventDelivery(ctx, req, claims.WorkEvents, true)
			switch {
			case err != nil:
				c.Status(http.StatusServiceUnavailable)
			case !confirmed:
				c.Status(http.StatusNoContent)
			default:
				c.Status(http.StatusOK)
			}
			return
		}
		channel, mode, err := personalZaloInternbotChannel(ctx, req)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.Status(http.StatusNoContent)
			return
		}
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if mode.Version != claims.Version || mode.SupervisorGroupID != claims.GroupID {
			c.Status(http.StatusNoContent)
			return
		}
		eligible, err := personalZaloInternbotEligible(ctx, channel, req, mode)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if !eligible {
			c.Status(http.StatusNoContent)
			return
		}
		settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, keys...)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if !personalZaloChatbotMasterEnabled(settings) {
			c.Status(http.StatusNoContent)
			return
		}
		allowed, err := authorizePersonalZaloInternbotContent(ctx, channel, req, claims, settings)
		switch {
		case err != nil:
			c.Status(http.StatusServiceUnavailable)
		case !allowed:
			c.Status(http.StatusNoContent)
		default:
			if len(claims.WorkEvents) != 0 {
				c.Status(authorizeInternbotWorkEvents(ctx, req, claims))
				return
			}
			c.Status(http.StatusOK)
		}
	}
}

// A prepared notice can overlap another turn's notice. Reserve the entire
// bundle atomically so neither a second gateway nor a partial bundle can send
// an event while its first attempt is in flight.
var reserveInternbotWorkEvents = redis.NewScript(`
for _, key in ipairs(KEYS) do
  local current = redis.call("GET", key)
  if current and current ~= ARGV[1] then return 0 end
end
for _, key in ipairs(KEYS) do
  redis.call("PSETEX", key, ARGV[2], ARGV[1])
end
return 1
`)

func authorizeInternbotWorkEvents(ctx context.Context, req personalZaloChatbotRequest, claims personalZaloInternbotClaims) int {
	pending, err := internbotWorkEventDelivery(ctx, req, claims.WorkEvents, false)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if !pending {
		return http.StatusConflict
	}
	if db.RedisClient == nil {
		return http.StatusServiceUnavailable
	}
	owner := claims.ID
	if owner == "" {
		// Drafts issued immediately before the upgrade have no JTI.
		owner = personalZaloIdentityDigest(claims.Subject + "\x00" + claims.Digest)
	}
	keys := make([]string, 0, len(claims.WorkEvents))
	for _, id := range claims.WorkEvents {
		keys = append(keys, "internbot-work-event:{"+personalZaloIdentityDigest(req.TenantID)+"}:"+id)
	}
	reserved, err := reserveInternbotWorkEvents.Run(ctx, db.RedisClient, keys, owner, (2 * time.Minute).Milliseconds()).Int()
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if reserved == 0 {
		return http.StatusTooEarly
	}
	// Acknowledgment can happen while a competing preflight waits for Redis.
	pending, err = internbotWorkEventDelivery(ctx, req, claims.WorkEvents, false)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if !pending {
		return http.StatusConflict
	}
	return http.StatusOK
}

// internbotWorkEventDelivery uses the signed event IDs and original chat
// binding to acknowledge the text that actually reached the supervisors.
func internbotWorkEventDelivery(ctx context.Context, req personalZaloChatbotRequest, ids []string, confirm bool) (bool, error) {
	work := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).Select("id").
		Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND case_kind = ?",
			req.TenantID, req.ChannelID, req.ThreadType, req.ThreadID, "internal_work")
	complaints := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).Select("id").
		Where("tenant_id = ? AND case_kind = ?", req.TenantID, "complaint")
	events := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Where("tenant_id = ? AND id IN ?", req.TenantID, ids).
		Where("((case_id IN (?) AND kind IN ?) OR (case_id IN (?) AND turn_id = ? AND actor = ? AND kind IN ?))",
			work, []string{"opened", "followup"}, complaints, personalZaloComplaintTurnID(req), "bot", []string{"opened", "followup", "reopened"})
	var eligible int64
	query := events.Session(&gorm.Session{})
	if !confirm {
		query = query.Where("staff_notified = ?", false)
	}
	if err := query.Count(&eligible).Error; err != nil || eligible != int64(len(ids)) {
		return false, err
	}
	if confirm {
		return true, events.Update("staff_notified", true).Error
	}
	return true, nil
}

func authorizePersonalZaloInternbotContent(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest,
	claims personalZaloInternbotClaims, settings map[string]models.AppSetting) (bool, error) {
	allowed, err := personalZaloGroupAccessForSideEffect(ctx, channel, req)
	if err != nil || !allowed {
		return false, err
	}
	if req.ThreadType == personalZaloThreadGroup {
		// Each part goes out only while the group still gives the sender
		// the access the draft signed (its turn's arrival access), as for a
		// Chatbot group reply; that access is then this delivery's scope.
		access, err := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
		if err != nil {
			return false, err
		}
		if claims.GroupAccess == "" || personalZaloGroupAccessHash(access) != claims.GroupAccess {
			return false, nil
		}
		req.groupAccess = &access
	}
	identity, staff, err := personalZaloInternbotIdentity(ctx, channel, req)
	if err != nil || staff || identity.ID != claims.IdentityID {
		return false, err
	}

	var permissions *engine.GroupPermissionContext
	if claims.ComplaintCustomer != "" {
		if identity.CRMGroupID == "" {
			return false, nil
		}
		current, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
		if errors.Is(err, errPersonalZaloGroupScopeChanged) {
			return false, nil
		}
		if err != nil || current.CustomerCode == "" || personalZaloIdentityDigest(current.CustomerCode) != claims.ComplaintCustomer {
			return false, err
		}
	}
	if claims.Permissions != "" {
		credential := strings.TrimSpace(settings["ai_agent_erp_token_public"].ValuePlain)
		if identity.AgentType != "public" || !erpActiveForRole(settings, identity.AgentType) ||
			credential == "" || personalZaloIdentityDigest(credential) != claims.Credential {
			return false, nil
		}
		current, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
		if errors.Is(err, errPersonalZaloGroupScopeChanged) {
			return false, nil
		}
		if err != nil || personalZaloPermissionsHash(current) != claims.Permissions {
			return false, err
		}
		permissions = &current
	}
	if claims.Part == "text" {
		return true, nil
	}
	if claims.ImageID == "" {
		return false, nil
	}
	if claims.Product {
		if permissions == nil {
			return false, nil
		}
		_, err := workers.LoadPersonalZaloProductAdviceImage(ctx, permissions, claims.ImageID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	images, err := engine.LoadDeliverableKnowledgeReplyImageMetadata(ctx, req.TenantID, identity.AgentType, claims.ImageID)
	return len(images) > 0, err
}
