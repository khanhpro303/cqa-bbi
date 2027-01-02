package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
)

const (
	personalZaloStaffFollowup = 5 * time.Minute
	personalZaloDeliveryTTL   = 2 * time.Minute
	personalZaloStaffSuffix   = ":staff_engaged"
)

type personalZaloGroupTurn struct {
	Inferred     bool
	Staff        bool
	Speaker      string
	Conversation string
}

type personalZaloPendingReply struct {
	SessionID string
	MessageID string
	Line      string
	Staff     bool
}

func preparePersonalZaloGroupTurn(ctx context.Context, channel models.Channel, session personalZaloSessionConfig, req personalZaloChatbotRequest, staff, addressed bool, needsReply func(context.Context, string, string) bool) personalZaloGroupTurn {
	if req.ThreadType != personalZaloThreadGroup || (!session.GroupAssistantMode && !addressed) {
		return personalZaloGroupTurn{}
	}
	welcome := intake.Is(req.Text, session.SessionKeyword)
	goodbye := intake.Is(req.Text, session.SessionEndKeyword)
	if welcome || goodbye {
		clearPersonalZaloStaffFollowup(ctx, req)
	}
	if goodbye {
		return personalZaloGroupTurn{}
	}

	speaker := personalZaloGroupSpeaker(req, staff)
	if !session.GroupAssistantMode || db.RedisClient == nil {
		return personalZaloGroupTurn{Staff: staff, Speaker: speaker}
	}
	recent, err := rememberPersonalZaloGroupLine(ctx, req, session, speaker+": "+personalZaloGroupText(req.Text))
	if err != nil {
		log.Printf("[personal-zalo] could not read group context for channel %s: %v", channel.ID, err)
		return personalZaloGroupTurn{Staff: staff}
	}
	// Staff discussing a customer request stay silent until they have called
	// the bot. Their messages still belong in the recent group context.
	if !addressed && staff && session.GroupStaffCallOnly && !personalZaloStaffFollowupOpen(ctx, req) {
		return personalZaloGroupTurn{Staff: staff}
	}

	turn := personalZaloGroupTurn{Staff: staff, Speaker: speaker}
	var botReplies []string
	if history := internbotConversationLines(ctx, channel, req); len(history) > 0 {
		for _, line := range recent {
			if strings.HasPrefix(line, "Bot → ") {
				botReplies = append(botReplies, line)
			}
		}
		recent = personalZaloGroupClassifierHistory(history)
	}
	turn.Conversation = personalZaloReplyConversation(req, staff, recent, botReplies)
	if !addressed {
		input := personalZaloGroupClassifierInput("Chatbot", req, staff, recent, botReplies)
		turn.Inferred = needsReply(ctx, req.TenantID, input)
	}
	// Whether the group calls for an answer shows from the start of each
	// message; the agent that answers reads them whole.
	if addressed || turn.Inferred {
		if whole := readPersonalZaloHistory(ctx, channel, req, personalZaloERPIdentity{}).Lines; len(whole) > 0 {
			turn.Conversation = personalZaloReplyConversation(req, staff, personalZaloGroupClassifierHistory(whole), botReplies)
		}
	}
	return turn
}

// personalZaloStaffFollowupOpen reports whether staff of the group had called
// the bot and could still go on talking to it without calling it again when
// they started writing: collecting the rest of what they wrote takes time.
func personalZaloStaffFollowupOpen(ctx context.Context, req personalZaloChatbotRequest) bool {
	if db.RedisClient == nil {
		return false
	}
	sessionKey := personalZaloSessionKey(req)
	state, err := db.RedisClient.MGet(ctx, sessionKey, sessionKey+personalZaloStaffSuffix).Result()
	if err != nil {
		return false
	}
	active, _ := state[0].(string)
	window, _ := state[1].(string)
	sessionID, until, _ := strings.Cut(window, "\x00")
	millis, err := strconv.ParseInt(until, 10, 64)
	return err == nil && active != "" && active == sessionID && personalZaloTurnStart(req) <= millis
}

// personalZaloStaffFollowupValue is what is kept of the window that staff have
// with the bot in one of their sessions.
func personalZaloStaffFollowupValue(sessionID string, until time.Time) string {
	return sessionID + "\x00" + strconv.FormatInt(until.UnixMilli(), 10)
}

// personalZaloStaffTalksToGroup reports whether a staff message that does not
// call the bot is certainly for the people in the group, not a message that the
// bot would answer.
func personalZaloStaffTalksToGroup(ctx context.Context, req personalZaloChatbotRequest, session personalZaloSessionConfig) bool {
	return !session.GroupAssistantMode || (session.GroupStaffCallOnly && !personalZaloStaffFollowupOpen(ctx, req))
}

func personalZaloReplyConversation(req personalZaloChatbotRequest, staff bool, recent, botReplies []string) string {
	return "Người gửi và giờ gửi tin hiện tại: " + personalZaloCurrentSpeaker(req, staff) + "\n" +
		personalZaloGroupContext("tin_gan_day", recent) + personalZaloGroupContext("tin_bot_da_gui", botReplies) +
		personalZaloQuotedContext(req) + req.ImageContext
}

func personalZaloGroupClassifierHistory(lines []string) []string {
	history := make([]string, len(lines))
	for i, line := range lines {
		history[i] = engine.UntrustedText(line)
	}
	return history
}

func personalZaloGroupClassifierInput(mode string, req personalZaloChatbotRequest, staff bool, recent, botReplies []string) string {
	return "Chế độ Zalo cá nhân: " + mode + "\n" +
		personalZaloGroupContext("tin_gan_day", recent) +
		personalZaloGroupContext("tin_bot_da_gui", botReplies) +
		"Tin mới: " + personalZaloCurrentSpeaker(req, staff) + ": " +
		personalZaloGroupText(redactPersonalZaloInternbotSecrets(req.Text)) + personalZaloQuotedContext(req) + req.ImageContext
}

func personalZaloCurrentSpeaker(req personalZaloChatbotRequest, staff bool) string {
	speaker := personalZaloGroupSpeaker(req, staff || req.staffSender)
	if name := personalZaloGroupText(redactPersonalZaloInternbotSecrets(req.SenderName)); name != "" {
		speaker += " " + name
	}
	if !req.SentAt.IsZero() {
		location := time.FixedZone("ICT", 7*60*60)
		speaker = req.SentAt.In(location).Format("15:04:05") + " " + speaker
	}
	return speaker
}

// isPersonalZaloGroupStaff tells whether a group message was written on our
// side, not by the customer (engine.IsCompanyZaloSender): a whitelisted or
// linked staff profile, the owner of one of the channel's Zalo accounts, or
// another bot account of the workspace. It labels the group's history; who the
// bot may serve is engine.ResolveZaloGroupAccess. Zalo OA user IDs are scoped
// to the OA, so an OA whitelist ID never equals the same person's personal
// Zalo ID; only the link maps them.
func isPersonalZaloGroupStaff(ctx context.Context, channel models.Channel, senderID string) (bool, error) {
	return engine.IsCompanyZaloSender(ctx, channel, senderID)
}

func personalZaloGroupSpeaker(req personalZaloChatbotRequest, staff bool) string {
	person := sha256.Sum256([]byte(personalZaloLegacyFlowScope(req) + "\x00" + req.SenderID))
	// Whoever is not staff writes as the group's customer, as on the OA.
	role := "khách"
	if staff {
		role = "nhân viên"
	}
	return fmt.Sprintf("Thành viên %x (%s)", person[:4], role)
}

func personalZaloGroupText(text string) string {
	text = engine.UntrustedText(text)
	return text[:personalZaloTextBoundary(text, 500)]
}

func personalZaloGroupContext(tag string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return "<" + tag + ">\n" + strings.Join(lines, "\n") + "\n</" + tag + ">\n"
}

func rememberPersonalZaloGroupLine(ctx context.Context, req personalZaloChatbotRequest, session personalZaloSessionConfig, line string) ([]string, error) {
	key := "personal_zalo_group_recent:" + personalZaloLegacyFlowScope(req)
	ttl := min(30*time.Minute, time.Duration(session.SessionTimeoutMinutes)*time.Minute)
	pipe := db.RedisClient.TxPipeline()
	recent := pipe.LRange(ctx, key, 0, -1)
	pipe.RPush(ctx, key, line)
	pipe.LTrim(ctx, key, -12, -1)
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	return recent.Result()
}

// rememberPersonalZaloRecordedLines keeps what staff wrote about a work item in
// the group's recent lines, although those messages of turn end there: rest is
// what is left of it, nothing when whole.
func rememberPersonalZaloRecordedLines(ctx context.Context, session personalZaloSessionConfig, turn, rest personalZaloChatbotRequest, whole bool) {
	if !session.GroupAssistantMode || db.RedisClient == nil {
		return
	}
	text := turn.Text
	if !whole {
		left := make(map[string]bool, len(rest.InternbotTurnMessages))
		for _, message := range rest.InternbotTurnMessages {
			left[message.MessageID] = true
		}
		var parts []string
		for _, message := range turn.InternbotTurnMessages {
			if !left[message.MessageID] {
				parts = append(parts, redactPersonalZaloPairingCodes(message.Text))
			}
		}
		text = strings.Join(parts, "\n")
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	if _, err := rememberPersonalZaloGroupLine(ctx, turn, session, personalZaloGroupSpeaker(turn, true)+": "+personalZaloGroupText(text)); err != nil {
		log.Printf("[personal-zalo] could not store group context for channel %s: %v", turn.ChannelID, err)
	}
}

func clearPersonalZaloStaffFollowup(ctx context.Context, req personalZaloChatbotRequest) {
	if req.ThreadType == personalZaloThreadGroup && db.RedisClient != nil {
		_ = db.RedisClient.Del(ctx, personalZaloSessionKey(req)+personalZaloStaffSuffix).Err()
	}
}

func awaitPersonalZaloGroupDelivery(ctx context.Context, req personalZaloChatbotRequest, turn personalZaloGroupTurn, reply, receipt string) string {
	sessionKey := personalZaloSessionKey(req)
	sessionID, err := db.RedisClient.Get(ctx, sessionKey).Result()
	if err != nil {
		return ""
	}
	record, err := json.Marshal(personalZaloPendingReply{
		SessionID: sessionID,
		MessageID: req.MessageID,
		Line:      "Bot → " + turn.Speaker + ": " + personalZaloGroupText(reply),
		Staff:     turn.Staff,
	})
	if err != nil {
		return ""
	}
	if receipt == "" {
		receipt = uuid.NewString()
	}
	if err := db.RedisClient.Set(ctx, sessionKey+":delivery:"+receipt, record, personalZaloDeliveryTTL).Err(); err != nil {
		log.Printf("[personal-zalo] could not stage group delivery for channel %s: %v", req.ChannelID, err)
		return ""
	}
	return receipt
}

func confirmPersonalZaloGroupReply(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest) {
	if !session.GroupAssistantMode || db.RedisClient == nil {
		return
	}
	sessionKey := personalZaloSessionKey(req)
	raw, err := db.RedisClient.GetDel(ctx, sessionKey+":delivery:"+req.DeliveryReceipt).Bytes()
	if errors.Is(err, redis.Nil) {
		return
	}
	if err != nil {
		log.Printf("[personal-zalo] could not confirm group delivery for channel %s: %v", req.ChannelID, err)
		return
	}
	var record personalZaloPendingReply
	if json.Unmarshal(raw, &record) != nil || record.MessageID != req.MessageID {
		return
	}
	if currentSession, err := db.RedisClient.Get(ctx, sessionKey).Result(); err != nil || currentSession != record.SessionID {
		return
	}
	if _, err := rememberPersonalZaloGroupLine(ctx, req, session, record.Line); err != nil {
		log.Printf("[personal-zalo] could not store group response for channel %s: %v", req.ChannelID, err)
	}
	if record.Staff && session.GroupStaffCallOnly {
		window := min(personalZaloStaffFollowup, time.Duration(session.SessionTimeoutMinutes)*time.Minute)
		value := personalZaloStaffFollowupValue(record.SessionID, time.Now().Add(window))
		// Kept longer for a turn that starts in the window and is collected.
		if err := db.RedisClient.Set(ctx, sessionKey+personalZaloStaffSuffix, value, window+engine.ChatSessionHold).Err(); err != nil {
			log.Printf("[personal-zalo] could not store staff follow-up window for channel %s: %v", req.ChannelID, err)
		}
	}
}
