package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/workers"
)

// personalZaloGoodbyePendingTTL bounds how long a closed session's goodbye
// may still be retried.
const personalZaloGoodbyePendingTTL = 30 * time.Minute

// closeIdlePersonalZaloSession deletes the session key only when it still
// holds this session and nobody has used it since the task was scheduled. In
// the same step it marks the session's goodbye pending (KEYS[2], one marker
// per chat session key, ARGV[4] = personalZaloGoodbyePendingValue), so a retry of
// a goodbye that could not be sent finds it, and a newer session (open, or
// closed with its own goodbye) makes it obsolete.
// 1 = closed now, 0 = already gone or replaced, -1 = still in use.
var closeIdlePersonalZaloSession = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
	return 0
end
if redis.call('PTTL', KEYS[1]) > tonumber(ARGV[2]) then
	return -1
end
redis.call('DEL', KEYS[1])
if KEYS[2] then
	redis.call('SET', KEYS[2], ARGV[4], 'PX', ARGV[3])
end
return 1
`)

// keepPersonalZaloGoodbye leaves the pending marker for ARGV[2] more
// milliseconds (0 removes it), only while it is still this session's: a newer
// session's goodbye keeps its own.
var keepPersonalZaloGoodbye = redis.NewScript(`
local pending = redis.call('GET', KEYS[1])
if pending and string.match(pending, '^(%Z+)%z') == ARGV[1] then
	return redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return 0
`)

// personalZaloGoodbyePendingKey is one marker per chat session key: the
// latest closed session's goodbye replaces an older one's.
func personalZaloGoodbyePendingKey(payload workers.PersonalZaloSessionTimeoutPayload) string {
	digest := sha256.Sum256([]byte(payload.SessionKey))
	return "personal_zalo_goodbye_pending:" + hex.EncodeToString(digest[:])
}

// personalZaloGoodbyePendingValue names the closed session, the idle cutoff
// fixed when it closed, so a retry later still treats a staff reply written
// after that cutoff as an answer, and when it closed: what the person wrote
// before that still belongs to it (reopenPersonalZaloSession).
func personalZaloGoodbyePendingValue(payload workers.PersonalZaloSessionTimeoutPayload, closedAt time.Time) string {
	idleSince := payload.IdleSince
	if idleSince == 0 {
		idleSince = closedAt.Add(-time.Duration(payload.TimeoutMinutes) * time.Minute).UnixMilli()
	}
	return strings.Join([]string{payload.SessionID, strconv.FormatInt(idleSince, 10), strconv.FormatInt(closedAt.UnixMilli(), 10)}, "\x00")
}

// personalZaloGoodbyePending returns the idle cutoff of this session's
// goodbye while it is still the chat's latest (pending, and no session open
// under its key). A Redis error is returned as such.
func personalZaloGoodbyePending(ctx context.Context, payload workers.PersonalZaloSessionTimeoutPayload) (time.Time, bool, error) {
	if db.RedisClient == nil {
		return time.Time{}, false, errors.New("Redis is required for personal Zalo session goodbyes")
	}
	pending, err := db.RedisClient.Get(ctx, personalZaloGoodbyePendingKey(payload)).Result()
	if errors.Is(err, redis.Nil) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	sessionID, rest, found := strings.Cut(pending, "\x00")
	cutoff, _, _ := strings.Cut(rest, "\x00")
	millis, parseErr := strconv.ParseInt(cutoff, 10, 64)
	if !found || parseErr != nil || sessionID != payload.SessionID {
		return time.Time{}, false, nil
	}
	_, err = db.RedisClient.Get(ctx, payload.SessionKey).Result()
	if errors.Is(err, redis.Nil) {
		return time.UnixMilli(millis), true, nil
	}
	return time.Time{}, false, err
}

// personalZaloGoodbyeStillPending: the session this goodbye closes is still
// the chat's last one.
func personalZaloGoodbyeStillPending(ctx context.Context, payload workers.PersonalZaloSessionTimeoutPayload) (bool, error) {
	_, pending, err := personalZaloGoodbyePending(ctx, payload)
	return pending, err
}

// personalZaloTimeoutNoticeWanted reports whether this turn's session should
// announce its idle close. 1:1 chats follow the channel switch. In a group
// the session belongs to one sender, so only a customer's session announces
// it, never in group assistant mode (where the bot never announces sessions,
// as on Zalo OA) and never a staff member's session.
func personalZaloTimeoutNoticeWanted(session personalZaloSessionConfig, req personalZaloChatbotRequest, turn personalZaloTurn, staff bool) bool {
	if !session.timeoutNoticeOn() || turn.SessionKey == "" || turn.SessionID == "" {
		return false
	}
	if req.ThreadType == personalZaloThreadGroup {
		return !session.GroupAssistantMode && !staff
	}
	return req.ThreadType == personalZaloThreadUser
}

// schedulePersonalZaloSessionTimeout looks after wait whether the session has
// been silent since idleSince.
func schedulePersonalZaloSessionTimeout(ctx context.Context, client *asynq.Client, session personalZaloSessionConfig, req personalZaloChatbotRequest,
	turn personalZaloTurn, idleSince time.Time, wait time.Duration) {
	if client == nil {
		return
	}
	task, err := workers.NewPersonalZaloSessionTimeoutTask(workers.PersonalZaloSessionTimeoutPayload{
		TenantID: req.TenantID, ChannelID: req.ChannelID, AccountExternalID: req.AccountExternalID,
		ThreadType: req.ThreadType, ThreadID: req.ThreadID, SenderID: req.SenderID,
		SessionKey: turn.SessionKey, SessionID: turn.SessionID, TimeoutMinutes: session.SessionTimeoutMinutes,
		IdleSince: idleSince.UnixMilli(),
	})
	if err != nil {
		return
	}
	if _, err := client.EnqueueContext(ctx, task, asynq.ProcessIn(wait)); err != nil {
		log.Printf("[personal-zalo] channel %s: cannot schedule session timeout: %v", req.ChannelID, err)
	}
}

// HandlePersonalZaloSessionTimeoutTask closes an idle personal Zalo session
// and, when the channel still wants it, sends the timeout message through the
// gateway. Sessions ended by keyword, handover or a newer session are left
// alone, like the Zalo OA timeout.
func HandlePersonalZaloSessionTimeoutTask(cfg *config.Config) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var payload workers.PersonalZaloSessionTimeoutPayload
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return fmt.Errorf("json.Unmarshal failed: %v: %w", err, asynq.SkipRetry)
		}
		if db.RedisClient == nil || payload.SessionKey == "" || payload.SessionID == "" {
			return nil
		}
		pendingKey := personalZaloGoodbyePendingKey(payload)
		_, err := closeIdlePersonalZaloSession.Run(ctx, db.RedisClient, []string{payload.SessionKey, pendingKey},
			payload.SessionID, engine.ChatSessionIdleWindow.Milliseconds(), personalZaloGoodbyePendingTTL.Milliseconds(),
			personalZaloGoodbyePendingValue(payload, time.Now())).Int()
		if err != nil {
			return fmt.Errorf("close idle personal Zalo session: %w", err)
		}
		// Closed now or by this task's earlier try: the goodbye is pending
		// with the idle cutoff fixed at the close. Closed by a keyword, a
		// handover or a newer session: nothing is pending for it.
		idleSince, pending, err := personalZaloGoodbyePending(ctx, payload)
		if err != nil {
			return fmt.Errorf("read the pending personal Zalo goodbye: %w", err)
		}
		if !pending {
			return nil
		}
		keep := func(left time.Duration) {
			_ = keepPersonalZaloGoodbye.Run(context.WithoutCancel(ctx), db.RedisClient, []string{pendingKey}, payload.SessionID, left.Milliseconds()).Err()
		}
		done := func() { keep(0) }
		text, err := personalZaloTimeoutNoticeText(ctx, cfg, payload)
		if err != nil {
			return fmt.Errorf("personal Zalo session goodbye: %w", err)
		}
		if text == "" {
			done()
			return nil
		}
		if payload.ThreadType == personalZaloThreadGroup {
			claimed, err := claimPersonalZaloGroupTimeoutNotice(ctx, payload)
			if err != nil {
				return fmt.Errorf("claim personal Zalo group goodbye: %w", err)
			}
			if !claimed {
				// Another member's session already said goodbye to this group.
				done()
				return nil
			}
		}
		status, err := sendPersonalZaloSessionNoticeAt(ctx, cfg, payload, text, idleSince,
			personalZaloSessionTimeoutNotice(payload, text))
		if err != nil {
			// The goodbye stays pending: the task retries it.
			return fmt.Errorf("personal Zalo session goodbye not sent: %w", err)
		}
		if payload.ThreadType == personalZaloThreadGroup && status != "sent" {
			// Nobody was told: the next member's session may say it.
			if err := releasePersonalZaloGroupTimeoutNotice(ctx, payload); err != nil {
				log.Printf("[personal-zalo] channel %s: give back the group goodbye: %v", payload.ChannelID, err)
			}
		}
		if status == "skipped_busy" {
			// Someone is writing. If it is this person, their turn, which the
			// gateway sends for no longer than this, reopens the session
			// (reopenPersonalZaloSession).
			keep(conversationturn.MaxAge)
		} else {
			done()
		}
		log.Printf("[personal-zalo] channel %s: closed idle session, timeout message %s", payload.ChannelID, status)
		return nil
	}
}

// personalZaloTimeoutNoticeText rechecks the channel as the reply path does
// and returns the message to send, or "" when the channel no longer wants it.
func personalZaloTimeoutNoticeText(ctx context.Context, cfg *config.Config, payload workers.PersonalZaloSessionTimeoutPayload) (string, error) {
	req := personalZaloChatbotRequest{
		TenantID: payload.TenantID, ChannelID: payload.ChannelID, AccountExternalID: payload.AccountExternalID,
		ThreadType: payload.ThreadType, ThreadID: payload.ThreadID, SenderID: payload.SenderID, SentAt: time.Now(),
	}
	channel, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil || !enabled || channel.ExternalID != req.AccountExternalID {
		return "", err
	}
	if req.ThreadType == personalZaloThreadGroup {
		access, accessErr := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
		bindPersonalGroupHistory(&req, &access)
		if accessErr != nil || !personalZaloDelayedCustomerAllowed(access) || personalZaloSessionKey(req) != payload.SessionKey {
			return "", accessErr
		}
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, agentswitch.SettingKey)
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return "", err
	}
	session, err := parsePersonalZaloSessionConfig(channel, cfg)
	if err != nil {
		return "", err
	}
	if !session.timeoutNoticeOn() || (req.ThreadType == personalZaloThreadGroup && session.GroupAssistantMode) {
		return "", nil
	}
	approved, err := personalZaloThreadApproved(ctx, req)
	if err != nil || !approved {
		return "", err
	}
	text := strings.TrimSpace(session.SessionTimeoutMessage)
	if personalZaloTextBoundary(text, personalZaloTextLimit) < len(text) {
		text = strings.TrimSpace(text[:personalZaloTextBoundary(text, personalZaloTextLimit-1)]) + "…"
	}
	return text, nil
}

// claimPersonalZaloGroupTimeoutNotice lets one timeout message reach a group
// per timeout window, however many members had a session with the bot. The
// claim names the session that holds it, so a retry of that session's
// goodbye keeps it.
var claimPersonalZaloGroupGoodbye = redis.NewScript(`
local holder = redis.call('GET', KEYS[1])
if holder == ARGV[1] then
	return 1
end
if holder then
	return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

// releasePersonalZaloGroupGoodbye gives the claim back, only while it is still
// this session's.
var releasePersonalZaloGroupGoodbye = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0
`)

func personalZaloGroupTimeoutNoticeKey(payload workers.PersonalZaloSessionTimeoutPayload) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{payload.TenantID, payload.ChannelID, payload.AccountExternalID, payload.ThreadID}, "\x00")))
	return "personal_zalo_timeout_notice:" + hex.EncodeToString(digest[:])
}

func releasePersonalZaloGroupTimeoutNotice(ctx context.Context, payload workers.PersonalZaloSessionTimeoutPayload) error {
	return releasePersonalZaloGroupGoodbye.Run(ctx, db.RedisClient, []string{personalZaloGroupTimeoutNoticeKey(payload)}, payload.SessionID).Err()
}

func claimPersonalZaloGroupTimeoutNotice(ctx context.Context, payload workers.PersonalZaloSessionTimeoutPayload) (bool, error) {
	window := time.Duration(payload.TimeoutMinutes) * time.Minute
	if window <= 0 {
		window = 30 * time.Minute
	}
	claimed, err := claimPersonalZaloGroupGoodbye.Run(ctx, db.RedisClient,
		[]string{personalZaloGroupTimeoutNoticeKey(payload)}, payload.SessionID, window.Milliseconds()).Int()
	return claimed == 1, err
}

// personalZaloSessionNotice is the gateway's /chatbot/session-notice request.
type personalZaloSessionNotice struct {
	ThreadType string `json:"threadType"`
	ThreadID   string `json:"threadId"`
	// SenderID is whom the message is about: in a group, what the others are
	// still writing does not keep it from going out.
	SenderID     string `json:"senderId,omitempty"`
	Text         string `json:"text"`
	IdleSince    string `json:"idleSince"`
	RecheckToken string `json:"recheckToken,omitempty"`
	// WhileCollecting: the message is not a goodbye and may go out while the
	// gateway collects what the person is writing.
	WhileCollecting bool `json:"whileCollecting,omitempty"`
}

// sendPersonalZaloSessionNoticeAt posts a delayed message. check is the
// notice's own rule that the chat still wants it (a group whose authority
// changed while the message waited gets nothing). It runs right before the
// gateway call, and the gateway runs it again through CQA, with the signed
// recheck token, right before its send: the message can wait in the gateway's
// rate limiter. (The gateway itself checks only that the chat is not busy and
// that no one answered by hand.)
func sendPersonalZaloSessionNoticeAt(ctx context.Context, cfg *config.Config, payload workers.PersonalZaloSessionTimeoutPayload, text string,
	idleSince time.Time, check personalZaloNoticeCheck) (string, error) {
	if cfg.PersonalZaloGatewayBaseURL == "" {
		return "", errors.New("PERSONAL_ZALO_GATEWAY_BASE_URL is not set")
	}
	text = strings.TrimSpace(text)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		return "", err
	}
	account := findPersonalZaloGatewayAccount(accounts, payload.TenantID, payload.ChannelID)
	if account == nil || account.AccountExternalID != payload.AccountExternalID {
		return "", errors.New("no gateway account for this channel")
	}
	ok, err := check.allowed(ctx, cfg)
	if err != nil {
		return "", err
	}
	if !ok {
		return "skipped_access", nil
	}
	recheck, attemptID, err := signPersonalZaloNoticeRecheck(cfg.EncryptionKey, check, text, time.Now())
	if err != nil {
		return "", err
	}
	personalzaloalerts.RememberSaid(ctx, personalzaloalerts.Chat{TenantID: payload.TenantID, ChannelID: payload.ChannelID,
		AccountExternalID: payload.AccountExternalID, ThreadType: payload.ThreadType, ThreadID: payload.ThreadID}, text)
	var resp struct {
		Status string `json:"status"`
	}
	err = personalZaloGatewayJSONContext(ctx, cfg.PersonalZaloGatewayBaseURL, http.MethodPost,
		"/api/v1/accounts/"+url.PathEscape(account.ID)+"/chatbot/session-notice", personalZaloSessionNotice{
			ThreadType: payload.ThreadType, ThreadID: payload.ThreadID, SenderID: payload.SenderID, Text: text,
			IdleSince: idleSince.UTC().Format(time.RFC3339Nano), RecheckToken: recheck,
			WhileCollecting: check.Kind != personalZaloNoticeSessionTimeout,
		}, &resp)
	if personalZaloNoticeNotSent(resp.Status, err) {
		// The gateway said it did not send it: the attempt's reservation,
		// if its last check made one, goes back for the retry.
		if releaseErr := check.release(context.WithoutCancel(ctx), attemptID); releaseErr != nil {
			log.Printf("[personal-zalo] release a delayed notice reservation: %v", releaseErr)
		}
	}
	if err != nil {
		return "", err
	}
	return resp.Status, nil
}

// personalZaloNoticeNotSent: the gateway answered and the notice did not go
// out (a busy chat, staff typing, its account not connected, CQA's check
// unavailable). A lost answer, a gateway send failure or "sent" are not.
func personalZaloNoticeNotSent(status string, err error) bool {
	var gatewayErr *personalZaloGatewayStatusError
	if errors.As(err, &gatewayErr) {
		switch gatewayErr.code {
		case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable:
			return true
		}
		return false
	}
	return err == nil && (status == "skipped_busy" || status == "skipped_manual" || status == "skipped_access")
}

func personalZaloDelayedCustomerAllowed(access engine.ZaloGroupAccess) bool {
	return access.Allowed && !access.Staff && !access.Internal
}

// GetChannelSessionDefaults returns the session texts a Zalo channel uses
// when its own field is empty, so the channel dialog can show them. Once the
// shared session rules are on for everyone, an empty opening keyword stands
// for none.
func GetChannelSessionDefaults(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		intakeModes, err := readChatIntake(c.Request.Context(), middleware.GetTenantID(c))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "session_defaults_unavailable"})
			return
		}
		keyword := cfg.ChatbotSessionKeyword
		if intakeModes["session"] == intake.All {
			keyword = ""
		}
		c.JSON(http.StatusOK, gin.H{
			"session_keyword":         keyword,
			"session_end_keyword":     cfg.ChatbotSessionEndKeyword,
			"session_welcome_message": cfg.ChatbotSessionWelcomeMessage,
			"session_goodbye_message": cfg.ChatbotSessionGoodbyeMessage,
			"session_timeout_minutes": cfg.ChatbotSessionTimeout,
			"session_timeout_message": cfg.ChatbotSessionTimeoutMessage,
		})
	}
}
