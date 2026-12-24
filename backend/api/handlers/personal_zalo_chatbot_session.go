package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"golang.org/x/text/unicode/norm"
)

const (
	personalZaloThreadUser       = "user"
	personalZaloThreadGroup      = "group"
	personalZaloAIHandoverMarker = engine.HumanReviewMarker
)

type personalZaloSessionConfig struct {
	SessionKeyword        string `json:"session_keyword"`
	SessionEndKeyword     string `json:"session_end_keyword"`
	SessionWelcomeMessage string `json:"session_welcome_message"`
	SessionGoodbyeMessage string `json:"session_goodbye_message"`
	SessionTimeoutMinutes int    `json:"session_timeout_minutes"`
	SessionTimeoutMessage string `json:"session_timeout_message"`
	// SessionTimeoutNotice sends SessionTimeoutMessage when a session closes
	// after the idle timeout. Unset means off on personal Zalo.
	SessionTimeoutNotice *bool  `json:"session_timeout_notice"`
	Managed              bool   `json:"-"`
	GroupBotNames        string `json:"group_bot_names"`
	GroupAssistantMode   bool   `json:"group_assistant_mode"`
	GroupStaffCallOnly   bool   `json:"group_staff_call_only"`
}

type personalZaloTurn struct {
	FlowScope string
	Reply     string
	RunFlow   bool
	// SessionKey and SessionID name the session this turn kept open, if any.
	SessionKey string
	SessionID  string
}

func (session personalZaloSessionConfig) timeoutNoticeOn() bool {
	return session.SessionTimeoutNotice != nil && *session.SessionTimeoutNotice
}

// sessionTTL is how long an idle session lives. With the timeout message on
// it lives one minute past the timeout, so the timeout task can still find it
// and tell an idle close from an end keyword or a handover (same as Zalo OA).
func (session personalZaloSessionConfig) sessionTTL() time.Duration {
	ttl := time.Duration(session.SessionTimeoutMinutes) * time.Minute
	if session.timeoutNoticeOn() {
		ttl += time.Minute
	}
	return ttl
}

func normalizePersonalZaloChatbotRequest(req *personalZaloChatbotRequest) bool {
	if req.ThreadType == "" {
		req.ThreadType = personalZaloThreadUser
	}
	if req.SenderID == "" && req.ThreadType == personalZaloThreadUser {
		req.SenderID = req.ThreadID
	}
	if req.ThreadType != personalZaloThreadUser && req.ThreadType != personalZaloThreadGroup {
		return false
	}
	if req.ThreadType == personalZaloThreadGroup && req.SchemaVersion != "personal-zalo-chatbot-v2" {
		return false
	}
	if !personalZaloUIDPattern.MatchString(req.ThreadID) || !personalZaloUIDPattern.MatchString(req.SenderID) ||
		req.SenderID == req.AccountExternalID {
		return false
	}
	if req.ThreadType == personalZaloThreadUser {
		return req.SenderID == req.ThreadID
	}
	return req.SenderID != req.ThreadID && req.ThreadID != req.AccountExternalID
}

func parsePersonalZaloSessionConfig(channel models.Channel, cfg *config.Config) (personalZaloSessionConfig, error) {
	var session personalZaloSessionConfig
	if strings.TrimSpace(channel.Metadata) != "" {
		if err := json.Unmarshal([]byte(channel.Metadata), &session); err != nil {
			return session, err
		}
	}
	// A timeout message needs a session to time out, so it turns sessions on.
	session.Managed = strings.Trim(session.SessionKeyword, "; \t\n\r") != "" ||
		strings.Trim(session.SessionEndKeyword, "; \t\n\r") != "" || session.SessionTimeoutMinutes > 0 ||
		session.timeoutNoticeOn()
	if strings.TrimSpace(session.SessionEndKeyword) == "" {
		session.SessionEndKeyword = cfg.ChatbotSessionEndKeyword
	}
	if strings.TrimSpace(session.SessionWelcomeMessage) == "" {
		session.SessionWelcomeMessage = cfg.ChatbotSessionWelcomeMessage
	}
	if strings.TrimSpace(session.SessionGoodbyeMessage) == "" {
		session.SessionGoodbyeMessage = cfg.ChatbotSessionGoodbyeMessage
	}
	if strings.TrimSpace(session.SessionTimeoutMessage) == "" {
		session.SessionTimeoutMessage = cfg.ChatbotSessionTimeoutMessage
	}
	if session.SessionTimeoutMinutes <= 0 {
		session.SessionTimeoutMinutes = cfg.ChatbotSessionTimeout
	}
	if session.SessionTimeoutMinutes <= 0 || session.SessionTimeoutMinutes > 1440 {
		session.SessionTimeoutMinutes = 30
	}
	return session, nil
}

func personalZaloMatchesKeyword(text, keywords string) bool {
	text = norm.NFC.String(strings.TrimSpace(text))
	for _, keyword := range strings.Split(keywords, ";") {
		if keyword = norm.NFC.String(strings.TrimSpace(keyword)); keyword != "" && strings.EqualFold(text, keyword) {
			return true
		}
	}
	return false
}

func personalZaloCallsBot(text, configuredNames string) bool {
	names := strings.Split(configuredNames, ";")
	if strings.Trim(configuredNames, "; \t\n\r") == "" {
		names = []string{"bot"}
	}
	lower := strings.ToLower(norm.NFC.String(strings.TrimSpace(text)))
	for _, name := range names {
		name = strings.ToLower(norm.NFC.String(strings.TrimSpace(name)))
		if name != "" && personalZaloContainsWholePhrase(lower, name) {
			return true
		}
	}
	return false
}

func personalZaloGroupMessageAddressed(req personalZaloChatbotRequest, session personalZaloSessionConfig) bool {
	if req.BotMentioned || personalZaloMatchesKeyword(req.Text, session.SessionKeyword) ||
		personalZaloMatchesKeyword(req.Text, session.SessionEndKeyword) {
		return true
	}
	text := req.Text
	if req.GroupWakeText != nil {
		text = *req.GroupWakeText
	}
	return personalZaloCallsBot(text, session.GroupBotNames)
}

func personalZaloHasHandoverDestination(channel models.Channel) bool {
	var metadata struct {
		AlertGroupID    string `json:"handover_alert_group_id"`
		PersonalGroupID string `json:"personal_zalo_handover_group_id"`
		StaffID         string `json:"personal_zalo_handover_staff_id"`
	}
	return json.Unmarshal([]byte(channel.Metadata), &metadata) == nil &&
		(strings.TrimSpace(metadata.AlertGroupID) != "" || strings.TrimSpace(metadata.StaffID) != "" || strings.TrimSpace(metadata.PersonalGroupID) != "")
}

// personalZaloHandoverPrompt is the tenant's handover rule (task prompt
// personal_zalo_handover), or "" when the channel has nowhere to hand over.
func personalZaloHandoverPrompt(channel models.Channel) string {
	if !personalZaloHasHandoverDestination(channel) {
		return ""
	}
	return engine.TaskPromptText(channel.TenantID, engine.PromptPZHandover)
}

func personalZaloStripHandoverMarker(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, personalZaloAIHandoverMarker, ""))
}

func personalZaloContainsWholePhrase(text, phrase string) bool {
	for offset := 0; offset <= len(text)-len(phrase); {
		index := strings.Index(text[offset:], phrase)
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + len(phrase)
		if !personalZaloWordBefore(text, start) && !personalZaloWordAfter(text, end) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		offset = start + size
	}
	return false
}

func personalZaloWordBefore(text string, index int) bool {
	if index == 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(text[:index])
	return personalZaloWordRune(r)
}

func personalZaloWordAfter(text string, index int) bool {
	if index >= len(text) {
		return false
	}
	for _, r := range text[index:] {
		return personalZaloWordRune(r)
	}
	return false
}

func personalZaloWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r)
}

func personalZaloLegacyFlowScope(req personalZaloChatbotRequest) string {
	digest := sha256.Sum256([]byte(personalZaloHistoryKey(req, []string{req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadID})))
	return "personal-zalo-" + hex.EncodeToString(digest[:])
}

func personalZaloSessionKey(req personalZaloChatbotRequest) string {
	digest := sha256.Sum256([]byte(personalZaloHistoryKey(req, []string{req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadType, req.ThreadID, req.SenderID})))
	return "personal_zalo_session:" + hex.EncodeToString(digest[:])
}

func personalZaloSessionFlowScope(req personalZaloChatbotRequest, sessionID string) string {
	digest := sha256.Sum256([]byte(personalZaloHistoryKey(req, []string{req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadType, req.ThreadID, req.SenderID, sessionID})))
	return "personal-zalo-" + hex.EncodeToString(digest[:])
}

func planPersonalZaloTurn(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest, groupAssistantReply bool) (personalZaloTurn, error) {
	return planPersonalZaloTurnFor(ctx, session, req, groupAssistantReply, func() bool { return false })
}

// planPersonalZaloTurnFor is planPersonalZaloTurn. openWithoutKeyword, asked
// when the 1:1 session is closed, opens it without the opening keyword: a
// customer answering a sales mission's offer or a staff member answering their
// assistant, as on the OA (zaloSessionSalesMission, zaloSessionNotice).
func planPersonalZaloTurnFor(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest, groupAssistantReply bool, openWithoutKeyword func() bool) (personalZaloTurn, error) {
	group := req.ThreadType == personalZaloThreadGroup
	if group && !groupAssistantReply && !personalZaloGroupMessageAddressed(req, session) {
		return personalZaloTurn{}, nil
	}
	if !group && !session.Managed {
		return personalZaloTurn{FlowScope: personalZaloLegacyFlowScope(req), RunFlow: true}, nil
	}
	if db.RedisClient == nil {
		return personalZaloTurn{}, errors.New("Redis is required for configured personal Zalo sessions")
	}

	key := personalZaloSessionKey(req)
	ttl := session.sessionTTL()
	if personalZaloMatchesKeyword(req.Text, session.SessionEndKeyword) {
		_, err := db.RedisClient.GetDel(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			return personalZaloTurn{}, nil
		}
		if err != nil {
			return personalZaloTurn{}, err
		}
		return personalZaloTurn{Reply: session.SessionGoodbyeMessage}, nil
	}
	if personalZaloMatchesKeyword(req.Text, session.SessionKeyword) {
		sessionID, err := replacePersonalZaloSession(ctx, key, ttl)
		if err != nil {
			return personalZaloTurn{}, err
		}
		return personalZaloTurn{FlowScope: personalZaloSessionFlowScope(req, sessionID), Reply: session.SessionWelcomeMessage,
			SessionKey: key, SessionID: sessionID}, nil
	}
	active, err := db.RedisClient.GetEx(ctx, key, ttl).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return personalZaloTurn{}, err
	}
	if active == "" {
		if !group && strings.Trim(session.SessionKeyword, "; \t\n\r") != "" && !openWithoutKeyword() {
			return personalZaloTurn{}, nil
		}
		active, err = replacePersonalZaloSession(ctx, key, ttl)
		if err != nil {
			return personalZaloTurn{}, err
		}
	}
	flowScope := personalZaloSessionFlowScope(req, active)
	if group && req.BotMentioned && req.Text == "" && !personalZaloTurnHasPhoto(req) {
		return personalZaloTurn{FlowScope: flowScope, Reply: session.SessionWelcomeMessage, SessionKey: key, SessionID: active}, nil
	}
	return personalZaloTurn{FlowScope: flowScope, RunFlow: true, SessionKey: key, SessionID: active}, nil
}

func closePersonalZaloSession(ctx context.Context, req personalZaloChatbotRequest) {
	if db.RedisClient != nil {
		_ = db.RedisClient.Del(ctx, personalZaloSessionKey(req)).Err()
	}
}

func replacePersonalZaloSession(ctx context.Context, key string, ttl time.Duration) (string, error) {
	sessionID := uuid.NewString()
	if err := db.RedisClient.Set(ctx, key, sessionID, ttl).Err(); err != nil {
		return "", fmt.Errorf("store personal Zalo session: %w", err)
	}
	return sessionID, nil
}

// The group may have been relinked while the gateway retained recent history.
// Keep Redis sessions, bot replies and the model conversation in the same scope.
func personalZaloHistoryKey(req personalZaloChatbotRequest, parts []string) string {
	if req.ThreadType == personalZaloThreadGroup && req.groupAccess != nil {
		parts = append(parts, req.groupAccess.Fingerprint())
	}
	return strings.Join(parts, "\x00")
}
