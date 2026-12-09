package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	FollowUpReplyReceived    = "received"
	FollowUpReplyShortage    = "shortage"
	FollowUpReplyNotReceived = "not_received"
)

// FollowUpReply identifies one signed customer message that may answer a
// delivered Cloudify follow-up. The channel-specific caller remains responsible
// for proving that the sender is an authorized customer of the destination.
type FollowUpReply struct {
	TenantID       string
	ChannelID      string
	GroupID        string
	ZaloGroupID    string
	SenderID       string
	SenderName     string
	MessageID      string
	QuoteMessageID string
	QuoteText      string // trusted same-thread content from the connected account
	Text           string
	SentAt         time.Time
}

// FollowUpReplyStatus recognizes only clear answers to the delivery-complete
// question. Ambiguous chat stays in the normal chatbot flow without changing
// CRM state.
func FollowUpReplyStatus(text string) string {
	normalized := normalizeFollowUpReplyText(strings.ToLower(text))
	normalized = strings.Join(strings.Fields(normalized), " ")
	if normalized == "" {
		return ""
	}
	for _, phrase := range []string{"giao thieu", "nhan thieu", "dang thieu", "thieu hang", "khong du hang", "chua du hang", "thieu do", "thieu san pham"} {
		if strings.Contains(normalized, phrase) {
			return FollowUpReplyShortage
		}
	}
	for _, phrase := range []string{"chua nhan", "chua thay hang", "chua giao", "khong nhan duoc", "van chua co hang", "hang chua toi"} {
		if strings.Contains(normalized, phrase) {
			return FollowUpReplyNotReceived
		}
	}
	for _, phrase := range []string{"da nhan du", "nhan du roi", "du hang roi", "hang du roi", "da nhan hang", "nhan duoc roi", "nhan roi"} {
		if strings.Contains(normalized, phrase) {
			return FollowUpReplyReceived
		}
	}
	return ""
}

// FindCampaignFollowUpReply matches an exact quoted outbound bubble or one
// unambiguous order code in the message. It intentionally has no "most recent"
// fallback because a customer can have several deliveries close together.
func FindCampaignFollowUpReply(ctx context.Context, database *gorm.DB, reply FollowUpReply) (*models.CampaignFollowUpDelivery, string, error) {
	status := FollowUpReplyStatus(reply.Text)
	if status == "" || database == nil || strings.TrimSpace(reply.MessageID) == "" || reply.SentAt.IsZero() {
		return nil, "", nil
	}
	query := database.WithContext(ctx).Model(&models.CampaignFollowUpDelivery{}).
		Where("tenant_id = ? AND channel_id = ? AND group_id = ? AND zalo_group_id = ?", reply.TenantID, reply.ChannelID, reply.GroupID, reply.ZaloGroupID).
		Where(&models.CampaignFollowUpDelivery{Trigger: KindDeliveryCompleted, Status: followUpSent}).
		Where("delivered_at IS NOT NULL AND delivered_at <= ?", reply.SentAt.Add(2*time.Second))
	var deliveries []models.CampaignFollowUpDelivery
	if quote := strings.TrimSpace(reply.QuoteMessageID); quote != "" {
		if err := query.Session(&gorm.Session{}).Where("CAST(outbound_message_id AS BINARY) = CAST(? AS BINARY)", quote).Limit(2).Find(&deliveries).Error; err != nil {
			return nil, "", err
		}
		if len(deliveries) > 0 {
			return unansweredFollowUpQuote(deliveries, status)
		}
		// Personal Zalo may lack a stored outbound ID. Accept the verified
		// quoted body only when it uniquely identifies a follow-up.
		quoteText := strings.TrimSpace(reply.QuoteText)
		if quoteText == "" {
			return nil, "", nil
		}
		if err := query.Session(&gorm.Session{}).Where("CAST(message_text AS BINARY) = CAST(? AS BINARY)", quoteText).Limit(2).Find(&deliveries).Error; err != nil {
			return nil, "", err
		}
		// A native quote identifies the intended message. Never redirect a
		// reply to a different order code when that quote cannot be matched.
		return unansweredFollowUpQuote(deliveries, status)
	}
	if err := query.Order("delivered_at DESC, id DESC").Limit(50).Find(&deliveries).Error; err != nil {
		return nil, "", err
	}
	var matched *models.CampaignFollowUpDelivery
	for i := range deliveries {
		if !followUpMentionsOrderCode(reply.Text, deliveries[i].OrderCode) {
			continue
		}
		if matched != nil {
			return nil, "", nil
		}
		matched = &deliveries[i]
	}
	if matched == nil || matched.ReplyStatus != "" {
		return nil, "", nil
	}
	return matched, status, nil
}

func unansweredFollowUpQuote(deliveries []models.CampaignFollowUpDelivery, status string) (*models.CampaignFollowUpDelivery, string, error) {
	if len(deliveries) != 1 || deliveries[0].ReplyStatus != "" {
		return nil, "", nil
	}
	return &deliveries[0], status, nil
}

func followUpMentionsOrderCode(text, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	pattern := `(?i)(^|[^\p{L}\p{N}_/-])` + regexp.QuoteMeta(code) + `($|[^\p{L}\p{N}_/-])`
	return regexp.MustCompile(pattern).MatchString(text)
}

// SaveCampaignFollowUpReply stores a classified response once. Retried inbound
// webhooks are idempotent through ReplyKey, while a second response cannot
// replace the first accepted answer.
func SaveCampaignFollowUpReply(ctx context.Context, database *gorm.DB, delivery models.CampaignFollowUpDelivery, status string, reply FollowUpReply) (bool, error) {
	if status != FollowUpReplyReceived && status != FollowUpReplyShortage && status != FollowUpReplyNotReceived {
		return false, nil
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{reply.TenantID, reply.ChannelID, reply.ZaloGroupID, reply.MessageID}, "\x00")))
	key := hex.EncodeToString(sum[:])
	result := database.WithContext(ctx).Model(&models.CampaignFollowUpDelivery{}).
		Where("tenant_id = ? AND id = ? AND COALESCE(reply_status, '') = ''", reply.TenantID, delivery.ID).
		Updates(map[string]any{
			"reply_status": status, "replied_at": reply.SentAt, "reply_sender_id": reply.SenderID,
			"reply_sender_name": reply.SenderName, "reply_message_id": reply.MessageID,
			"reply_quote_message_id": reply.QuoteMessageID, "reply_text": reply.Text, "reply_key": key,
		})
	if result.Error == nil {
		return result.RowsAffected == 1, nil
	}
	if errors.Is(result.Error, gorm.ErrDuplicatedKey) {
		return true, nil
	}
	return false, result.Error
}

// normalizeFollowUpReplyText is intentionally small and deterministic for reply
// classification. It strips Vietnamese diacritics without changing letters,
// numbers or word boundaries used by the phrases above.
func normalizeFollowUpReplyText(value string) string {
	return strings.NewReplacer(
		"à", "a", "á", "a", "ạ", "a", "ả", "a", "ã", "a", "â", "a", "ầ", "a", "ấ", "a", "ậ", "a", "ẩ", "a", "ẫ", "a", "ă", "a", "ằ", "a", "ắ", "a", "ặ", "a", "ẳ", "a", "ẵ", "a",
		"è", "e", "é", "e", "ẹ", "e", "ẻ", "e", "ẽ", "e", "ê", "e", "ề", "e", "ế", "e", "ệ", "e", "ể", "e", "ễ", "e",
		"ì", "i", "í", "i", "ị", "i", "ỉ", "i", "ĩ", "i",
		"ò", "o", "ó", "o", "ọ", "o", "ỏ", "o", "õ", "o", "ô", "o", "ồ", "o", "ố", "o", "ộ", "o", "ổ", "o", "ỗ", "o", "ơ", "o", "ờ", "o", "ớ", "o", "ợ", "o", "ở", "o", "ỡ", "o",
		"ù", "u", "ú", "u", "ụ", "u", "ủ", "u", "ũ", "u", "ư", "u", "ừ", "u", "ứ", "u", "ự", "u", "ử", "u", "ữ", "u",
		"ỳ", "y", "ý", "y", "ỵ", "y", "ỷ", "y", "ỹ", "y", "đ", "d",
	).Replace(value)
}
