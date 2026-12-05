package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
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

func preparePersonalZaloGroupTurn(ctx context.Context, channel models.Channel, session personalZaloSessionConfig, req personalZaloChatbotRequest, addressed bool, needsReply func(context.Context, string, string) bool) personalZaloGroupTurn {
	if req.ThreadType != personalZaloThreadGroup || (!session.GroupAssistantMode && !addressed) {
		return personalZaloGroupTurn{}
	}
	welcome := personalZaloMatchesKeyword(req.Text, session.SessionKeyword)
	goodbye := personalZaloMatchesKeyword(req.Text, session.SessionEndKeyword)
	if welcome || goodbye {
		clearPersonalZaloStaffFollowup(ctx, req)
	}
	if goodbye {
		return personalZaloGroupTurn{}
	}

	staff, err := isPersonalZaloGroupStaff(ctx, channel, req.SenderID)
	if err != nil {
		log.Printf("[personal-zalo] could not check staff assignments for channel %s: %v", channel.ID, err)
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
	if !addressed && staff && session.GroupStaffCallOnly {
		sessionKey := personalZaloSessionKey(req)
		state, err := db.RedisClient.MGet(ctx, sessionKey, sessionKey+personalZaloStaffSuffix).Result()
		if err != nil || state[0] == nil || state[0] != state[1] {
			return personalZaloGroupTurn{Staff: staff}
		}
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
	return turn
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
	speaker := personalZaloGroupSpeaker(req, staff)
	if name := personalZaloGroupText(redactPersonalZaloInternbotSecrets(req.SenderName)); name != "" {
		speaker += " " + name
	}
	if !req.SentAt.IsZero() {
		location := time.FixedZone("ICT", 7*60*60)
		speaker = req.SentAt.In(location).Format("15:04:05") + " " + speaker
	}
	return speaker
}

// isPersonalZaloGroupStaff tells whether a group sender is one of our staff:
// a CQA member who owns the Zalo account, or a person an admin linked to a
// whitelist profile for this account ("Xác thực người dùng chatbot" on the
// channel page). Zalo OA user IDs are scoped to the OA, so an OA whitelist ID
// never equals the same person's personal Zalo ID; only the link maps them.
func isPersonalZaloGroupStaff(ctx context.Context, channel models.Channel, senderID string) (bool, error) {
	owners, err := decodePersonalZaloAccountOwners(channel.Metadata)
	if err != nil {
		return false, err
	}
	for _, owner := range owners {
		if owner.AccountExternalID != senderID || owner.UserID == "" {
			continue
		}
		var member models.UserTenant
		err := db.DB.WithContext(ctx).Select("user_id").
			Where("tenant_id = ? AND user_id = ?", channel.TenantID, owner.UserID).Take(&member).Error
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
		break // A former member can still hold a staff link.
	}
	// The link is stored for the sender's 1:1 identity on this account. A
	// customer link alone grants nothing in a group.
	direct := personalZaloChatbotRequest{TenantID: channel.TenantID, ChannelID: channel.ID,
		AccountExternalID: channel.ExternalID, ThreadType: personalZaloThreadUser, ThreadID: senderID, SenderID: senderID}
	identity, err := resolvePersonalZaloERPIdentity(ctx, channel, direct)
	return identity.AgentType == "private", err
}

func personalZaloGroupSpeaker(req personalZaloChatbotRequest, staff bool) string {
	person := sha256.Sum256([]byte(personalZaloLegacyFlowScope(req) + "\x00" + req.SenderID))
	role := "chưa xác thực"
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
		ttl := min(personalZaloStaffFollowup, time.Duration(session.SessionTimeoutMinutes)*time.Minute)
		if err := db.RedisClient.Set(ctx, sessionKey+personalZaloStaffSuffix, record.SessionID, ttl).Err(); err != nil {
			log.Printf("[personal-zalo] could not store staff follow-up window for channel %s: %v", req.ChannelID, err)
		}
	}
}
