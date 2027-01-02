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
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

const personalZaloDirectProtocol = "personal-zalo-chatbot-v3"

// A persisted reply must still belong to the same turn, recipient and grant
// when its text or image reaches the head of the gateway's rate limiter.
type personalZaloDeliveryClaims struct {
	jwt.RegisteredClaims
	Role        string `json:"role,omitempty"`
	IdentityID  string `json:"identity,omitempty"`
	Permissions string `json:"permissions,omitempty"`
	Credential  string `json:"credential,omitempty"`
	TextDigest  string `json:"text_hash"`
	ImageID     string `json:"image_id,omitempty"`
	ImageDigest string `json:"image_hash,omitempty"`
	ImageSource string `json:"image_source,omitempty"`
	GroupAccess string `json:"group_access,omitempty"`
	// Assistants: the reply may tell what the recipient's personal assistants
	// did.
	Assistants *engine.AssistantsGrant `json:"assistants,omitempty"`
	// SecondBrain is whose note draft the reply may show, with the code that
	// saves it.
	SecondBrain string `json:"second_brain,omitempty"`
}

func personalZaloDeliveryKey(key string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("cqa-personal-zalo-delivery-v3"))
	return mac.Sum(nil)
}

func personalZaloDeliveryBinding(req personalZaloChatbotRequest) string {
	return personalZaloIdentityDigest(strings.Join([]string{req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadID, req.SenderID, req.MessageID, req.SentAt.UTC().Format(time.RFC3339Nano)}, "\x00"))
}

func signPersonalZaloDeliveryClaims(key string, claims personalZaloDeliveryClaims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(personalZaloDeliveryKey(key))
}

func writePersonalZaloGroupReply(c *gin.Context, ctx context.Context, key string, req personalZaloChatbotRequest,
	response gin.H, identity personalZaloERPIdentity, grant personalZaloDirectGrant,
) {
	reply, _ := response["reply"].(string)
	access := req.groupAccess
	if key == "" || reply == "" || req.ThreadType != personalZaloThreadGroup || access == nil || !access.Allowed {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	channel, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, agentswitch.SettingKey)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !enabled || !approved || !personalZaloChatbotMasterEnabled(settings) || channel.ExternalID != req.AccountExternalID {
		c.Status(http.StatusNoContent)
		return
	}
	matches, err := access.StillMatches(ctx, channel, req.ThreadID, req.SenderID)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !matches {
		c.Status(http.StatusNoContent)
		return
	}
	claims := personalZaloDeliveryClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: personalZaloDeliveryBinding(req), ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute))},
		Role:             identity.AgentType, IdentityID: identity.ID, Permissions: grant.grantHash,
		TextDigest: personalZaloIdentityDigest(reply), GroupAccess: access.Fingerprint(),
	}
	if grant.turnID != "" {
		claims.Credential = personalZaloIdentityDigest(grant.agentToken)
	}
	token, err := signPersonalZaloDeliveryClaims(key, claims)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	personalzaloalerts.RememberSaid(ctx, req.zaloChat(), reply)
	response["delivery_token"] = token
	c.JSON(http.StatusOK, response)
}

func writePersonalZaloDirectReply(c *gin.Context, key string, req personalZaloChatbotRequest, response gin.H, identity personalZaloERPIdentity, grant personalZaloDirectGrant) {
	if key == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	claims := personalZaloDeliveryClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: personalZaloDeliveryBinding(req), ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute))},
		Role:             identity.AgentType, IdentityID: identity.ID, Permissions: grant.grantHash,
		TextDigest: personalZaloIdentityDigest(response["reply"].(string)), Assistants: grant.assistantsGrant,
	}
	if grant.turnID != "" {
		claims.Credential = personalZaloIdentityDigest(grant.agentToken)
	}
	if grant.secondBrain != nil {
		claims.SecondBrain = grant.secondBrain.UserID
	}
	images, _ := response["images"].([]personalZaloKnowledgeImage)
	// Older gateways only decode one image and only use the top-level token.
	if !req.MultipleImages && len(images) > 1 {
		images = images[:1]
	}
	if len(images) == 1 && !images[0].Ephemeral && (!req.MultipleImages || !images[0].product) {
		imageHash := sha256.Sum256(images[0].Data)
		claims.ImageID, claims.ImageDigest = images[0].ID, hex.EncodeToString(imageHash[:])
		if images[0].product {
			claims.ImageSource = "product"
		}
	}
	token, err := signPersonalZaloDeliveryClaims(key, claims)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	for i := range images {
		imageClaims := claims
		imageClaims.TextDigest = ""
		imageClaims.ImageSource = ""
		imageHash := sha256.Sum256(images[i].Data)
		imageClaims.ImageID, imageClaims.ImageDigest = images[i].ID, hex.EncodeToString(imageHash[:])
		if images[i].Ephemeral {
			imageClaims.ImageSource = personalZaloSePayImageSource
		} else if images[i].product {
			imageClaims.ImageSource = "product"
		}
		images[i].DeliveryToken, err = signPersonalZaloDeliveryClaims(key, imageClaims)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
	}
	if len(images) > 0 {
		response["images"] = images
	}
	response["delivery_token"] = token
	personalzaloalerts.RememberSaid(c, req.zaloChat(), response["reply"].(string))
	c.JSON(http.StatusOK, response)
}

func checkPersonalZaloDelivery(c *gin.Context, ctx context.Context, key string, channel models.Channel, req personalZaloChatbotRequest, settings map[string]models.AppSetting) {
	var claims personalZaloDeliveryClaims
	var currentPermissions *engine.GroupPermissionContext
	group := req.ThreadType == personalZaloThreadGroup
	accountMatches := personalZaloIdentityAccountMatches(channel, req) || (group &&
		channel.ChannelType == "personal_zalo_import" && channel.TenantID == req.TenantID && channel.ID == req.ChannelID &&
		channel.ExternalID == req.AccountExternalID && personalZaloUIDPattern.MatchString(req.SenderID) &&
		req.SenderID != req.AccountExternalID && personalZaloUIDPattern.MatchString(req.ThreadID))
	if key == "" || !accountMatches {
		c.Status(http.StatusNoContent)
		return
	}
	_, err := jwt.ParseWithClaims(req.DeliveryToken, &claims, func(*jwt.Token) (any, error) { return personalZaloDeliveryKey(key), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithSubject(personalZaloDeliveryBinding(req)))
	if err != nil || group != (claims.GroupAccess != "") || (req.DeliveryPart == "text" && req.DeliveryDigest != claims.TextDigest) ||
		(req.DeliveryPart == "image" && (claims.ImageID == "" || req.DeliveryDigest != claims.ImageDigest)) {
		c.Status(http.StatusNoContent)
		return
	}
	if group {
		if req.DeliveryPart != "text" || claims.GroupAccess == "" {
			c.Status(http.StatusNoContent)
			return
		}
		access, err := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if !access.Allowed || access.Fingerprint() != claims.GroupAccess {
			c.Status(http.StatusNoContent)
			return
		}
		// The signed hash proves this is still the access the reply was
		// made under: it is this delivery's arrival scope.
		req.groupAccess = &access
	}
	if ok, err := personalZaloAssistantsStill(ctx, req, claims.Assistants); err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	} else if !ok {
		c.Status(http.StatusNoContent)
		return
	}
	if claims.SecondBrain != "" {
		userID, err := personalZaloAssistantsUser(ctx, req)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if userID != claims.SecondBrain {
			c.Status(http.StatusNoContent)
			return
		}
	}
	if claims.Role != "" {
		identity, err := personalZaloOrderIdentity(ctx, channel, req)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if identity.AgentType != claims.Role || identity.ID != claims.IdentityID {
			c.Status(http.StatusNoContent)
			return
		}
		if claims.Permissions != "" {
			if !erpActiveForRole(settings, identity.AgentType) {
				c.Status(http.StatusNoContent)
				return
			}
			current, err := resolvePersonalZaloIdentityPermissions(ctx, req, identity)
			if errors.Is(err, errPersonalZaloGroupScopeChanged) {
				c.Status(http.StatusNoContent)
				return
			}
			if err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			token := strings.TrimSpace(settings["ai_agent_erp_token_"+identity.AgentType].ValuePlain)
			if token == "" && identity.AgentType == "private" {
				token = strings.TrimSpace(settings["ai_agent_erp_token"].ValuePlain)
			}
			if claims.Permissions != personalZaloPermissionsHash(current) || (claims.Credential != "" && claims.Credential != personalZaloIdentityDigest(token)) {
				c.Status(http.StatusNoContent)
				return
			}
			currentPermissions = &current
		}
	}
	if req.DeliveryPart == "image" {
		if claims.ImageSource == personalZaloSePayImageSource {
			if !personalZaloSePayReportAllowed(ctx, key, req, claims.Role, claims.ImageID) {
				c.Status(http.StatusNoContent)
				return
			}
			c.JSON(http.StatusOK, gin.H{"allowed": true})
			return
		}
		if claims.ImageSource == "product" {
			if currentPermissions == nil {
				c.Status(http.StatusNoContent)
				return
			}
			if _, err := workers.LoadPersonalZaloProductAdviceImage(ctx, currentPermissions, claims.ImageID); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					c.Status(http.StatusNoContent)
				} else {
					c.Status(http.StatusServiceUnavailable)
				}
				return
			}
			c.JSON(http.StatusOK, gin.H{"allowed": true})
			return
		}
		images, err := engine.LoadDeliverableKnowledgeReplyImageMetadata(ctx, req.TenantID, claims.Role, claims.ImageID)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		if len(images) == 0 {
			c.Status(http.StatusNoContent)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"allowed": true})
}
