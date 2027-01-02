package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/intake"
)

// answerPersonalZaloLongText tells a person who trains the vault that their
// message was too long to read (personalZaloChatbotRequest.TextTooLong). For
// everyone else nothing happens, as when the gateway kept such a message to
// itself: nothing else may work on a text that was cut.
func (ai personalZaloAI) answerPersonalZaloLongText(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, internbotOnly bool) int {
	if internbotOnly || req.ThreadType != personalZaloThreadUser || len(req.InternbotTurnMessages) > 0 {
		return http.StatusNoContent
	}
	// Nearly everyone stops here.
	if personalZaloSecondBrain(ctx, req, personalZaloERPIdentity{AgentType: agents.TierPrivate}) == nil {
		return http.StatusNoContent
	}
	fail := func(step string, err error) int {
		log.Printf("[second-brain] channel %s: answer a message that is too long, %s: %v", req.ChannelID, step, err)
		return http.StatusServiceUnavailable
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, ai.settingKeys...)
	if err != nil {
		return fail("settings", err)
	}
	if !personalZaloChatbotMasterEnabled(settings) {
		return http.StatusNoContent
	}
	channel, mode, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusNoContent
	}
	if err != nil {
		return fail("channel", err)
	}
	if mode.Mode == "internbot" {
		if eligible, err := personalZaloInternbotEligible(ctx, channel, req, mode); err != nil {
			return fail("mode", err)
		} else if !eligible {
			return http.StatusNoContent
		}
	} else {
		chatbot, enabled, err := personalZaloChatbotChannel(ctx, req)
		if err != nil {
			return fail("mode", err)
		}
		if !enabled || chatbot.ExternalID != req.AccountExternalID {
			return http.StatusNoContent
		}
		if approved, err := personalZaloThreadApproved(ctx, req); err != nil {
			return fail("approval", err)
		} else if !approved {
			return http.StatusNoContent
		}
		session, err := parsePersonalZaloSessionConfig(channel, ai.cfg)
		if err != nil {
			return fail("session", err)
		}
		session.KeywordWithText = intake.ParseMode(settings[intake.SessionSetting].ValuePlain).For(true)
		defer ai.holdPersonalZaloSession(ctx, session, req, personalZaloLongTextHolder, true).release(ctx)
		// A colleague may write to this account without the bot: it stays out of
		// a chat that nobody opened, as with any other message.
		if open, err := personalZaloChatOpen(ctx, session, req); err != nil {
			return fail("session", err)
		} else if !open {
			return http.StatusNoContent
		}
	}
	identity, err := personalZaloOrderIdentity(ctx, channel, req)
	if err != nil {
		return fail("identity", err)
	}
	grant := personalZaloSecondBrain(ctx, req, identity)
	if grant == nil {
		return http.StatusNoContent
	}
	writePersonalZaloDirectReply(c, ai.cfg.EncryptionKey, req, gin.H{"reply": agents.NoteTextTooLong}, identity, personalZaloDirectGrant{secondBrain: grant})
	return c.Writer.Status()
}

// personalZaloChatOpen reports whether the bot answers in the 1:1 chat of req
// now: always without an opening keyword, else while a session runs or when the
// message opens one.
func personalZaloChatOpen(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest) (bool, error) {
	turn := intake.Turn{Text: req.Text}
	if !intake.HasKeyword(session.SessionKeyword) || intake.Decide(turn, session.rules()).Action != intake.Silent {
		return true, nil
	}
	if db.RedisClient == nil {
		return false, nil
	}
	active, err := db.RedisClient.Get(ctx, personalZaloSessionKey(req)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return active != "", err
}
