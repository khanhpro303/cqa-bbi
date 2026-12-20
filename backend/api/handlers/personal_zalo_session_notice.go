package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/workers"
)

// A delayed notice (the scope-wait acknowledgement, the idle-session
// goodbye) waits in the gateway's rate limiter after CQA has checked it. The
// gateway calls CQA back right before the send with the notice's recheck
// token, and CQA runs the same check again: one rule, read at the last
// moment, for every delayed notice.
const personalZaloNoticeRecheckTTL = 10 * time.Minute

// personalZaloNoticeAudience names what a recheck token is for.
const personalZaloNoticeAudience = "cqa-personal-zalo-notice-recheck"

const (
	personalZaloNoticeScopeWait      = "scope_wait"
	personalZaloNoticeSessionTimeout = "session_timeout"
)

// personalZaloNoticeCheck names a delayed notice and the facts it was
// decided on. allowed is its whole "does the chat still want it" rule.
type personalZaloNoticeCheck struct {
	Kind      string                                     `json:"kind"`
	ScopeWait *workers.PersonalZaloScopeWaitPayload      `json:"scope_wait,omitempty"`
	Timeout   *workers.PersonalZaloSessionTimeoutPayload `json:"timeout,omitempty"`
	// TextDigest: the idle-session text the notice carries; a changed
	// channel text means the channel no longer wants this one.
	TextDigest string `json:"text,omitempty"`
}

type personalZaloNoticeClaims struct {
	jwt.RegisteredClaims
	Check personalZaloNoticeCheck `json:"check"`
}

func personalZaloScopeWaitNotice(payload workers.PersonalZaloScopeWaitPayload) personalZaloNoticeCheck {
	return personalZaloNoticeCheck{Kind: personalZaloNoticeScopeWait, ScopeWait: &payload}
}

func personalZaloSessionTimeoutNotice(payload workers.PersonalZaloSessionTimeoutPayload, text string) personalZaloNoticeCheck {
	return personalZaloNoticeCheck{Kind: personalZaloNoticeSessionTimeout, Timeout: &payload,
		TextDigest: personalZaloIdentityDigest(text)}
}

// chat returns the chat the notice goes to: tenant, channel, account, thread.
func (n personalZaloNoticeCheck) chat() (tenantID, channelID, accountExternalID, threadType, threadID string) {
	switch {
	case n.Kind == personalZaloNoticeScopeWait && n.ScopeWait != nil:
		p := n.ScopeWait
		return p.TenantID, p.ChannelID, p.AccountExternalID, p.ThreadType, p.ThreadID
	case n.Kind == personalZaloNoticeSessionTimeout && n.Timeout != nil:
		p := n.Timeout
		return p.TenantID, p.ChannelID, p.AccountExternalID, p.ThreadType, p.ThreadID
	}
	return "", "", "", "", ""
}

// allowed reports whether the chat still wants the notice now. A database
// error is returned as such, never as "no".
func (n personalZaloNoticeCheck) allowed(ctx context.Context, cfg *config.Config) (bool, error) {
	switch {
	case n.Kind == personalZaloNoticeScopeWait && n.ScopeWait != nil:
		return personalZaloScopeWaitStillWanted(ctx, *n.ScopeWait)
	case n.Kind == personalZaloNoticeSessionTimeout && n.Timeout != nil:
		// The goodbye belongs to the session it closes: a newer session
		// (the customer wrote again meanwhile) makes it obsolete.
		pending, err := personalZaloGoodbyeStillPending(ctx, *n.Timeout)
		if err != nil || !pending {
			return false, err
		}
		current, err := personalZaloTimeoutNoticeText(ctx, cfg, *n.Timeout)
		if err != nil || current == "" {
			return false, err
		}
		return personalZaloIdentityDigest(current) == n.TextDigest, nil
	}
	return false, nil
}

func personalZaloNoticeKey(key string) []byte {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("cqa-personal-zalo-notice-recheck-v1"))
	return mac.Sum(nil)
}

func personalZaloNoticeBinding(tenantID, channelID, accountExternalID, threadType, threadID, textDigest string) string {
	return personalZaloIdentityDigest(strings.Join([]string{tenantID, channelID, accountExternalID, threadType, threadID, textDigest}, "\x00"))
}

// signPersonalZaloNoticeRecheck binds the check to the chat and the exact
// text the gateway is asked to send, byte for byte as CQA sends it (the
// gateway hashes the text it receives, before its own trim).
func signPersonalZaloNoticeRecheck(key string, check personalZaloNoticeCheck, text string, now time.Time) (string, error) {
	if key == "" {
		return "", errors.New("notice signing is unavailable")
	}
	tenantID, channelID, accountExternalID, threadType, threadID := check.chat()
	if tenantID == "" {
		return "", errors.New("notice check names no chat")
	}
	claims := personalZaloNoticeClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: personalZaloNoticeBinding(tenantID, channelID, accountExternalID, threadType, threadID,
				personalZaloIdentityDigest(text)),
			Audience:  jwt.ClaimStrings{personalZaloNoticeAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(personalZaloNoticeRecheckTTL)),
		},
		Check: check,
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(personalZaloNoticeKey(key))
}

// NewPersonalZaloSessionNoticeCheckHandler answers the gateway's last check
// before it sends a delayed notice: 200 {"allowed":true} to send, 204 to skip
// it, 503 when CQA cannot tell (the gateway reports it and CQA retries).
func NewPersonalZaloSessionNoticeCheckHandler(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var body struct {
			RequestID         string `json:"request_id" binding:"required,max=64"`
			TenantID          string `json:"tenant_id" binding:"required,max=36"`
			ChannelID         string `json:"channel_id" binding:"required,max=36"`
			AccountExternalID string `json:"account_external_id" binding:"required"`
			ThreadType        string `json:"thread_type" binding:"required,oneof=user group"`
			ThreadID          string `json:"thread_id" binding:"required"`
			TextDigest        string `json:"text_digest" binding:"required,len=64,hexadecimal"`
			NoticeToken       string `json:"notice_token" binding:"required,max=8192"`
		}
		if c.ShouldBindJSON(&body) != nil || !personalZaloUIDPattern.MatchString(body.AccountExternalID) ||
			!personalZaloUIDPattern.MatchString(body.ThreadID) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		if c.GetString("internal_request_id") != body.RequestID {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
			return
		}
		if cfg == nil || cfg.EncryptionKey == "" {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		var claims personalZaloNoticeClaims
		token, err := jwt.ParseWithClaims(body.NoticeToken, &claims, func(*jwt.Token) (interface{}, error) {
			return personalZaloNoticeKey(cfg.EncryptionKey), nil
		}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(),
			jwt.WithAudience(personalZaloNoticeAudience))
		tenantID, channelID, accountExternalID, threadType, threadID := claims.Check.chat()
		if err != nil || !token.Valid ||
			claims.Subject != personalZaloNoticeBinding(body.TenantID, body.ChannelID, body.AccountExternalID,
				body.ThreadType, body.ThreadID, strings.ToLower(body.TextDigest)) ||
			tenantID != body.TenantID || channelID != body.ChannelID || accountExternalID != body.AccountExternalID ||
			threadType != body.ThreadType || threadID != body.ThreadID {
			// An expired or foreign token never sends: the notice is skipped.
			c.Status(http.StatusNoContent)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Second)
		defer cancel()
		allowed, err := claims.Check.allowed(ctx, cfg)
		switch {
		case err != nil:
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "notice_check_unavailable"})
		case !allowed:
			c.Status(http.StatusNoContent)
		default:
			c.JSON(http.StatusOK, gin.H{"allowed": true})
		}
	}
}
