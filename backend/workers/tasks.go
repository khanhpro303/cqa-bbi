package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/sepay"
	"gorm.io/gorm"
)

// disambiguationReplyPattern matches the short replies the Langflow agent's
// DISAMBIGUATION FOLLOW-UP rule expects to resolve against a recent option
// list: a single digit 1–9, or an SP product code (with optional 1–4 char
// alpha/underscore suffix, e.g. SP458495_TL). These would otherwise be
// classified as CASUAL by the intent LLM — "1" looks exactly like the
// throwaway acknowledgements ("ok", "dạ") the prompt teaches it to skip.
var disambiguationReplyPattern = regexp.MustCompile(`^\s*(?:[1-9]|SP\d{6}[a-zA-Z_]{0,4})\s*$`)

// isDisambiguationReply reports whether the given user text should bypass
// the CASUAL/HANDOVER intent classifier and be treated as IN_SCOPE because
// it is structurally a follow-up to an earlier product disambiguation list.
func isDisambiguationReply(text string) bool {
	return disambiguationReplyPattern.MatchString(text)
}

const (
	TypeZaloWebhook    = "zalo:webhook"
	typeZaloTurnFlush  = "zalo:turn-flush"
	TypeSessionTimeout = "session:timeout"
)

// ZaloWebhookMaxRetry is how often a Zalo OA turn runs again after a passing
// error, whether it comes straight from the webhook or merged from several
// messages. While a model error may pass, only the last attempt tells the
// customer and staff (see isLastAttempt), so this bounds that wait to about 1
// to 4 minutes plus the runs. At the queue's default (25) a lasting error
// outlives the session, the turn is dropped as stale, and nobody is told.
const ZaloWebhookMaxRetry = 3

type ZaloWebhookAttachment struct {
	Type    string `json:"type"`
	Payload struct {
		Thumbnail   string `json:"thumbnail,omitempty"`
		Description string `json:"description,omitempty"`
		URL         string `json:"url,omitempty"`
		Size        string `json:"size,omitempty"`
		Name        string `json:"name,omitempty"`
		Checksum    string `json:"checksum,omitempty"`
		Type        string `json:"type,omitempty"`
		Coordinates struct {
			Latitude  string `json:"latitude,omitempty"`
			Longitude string `json:"longitude,omitempty"`
		} `json:"coordinates,omitempty"`
	} `json:"payload"`
}

// ZaloWebhookPayload must match the one in handlers/webhooks.go
type ZaloWebhookPayload struct {
	AppID     string `json:"app_id"`
	EventName string `json:"event_name"`
	Timestamp string `json:"timestamp"`
	Sender    struct {
		ID      string `json:"id"`
		AdminID string `json:"admin_id,omitempty"`
	} `json:"sender"`
	Recipient struct {
		ID string `json:"id"`
	} `json:"recipient"`
	Message struct {
		Text        string                  `json:"text"`
		MsgID       string                  `json:"msg_id"`
		AlternateID string                  `json:"message_id,omitempty"` // Also documented for outbound GMF events.
		QuoteMsgID  string                  `json:"quote_msg_id,omitempty"`
		Attachments []ZaloWebhookAttachment `json:"attachments,omitempty"`
	} `json:"message"`
	OAID string `json:"oa_id"`
	// SignatureVerified: the webhook handler checked Zalo's signature on
	// this event. Always overwritten by the handler, never read from Zalo.
	SignatureVerified bool `json:"cqa_signature_verified,omitempty"`
	// CollectedTurn is set only by the internal turn collector. The public
	// task constructor clears it so webhook JSON can never bypass collection.
	CollectedTurn         bool                          `json:"cqa_collected_turn,omitempty"`
	CollectedMsgIDs       []string                      `json:"cqa_collected_msg_ids,omitempty"`
	CollectedSessionID    string                        `json:"cqa_collected_session_id,omitempty"`
	CollectedSinceMS      int64                         `json:"cqa_collected_since_ms,omitempty"` // when its first message was sent
	CollectedTimeline     []zaloOATimedText             `json:"cqa_collected_timeline,omitempty"`
	CollectedWorkMedia    []models.WorkAttachmentSource `json:"cqa_collected_work_media,omitempty"`
	CollectedReplyRefs    []zaloOAReplyReference        `json:"cqa_collected_reply_refs,omitempty"`
	CollectedCaseMessages []caselink.Message            `json:"cqa_collected_case_messages,omitempty"`
	ResolvedReplies       []engine.ZaloReply            `json:"-"`
	ResolvedReplyChain    []engine.ZaloReply            `json:"-"`
	ResolvedReplyMedia    []zaloOAReplyMedia            `json:"-"`
	// StaffChat: this is a staff member's own chat with the bot.
	StaffChat bool `json:"-"`
	// WholeQuotes: what the message quotes is given whole
	// (engine.ZaloReply.Whole). Staff in their own chat ask for things to be
	// done with it; for customers it is part of intake.HistorySetting.
	WholeQuotes bool `json:"-"`
	// ComplaintReply: this message is a complaint that was recorded as it came.
	// What the customer is told waits with it for staff to go first. On a
	// collected turn it is what to tell them, before the rest is answered.
	ComplaintReply string `json:"cqa_complaint_reply,omitempty"`
	// ComplaintAt is when the last complaint of a collected turn was sent, as
	// Timestamp.
	ComplaintAt string `json:"cqa_complaint_at,omitempty"`
	// OnlyComplaints: a collected turn has nothing else to answer.
	OnlyComplaints bool `json:"cqa_only_complaints,omitempty"`
}

type zaloOAReplyReference struct {
	OriginalMessageID string `json:"original_message_id"`
	ReplyMessageID    string `json:"reply_message_id"`
	ReplyTimestamp    string `json:"reply_timestamp"`
	ReplyText         string `json:"reply_text,omitempty"`
}

// complaintTurnID is the turn id for a Zalo message, stable across retries
// of the same task: from the msg_id, or without one from the sender, chat,
// timestamp and content.
func complaintTurnID(channelID string, p ZaloWebhookPayload) string {
	if id := strings.TrimSpace(p.Message.MsgID); id != "" {
		return casework.ZaloOAMessageTurnID(channelID, id)
	}
	key := channelID + "|" + p.Sender.ID + "|" + p.Recipient.ID + "|" + p.Timestamp + "|" + p.EventName + "|" + p.Message.Text
	for _, a := range p.Message.Attachments {
		key += "|" + a.Payload.URL
	}
	sum := sha256.Sum256([]byte(key))
	return "m" + hex.EncodeToString(sum[:])[:35]
}

// NewZaloWebhookTask creates a new task for processing a Zalo webhook
func NewZaloWebhookTask(payload ZaloWebhookPayload) (*asynq.Task, error) {
	payload.CollectedTurn = false
	payload.CollectedMsgIDs = nil
	payload.CollectedSessionID = ""
	payload.CollectedSinceMS = 0
	payload.CollectedTimeline = nil
	payload.CollectedWorkMedia = nil
	payload.CollectedReplyRefs = nil
	payload.CollectedCaseMessages = nil
	payload.ComplaintReply, payload.ComplaintAt, payload.OnlyComplaints = "", "", false
	payload.ResolvedReplies = nil
	payload.ResolvedReplyChain = nil
	payload.ResolvedReplyMedia = nil
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeZaloWebhook, payloadBytes), nil
}

type SessionTimeoutPayload struct {
	SessionKey     string `json:"session_key"`
	SessionID      string `json:"session_id"`
	TenantID       string `json:"tenant_id"`
	ChannelID      string `json:"channel_id"`
	ZaloUserID     string `json:"zalo_user_id"`
	ZaloGroupID    string `json:"zalo_group_id"`
	TimeoutMessage string `json:"timeout_message"`
	// Quiet closes the session without a message (group assistant mode,
	// where the bot never announces sessions).
	Quiet bool `json:"quiet,omitempty"`
}

// NewSessionTimeoutTask creates a new task to check session timeout
func NewSessionTimeoutTask(payload SessionTimeoutPayload) (*asynq.Task, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSessionTimeout, payloadBytes), nil
}

// ChannelMetadata holds the session settings mapped from models.Channel.Metadata
type ChannelMetadata struct {
	SessionKeyword        string `json:"session_keyword"`
	SessionEndKeyword     string `json:"session_end_keyword"`
	SessionWelcomeMessage string `json:"session_welcome_message"`
	SessionGoodbyeMessage string `json:"session_goodbye_message"`
	SessionTimeout        int    `json:"session_timeout_minutes"`
	SessionTimeoutMessage string `json:"session_timeout_message"`
	// SessionTimeoutNotice turns the idle-timeout message on or off. Unset
	// means on for Zalo OA (the long-standing behaviour).
	SessionTimeoutNotice *bool `json:"session_timeout_notice"`
	// IntakeSession is the tenant's switch for the shared session rules
	// (package intake), read with each turn.
	IntakeSession intake.Mode `json:"-"`
	// IntakeHistory: the same for what the agent reads (intake.HistorySetting).
	IntakeHistory intake.Mode `json:"-"`
	// GroupAssistant makes the bot a quiet member of customer groups: no
	// trigger word, it reads the whole group and answers only when needed.
	// See group_assistant.go.
	GroupAssistant bool `json:"group_assistant_mode"`

	HandoverAlertGroupID string `json:"handover_alert_group_id"`
	// Backend rollout gate for BBI OA; admin group routing uses the existing field.
	UnansweredHandoverEnabled bool `json:"unanswered_handover_enabled"`
	// GroupStaffCallOnly: in a customer group a staff message reaches the bot
	// only when it calls the bot or the staff member is already talking with
	// it. Unset means on. See group_staff.go.
	GroupStaffCallOnly *bool `json:"group_staff_call_only"`
	// GroupBotNames are the names staff call the bot by in a group,
	// separated by ";". Empty means "bot".
	GroupBotNames string `json:"group_bot_names"`
	// ColleagueQuietMinutes: for how long after a staff member wrote by hand in
	// a 1:1 chat the bot lets them go first (intake.ColleagueSetting).
	ColleagueQuietMinutes int `json:"colleague_quiet_minutes"`
	// GuestFileReadingEnabled lets the bot read the files an unverified 1:1
	// sender sends (package chatfiles). Off unless the channel turns it on:
	// anyone can write to the OA, and every file costs model tokens.
	GuestFileReadingEnabled bool `json:"guest_file_reading_enabled"`

	LangflowAPIURL       string `json:"langflow_api_url"`
	LangflowAPIKey       string `json:"langflow_api_key"`
	LangflowFlowID       string `json:"langflow_flow_id"`
	LangflowPublicFlowID string `json:"langflow_public_flow_id"`

	AstraDBAPIEndpoint string `json:"astradb_api_endpoint"`
	AstraDBToken       string `json:"astradb_token"`
	AstraDBKeyspace    string `json:"astradb_keyspace"`
	AstraDBCollection  string `json:"astradb_collection"`
}

// FlowSourceAgent is the source of a flow that is the answering agent's own.
const FlowSourceAgent = "agent"

// AgentTurnFlow returns the Langflow flow for a turn: the answering agent's
// own flow when it has one, else the flow of the tier. A customer turn never
// runs on the staff flow, even if an agent was set up with it.
func AgentTurnFlow(plan agents.Plan, lf engine.LangflowConfig, tier string) (flowID, source string) {
	flowID, source = lf.FlowFor(tier)
	if tier == agents.TierPrivate {
		if id, own := plan.Flow(flowID); own {
			return id, FlowSourceAgent
		}
		return flowID, source
	}
	isStaffFlow := func(id string) bool {
		id, staffFlow := strings.TrimSpace(id), strings.TrimSpace(lf.FlowID)
		if strings.EqualFold(id, staffFlow) {
			return id != ""
		}
		parsed, err := uuid.Parse(id)
		staffID, staffErr := uuid.Parse(staffFlow)
		return err == nil && staffErr == nil && parsed == staffID
	}
	if isStaffFlow(flowID) {
		flowID, source = "", ""
	}
	id, own := plan.Flow(flowID)
	if !own {
		return flowID, source
	}
	if isStaffFlow(id) {
		log.Printf("[agents] customer agent %s is set to the staff flow; ignoring that flow", plan.Selection.Agent.Key)
		return flowID, source
	}
	return id, FlowSourceAgent
}

// langflowResultFromRun reads an agent runtime's answer as the Langflow
// result the rest of the turn (reply parsing, cost log) works with.
func langflowResultFromRun(res agents.RunResult) engine.LangflowResult {
	return res.LangflowResult()
}

const (
	botUnavailableMessage   = "Dạ hệ thống tra cứu đang bận nên em chưa trả lời được câu này. Anh/chị vui lòng nhắn lại sau ít phút giúp em ạ."
	botEmptyAnswerMessage   = "Dạ em chưa có đủ thông tin để xác nhận câu này. Anh/chị có thể hỏi em câu khác hoặc liên hệ nhân viên phụ trách để được hỗ trợ ạ."
	botOutOfScopeMessage    = "Dạ em chưa thể hỗ trợ câu hỏi này. Anh/chị có thể hỏi em câu khác nhé."
	stockUnconfirmedMessage = "Dạ em chưa xác nhận được tồn khả dụng của mẫu này trong dữ liệu em có thể tra cứu. Anh/chị có thể hỏi nhân viên phụ trách để được kiểm tra thêm ạ."
	// caseRecordedReply replaces a reply that was nothing but a ticket number.
	// It promises nothing: whether staff were told is not known here.
	caseRecordedReply = "Dạ em đã nhận được thông tin của anh/chị ạ."

	handoverStaffNotifiedMessage = "Dạ, em xin lỗi về trải nghiệm không tốt của mình ạ. Em đã báo các bạn nhân viên admin liên hệ trực tiếp hỗ trợ mình ngay nhé ạ!"
	handoverNoStaffMessage       = "Dạ, em xin lỗi về trải nghiệm không tốt của mình ạ. Anh/chị vui lòng nhắn trực tiếp cho nhân viên phụ trách để được hỗ trợ ngay giúp em nhé ạ!"
)

var errNoVisibleStock = errors.New("no eligible stock SKUs in scope")

func stockLookupFailureMessage(err error) string {
	if errors.Is(err, errNoVisibleStock) {
		return stockUnconfirmedMessage
	}
	return botUnavailableMessage
}

func publicLineStockReply(label string, stock float64) string {
	if stock > 0 {
		return fmt.Sprintf("Dòng %s hiện còn hàng tại Kho Tổng. Anh/chị cần kiểm tra màu/size cụ thể nào thì nhắn em nhé.", label)
	}
	return fmt.Sprintf("Dòng %s hiện hết hàng tại Kho Tổng.", label)
}

// Some saved flow prompts still return this standalone fallback. Do not let
// older prompt wording reach Zalo as an English error in a Vietnamese bot.
func normalizeLangflowReply(reply string) string {
	const legacyNoSources = "No relevant supporting sources were found for that request"
	if strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(reply), "."), legacyNoSources) {
		return botEmptyAnswerMessage
	}
	return reply
}

// sendChatReply sends text into the chat the message came from: the Zalo group
// when there is one, otherwise the 1:1 thread.
func sendChatReply(ctx context.Context, adapter *channels.ZaloOAAdapter, zaloGroupID, zaloUserID, text string) error {
	if zaloGroupID != "" {
		return adapter.SendGroupMessage(ctx, zaloGroupID, text)
	}
	return adapter.SendMessage(ctx, zaloUserID, text)
}

// isLastAttempt reports whether this asynq run is the final one (no retries
// left). Outside asynq (tests) it returns true so callers never stay silent.
func isLastAttempt(ctx context.Context) bool {
	retried, ok1 := asynq.GetRetryCount(ctx)
	maxRetry, ok2 := asynq.GetMaxRetry(ctx)
	if !ok1 || !ok2 {
		return true
	}
	return retried >= maxRetry
}

// turnRunsAgain reports whether asynq will run the task again after it ended
// with err.
func turnRunsAgain(ctx context.Context, err error) bool {
	return err != nil && !errors.Is(err, asynq.SkipRetry) && !isLastAttempt(ctx)
}

// quietGroupCasualTurn reports whether a turn is small talk inside a Zalo
// group, which the bot ignores instead of warning and ending the session.
func quietGroupCasualTurn(intent, zaloGroupID string) bool {
	return intent == "CASUAL" && zaloGroupID != ""
}

// loadTenantSettings fetches the requested app settings for a tenant in a
// single query, keyed by setting_key. Missing keys are simply absent.
func loadTenantSettings(tenantID string, keys ...string) map[string]models.AppSetting {
	out, err := readTenantSettings(context.Background(), tenantID, keys...)
	if err != nil {
		log.Printf("[worker] failed to load tenant settings for %s: %v", tenantID, err)
		return make(map[string]models.AppSetting, len(keys))
	}
	return out
}

// readTenantSettings reads the tenant's settings by key. A query error is
// returned as such, for checks where an unread setting must not read as off.
func readTenantSettings(ctx context.Context, tenantID string, keys ...string) (map[string]models.AppSetting, error) {
	out := make(map[string]models.AppSetting, len(keys))
	if db.DB == nil || len(keys) == 0 {
		return out, nil
	}
	var rows []models.AppSetting
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SettingKey] = r
	}
	return out, nil
}

// erpAgentTokenFor returns the tenant's ERP agent token for the given bot type
// ("public" or "private"). The private bot falls back to the legacy single
// token, which the ERP gateway also treats as private. Empty when unset.
func erpAgentTokenFor(tenantID, agentType string) string {
	key := "ai_agent_erp_token_" + agentType
	keys := []string{key}
	if agentType == "private" {
		keys = append(keys, "ai_agent_erp_token")
	}
	settings := loadTenantSettings(tenantID, keys...)
	for _, k := range keys {
		if v := strings.TrimSpace(settings[k].ValuePlain); v != "" {
			return v
		}
	}
	return ""
}

func activateZaloWhitelistInvite(ctx context.Context, invite models.ZaloWhitelist, channelID, zaloUserID, avatarURL string) (bool, error) {
	fields := map[string]any{
		"channel_id": channelID, "zalo_user_id": zaloUserID, "status": "active",
	}
	if avatarURL != "" {
		fields["avatar"] = avatarURL
	}
	result := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).
		Where("id = ? AND tenant_id = ? AND verify_token = ? AND status = ?", invite.ID, invite.TenantID, invite.VerifyToken, "pending").
		Where("channel_id = ? OR channel_id = '' OR channel_id IS NULL", channelID).
		Updates(fields)
	return result.RowsAffected == 1, result.Error
}

// agentRouterAsk is the model the coordinator asks (a seam for tests).
var agentRouterAsk = agents.TenantAsk

// HandleZaloWebhookTask processes the webhook task.
type PromotionPromptLookup func(context.Context, *engine.GroupPermissionContext) engine.PromotionTurnGuidance

func HandleZaloWebhookTask(cfg *config.Config, langflowClient *engine.LangflowClient, promotionLookup ...PromotionPromptLookup) asynq.HandlerFunc {
	return handleZaloWebhookTask(cfg, langflowClient, nil, nil, nil, promotionLookup...)
}

func HandleZaloWebhookTaskWithDongNghiep(cfg *config.Config, langflowClient *engine.LangflowClient,
	handleDongNghiep ZaloOAInboxAction, promotionLookup ...PromotionPromptLookup) asynq.HandlerFunc {
	return handleZaloWebhookTask(cfg, langflowClient, nil, handleDongNghiep, nil, promotionLookup...)
}

func HandleZaloWebhookTaskWithGroupWork(cfg *config.Config, langflowClient *engine.LangflowClient,
	handleGroupWork ZaloOAGroupWorkAction, promotionLookup ...PromotionPromptLookup) asynq.HandlerFunc {
	return handleZaloWebhookTask(cfg, langflowClient, nil, nil, handleGroupWork, promotionLookup...)
}

// exactZaloOAStaffUser is the member an OA sender is now, asked again where a
// turn acts in their name. It is narrower than being staff: it takes a record of
// this very OA that is linked to one current member (engine.ZaloStaff.UserID).
func exactZaloOAStaffUser(ctx context.Context, channel models.Channel, zaloUserID string) (string, error) {
	staff, err := engine.ResolveZaloStaff(ctx, channel, zaloUserID)
	return staff.UserID, err
}

type HandoverOrderAction func(ctx context.Context, tenantID, agentToken, permissionToken, text string,
	sentAt time.Time) orderactions.ZaloHandoverOutcome

func HandleZaloWebhookTaskWithHandoverOrder(cfg *config.Config, langflowClient *engine.LangflowClient,
	handleHandoverOrder HandoverOrderAction,
	promotionLookup ...PromotionPromptLookup) asynq.HandlerFunc {
	return handleZaloWebhookTask(cfg, langflowClient, handleHandoverOrder, nil, nil, promotionLookup...)
}

func zaloOAGroupMessageEvent(event string) bool {
	switch event {
	case "user_send_group_text", "user_send_group_image", "user_send_group_video", "user_send_group_file":
		return true
	default:
		return false
	}
}

func handleZaloWebhookTask(cfg *config.Config, langflowClient *engine.LangflowClient,
	handleHandoverOrder HandoverOrderAction, handleDongNghiep ZaloOAInboxAction, handleGroupWork ZaloOAGroupWorkAction,
	promotionLookup ...PromotionPromptLookup) asynq.HandlerFunc {
	guestLangflow := engine.NewLangflowPreviewClient(cfg)
	var asynqClient *asynq.Client
	if cfg.RedisURL != "" {
		opt, err := asynq.ParseRedisURI(cfg.RedisURL)
		if err == nil {
			asynqClient = asynq.NewClient(opt)
		}
	}

	return func(ctx context.Context, t *asynq.Task) (taskErr error) {
		var payload ZaloWebhookPayload
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return fmt.Errorf("json.Unmarshal failed: %v: %w", err, asynq.SkipRetry)
		}
		if IsZaloOAOutboundContextEvent(payload.EventName) {
			return nil
		}

		log.Printf("[worker] processing webhook for Zalo user %s to OA %s", payload.Sender.ID, payload.Recipient.ID)

		// 1. Find the channel in DB that matches this OA ID
		var allChannels []models.Channel
		if err := db.DB.Where("channel_type = ? AND is_active = true", "zalo_oa").Find(&allChannels).Error; err != nil {
			return fmt.Errorf("error finding channels: %w", err)
		}

		var matchedChannel *models.Channel
		var zaloCreds channels.ZaloOACredentials
		var resolvedGroup *models.CRMGroup

		// Some legacy group events do not carry an OA ID. Only a unique
		// active OA group can identify their account.
		if payload.OAID == "" && payload.Recipient.ID != "" && len(allChannels) > 0 {
			channelIDs := make([]string, 0, len(allChannels))
			for _, ch := range allChannels {
				channelIDs = append(channelIDs, ch.ID)
			}
			var groups []models.CRMGroup
			if err := db.DB.WithContext(ctx).Where("zalo_group_id = ? AND channel_id IN ?", payload.Recipient.ID, channelIDs).
				Limit(2).Find(&groups).Error; err != nil {
				return fmt.Errorf("resolve Zalo OA group: %w", err)
			}
			if len(groups) > 1 {
				log.Printf("[worker] ambiguous OA mapping for Zalo group %s", payload.Recipient.ID)
				return asynq.SkipRetry
			}
			if len(groups) == 1 {
				for i, ch := range allChannels {
					if ch.ID != groups[0].ChannelID || ch.TenantID != groups[0].TenantID {
						continue
					}
					credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
					if err == nil && json.Unmarshal(credBytes, &zaloCreds) == nil {
						matchedChannel, resolvedGroup = &allChannels[i], &groups[0]
					}
					break
				}
			}
		}

		// Determine the OA ID from the payload (either Recipient.ID for direct messages, or OAID for group messages)
		oaID := payload.Recipient.ID
		if payload.OAID != "" {
			oaID = payload.OAID
		}

		// Single pass over the active channels, decrypting each credential blob
		// at most once (was up to three decrypt passes per message). Priority:
		// ExternalID == OA ID, then decrypted OAId == OA ID, then AppID.
		if matchedChannel == nil {
			const (
				byExternalID = iota + 1
				byOAID
				byAppID
			)
			bestRank := 0
			ambiguous := false
			for i, ch := range allChannels {
				rank := 0
				if oaID != "" && ch.ExternalID != "" && ch.ExternalID == oaID {
					rank = byExternalID
				}
				credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
				if err != nil {
					continue
				}
				var creds channels.ZaloOACredentials
				if err := json.Unmarshal(credBytes, &creds); err != nil {
					continue
				}
				if rank == 0 {
					switch {
					case oaID != "" && creds.OAId != "" && creds.OAId == oaID:
						rank = byOAID
					case payload.OAID == "" && creds.AppID != "" && creds.AppID == payload.AppID:
						rank = byAppID
					}
				}
				if rank == 0 {
					continue
				}
				if bestRank == 0 || rank < bestRank {
					bestRank, ambiguous = rank, false
					matchedChannel, zaloCreds = &allChannels[i], creds
				} else if rank == bestRank {
					ambiguous = true
				}
			}
			if ambiguous {
				log.Printf("[worker] ambiguous active account mapping for Zalo OA %s", oaID)
				return nil
			}
		}

		if matchedChannel == nil {
			log.Printf("[worker] no active channel found for OA/Group %s (OAID: %s) or App %s", payload.Recipient.ID, payload.OAID, payload.AppID)
			if payload.OAID != "" && strings.HasPrefix(payload.EventName, "user_send_group_") {
				return nil
			}
			return asynq.SkipRetry // Skip retry if channel not found
		}

		if resolvedGroup == nil && payload.Recipient.ID != "" && (payload.Recipient.ID != oaID || strings.HasPrefix(payload.EventName, "user_send_group_")) {
			var groups []models.CRMGroup
			if err := db.DB.WithContext(ctx).
				Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ?", matchedChannel.TenantID, matchedChannel.ID, payload.Recipient.ID).
				Limit(2).Find(&groups).Error; err != nil {
				return fmt.Errorf("read Zalo OA group: %w", err)
			}
			if len(groups) > 1 {
				log.Printf("[worker] ambiguous CRM mapping for OA channel %s group %s", matchedChannel.ID, payload.Recipient.ID)
				return asynq.SkipRetry
			}
			if len(groups) == 1 {
				resolvedGroup = &groups[0]
			} else if crmGroupArchived(matchedChannel.TenantID, matchedChannel.ID, payload.Recipient.ID) {
				log.Printf("[worker] Zalo group %s is archived on OA channel %s", payload.Recipient.ID, matchedChannel.ID)
				return nil
			}
		}

		// Group traffic is classified before any callback, verification, session,
		// collection, AI or write path, by the one policy every surface uses
		// (engine.ResolveZaloGroupAccess): unclassified groups stay silent,
		// internal groups admit only their staff, and in a customer group every
		// other sender writes as the group's customer.
		groupEvent := strings.HasPrefix(payload.EventName, "user_send_group_")
		groupMessageEvent := zaloOAGroupMessageEvent(payload.EventName)
		var groupAccess engine.ZaloGroupAccess
		if resolvedGroup != nil && !groupEvent {
			log.Printf("[zalo-drop] reason=invalid_legacy_group_event channel=%s group=%s event=%s",
				matchedChannel.ID, resolvedGroup.ZaloGroupID, payload.EventName)
			return nil
		}
		if groupEvent {
			groupID, senderID := strings.TrimSpace(payload.Recipient.ID), strings.TrimSpace(payload.Sender.ID)
			if !payload.SignatureVerified || !groupMessageEvent || groupID == "" || senderID == "" {
				log.Printf("[zalo-drop] reason=invalid_group_turn channel=%s group=%s sender=%s event=%s signed=%v",
					matchedChannel.ID, groupID, senderID, payload.EventName, payload.SignatureVerified)
				return nil
			}
			// A reply to a bank transfer notice names the customer. The notice's
			// group may not be a chatbot group, so this comes before that policy
			// and checks the group and the staff member itself.
			if !payload.CollectedTurn { // its messages were already seen one by one
				answer, handled, err := sepay.CaptureStaffReply(ctx, db.DB, cfg, sepay.StaffReply{
					Channel: *matchedChannel, ThreadID: groupID, SenderID: senderID,
					MessageID: firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID),
					QuotedID:  payload.Message.QuoteMsgID, Text: payload.Message.Text,
					SentAt: sentTime(payload.Timestamp),
				})
				if err != nil {
					return fmt.Errorf("read reply to a transfer notice: %w", err)
				}
				if handled {
					answer.Send(context.WithoutCancel(ctx), db.DB)
					return nil
				}
			}
			access, err := engine.ResolveZaloGroupAccess(ctx, *matchedChannel, groupID, senderID)
			if err != nil {
				return fmt.Errorf("resolve Zalo OA group access: %w", err)
			}
			if !access.Allowed {
				log.Printf("[zalo-drop] reason=group_access_denied channel=%s group=%s sender=%s", matchedChannel.ID, groupID, senderID)
				return nil
			}
			groupAccess = access
			initialChannel := *matchedChannel
			ctx = engine.WithZaloGroupWorkCheck(ctx, func(checkCtx context.Context, _ string) (bool, error) {
				latest, enabled, err := engine.CurrentZaloGroupChannel(checkCtx, initialChannel, groupID)
				if err != nil || !enabled {
					return false, err
				}
				return access.StillMatches(checkCtx, latest, groupID, senderID)
			})
		}

		// Setup Zalo adapter for replies
		adapter := zalotoken.NewAdapter(matchedChannel.ID, zaloCreds, cfg.EncryptionKey)
		if !groupAccess.Internal {
			if err := captureCampaignFollowUpReply(ctx, payload, matchedChannel, resolvedGroup, zaloCreds); err != nil {
				log.Printf("[campaign-follow-up] could not record customer reply for tenant %s: %v", matchedChannel.TenantID, err)
			}
			// Order confirmations are received even when conversational auto-reply
			// is disabled. Only signed messages from linked customers can write them.
			handled, err := captureOrderConfirmation(ctx, cfg, payload, matchedChannel, resolvedGroup, zaloCreds, adapter)
			if err != nil {
				log.Printf("[cloudify-orders] could not record confirmation for tenant %s: %v", matchedChannel.TenantID, err)
			}
			if handled {
				return enqueueZaloOrderScreenshot(ctx, asynqClient, matchedChannel, resolvedGroup, payload.Message.MsgID)
			}
		}

		messageText := strings.TrimSpace(payload.Message.Text)
		userText := messageText
		attachmentText := parseAttachmentText(payload.Message.Attachments)
		if attachmentText != "" {
			if userText == "" {
				userText = strings.TrimSpace(attachmentText)
			} else {
				userText = userText + "\n" + strings.TrimSpace(attachmentText)
			}
		}

		// Pairing ("verify <token>") must work whether or not the chatbot is switched on:
		// staff/customers link their Zalo account before any auto-reply is enabled, so
		// this runs before the auto-reply gate below.
		// 1. Check for verification token command: "verify <token>"
		if groupEvent && strings.HasPrefix(strings.ToLower(userText), "verify ") {
			return nil
		}
		if strings.HasPrefix(strings.ToLower(userText), "verify ") {
			token := strings.TrimSpace(userText[7:])
			if token != "" && verifyAttemptsExceeded(ctx, matchedChannel.TenantID, payload.Sender.ID) {
				log.Printf("[verify] too many wrong codes from Zalo user %s (tenant %s); ignoring this attempt", payload.Sender.ID, matchedChannel.TenantID)
				_ = adapter.SendMessage(ctx, payload.Sender.ID, verifyLockedMessage)
				return nil
			}
			if token != "" {
				// Try to find a pending whitelist record for this tenant and channel with this token
				var whitelistRec models.ZaloWhitelist
				if err := db.DB.Where("tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND verify_token = ? AND status = ?", matchedChannel.TenantID, matchedChannel.ID, token, "pending").First(&whitelistRec).Error; err == nil {
					// Found! Fetch their Zalo profile to get their avatar
					avatarURL := ""
					if profile, err := adapter.FetchUserProfile(ctx, payload.Sender.ID); err == nil {
						avatarURL = profile.Avatar
					}

					// Preserve the name and system-user mapping set by the admin.
					if activated, err := activateZaloWhitelistInvite(ctx, whitelistRec, matchedChannel.ID, payload.Sender.ID, avatarURL); err != nil {
						return fmt.Errorf("link the Zalo OA staff member: %w", err)
					} else if activated {
						// Let open admin screens flip "pending" to "linked" without a reload.
						realtime.Publish(ctx, matchedChannel.TenantID, realtime.EventZaloWhitelistUpdated)
						// Send success message back to Zalo
						successMsg := "Xác thực thành công! Tài khoản Zalo của bạn đã được thêm vào danh sách nhân viên nội bộ được phép sử dụng Chatbot."
						_ = adapter.SendMessage(ctx, payload.Sender.ID, successMsg)
						log.Printf("[worker] successfully whitelisted Zalo user %s for tenant %s", payload.Sender.ID, matchedChannel.TenantID)
						return nil
					}
				} else if !errors.Is(err, gorm.ErrRecordNotFound) {
					// Unread is not wrong: the code is tried again, not refused.
					return fmt.Errorf("read the Zalo OA staff invite: %w", err)
				} else {
					// Not found in whitelist staff. Try ZaloCustomer!
					var customerRec models.ZaloCustomer
					if err := db.DB.Where("tenant_id = ? AND verify_token = ?", matchedChannel.TenantID, token).First(&customerRec).Error; err == nil {
						// A code links ONE Zalo account. Without this check anyone who
						// got hold of an approved customer's code could send it and take
						// over that customer's identity (orders, debt, profile).
						if customerRec.ZaloUserID != "" && customerRec.ZaloUserID != payload.Sender.ID {
							recordVerifyFailure(ctx, matchedChannel.TenantID, payload.Sender.ID)
							log.Printf("[verify] refused: customer %s is already linked to another Zalo account (attempt from %s)", customerRec.ID, payload.Sender.ID)
							_ = adapter.SendMessage(ctx, payload.Sender.ID, verifyAlreadyLinkedMessage)
							return nil
						}
						avatarURL := ""
						if profile, err := adapter.FetchUserProfile(ctx, payload.Sender.ID); err == nil {
							avatarURL = profile.Avatar
							if profile.DisplayName != "" {
								customerRec.Name = profile.DisplayName
							}
						}

						customerRec.ZaloUserID = payload.Sender.ID
						if avatarURL != "" {
							customerRec.Avatar = avatarURL
						}

						statusWas := customerRec.Status
						if customerRec.Status == "pending_verify" {
							customerRec.Status = "pending_approval"
						}
						// Single use: the code that was just spent must not link again.
						customerRec.VerifyToken = pkg.NewVerifyToken()
						customerRec.UpdatedAt = time.Now()

						updated := db.DB.WithContext(ctx).Model(&customerRec).
							Where("tenant_id = ? AND verify_token = ? AND status = ?", matchedChannel.TenantID, token, statusWas).
							Where("zalo_user_id IS NULL OR zalo_user_id IN ?", []string{"", payload.Sender.ID}).
							Select("zalo_user_id", "name", "avatar", "status", "verify_token", "updated_at").Updates(&customerRec)
						if updated.Error == nil && updated.RowsAffected == 1 {
							if customerRec.Status == "approved" {
								successMsg := "Xác thực thành công! Tài khoản Zalo của bạn đã được liên kết với hệ thống CRM."
								_ = adapter.SendMessage(ctx, payload.Sender.ID, successMsg)

								// Auto-invite customer to Zalo GMF group chats they are already pre-added to locally
								var groupLinks []models.CRMGroupCustomer
								if err := db.DB.Where("zalo_customer_id = ? AND group_id IN (?)", customerRec.ID, db.ActiveCRMGroupIDs()).Find(&groupLinks).Error; err == nil {
									for _, link := range groupLinks {
										var grp models.CRMGroup
										if err := db.DB.First(&grp, "id = ?", link.GroupID).Error; err == nil && grp.ZaloGroupID != "" {
											if inviteErr := adapter.InviteGMFGroupMembers(ctx, grp.ZaloGroupID, []string{customerRec.ZaloUserID}); inviteErr != nil {
												log.Printf("[worker] failed to auto-invite customer %s to Zalo GMF group %s: %v", customerRec.ID, grp.Name, inviteErr)
											} else {
												log.Printf("[worker] successfully auto-invited customer %s to Zalo GMF group %s", customerRec.ID, grp.Name)
											}
										}
									}
								}
							} else {
								successMsg := "Xác thực thành công! Yêu cầu liên kết tài khoản của bạn đã được gửi tới Ban quản trị để phê duyệt."
								_ = adapter.SendMessage(ctx, payload.Sender.ID, successMsg)
							}
							log.Printf("[worker] successfully processed customer verification (customer: %s, previous status: %s, current status: %s) for Zalo user %s", customerRec.ID, statusWas, customerRec.Status, payload.Sender.ID)
							return nil
						}
					} else if !errors.Is(err, gorm.ErrRecordNotFound) {
						return fmt.Errorf("read the Zalo OA customer code: %w", err)
					}

					// Token invalid or expired
					recordVerifyFailure(ctx, matchedChannel.TenantID, payload.Sender.ID)
					errorMsg := "Mã xác thực không hợp lệ hoặc đã hết hạn. Vui lòng kiểm tra lại."
					_ = adapter.SendMessage(ctx, payload.Sender.ID, errorMsg)
					return nil
				}
			}
		}

		// Load every tenant setting this turn needs in ONE query instead of one
		// round-trip per key (was 7 sequential SELECTs on every message).
		// The AI Agents switch is one of them, so an unread row must not pass
		// for "off" and drop the message: the turn is retried.
		tenantSettings, err := readTenantSettings(ctx, matchedChannel.TenantID,
			agentswitch.SettingKey,
			intake.SessionSetting, intake.HistorySetting,
			"ai_engine_langflow_url",
			"ai_engine_langflow_token",
			"ai_engine_langflow_flow_id",
			"ai_engine_langflow_public_flow_id",
		)
		if err != nil {
			return fmt.Errorf("read the OA turn's settings: %w", err)
		}

		// Auto-reply requires BOTH the tenant's AI Agents switch AND the
		// per-channel flag. AutoReplyEnabled comes from the already-loaded channel (no extra query).
		agentsOn := agentswitch.On(tenantSettings[agentswitch.SettingKey].ValuePlain)
		if !agentsOn || !matchedChannel.AutoReplyEnabled {
			log.Printf("[zalo-drop] reason=auto_reply_off tenant=%s agents=%v channel=%s auto_reply=%v sender=%s",
				matchedChannel.TenantID, agentsOn, matchedChannel.ID, matchedChannel.AutoReplyEnabled, payload.Sender.ID)
			return nil
		}

		// Parse metadata for session configuration
		var meta ChannelMetadata
		if matchedChannel.Metadata != "" {
			_ = json.Unmarshal([]byte(matchedChannel.Metadata), &meta)
		}

		// Fallback to global config. An empty opening keyword keeps its default
		// until the shared session rules are on for everyone; then it means
		// that a 1:1 chat needs none, as on personal Zalo. Groups keep it: there
		// it is one more way to call the bot.
		meta.IntakeSession = intake.ParseMode(tenantSettings[intake.SessionSetting].ValuePlain)
		meta.IntakeHistory = intake.ParseMode(tenantSettings[intake.HistorySetting].ValuePlain)
		if meta.SessionKeyword == "" && (meta.IntakeSession != intake.All || groupEvent) {
			meta.SessionKeyword = cfg.ChatbotSessionKeyword
		}
		if meta.SessionEndKeyword == "" {
			meta.SessionEndKeyword = cfg.ChatbotSessionEndKeyword
		}
		if meta.SessionWelcomeMessage == "" {
			meta.SessionWelcomeMessage = cfg.ChatbotSessionWelcomeMessage
		}
		if meta.SessionGoodbyeMessage == "" {
			meta.SessionGoodbyeMessage = cfg.ChatbotSessionGoodbyeMessage
		}
		if meta.SessionTimeout == 0 {
			meta.SessionTimeout = cfg.ChatbotSessionTimeout
		}
		if meta.SessionTimeoutMessage == "" {
			meta.SessionTimeoutMessage = cfg.ChatbotSessionTimeoutMessage
		}
		// Langflow connection: AI Engine settings → legacy channel metadata → .env,
		// resolved per field with its source (see engine.ResolveLangflowConfig).
		// lfTenantCfg is the override-free config used to self-heal when a stale
		// channel override is rejected by Langflow.
		lfCfg := engine.ResolveLangflowConfig(engine.LangflowOverrides{
			APIURL:       meta.LangflowAPIURL,
			APIKey:       meta.LangflowAPIKey,
			FlowID:       meta.LangflowFlowID,
			PublicFlowID: meta.LangflowPublicFlowID,
		}, tenantSettings, cfg)
		lfTenantCfg := engine.ResolveTenantLangflowConfig(tenantSettings, cfg)

		// Astra DB Configuration Fallbacks
		if meta.AstraDBAPIEndpoint == "" {
			meta.AstraDBAPIEndpoint = cfg.AstraDBAPIEndpoint
		}
		if meta.AstraDBToken == "" {
			meta.AstraDBToken = cfg.AstraDBToken
		}
		if meta.AstraDBKeyspace == "" {
			meta.AstraDBKeyspace = cfg.AstraDBKeyspace
		}
		if meta.AstraDBCollection == "" {
			meta.AstraDBCollection = cfg.AstraDBCollection
		}

		// Embedder for $vector field on AstraDB chat history rows. Reads the
		// tenant's `ai_api_key_openai` setting first (set via CQA Settings UI)
		// then falls back to env LANGFLOW_EMBEDDING_API_KEY / OPENAI_API_KEY.
		// Returns nil if no key is available — rows are then written without a
		// vector (degraded mode).
		astraEmbedder := engine.BuildTenantEmbedder(matchedChannel.TenantID, engine.EmbeddingConfig{
			FallbackAPIKey: cfg.LangflowEmbeddingAPIKey,
			Model:          cfg.LangflowEmbeddingModel,
			BaseURL:        cfg.LangflowEmbeddingBaseURL,
			EncryptionKey:  cfg.EncryptionKey,
		})

		// 2. Who is writing: staff of this channel, a customer, or neither. In a
		// group the shared group policy decides (below). In a 1:1 chat this one
		// answer serves the whole turn, and records that cannot be read retry it:
		// taking a staff member for a stranger would lose what they asked.
		isWhitelisted := false
		var whitelistRec models.ZaloWhitelist
		var staff engine.ZaloStaff
		if !groupEvent {
			var err error
			if staff, err = engine.ResolveZaloStaff(ctx, *matchedChannel, payload.Sender.ID); err != nil {
				return fmt.Errorf("recognise the Zalo OA sender: %w", err)
			}
		}
		if staff.Known() {
			isWhitelisted, whitelistRec = true, staff.Record
		}
		inboxSentAt, inboxMessageID, verifiedInbox := verifiedZaloOAInboxTurn(payload, *matchedChannel, zaloCreds)
		verifiedInboxStaffUser := ""
		if verifiedInbox {
			verifiedInboxStaffUser = staff.UserID
		}
		dongNghiepStaffTurn := false
		if handleDongNghiep != nil && verifiedInboxStaffUser != "" && resolvedGroup == nil {
			turn := ZaloOAInboxTurn{
				TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, AccountExternalID: matchedChannel.ExternalID,
				SenderID: payload.Sender.ID, MessageID: inboxMessageID, Text: messageText, SentAt: inboxSentAt,
				Attachments: zaloOAWorkAttachments(payload), Mentions: zaloOAInboxMentions(payload.Message.Text),
			}
			served, err := handleDongNghiep(ctx, turn)
			if err != nil {
				return fmt.Errorf("handle Zalo OA Đồng nghiệp turn: %w", err)
			}
			dongNghiepStaffTurn = served
		}
		if verifiedInboxStaffUser != "" && resolvedGroup == nil {
			if err := noteZaloOASentFiles(ctx, payload, *matchedChannel, verifiedInboxStaffUser, inboxMessageID, inboxSentAt); err != nil {
				return fmt.Errorf("remember the files a member sent the OA: %w", err)
			}
		}

		isCustomer := false
		customerCode := ""
		// customerCodes carries the full set of mã KH for owners of multiple shops
		// (single-store customers resolve to exactly one). It is signed into the
		// permission token so scope="own" can aggregate debt/orders across shops.
		var customerCodes []string
		var customerRec models.ZaloCustomer
		// Staff writing 1:1 are staff only, also when a customer record carries
		// their Zalo: that shop's name and codes stay out of a staff turn, as on
		// personal Zalo.
		if !groupAccess.Internal && (groupEvent || !isWhitelisted) {
			if err := db.DB.Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", matchedChannel.TenantID, payload.Sender.ID, "approved").First(&customerRec).Error; err == nil {
				isCustomer = true
				customerCode = customerRec.CustomerCode
				customerCodes = db.GetZaloCustomerCodes(matchedChannel.TenantID, customerRec.ID, customerRec.CustomerCode)
			} else if !isWhitelisted && !groupEvent && !errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("recognise the Zalo OA customer: %w", err)
			}
		}

		// GMF Group Chat Context Detection & CustomerCode Override
		var matchedGroup models.CRMGroup
		hasGroup := resolvedGroup != nil
		if hasGroup {
			matchedGroup = *resolvedGroup
		}

		if matchedGroup.ZaloGroupID == "" && (payload.EventName == "user_send_group_text" || payload.EventName == "user_send_group_image" ||
			payload.EventName == "user_send_group_video" || payload.EventName == "user_send_group_file") {
			matchedGroup.ZaloGroupID = payload.Recipient.ID
		}

		// The shared resolver already decided the sender's role in the group.
		// Never use a sender's private shop set as a fallback inside a group.
		groupMember := hasGroup && groupAccess.Allowed
		if groupEvent {
			if !groupMember || matchedGroup.ID != groupAccess.CRMGroupID {
				return nil
			}
			// The shared policy decides the sender's role in a group, and
			// staff are the whitelist record it matched.
			isWhitelisted = groupAccess.Staff
			if whitelistRec.ID != groupAccess.StaffID {
				whitelistRec = models.ZaloWhitelist{}
				if isWhitelisted {
					err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", groupAccess.StaffID, matchedChannel.TenantID).Take(&whitelistRec).Error
					if errors.Is(err, gorm.ErrRecordNotFound) {
						// The staff record went away since the policy matched it.
						return nil
					}
					if err != nil {
						// Nothing was sent yet: retry rather than drop the turn.
						return fmt.Errorf("load the Zalo OA group staff record: %w", err)
					}
				}
			}
			// Whoever is not staff writes as this group's customer, verified
			// or not, and is served under the group's codes below.
			isCustomer = !groupAccess.Staff
			customerCode, customerCodes = "", groupAccess.CustomerCodes
			if len(customerCodes) > 0 {
				customerCode = customerCodes[0]
			}
			matchedGroup.CustomerCode = customerCode
		}
		if isWhitelisted && strings.TrimSpace(whitelistRec.Avatar) == "" {
			if profile, profileErr := adapter.FetchUserProfile(ctx, payload.Sender.ID); profileErr == nil && strings.TrimSpace(profile.Avatar) != "" {
				_ = db.DB.Model(&whitelistRec).UpdateColumn("avatar", profile.Avatar).Error
				whitelistRec.Avatar = profile.Avatar
			}
		}
		// The customer a turn speaks for: in a group, the group itself.
		customerName := customerRec.Name
		if groupEvent {
			customerName = matchedGroup.Name
		}
		// Unverified 1:1 senders have their own trigger-gated public knowledge
		// session, isolated from verified OA and ERP state.
		guest := !isWhitelisted && !isCustomer && !hasGroup && matchedGroup.ZaloGroupID == ""
		if !guest && matchedGroup.ZaloGroupID == "" {
			if guest, err = zaloOAGuestCollected(ctx, matchedChannel.ID, payload); err != nil {
				return err
			}
		}
		if guest {
			if !payload.SignatureVerified || payload.EventName != "user_send_text" || payload.Sender.ID == "" || userText == "" {
				keepZaloOAGuestFile(ctx, *matchedChannel, zaloCreds, meta, payload)
				return nil
			}
			return handleZaloOAGuestKnowledge(ctx, cfg, asynqClient, guestLangflow, adapter, *matchedChannel, zaloCreds, payload, lfTenantCfg, meta, userText)
		}

		// The chat's memory scope: the group's mã KH in a group chat, whoever
		// writes; the verified customer's in a 1:1 chat.
		memCode, memCodes := zaloOAMemoryScope(customerCode, matchedGroup.ZaloGroupID, groupAccess.CustomerCodes)
		if matchedGroup.ZaloGroupID == "" || (hasGroup && groupMember) {
			attachZaloOAReplyContext(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, &payload)
		}
		payload.StaffChat = isWhitelisted && !groupEvent
		payload.WholeQuotes = !groupEvent && (isWhitelisted || meta.IntakeHistory.For(false))
		replyContext := zaloOAReplyContext(payload)

		// sessionKey is the ACTIVATION/base key: it stores the active session UUID
		// and drives the idle-timeout. It stays group-level for group chats so one
		// trigger word activates the bot for the whole group.
		sessionKey := fmt.Sprintf("zalo_session:%s:%s", matchedChannel.ID, payload.Sender.ID)
		if matchedGroup.ZaloGroupID != "" {
			sessionKey = fmt.Sprintf("zalo_session:%s:group:%s", matchedChannel.ID, matchedGroup.ZaloGroupID)
		}

		// workKey scopes a turn's FLOW STATE (the processing lock, pending_options,
		// and the awaiting_* sidecars) to the individual sender inside a group when
		// per-sender group sessions are enabled — so two employees never share a
		// pending menu/picker or block each other. It is built by the SAME function
		// the ERP handler uses (engine.BuildSessionKey), so the two ends can never
		// disagree on the exact key. For 1:1 chats, and for groups when the feature
		// is off, workKey == sessionKey (byte-identical to the previous behaviour).
		workKey := engine.BuildSessionKey(matchedChannel.ID, payload.Sender.ID, matchedGroup.ZaloGroupID)
		// Group assistant mode: the bot reads the whole customer group and
		// answers only when needed (group_assistant.go).
		groupAssistant := groupAssistantOn(meta, matchedGroup.ZaloGroupID, hasGroup, matchedGroup.CustomerCode)
		// An open session stays open from here on, while this message waits for
		// the turn before it, is collected and is answered.
		sessionTTL := time.Duration(meta.SessionTimeout)*time.Minute + time.Minute
		session := zaloSessionHold{client: asynqClient, ttl: sessionTTL,
			timeout: SessionTimeoutPayload{
				SessionKey: sessionKey, TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID,
				ZaloUserID: payload.Sender.ID, ZaloGroupID: matchedGroup.ZaloGroupID,
				TimeoutMessage: meta.SessionTimeoutMessage, Quiet: groupAssistant || !oaTimeoutNoticeOn(meta),
			},
			collection: func(sessionID string) string {
				return zaloTurnCollectionKey(matchedChannel.TenantID, matchedChannel.ID, matchedGroup.ZaloGroupID, payload.Sender.ID, sessionID)
			},
		}
		collectedIn := ""
		if payload.CollectedTurn {
			collectedIn = payload.CollectedSessionID
		}
		if _, err := session.hold(ctx, collectedIn); err != nil {
			return err
		}
		liveHandoverEligible := zaloOALiveWorkEligible(payload.SignatureVerified, isCustomer, isWhitelisted,
			matchedGroup.ZaloGroupID, groupMember)
		staffHandoverEligible := false
		publicChat := !isWhitelisted || matchedGroup.ZaloGroupID != ""
		turnID := complaintTurnID(matchedChannel.ID, payload)
		handoverTurnID := turnID
		// A collected turn represents several inbound messages.  Use its last
		// original provider id as the handover receipt anchor so the collector
		// retry and the eventual webhook cannot create two staff alerts.
		if payload.CollectedTurn && len(payload.CollectedMsgIDs) > 0 {
			if anchor := strings.TrimSpace(payload.CollectedMsgIDs[len(payload.CollectedMsgIDs)-1]); anchor != "" {
				handoverTurnID = casework.ZaloOAMessageTurnID(matchedChannel.ID, anchor)
			}
		}
		scopeWait, canWaitForStaff := zaloScopeWaitForEvent(asynqClient, *matchedChannel, zaloCreds, matchedGroup, groupAccess, payload)
		canWaitForStaff = canWaitForStaff && !isWhitelisted
		staffRequestRecipient, hasStaffRequestRecipient := engine.ReadZaloStaffRecipient(
			matchedChannel.Metadata, engine.MetaStaffRequestZaloRecipient)
		newHandoverAlert := func(message, reason string) engine.HandoverAlert {
			alert := engine.HandoverAlert{
				TenantID: matchedChannel.TenantID, Channel: *matchedChannel,
				ZaloUserID: payload.Sender.ID, ZaloGroupID: matchedGroup.ZaloGroupID, ChatGroup: matchedGroup.Name,
				Message: strings.TrimSpace(message), Reason: strings.TrimSpace(reason),
			}
			if alert.Message == "" {
				alert.Message = "Tin nhắn có tệp đính kèm."
			}
			if isCustomer {
				alert.CustomerName = customerName
				alert.CustomerCode = customerCode
			}
			if isWhitelisted {
				alert.Staff, alert.CustomerName, alert.CustomerCode = true, whitelistRec.Name, ""
			}
			return alert
		}
		var trackedResult casework.Result
		var workFollowupNotified bool
		var deliverStaffRequest bool
		var taggedCustomerStaffRequest, suppressTaggedWorkAlerts bool
		var rawNativeMentions []engine.InternalWorkMention
		deliverTaggedCustomerHandover := func(sendCtx context.Context, alert engine.HandoverAlert, deliveryID string,
			observers ...engine.HandoverDeliveryObserver,
		) (bool, bool) {
			return engine.DeliverTaggedZaloHandover(sendCtx, cfg, alert, handoverTurnID, rawNativeMentions,
				func(fallbackCtx context.Context) (bool, bool) {
					if hasStaffRequestRecipient {
						return engine.NotifyConfiguredZaloStaffHandover(fallbackCtx, cfg, alert, staffRequestRecipient,
							matchedGroup.ZaloGroupID, deliveryID, observers...)
					}
					if strings.TrimSpace(meta.HandoverAlertGroupID) == "" {
						// A tagged customer turn must never fall through to the OA
						// whitelist broadcast used by the legacy generic route.
						return false, false
					}
					return engine.NotifyInheritedOAHandoverGroup(fallbackCtx, cfg, alert, meta.HandoverAlertGroupID,
						matchedGroup.ZaloGroupID, deliveryID, observers...)
				}, observers...)
		}
		notifyWorkEvent := func(result casework.Result) bool {
			settings := engine.ParseInternalWorkAlertSettings(matchedChannel.Metadata)
			if settings.Enabled {
				if result.Event.Kind == "followup" {
					return engine.NotifyInternalWorkFollowup(ctx, *matchedChannel, settings, result)
				}
				return notifyZaloOAInternalWork(ctx, *matchedChannel, settings, result.Work)
			}
			alert := newHandoverAlert(result.Event.Text, "").WithInternalWorkNotice(result)
			alert.WorkAttachmentNotice = casework.AttachmentNotice(result.Work, nil)
			return engine.DeliverInternalWorkNotice(ctx, result, func() bool {
				return engine.NotifyHandover(ctx, adapter, alert, engine.HandoverTracking{
					SourceGroupID: matchedGroup.ZaloGroupID,
				})
			})
		}
		deliverHandoverWork := func(work *engine.ZaloHandoverWork, alert engine.HandoverAlert, saved models.CustomerCase, fallbackRoute, attachmentNotice string) (bool, bool) {
			useTaggedHandover := deliverStaffRequest || suppressTaggedWorkAlerts ||
				(liveHandoverEligible && len(rawNativeMentions) > 0 && fallbackRoute == "normal" && !work.Matched)
			if !useTaggedHandover && trackedResult.Event.Kind == "followup" && trackedResult.Work.ID == saved.ID {
				return workFollowupNotified, true
			}
			alert = work.Apply(alert, saved)
			if trackedResult.Event.Kind == "opened" && trackedResult.Work.ID == saved.ID && work.Matched {
				alert = alert.WithInternalWorkNotice(trackedResult)
			}
			if attachmentNotice != "" {
				alert.WorkAttachmentNotice = attachmentNotice
				alert.DedupeKey = "work-attachment:" + turnID
			}
			route := strings.TrimSpace(work.Route)
			if route == "" {
				route = fallbackRoute
			}
			deliveryID := work.DeliveryID(turnID)
			if attachmentNotice != "" {
				deliveryID = alert.DedupeKey
			}
			if useTaggedHandover {
				return deliverTaggedCustomerHandover(ctx, alert, deliveryID)
			}
			if staffHandoverEligible {
				if saved.ID == "" || strings.TrimSpace(saved.WorkRef) == "" {
					return false, false
				}
				settings := engine.ParseInternalWorkAlertSettings(matchedChannel.Metadata)
				if settings.Enabled && (meta.HandoverAlertGroupID == "" || saved.AssigneeID != "" || saved.AssigneeWhitelistID != "") {
					return notifyZaloOAInternalWork(ctx, *matchedChannel, settings, saved), true
				}
				if strings.TrimSpace(meta.HandoverAlertGroupID) == "" {
					// Staff work must go to a configured recipient, not the OA
					// customer fallback that messages every whitelist entry.
					return false, false
				}
			}
			if route == "unanswered" || staffHandoverEligible {
				// Keep internal alerts out of chatbot history. This adapter still
				// coordinates token rotation through the same channel store.
				staffAdapter := zalotoken.NewAdapter(matchedChannel.ID, zaloCreds, cfg.EncryptionKey)
				staffAdapter.SetSentObserver(nil)
				return engine.NotifyUnansweredHandover(ctx, staffAdapter, *matchedChannel,
					meta.HandoverAlertGroupID, matchedGroup.ZaloGroupID, deliveryID, alert)
			}
			return engine.NotifyHandover(ctx, adapter, alert, engine.HandoverTracking{
				SourceGroupID: matchedGroup.ZaloGroupID,
			}), true
		}
		workReply := func(work *engine.ZaloHandoverWork, confirmed, hasDestination bool, route string) string {
			if work.Matched && !work.NeedsAlert {
				return ""
			}
			fallback := handoverNoStaffMessage
			if route == "unanswered" {
				fallback = unansweredCustomerReply(confirmed, hasDestination)
			} else if confirmed {
				fallback = handoverStaffNotifiedMessage
			}
			return work.Reply(confirmed, fallback)
		}

		groupName, groupRole := groupSpeaker(isCustomer, whitelistRec.Name, customerRec.Name)
		botAccountMentioned := false
		staffRequestText := messageText
		botAccountID := strings.TrimSpace(zaloCreds.OAId)
		if botAccountID == "" {
			botAccountID = strings.TrimSpace(matchedChannel.ExternalID)
		}
		if payload.SignatureVerified && groupMessageEvent && hasGroup && matchedGroup.ZaloGroupID != "" &&
			matchedGroup.ChannelID == matchedChannel.ID && (isWhitelisted || isCustomer) {
			incomingOAID := strings.TrimSpace(payload.OAID)
			if botAccountID != "" && incomingOAID != "" && incomingOAID != botAccountID {
				botAccountID = ""
			} else if botAccountID == "" {
				botAccountID = incomingOAID
			}
			strippedText, mentioned := stripGroupBotAccountMention(messageText, botAccountID)
			if mentioned {
				botAccountMentioned = true
				staffRequestText = strippedText
				userText = strippedText
				if attachmentText != "" {
					if userText == "" {
						userText = strings.TrimSpace(attachmentText)
					} else {
						userText += "\n" + strings.TrimSpace(attachmentText)
					}
				}
			}
		}
		var nativeMentions []engine.InternalWorkMention
		if payload.SignatureVerified && (isCustomer || isWhitelisted) &&
			groupMessageEvent && matchedGroup.ZaloGroupID != "" {
			excludedMentionIDs := []string{botAccountID, matchedChannel.ExternalID, payload.OAID}
			rawNativeMentions = zaloOARawMentions(messageText, excludedMentionIDs...)
			nativeMentions = zaloOANativeMentions(ctx, matchedChannel.TenantID, matchedChannel.ID, messageText,
				excludedMentionIDs...)
		}
		// Use the customer's caption after removing the native bot tag.
		// Attachment descriptions are not requests to contact a person.
		taggedCustomerStaffRequest = liveHandoverEligible && len(rawNativeMentions) > 0 &&
			conversationturn.TaggedHumanRequested(staffRequestText)
		explicitCustomerStaffRequest := liveHandoverEligible &&
			((hasStaffRequestRecipient && conversationturn.HumanRequested(staffRequestText)) || taggedCustomerStaffRequest)

		// Staff in a customer group mostly talk to the customer; their
		// messages reach the bot only when they call it (group_staff.go).
		staffGated := groupAccess.Internal || staffCallOnlyOn(meta, matchedGroup.ZaloGroupID, hasGroup, matchedGroup.CustomerCode, groupRole)
		staffHandoverEligible = zaloOAStaffHandoverEligible(payload.SignatureVerified, isWhitelisted,
			matchedGroup.ZaloGroupID, botAccountMentioned && userText != "")
		// Concurrency control: sequential processing per lock key using a safe,
		// owner-token Redis lock (engine.AcquireSessionLock / ReleaseSessionLock).
		// The lock TTL (engine.SessionLockTTL) comfortably exceeds the Langflow
		// timeout so it never lapses mid-flight (a native agent's longer run
		// renews it, see engine.KeepSessionLock), and release is compare-and-del so
		// a holder can only ever release its own lock — never one a later worker
		// acquired after a TTL lapse. Locking on workKey means different senders in
		// a group run in parallel (when the feature is on) instead of serialising.
		// lockKey/lockToken: this turn's session lock (empty without Redis).
		var lockKey, lockToken string
		if db.RedisClient != nil {
			lockKey = workKey + ":lock"
			var err error
			lockToken, err = waitForZaloTurnLock(ctx, lockKey)
			if err != nil {
				// The session stays held: a turn of the same sender has the lock,
				// and lets go of it.
				return err
			}
			defer engine.ReleaseSessionLock(ctx, lockKey, lockToken)
		}
		// Under the lock still: the sender's next turn may be waiting for it.
		defer func() { session.release(ctx, turnRunsAgain(ctx, taskErr)) }()
		// Replay protection must happen after the per-session lock, but before
		// any classifier, case, work, or alert side effect.  The shared helper
		// claims the turn even when this message has no native mentions.
		if liveHandoverEligible {
			attempted, err := engine.TaggedZaloHandoverAttempted(ctx, *matchedChannel, handoverTurnID)
			if err != nil {
				return fmt.Errorf("check OA handover receipt: %w", err)
			}
			if attempted {
				return nil
			}
		}
		// turnStart is when this turn took the session lock; the small-talk
		// call is bounded from it so a main-bot fallback still fits.
		turnStart := time.Now()

		// Display name of the sender for chat memory.
		memSenderName := ""
		if isCustomer {
			memSenderName = customerRec.Name
		} else if isWhitelisted {
			memSenderName = whitelistRec.Name
		}
		workAttachments := zaloOAWorkAttachments(payload)
		if isWhitelisted {
			workAttachments = casework.StaffAttachments(workAttachments)
		}
		// Staff reporting on the group's work, in an internal group that takes it.
		if handleGroupWork != nil && groupMember && groupAccess.Internal && isWhitelisted && payload.SignatureVerified && !payload.CollectedTurn &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) {
			turn := zaloOAGroupWorkTurn(ctx, *matchedChannel, groupAccess, payload, workAttachments)
			turn.SenderName, turn.TurnID, turn.Text, turn.Quotes = memSenderName, turnID, staffRequestText, replyContext
			turn.Called = botAccountMentioned || intake.CallsBot(staffRequestText, meta.GroupBotNames)
			// Its native agent's run may outlast the lock's lease.
			keepLock, err := engine.KeepSessionLock(ctx, lockKey, lockToken)
			if err != nil && !isLastAttempt(ctx) {
				return fmt.Errorf("session lock not renewed before the group's work (sender=%s): %w", payload.Sender.ID, err)
			}
			defer keepLock()
			reply, handled, err := handleGroupWork(ctx, turn)
			keepLock()
			if err != nil {
				return err
			}
			if handled {
				recordGroupLineOutsideSession(ctx, matchedChannel.TenantID, matchedChannel.ID, payload, matchedGroup.ZaloGroupID,
					matchedGroup.Name, messageText, memSenderName, true)
				return sendZaloOAGroupWorkReply(ctx, adapter, *matchedChannel, groupAccess, turn, reply)
			}
		}
		// Photo evidence for complaints comes from the same shared core as
		// personal Zalo (customercases/complaint_photos.go). An uncaptioned
		// group photo turn whose photos another member's complaint took is
		// part of that complaint: it opens no work and gets no reply.
		photoChat := zaloOAPhotoChat(*matchedChannel, matchedGroup.ZaloGroupID, payload.Sender.ID)
		photoTurnClaimed := func() bool {
			return zaloOAPhotoTurnClaimed(ctx, photoChat, payload, workAttachments, turnID)
		}
		workTracked := false
		var trackedWork models.CustomerCase
		var trackWorkErr error
		trackInternalWork := func(ref, text, history, action string, options zaloOAInternalWorkOptions) models.CustomerCase {
			if workTracked {
				if !options.permissionFollowUp {
					return models.CustomerCase{}
				}
				if trackedWork.ID != "" && trackedWork.WorkRef != "" {
					return trackedWork
				}
			}
			if (!liveHandoverEligible && !staffHandoverEligible) || strings.TrimSpace(text) == "" ||
				(payload.EventName != "user_send_text" && !groupMessageEvent && payload.EventName != "user_send_image" &&
					payload.EventName != "user_send_video" && payload.EventName != "user_send_file") || photoTurnClaimed() {
				return models.CustomerCase{}
			}
			workTracked = true
			if ref == "" {
				ref = zaloOAHandoverScope(*matchedChannel, matchedGroup.ZaloGroupID,
					payload.Sender.ID, turnID, "").InternalWorkReference()
			}
			trackedResult, trackWorkErr = trackZaloOAInternalWork(ctx, *matchedChannel, matchedGroup.ZaloGroupID, payload.Sender.ID, turnID, memSenderName,
				ref, text, history, replyContext, action, nativeMentions, workAttachments, zaloOAWorkMessageIDs(payload),
				time.Now(), options, zaloOACaseEvidence(payload))
			trackedWork = trackedResult.Work
			if trackedResult.Event.Kind == "followup" && !deliverStaffRequest && !suppressTaggedWorkAlerts {
				workFollowupNotified = notifyWorkEvent(trackedResult)
			}
			return trackedWork
		}
		handoverActionSentAt := orderDraftReplyTime(payload, matchedGroup.ZaloGroupID)
		if handoverActionSentAt.IsZero() && payload.SignatureVerified && payload.CollectedTurn && len(payload.CollectedTimeline) > 0 {
			// CollectedTimeline is internal-only state built from already verified
			// webhook events. Keep the original final bubble's time instead of a
			// server-clock fallback, which must never authorize a customer action.
			ms := payload.CollectedTimeline[len(payload.CollectedTimeline)-1].SentAtMS
			if at := time.UnixMilli(ms); ms > 0 && !at.After(time.Now().Add(30*time.Second)) {
				handoverActionSentAt = at
			}
		}
		mayConfirmHandoverNote := func(ctx context.Context, orderCustomer string) (bool, error) {
			if !payload.SignatureVerified || !publicChat || !isCustomer || orderCustomer == "" {
				return false, nil
			}
			if on, err := publicERPActive(ctx, matchedChannel.TenantID); err != nil || !on {
				return false, err
			}
			permissions, err := engine.ResolvePermissionsWithGroup(ctx, matchedChannel.TenantID, payload.Sender.ID, customerCode,
				agents.TierPublic, matchedGroup.ID)
			if err != nil {
				return false, err
			}
			allowed, scope := orderactions.WriteScope(&permissions, "order_update")
			if !allowed || scope != "own" {
				return false, nil
			}
			for _, alias := range customerCodes {
				code, _, _ := strings.Cut(strings.TrimSpace(alias), " - ")
				if strings.EqualFold(code, orderCustomer) {
					return true, nil
				}
			}
			code, _, _ := strings.Cut(strings.TrimSpace(customerCode), " - ")
			return len(customerCodes) == 0 && strings.EqualFold(code, orderCustomer), nil
		}
		mayConfirmOrderApproval := func(ctx context.Context, orderCustomer string) (bool, error) {
			if !payload.SignatureVerified || matchedGroup.ZaloGroupID != "" {
				return false, nil
			}
			return mayConfirmOAOrderApproval(ctx, matchedChannel.TenantID, matchedChannel.ID, payload.Sender.ID, orderCustomer)
		}
		joinHandoverEvidence := func(action, evidence string) string {
			action, evidence = strings.TrimSpace(action), strings.TrimSpace(evidence)
			if evidence == "" {
				return action
			}
			if action == "" {
				return evidence
			}
			if action == evidence {
				return action
			}
			return evidence + "\n" + action
		}
		resolveHandoverOrderPlan := func(actionCtx context.Context) (agents.Plan, bool) {
			plan, err := agents.PlanTurn(actionCtx, matchedChannel.TenantID, matchedChannel.ID, agents.TierPublic)
			if err != nil || plan.Mode == agents.ModeSilent {
				if err != nil {
					log.Printf("[handover-order] resolve OA agent plan: %v", err)
				}
				return agents.Plan{}, false
			}
			if payload.SignatureVerified {
				if salesPlan, ok := salesmissions.PlanForCustomer(actionCtx, matchedChannel.TenantID, customerCodes, matchedGroup.ZaloGroupID != "", plan); ok {
					plan = salesPlan
				}
			}
			plan.Stick(actionCtx, workKey)
			return plan, true
		}
		runHandoverOrderAction := func(actionCtx context.Context, text string, plan *agents.Plan) orderactions.ZaloHandoverOutcome {
			if handleHandoverOrder == nil || !payload.SignatureVerified || !publicChat || !isCustomer || strings.TrimSpace(text) == "" {
				return orderactions.ZaloHandoverOutcome{}
			}
			resolvedPlan := agents.Plan{}
			if plan == nil {
				var ok bool
				resolvedPlan, ok = resolveHandoverOrderPlan(actionCtx)
				if !ok {
					return orderactions.ZaloHandoverOutcome{}
				}
			} else {
				resolvedPlan = *plan
			}
			if resolvedPlan.Mode == agents.ModeSilent || !resolvedPlan.Allows(agents.ToolLookupOrder) {
				return orderactions.ZaloHandoverOutcome{}
			}
			permissions, err := engine.ResolvePermissionsWithGroup(actionCtx,
				matchedChannel.TenantID, payload.Sender.ID, customerCode, agents.TierPublic, matchedGroup.ID)
			if err != nil {
				// The order lookup only enriches a handover: without it the
				// request still goes to staff as a plain handover.
				log.Printf("[handover-order] read the OA ERP grant: %v", err)
				return orderactions.ZaloHandoverOutcome{}
			}
			permissions.CustomerCodes = customerCodes
			permissions.ChannelID = matchedChannel.ID
			permissions.ZaloGroupID = matchedGroup.ZaloGroupID
			permissions.GroupChat = matchedGroup.ZaloGroupID != ""
			if permissions.GroupChat {
				engine.LimitZaloGroupResources(&permissions)
			}
			permissions.TurnID = turnID
			// The signed plan is authoritative for both lookup_order and
			// draft_order_update. The action helper can read candidates without
			// silently granting a write tool the selected agent does not own.
			resolvedPlan.Sign(&permissions)
			if allowed, _, _ := permissions.IsResourceAllowed("orders"); !allowed ||
				!permissions.ToolAllowed(agents.ToolLookupOrder) {
				return orderactions.ZaloHandoverOutcome{}
			}
			permissionToken, err := engine.SignPermissionToken(permissions, cfg.EncryptionKey)
			if err != nil {
				log.Printf("[handover-order] sign OA permission: %v", err)
				return orderactions.ZaloHandoverOutcome{}
			}
			agentToken := erpAgentTokenFor(matchedChannel.TenantID, agents.TierPublic)
			if agentToken == "" {
				return orderactions.ZaloHandoverOutcome{}
			}
			return handleHandoverOrder(actionCtx, matchedChannel.TenantID, agentToken, permissionToken,
				text, handoverActionSentAt)
		}
		finishHandoverOrderAction := func(actionCtx context.Context, outcome orderactions.ZaloHandoverOutcome) (bool, error) {
			if !outcome.Handled {
				return false, nil
			}
			if outcome.OrderDraft {
				log.Printf("[handover-order] OA order draft prepared for turn %s", turnID)
			}
			if strings.TrimSpace(outcome.Reply) == "" {
				return true, nil
			}
			return true, sendChatReply(actionCtx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, outcome.Reply)
		}

		handleExistingWork := func(history string) (bool, error) {
			if !liveHandoverEligible || strings.TrimSpace(userText) == "" ||
				intake.Is(userText, meta.SessionKeyword) || intake.Is(userText, meta.SessionEndKeyword) ||
				zaloTurnHasInteractiveState(ctx, workKey, userText) {
				return false, nil
			}
			thread := zaloOAHandoverScope(*matchedChannel, matchedGroup.ZaloGroupID, payload.Sender.ID, turnID, "")
			target, err := engine.VerifiedInternalWorkTarget(ctx, engine.InternalWorkTurn{
				TenantID: thread.TenantID, ChannelID: thread.ChannelID, ThreadType: thread.ThreadType, ThreadID: thread.ThreadID,
				MessageIDs: zaloOAWorkMessageIDs(payload), LinkEvidence: zaloOACaseEvidence(payload),
			})
			if err != nil || target.ID == "" {
				return false, err
			}
			work := prepareZaloOAHandoverWork(ctx, thread, userText, history, "", false)
			if !work.Matched || work.Ref != target.WorkRef {
				return false, nil
			}
			outcome := runHandoverOrderAction(ctx, userText, nil)
			if handled, err := finishHandoverOrderAction(ctx, outcome); handled || err != nil {
				return handled, err
			}
			work.Context.StaffAction = joinHandoverEvidence(work.Context.StaffAction, outcome.StaffEvidence)
			saved := trackInternalWork(work.Ref, userText, history, work.Context.StaffAction, zaloOAInternalWorkOptions{})
			if trackedResult.Event.Kind != "followup" {
				// A temporary match cannot suppress the ordinary route. If
				// CRM opened a fresh item, route it without the old draft.
				if trackedResult.Event.Kind == "opened" && !engine.ParseInternalWorkAlertSettings(matchedChannel.Metadata).Enabled {
					notifyWorkEvent(trackedResult)
				}
				return false, trackWorkErr
			}
			attachmentNotice := casework.AttachmentNotice(saved, workAttachments)
			reply := work.CustomerReply
			if work.NeedsAlert {
				confirmed, hasDestination := deliverHandoverWork(&work, newHandoverAlert(userText, ""), saved, work.Route, attachmentNotice)
				work.Complete(ctx, confirmed)
				if reply != "" {
					reply = workReply(&work, confirmed, hasDestination, work.Route)
				}
			} else if attachmentNotice != "" {
				deliverHandoverWork(&work, newHandoverAlert(userText, ""), saved, work.Route, attachmentNotice)
			}
			if reply = customercases.StripRefs(reply); reply != "" {
				return true, sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply)
			}
			return true, nil
		}

		// A candidate selection is a protocol command, not conversational text.
		// Consume it before session buffering and intent classification, using a
		// fresh permission grant bound to this exact OA chat and sender.
		if orderactions.IsZaloHandoverOrderChoice(userText) {
			outcome := runHandoverOrderAction(ctx, userText, nil)
			if handled, err := finishHandoverOrderAction(ctx, outcome); handled || err != nil {
				return err
			}
			if strings.TrimSpace(outcome.StaffEvidence) != "" {
				staffHandoverEligible = staffHandoverEligible || zaloOAStaffHandoverEligible(payload.SignatureVerified,
					isWhitelisted, matchedGroup.ZaloGroupID, hasGroup && matchedGroup.ChannelID == matchedChannel.ID)
				work := prepareZaloOAHandoverWork(ctx, zaloOAHandoverScope(*matchedChannel, matchedGroup.ZaloGroupID,
					payload.Sender.ID, turnID, "normal"), userText, "", outcome.StaffEvidence, true)
				work.Context.StaffAction = joinHandoverEvidence(work.Context.StaffAction, outcome.StaffEvidence)
				saved := trackInternalWork(work.Ref, userText, "", work.Context.StaffAction, zaloOAInternalWorkOptions{
					handover: true, requireWork: staffHandoverEligible, suppressAlert: staffHandoverEligible,
				})
				if staffHandoverEligible && (saved.ID == "" || saved.WorkRef == "") {
					return fmt.Errorf("could not save staff order selection handover for Zalo OA turn %s: %v", turnID, trackWorkErr)
				}
				attachmentNotice := casework.AttachmentNotice(saved, workAttachments)
				confirmed, hasDestination := deliverHandoverWork(&work, newHandoverAlert(userText, ""), saved, "normal", attachmentNotice)
				work.Complete(ctx, confirmed)
				if reply := workReply(&work, confirmed, hasDestination, "normal"); strings.TrimSpace(reply) != "" {
					return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply)
				}
				return nil
			}
		}

		// Check session: the turn before this one may have closed or replaced it.
		activeSessionID, err := session.hold(ctx, collectedIn)
		if err != nil {
			return err
		}
		// A delayed collected turn belongs to the exact session in which its
		// source bubbles arrived. Never reopen a closed session or carry it into
		// a newer session after an explicit end/timeout.
		if payload.CollectedTurn && payload.CollectedSessionID != activeSessionID {
			log.Printf("[zalo-turn] dropping collected turn for stale session %s (current %s)", payload.CollectedSessionID, activeSessionID)
			return nil
		}
		complaintReply := ""
		if payload.CollectedTurn && payload.ComplaintReply != "" {
			// Staff who have answered the complaint by hand say what comes next,
			// whatever the customer wrote after that.
			complaint := payload
			complaint.Timestamp, complaint.Message.Text = payload.ComplaintAt, ""
			if !zaloColleague(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, meta, complaint).Answered() {
				complaintReply = payload.ComplaintReply
			}
			if complaintReply != "" && firstZaloComplaintReply(ctx, turnID) {
				memTurn := chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
					payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes, false)
				if err := sendChatReply(chatmemory.WithTurn(ctx, memTurn), adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, complaintReply); err != nil {
					log.Printf("[worker] failed to send complaint acknowledgement: %v", err)
					db.RedisClient.Del(ctx, zaloComplaintToldKey(turnID))
					complaintReply = "" // the agent must not think it was told
				}
			}
			if payload.OnlyComplaints {
				return nil
			}
		}
		// A merged turn of the sender's own session is their verified inbox too.
		// Each bubble already left its files and tags with Đồng nghiệp, so the
		// action gets none here and only reports whether it serves them.
		if handleDongNghiep != nil && isWhitelisted && resolvedGroup == nil &&
			verifiedCollectedZaloOAInbox(payload, *matchedChannel, zaloCreds, activeSessionID) {
			staffUser, err := exactZaloOAStaffUser(ctx, *matchedChannel, payload.Sender.ID)
			if err != nil {
				return fmt.Errorf("verify collected Zalo OA inbox staff: %w", err)
			}
			verifiedInboxStaffUser = staffUser
			if staffUser != "" {
				if dongNghiepStaffTurn, err = handleDongNghiep(ctx, ZaloOAInboxTurn{
					TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, AccountExternalID: matchedChannel.ExternalID,
					SenderID: payload.Sender.ID,
				}); err != nil {
					return fmt.Errorf("check Zalo OA Đồng nghiệp turn: %w", err)
				}
			}
		}
		// The emails to customers a verified staff member has written here.
		var customerEmails CustomerEmailChat
		if verifiedInboxStaffUser != "" && matchedGroup.ZaloGroupID == "" {
			customerEmails = CustomerEmailChat{TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, SenderID: payload.Sender.ID}
		}
		videoContextAdded := false
		appendVideoContext := func() error {
			if videoContextAdded || !payload.SignatureVerified {
				return nil
			}
			urls := videoURLs(payload.Message.Attachments)
			if len(urls) == 0 {
				return nil
			}
			videos := readInboundVideos(ctx, matchedChannel.TenantID, matchedChannel.ID, urls, messageText, isWhitelisted)
			if lockToken != "" {
				if held, err := engine.ExtendSessionLock(ctx, lockKey, lockToken); !held {
					return fmt.Errorf("session lock not renewed after reading videos (sender=%s): %v", payload.Sender.ID, err)
				}
			}
			if text := videosText(videos, isWhitelisted); text != "" {
				if userText == "" {
					userText = text
				} else {
					userText += "\n" + text
				}
			}
			videoContextAdded = true
			return nil
		}
		// A signed clip-only message has no text with which the closed-session
		// work matcher could identify or create internal work. Read it before the
		// session decision, while preserving normal keyword routing for messages
		// that already contain text. Even a failed read adds a bounded fallback,
		// so the exact original clip remains eligible as work evidence.
		if activeSessionID == "" && userText == "" && payload.SignatureVerified && (isCustomer || isWhitelisted) {
			if err := appendVideoContext(); err != nil {
				return err
			}
		}
		archiveClosedTurn := func() {
			if matchedGroup.ZaloGroupID != "" {
				recordGroupLineOutsideSession(ctx, matchedChannel.TenantID, matchedChannel.ID, payload, matchedGroup.ZaloGroupID,
					matchedGroup.Name, messageText, memSenderName, isWhitelisted)
			} else if isCustomer || isWhitelisted {
				archiveZaloOADirectInboundLine(ctx, *matchedChannel, zaloCreds, payload, memSenderName)
			}
		}
		if isCustomer && !isWhitelisted && (matchedGroup.ZaloGroupID == "" || (groupMember && matchedGroup.ChannelID == matchedChannel.ID)) &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) {
			chat := orderactions.PaymentReportChat{
				TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, WorkKey: workKey,
				SenderID: payload.Sender.ID, GroupID: matchedGroup.ZaloGroupID, CRMGroupID: matchedGroup.ID, CustomerCodes: customerCodes,
			}
			if reply, handled := readOAOrderPaymentReport(ctx, chat, payload, customerCode, cfg.EncryptionKey); handled {
				if reply == "" {
					// The sender no longer speaks for the group's customer.
					return nil
				}
				if activeSessionID == "" {
					archiveClosedTurn()
				} else {
					memTurn := chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
						payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes, false)
					ctx = startChatMemoryTurn(ctx, memTurn, payload, userText, memSenderName)
				}
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply)
			}
		}
		// Route a defect before quoted-work and generic handoff handling.
		complaintCtx := engine.WithAIUsageScope(ctx, engine.AIUsageScope{
			ChannelID: matchedChannel.ID, SenderExternalID: payload.Sender.ID, SenderName: memSenderName,
			AgentType: "public", GroupID: matchedGroup.ZaloGroupID,
		})
		isDefect := false
		if (matchedGroup.ZaloGroupID == "" || customercases.EnabledFor(matchedChannel.Metadata)) &&
			payload.SignatureVerified && isCustomer && !isWhitelisted && strings.TrimSpace(userText) != "" &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) {
			var defectErr error
			isDefect, defectErr = customercases.IsZaloProductDefectInContext(complaintCtx, matchedChannel.TenantID, turnID, userText,
				customercases.ArchivedChatText(ctx, photoChat))
			if defectErr != nil {
				return fmt.Errorf("classify a Zalo defect turn: %w", defectErr)
			}
		}
		// In a 1:1 chat where a staff member has just written by hand, the turn
		// waits for them, also one that quotes a message. A complaint is recorded
		// at once: only what the customer is told waits.
		colleague := zaloColleague(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, meta, payload).Yield()
		if colleague == intake.Leave && isWhitelisted {
			colleague = intake.Speak // what staff write to the bot may be work they give it
		}
		if isDefect {
			// A complaint that opens the chat by itself, with the keyword before
			// it, opens it here: the customer hears that it was recorded and can
			// go on.
			if activeSessionID == "" && matchedGroup.ZaloGroupID == "" &&
				intake.Decide(intake.Turn{Text: userText}, meta.sessionRules(false)).Action == intake.Answer {
				sessionID, _, err := openZaloSession(ctx, sessionKey, workKey, "", sessionTTL)
				if err != nil {
					return err
				}
				activeSessionID = sessionID
				if _, err := session.hold(ctx, activeSessionID); err != nil {
					return err
				}
			}
			report := customercases.Report{
				TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID,
				SubjectType: "user", SubjectID: payload.Sender.ID, ZaloUserID: payload.Sender.ID,
				ReporterName: customerRec.Name, CustomerName: customerName, CustomerCode: customerCode,
				TurnID: turnID, SessionID: activeSessionID, Detail: userText,
				Mentions:     nativeMentions,
				LinkEvidence: zaloOACaseEvidence(payload),
			}
			if groupEvent {
				serving := func(ctx context.Context) (bool, error) {
					_, ok, err := engine.CurrentZaloGroupChannel(ctx, *matchedChannel, matchedGroup.ZaloGroupID)
					return ok, err
				}
				err := report.FileUnderGroup(ctx, groupAccess, matchedGroup.ZaloGroupID, serving)
				if errors.Is(err, customercases.ErrGroupScopeChanged) {
					return nil
				}
				if err != nil {
					return fmt.Errorf("file a group defect under its CRM group: %w", err)
				}
			}
			casePhotos := customercases.ReportPhotos(complaintCtx, report, customercases.ArchivedChatText(ctx, photoChat),
				customercases.ArchivedPhotoCandidates(ctx, photoChat, payload.Sender.ID, turnID))
			report.Images = customercases.ComplaintPhotoImages(casePhotos)
			if groupEvent {
				// A database error retries the turn; only a group the bot
				// no longer serves, or a changed access, drops the report.
				latest, ok, err := engine.CurrentZaloGroupChannel(ctx, *matchedChannel, matchedGroup.ZaloGroupID)
				if err != nil {
					return fmt.Errorf("recheck the group before a defect report: %w", err)
				}
				if !ok {
					return nil
				}
				allowed, err := ZaloGroupDefectAllowed(ctx, cfg, latest, userText)
				if err != nil {
					return err
				}
				if !allowed {
					return nil
				}
				current, err := engine.ResolveZaloGroupAccess(ctx, latest, matchedGroup.ZaloGroupID, payload.Sender.ID)
				if err != nil {
					return fmt.Errorf("recheck the sender's group access before a defect report: %w", err)
				}
				if !groupAccess.Matches(current) {
					return nil
				}
			}
			complaint, err := customercases.RecordZaloProductDefect(complaintCtx, report)
			if errors.Is(err, customercases.ErrGroupScopeChanged) {
				// The sender's group access changed while the models ran.
				return nil
			}
			if err != nil {
				return err
			}
			customercases.FinishComplaintPhotos(ctx, photoChat, turnID, "zalo_oa", casePhotos, complaint.Case)
			if !payload.CollectedTurn {
				if activeSessionID == "" {
					archiveClosedTurn()
				} else {
					memTurn := chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
						payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes, false)
					ctx = startChatMemoryTurn(ctx, memTurn, payload, userText, memSenderName)
				}
			}
			sent := complaint.DeliveryStatus == "sent"
			// Staff who have answered the customer by hand say what comes next.
			if activeSessionID != "" && !zaloColleague(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, meta, payload).Answered() {
				reply := "Dạ, em đã ghi nhận vấn đề anh/chị báo ạ."
				if sent {
					reply += " Em đã chuyển thông tin cho nhân viên phụ trách ạ."
				}
				if matchedGroup.ZaloGroupID == "" && isCustomer && !complaint.Case.Private && complaint.Case.ReceiptCode != nil {
					reply += " Mã tiếp nhận #" + *complaint.Case.ReceiptCode + "."
				}
				if colleague == intake.Wait || colleague == intake.Now {
					held := payload
					held.ComplaintReply = reply
					collected, err := collectZaloTextTurn(ctx, asynqClient, held, matchedChannel.TenantID, matchedChannel.ID, matchedGroup.ZaloGroupID, activeSessionID,
						func() time.Duration { return conversationturn.ContinuationWait }, func() bool { return colleague == intake.Now })
					if err != nil {
						return fmt.Errorf("hold back a complaint acknowledgement: %w", err)
					}
					if collected {
						return nil
					}
				}
				if err := sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply); err != nil {
					log.Printf("[worker] failed to send complaint acknowledgement: %v", err)
				}
			}
			return nil
		}
		// A native reply to the message that opened or updated durable work is
		// tied directly to that work, even after the live six-hour handover cache
		// has expired. Interactive replies and explicit bot/session commands keep
		// their specialized handling below. Collected turns retain their session
		// fence above, so a delayed flush cannot update work from a stale session.
		//
		// Staff talking in the group rather than to the bot are recorded too,
		// but in silence: a note a colleague wrote in the open raises no alert.
		staffGroupReply := groupMember && zaloOAStaffTalksToGroup(ctx, payload, meta, sessionKey, matchedGroup.ZaloGroupID, userText,
			isWhitelisted, botAccountMentioned, activeSessionID != "" || groupAssistant, staffGated)
		durableReply := (liveHandoverEligible || staffGroupReply) && !explicitCustomerStaffRequest && len(payload.ResolvedReplies) > 0 && !(botAccountMentioned && userText == "") &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) &&
			!zaloTurnHasInteractiveState(ctx, workKey, userText)
		if durableReply {
			// A reply to the chat's order draft is not durable work. Whether
			// there is one is unknown on a database error: retry the turn.
			orderReply, err := isPendingZaloOrderReply(ctx, matchedChannel.TenantID, workKey, matchedGroup.ZaloGroupID, payload, activeSessionID != "")
			if err != nil {
				return err
			}
			durableReply = !orderReply
		}
		if durableReply {
			matched, outcomes, err := recordZaloOADurableReplyWork(ctx, *matchedChannel, matchedGroup.ZaloGroupID, memSenderName, isWhitelisted,
				payload, nativeMentions, workAttachments, func() string {
					if matchedGroup.ZaloGroupID == "" {
						return ""
					}
					return renderGroupLines(recentGroupLines(ctx, sessionKey))
				})
			for _, outcome := range outcomes {
				if staffGroupReply && outcome.Event.Kind == "followup" {
					continue
				}
				notifyWorkEvent(outcome)
			}
			if err != nil {
				return err
			}
			// A quote that said nothing about the work stays an ordinary line.
			if matched && (!staffGroupReply || len(outcomes) > 0) {
				// Real source bubbles in a collected turn were archived before
				// collection. Keep an immediate reply in the same transcript path
				// it would have taken without the durable-work shortcut.
				if !payload.CollectedTurn {
					if activeSessionID != "" && !staffGroupReply {
						startChatMemoryTurn(ctx, chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
							payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes,
							isWhitelisted), payload, userText, memSenderName)
					} else {
						recordGroupLineOutsideSession(ctx, matchedChannel.TenantID, matchedChannel.ID, payload, matchedGroup.ZaloGroupID,
							matchedGroup.Name, messageText, memSenderName, isWhitelisted)
					}
				}
				return nil
			}
		}
		// Staff replying to what the bot told them about a work, session or
		// not. Đồng nghiệp, where it serves them, answers with the work at hand;
		// elsewhere the reply is noted on the work.
		var quotedWorks []engine.QuotedWork
		if isWhitelisted && matchedGroup.ZaloGroupID == "" && payload.SignatureVerified && !payload.CollectedTurn && payload.Message.QuoteMsgID != "" &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) {
			messageID := firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID)
			workReply := casework.AlertReply{
				TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, SenderID: payload.Sender.ID,
				QuotedID: payload.Message.QuoteMsgID, TurnID: messageID,
				Text: payload.Message.Text, Attachments: workAttachments, At: webhookTime(payload.Timestamp),
			}
			if dongNghiepStaffTurn {
				quoted, err := engine.ReadQuotedWork(ctx, workReply, verifiedInboxStaffUser)
				if err != nil {
					return err
				}
				if quoted != nil {
					quotedWorks = append(quotedWorks, *quoted)
				}
			}
			var reply string
			var handled bool
			if len(quotedWorks) == 0 {
				var err error
				if reply, handled, err = engine.AnswerInternalWorkAlert(ctx, workReply, activeSessionID != ""); err != nil {
					return err
				}
			}
			if handled {
				if activeSessionID == "" {
					archiveClosedTurn()
				} else {
					memTurn := chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
						payload.Sender.ID, "", "", memSenderName, memCode, memCodes, true)
					payload.Message.MsgID = messageID
					ctx = startChatMemoryTurn(ctx, memTurn, payload, userText, memSenderName)
				}
				engine.DeliverOAInternalWorkAlertAnswer(ctx, *matchedChannel, payload.Sender.ID, messageID, func() error {
					if err := adapter.SendMessage(ctx, payload.Sender.ID, reply); err != nil {
						log.Printf("[internal-work-alert] ack to %s not confirmed: %v", payload.Sender.ID, err)
						return err
					}
					return nil
				})
				return nil
			}
		}
		describeZaloOAReplyMedia(ctx, matchedChannel.TenantID, matchedChannel.ID, &payload, isWhitelisted && !groupEvent)
		replyContext = zaloOAReplyContext(payload)
		if lockToken != "" && len(payload.ResolvedReplyMedia) > 0 {
			if held, err := engine.ExtendSessionLock(ctx, lockKey, lockToken); !held {
				return fmt.Errorf("session lock not renewed after reading quoted media (sender=%s): %v", payload.Sender.ID, err)
			}
		}

		// The person in charge of a sales mission answering the bot's
		// question (Bộ điều phối bán hàng › kênh liên lạc): the answer is an
		// instruction for the bot, not a chat with it, session or not.
		if isWhitelisted && matchedGroup.ZaloGroupID == "" && whitelistRec.UserID != "" && payload.SignatureVerified && len(quotedWorks) == 0 {
			if reply := salesmissions.HandleManagerReply(ctx, matchedChannel.TenantID, whitelistRec.UserID, userText,
				salesmissions.Chat{ChannelID: matchedChannel.ID, SenderID: payload.Sender.ID}); reply.Handled {
				if activeSessionID == "" {
					archiveClosedTurn()
				}
				if reply.Ack != "" {
					if err := adapter.SendMessage(ctx, payload.Sender.ID, reply.Ack); err != nil {
						log.Printf("[sales-missions] ack to %s not sent: %v", payload.Sender.ID, err)
					}
				}
				reply.FollowUp(ctx)
				return nil
			}
		}
		saysGoodbye := intake.Is(userText, meta.SessionEndKeyword)
		if saysGoodbye && isWhitelisted && matchedGroup.ZaloGroupID == "" {
			agenttask.EndChat(ctx, zaloOAAssistants(ctx, payload, *matchedChannel, zaloCreds, activeSessionID, verifiedInboxStaffUser))
		}
		if activeSessionID == "" {
			// A delivered draft has its own expiry, independent of the
			// conversational session. The signed reply can settle it without
			// reopening the bot or giving the sender access to other tools.
			if (isCustomer || isWhitelisted) && len(quotedWorks) == 0 && orderactions.ParseShortReply(messageText) != orderactions.ReplyNone &&
				!intake.Is(userText, meta.SessionEndKeyword) {
				// An error before the draft was read (handled false) retries the turn.
				if handled, err := handleOrderDraftReply(ctx, cfg, adapter, matchedChannel.TenantID, workKey, matchedGroup.ZaloGroupID, payload, *matchedChannel, groupAccess, mayConfirmHandoverNote, mayConfirmOrderApproval); handled || err != nil {
					if err == nil {
						customerEmails.ShowLeft(ctx, turnID, func(text string) error { return adapter.SendTextMessage(ctx, payload.Sender.ID, text) })
					}
					return err
				}
			}
			inGroup := matchedGroup.ZaloGroupID != ""
			decision := intake.Decide(intake.Turn{
				Group: inGroup, Text: userText, Engaged: groupAssistant,
				Addressed: zaloGroupCallsBot(meta, userText, botAccountMentioned, staffGated),
				Reopen: func() bool {
					// A customer in a sales negotiation replies to the bot's offer
					// or follow-up without saying the opening keyword.
					if isCustomer && payload.SignatureVerified && salesmissions.Negotiating(ctx, matchedChannel.TenantID, customerCodes) {
						return true
					}
					// So does a staff member who replies to a message about their
					// work, one whose assistant wrote to them here, who was asked to
					// approve an email to a customer, or who was shown a note draft.
					return len(quotedWorks) > 0 || (isWhitelisted && !saysGoodbye &&
						(customerEmails.Asked(ctx) ||
							agenttask.WroteHere(ctx, zaloOAAssistants(ctx, payload, *matchedChannel, zaloCreds, "", verifiedInboxStaffUser), sessionTTL) ||
							answersZaloOANoteDraft(ctx, payload, *matchedChannel, zaloCreds, "", verifiedInboxStaffUser)))
				},
			}, meta.sessionRules(isWhitelisted))
			closed := decision.Action == intake.Silent
			// A normal handoff closes the bot session. A verified customer can
			// still add a size, condition or packing detail without calling the bot
			// again. Handle only an evidence-backed update to existing handoff work
			// here; do not reopen the general AI session or expose protected tools.
			if closed && liveHandoverEligible && !explicitCustomerStaffRequest {
				if err := appendVideoContext(); err != nil {
					return err
				}
				var history string
				if inGroup {
					history = renderGroupLines(recentGroupLines(ctx, sessionKey))
				}
				if handled, err := handleExistingWork(history + replyContext); handled || err != nil {
					if handled && err == nil {
						archiveClosedTurn()
					}
					return err
				}
			}
			if closed {
				if !explicitCustomerStaffRequest && !intake.Is(userText, meta.SessionEndKeyword) && !zaloTurnHasInteractiveState(ctx, workKey, userText) {
					trackInternalWork("", userText, renderGroupLines(recentGroupLines(ctx, sessionKey)), "", zaloOAInternalWorkOptions{evaluateNew: groupMessageEvent})
				}
				archiveClosedTurn()
				log.Printf("[zalo-drop] reason=%s sender=%s key=%s", decision.Reason, payload.Sender.ID, sessionKey)
				return nil
			}
			sessionID, opened, err := openZaloSession(ctx, sessionKey, workKey, matchedGroup.ZaloGroupID, sessionTTL)
			if err != nil {
				return err
			}
			activeSessionID = sessionID
			if _, err := session.hold(ctx, activeSessionID); err != nil {
				return err
			}
			if opened {
				log.Printf("[intake] session %s opened for key %s: %s", activeSessionID, sessionKey, decision.Reason)
			}
			if opened && decision.Action == intake.Welcome {
				// Record the trigger message; the welcome sent with this ctx
				// lands in the same chat-memory session.
				ctx = startChatMemoryTurn(ctx, chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
					payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes,
					isWhitelisted), payload, userText, memSenderName)
				// Send welcome message
				var sendErr error
				if matchedGroup.ZaloGroupID != "" {
					sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, meta.SessionWelcomeMessage)
				} else {
					sendErr = adapter.SendMessage(ctx, payload.Sender.ID, meta.SessionWelcomeMessage)
				}
				if sendErr != nil {
					log.Printf("[worker] failed to send welcome message: %v", sendErr)
				}
				if staffGated {
					markStaffEngaged(ctx, sessionKey, payload.Sender.ID)
				}
				return nil
			}
			// Any other start answers this same turn.
		}

		// Images: the tenant's AI model reads what the customer sent, and the
		// rest of the turn (classifier, bot, chat memory) sees it as text.
		memTurn := chatMemoryTurn(matchedChannel.TenantID, matchedChannel.ID, activeSessionID,
			payload.Sender.ID, matchedGroup.ZaloGroupID, matchedGroup.Name, memSenderName, memCode, memCodes,
			isWhitelisted)
		chooseCollectionWait := func() time.Duration {
			if colleague == intake.Wait {
				return conversationturn.ContinuationWait
			}
			if !publicChat {
				return conversationturn.Wait(payload.Message.Text, false)
			}
			collectionCtx := engine.WithAIUsageScope(ctx, engine.AIUsageScope{
				ChannelID: matchedChannel.ID, SenderExternalID: payload.Sender.ID, SenderName: memSenderName,
				AgentType: "public", GroupID: matchedGroup.ID,
			})
			return zaloOACollectionWait(collectionCtx, matchedChannel.TenantID, activeSessionID, matchedGroup.ZaloGroupID, payload)
		}
		endsTurn := func() bool {
			return colleague == intake.Now || !publicChat && savesZaloOANoteNow(ctx, payload, *matchedChannel, zaloCreds, activeSessionID, verifiedInboxStaffUser)
		}
		canCollect := !payload.CollectedTurn && len(quotedWorks) == 0 && !explicitCustomerStaffRequest && !videoContextAdded && !botAccountMentioned && !(matchedGroup.ZaloGroupID != "" && isWhitelisted) &&
			(len(payload.ResolvedReplies) == 0 || colleague == intake.Wait || colleague == intake.Now) &&
			!intake.Is(userText, meta.SessionKeyword) && !intake.Is(userText, meta.SessionEndKeyword) &&
			!zaloTurnHasInteractiveState(ctx, workKey, userText)
		if len(workAttachments) > 0 && canCollect {
			collected, err := collectZaloTextTurn(ctx, asynqClient, payload, matchedChannel.TenantID, matchedChannel.ID, matchedGroup.ZaloGroupID, activeSessionID, chooseCollectionWait, endsTurn)
			if err != nil {
				return fmt.Errorf("collect Zalo OA media turn: %w", err)
			}
			if collected {
				var originals []inboundImage
				for _, original := range imageURLs(payload.Message.Attachments) {
					originals = append(originals, inboundImage{URL: original})
				}
				startChatMemoryTurn(ctx, memTurn, payload, userText, memSenderName, imageAttachments(originals)...)
				return nil
			}
		}

		var images []inboundImage
		if urls := imageURLs(payload.Message.Attachments); len(urls) > 0 {
			var archive func(context.Context, string, ai.ImageInput) (string, error)
			if payload.SignatureVerified && chatmemory.Enabled() {
				turnID := complaintTurnID(matchedChannel.ID, payload)
				archive = func(ctx context.Context, sourceURL string, img ai.ImageInput) (string, error) {
					return customercases.StageImage(ctx, matchedChannel.TenantID, matchedChannel.ID,
						payload.Sender.ID, turnID, sourceURL, img.MediaType, img.Data)
				}
			}
			images = readInboundImages(ctx, matchedChannel.TenantID, matchedChannel.ID, urls, strings.TrimSpace(payload.Message.Text), isWhitelisted, archive)
			// Reading images can take up to imageReadTimeout of the lock's
			// lease; renew it so the classifier and Langflow call that follow
			// still finish under the lock.
			if lockToken != "" {
				if held, err := engine.ExtendSessionLock(ctx, lockKey, lockToken); !held {
					// Nothing is recorded yet: retry the whole message later
					// rather than run without the lock.
					return fmt.Errorf("session lock not renewed after reading images (sender=%s): %v", payload.Sender.ID, err)
				}
			}
			if text := imagesText(images, isWhitelisted); text != "" {
				if userText == "" {
					userText = text
				} else {
					userText += "\n" + text
				}
			}
		}
		if err := appendVideoContext(); err != nil {
			return err
		}

		// Record this message in the session's chat memory (MySQL). Replies
		// sent with ctx from here on, including the goodbye, are recorded too.
		if payload.CollectedTurn {
			ctx = chatmemory.WithTurn(ctx, memTurn)
		} else {
			ctx = startChatMemoryTurn(ctx, memTurn, payload, userText, memSenderName, imageAttachments(images)...)
		}
		if photoTurnClaimed() {
			log.Printf("[zalo-drop] reason=photos_in_complaint sender=%s key=%s", payload.Sender.ID, sessionKey)
			return nil
		}

		// Has session. Check for end word.
		if intake.Is(userText, meta.SessionEndKeyword) {
			teardownSession(ctx, sessionKey, matchedGroup.ZaloGroupID)
			if staffGated {
				clearStaffEngaged(ctx, sessionKey, payload.Sender.ID)
			}
			var err error
			if matchedGroup.ZaloGroupID != "" {
				err = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, meta.SessionGoodbyeMessage)
			} else {
				err = adapter.SendMessage(ctx, payload.Sender.ID, meta.SessionGoodbyeMessage)
			}
			if err != nil {
				log.Printf("[worker] failed to send end session message: %v", err)
			}
			log.Printf("[worker] closed session for key %s", sessionKey)
			return nil
		}

		// A tag with no accompanying question is the account-level equivalent of
		// an opening keyword. Like one, it opens or keeps the session and gets the
		// configured welcome before any draft handling, classifier or model call.
		if botAccountMentioned && userText == "" {
			if err := adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, meta.SessionWelcomeMessage); err != nil {
				log.Printf("[worker] failed to send account-mention welcome: %v", err)
			} else if staffGated {
				markStaffEngaged(ctx, sessionKey, payload.Sender.ID)
			}
			return nil
		}

		// Legacy raw history in Astra, read by the flow's history retriever.
		// Off by default: the flow's own history store already writes each
		// turn, and chat memory keeps the full transcript in MySQL.
		if cfg.AstraRawChatHistoryWrite && !payload.CollectedTurn {
			go func() {
				err := engine.SaveChatMessage(context.Background(), meta.AstraDBAPIEndpoint, meta.AstraDBToken, meta.AstraDBKeyspace, meta.AstraDBCollection, engine.ChatMessage{
					ZaloUserID: payload.Sender.ID,
					SessionID:  activeSessionID,
					Role:       "user",
					Content:    payload.Message.Text,
				}, astraEmbedder)
				if err != nil {
					log.Printf("[worker] failed to save user message to Astra DB: %v", err)
				}
			}()
		}

		// Check the sender's latest bot reply before treating "1"/"2" as
		// legacy order commands or numbered menu choices.
		msgID, sessionID, input := payload.Message.MsgID, activeSessionID, userText
		stockQuantityReply := publicChat && isStockQuantityReply(input)
		history := onceTurns(func() []chatmemory.RecentTurn {
			if matchedGroup.ZaloGroupID != "" {
				if !meta.UnansweredHandoverEnabled && !stockQuantityReply {
					return nil
				}
				return chatmemory.RecentTurnsForSender(ctx, sessionID, msgID, input, payload.Sender.ID, 0)
			}
			return chatmemory.RecentTurns(ctx, sessionID, msgID, input, isWhitelisted, 0)
		})
		stockQuantityFollowup := stockQuantityReply && followsStockQuantityQuestion(history())
		if !stockQuantityFollowup && len(quotedWorks) == 0 {
			handled, err := handleOrderDraftReply(ctx, cfg, adapter, matchedChannel.TenantID, workKey, matchedGroup.ZaloGroupID, payload, *matchedChannel, groupAccess, mayConfirmHandoverNote, mayConfirmOrderApproval)
			if !handled && err != nil {
				// The draft could not be read: nothing was sent, retry the turn.
				return err
			}
			if handled {
				if casualBudgetActive(ctx) {
					engine.ResetCasualStreak(ctx, workKey)
				}
				if err == nil {
					customerEmails.ShowLeft(ctx, turnID, func(text string) error { return adapter.SendTextMessage(ctx, payload.Sender.ID, text) })
				}
				return err
			}
		}

		// Ordinary text often arrives as several consecutive bubbles. Persist
		// each real bubble above, but delay AI processing until the sender has
		// paused. Interactive replies and explicit bot calls remain immediate.
		if len(workAttachments) == 0 && canCollect && !stockQuantityFollowup && !zaloTurnHasInteractiveState(ctx, workKey, userText) {
			collected, err := collectZaloTextTurn(ctx, asynqClient, payload, matchedChannel.TenantID, matchedChannel.ID, matchedGroup.ZaloGroupID, activeSessionID, chooseCollectionWait, endsTurn)
			if err != nil {
				return fmt.Errorf("collect Zalo OA turn: %w", err)
			}
			if collected {
				return nil
			}
		}

		// The channel's team ("Bộ điều phối") picks the agent that answers,
		// with its own prompt, flow and tools.
		// The tier (and with it the data scope) still comes from the sender.
		turnTier := agents.TierPublic
		if isWhitelisted && matchedGroup.ZaloGroupID == "" {
			turnTier = agents.TierPrivate
		}
		agentPlan, planErr := agents.PlanTurn(ctx, matchedChannel.TenantID, matchedChannel.ID, turnTier)
		if planErr != nil {
			log.Printf("[agents] channel %s: cannot resolve answering agent: %v (%s)", matchedChannel.ID, planErr, agentPlan.LogFields())
			if !staffHandoverEligible {
				return nil
			}
		}
		// A verified customer with an open sales mission: the mission's sales
		// agent joins the agents the channel's coordinator picks from, message
		// by message (it answers alone when the channel has no agent for
		// customers).
		if turnTier == agents.TierPublic && payload.SignatureVerified {
			if salesPlan, ok := salesmissions.PlanForCustomer(ctx, matchedChannel.TenantID, customerCodes, matchedGroup.ZaloGroupID != "", agentPlan); ok {
				log.Printf("[sales-missions] channel %s sender %s: sales agent joins (%s)", matchedChannel.ID, payload.Sender.ID, salesPlan.LogFields())
				agentPlan = salesPlan
			}
		}
		if agentPlan.Mode == agents.ModeSilent || colleague == intake.Leave {
			required := staffHandoverEligible && conversationturn.HumanRequested(userText)
			work := trackInternalWork("", userText, renderGroupLines(recentGroupLines(ctx, sessionKey)), "",
				zaloOAInternalWorkOptions{evaluateNew: groupMessageEvent, handover: required, requireWork: required, suppressAlert: staffHandoverEligible})
			if staffHandoverEligible {
				if trackWorkErr != nil && (required || errors.Is(trackWorkErr, engine.ErrInternalWorkPersistence)) {
					return trackWorkErr
				}
				if required && (work.ID == "" || work.WorkRef == "") {
					return fmt.Errorf("could not save required staff handover for Zalo OA turn %s", turnID)
				}
				if work.ID != "" && work.WorkRef != "" {
					handoff := engine.ZaloHandoverWork{NeedsAlert: true}
					notified, _ := deliverHandoverWork(&handoff, newHandoverAlert(userText, ""), work, "unanswered", "")
					return adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, zaloOAStaffWorkReply(work, notified))
				}
			}
			why := agentPlan.LogFields()
			if colleague == intake.Leave {
				why = "staff answered by hand"
			}
			log.Printf("[agents] channel %s sender %s: staying silent (%s)", matchedChannel.ID, payload.Sender.ID, why)
			return nil
		}
		// The agent that answered this chat's last turn keeps it until the
		// coordinator decides otherwise (below, once the intent is known).
		agentPlan.Stick(ctx, workKey)
		if len(quotedWorks) == 0 || !agentPlan.TakeTurn(agents.ToolInternalWorkCommit) {
			customerEmails.Keep(ctx, &agentPlan)
		}
		// AI task calls of this turn (classifiers, coordinator, small talk,
		// lookups) are billed to the channel and sender in the cost logs.
		usageAgentType := "public"
		if turnTier == agents.TierPrivate {
			usageAgentType = "private"
		}
		ctx = engine.WithAIUsageScope(ctx, engine.AIUsageScope{
			ChannelID: matchedChannel.ID, SenderExternalID: payload.Sender.ID, SenderName: whitelistRec.Name,
			AgentType: usageAgentType, GroupID: matchedGroup.ID, AgentKey: agentPlan.AgentKey(),
		})

		// Real-time intent classification for active sessions. Skip it when the
		// previous turn was a backend-pushed prompt awaiting this reply: the
		// answer ("tháng này", "quý 2", "3 ngày", a tapped option) is ordinary
		// short text the classifier could mislabel CASUAL and skip. The marker
		// is single-use, so only this continuation turn bypasses classification.
		// classified keeps the classifier's own label: the open-cart override
		// below routes small talk to the agent as IN_SCOPE, but small talk
		// must still not consume the variant-line lock further down.
		// continuation marks a reply to a question the backend just asked;
		// it stays with the agent that asked.
		var intent, classified string
		continuation := false
		var assistants *engine.AssistantsGrant
		var secondBrain *engine.SecondBrainGrant
		if turnTier == agents.TierPrivate {
			assistants = zaloOAAssistants(ctx, payload, *matchedChannel, zaloCreds, activeSessionID, verifiedInboxStaffUser)
			secondBrain = zaloOASecondBrain(ctx, payload, *matchedChannel, zaloCreds, activeSessionID, verifiedInboxStaffUser)
			noteZaloOATold(ctx, payload, *matchedChannel, secondBrain)
		}
		outboundBatchContext := zaloOABatchContext(ctx, payload, zaloCreds, matchedChannel.ExternalID, matchedGroup.ZaloGroupID, turnTier == agents.TierPrivate)
		turnContext := outboundBatchContext + replyContext
		if liveHandoverEligible && !explicitCustomerStaffRequest {
			var workHistory strings.Builder
			if matchedGroup.ZaloGroupID != "" {
				workHistory.WriteString(renderGroupLines(recentGroupLines(ctx, sessionKey)))
			} else {
				for _, turn := range history() {
					fmt.Fprintf(&workHistory, "%s: %s\n", turn.Speaker, engine.UntrustedText(turn.Text))
				}
			}
			if handled, err := handleExistingWork(workHistory.String() + turnContext); handled || err != nil {
				if groupAssistant {
					rememberGroupLine(ctx, sessionKey, newGroupLine(groupName, groupRole, userText), true, sessionTTL)
				}
				return err
			}
		}
		staffTurnKind := staffTurnUngated
		if staffGated && !botAccountMentioned {
			staffTurnKind = classifyStaffTurn(ctx, meta, matchedChannel.TenantID, sessionKey, workKey, payload.Sender.ID, userText)
		}
		staffHandoverEligible = zaloOAStaffHandoverEligible(payload.SignatureVerified, isWhitelisted,
			matchedGroup.ZaloGroupID, hasGroup && matchedGroup.ChannelID == matchedChannel.ID &&
				(botAccountMentioned || staffTurnKind == staffTurnCalled))
		stockQuantityContinuation := stockQuantityFollowup && agentPlan.Allows("inventory_by_sku")
		// A reply about a work leaves what else waits for an answer alone.
		awaiting := len(quotedWorks) == 0 && engine.TakeAwaitingFollowup(ctx, workKey)
		if explicitCustomerStaffRequest || (staffHandoverEligible && conversationturn.HumanRequested(userText)) {
			intent, classified = "HANDOVER", "HANDOVER"
		} else if len(quotedWorks) > 0 {
			// The agent that keeps the works answers, whatever the words.
			intent, classified, continuation = "IN_SCOPE", "IN_SCOPE", true
		} else if (awaiting && !meta.UnansweredHandoverEnabled) ||
			(staffTurnKind != staffTurnNotForBot && (stockQuantityContinuation || (awaiting && isExpectedLookupFollowup(userText)))) {
			log.Printf("[worker] reply continues a lookup; treating it as IN_SCOPE (bypassing intent classifier)")
			intent, classified = "IN_SCOPE", "IN_SCOPE"
			continuation = true
		} else if dongNghiepStaffTurn && (!payload.CollectedTurn || agentPlan.Allows(agents.ToolInternalWorkCommit)) {
			// Staff talking to Đồng nghiệp: the agent reads the message and
			// decides (assign, report progress, ask) with its tools. While
			// another agent of the team holds the chat, a merged turn is
			// classified and routed like any other.
			intent, classified = "IN_SCOPE", "IN_SCOPE"
		} else if botAccountMentioned || staffTurnKind == staffTurnCalled {
			// The sender explicitly called the bot: answer without asking
			// the classifier, which could read the call as group chatter.
			log.Printf("[group-chatbot] group %s sender %s called the bot", matchedGroup.ZaloGroupID, payload.Sender.ID)
			intent, classified = "IN_SCOPE", "IN_SCOPE"
		} else if staffTurnKind == staffTurnNotForBot {
			// Staff talking to the customer: not for the bot. No classifier
			// call, so no AI cost; the group log below still keeps the line.
			log.Printf("[group-staff] group %s staff %s did not call the bot; staying silent", matchedGroup.ZaloGroupID, payload.Sender.ID)
			intent, classified = "CASUAL", "CASUAL"
		} else if groupAssistant {
			intent = classifyGroupMessage(ctx, matchedChannel.TenantID, workKey, recentGroupLines(ctx, sessionKey), groupName, groupRole, userText, turnContext, meta.UnansweredHandoverEnabled)
			log.Printf("[group-assistant] group %s sender %s: %s", matchedGroup.ZaloGroupID, payload.Sender.ID, intent)
			classified = intent
			if (!meta.UnansweredHandoverEnabled || intent != "OUT_OF_SCOPE") && keepOrderConversation(ctx, matchedChannel.TenantID, workKey, intent) {
				log.Printf("[worker] chat has an open order cart; treating %s reply as IN_SCOPE", intent)
				intent = "IN_SCOPE"
			}
		} else if secondBrain != nil && secondBrain.Answered {
			// LƯU and a code is for the agent, whatever else it reads like.
			intent, classified = "IN_SCOPE", "IN_SCOPE"
		} else {
			senderRule := agentPlan.StaffDriveIntentRule(matchedChannel.TenantID,
				agents.SecondBrainIntentRule(matchedChannel.TenantID, agenttask.AssistantsIntentRule(ctx, matchedChannel.TenantID, assistants), secondBrain))
			if turnTier == agents.TierPrivate {
				senderRule = engine.StaffSenderIntentRule(matchedChannel.TenantID, senderRule)
			}
			var err error
			intent, err = classifyMessageIntent(ctx, matchedChannel.TenantID, userText, history, turnContext, senderRule, meta.UnansweredHandoverEnabled)
			if err != nil {
				log.Printf("[worker] error classifying message intent: %v. Proceeding as IN_SCOPE.", err)
				intent = "IN_SCOPE"
			}
			classified = intent
			if (!meta.UnansweredHandoverEnabled || intent != "OUT_OF_SCOPE") && keepOrderConversation(ctx, matchedChannel.TenantID, workKey, intent) {
				log.Printf("[worker] chat has an open order cart; treating %s reply as IN_SCOPE", intent)
				intent = "IN_SCOPE"
			}
		}
		// A customer the agents are negotiating with: a bare counter-offer
		// ("1tr6 được không", "ok lấy") is part of the deal, not small talk.
		if (intent == "CASUAL" || intent == "OUT_OF_SCOPE") && turnTier == agents.TierPublic && payload.SignatureVerified &&
			salesmissions.Negotiating(ctx, matchedChannel.TenantID, customerCodes) {
			log.Printf("[sales-missions] customer %s has an open mission; treating %s reply as IN_SCOPE", payload.Sender.ID, intent)
			intent = "IN_SCOPE"
		}

		// An email to a customer waits for this person's yes, which may be a
		// bare "ok".
		if (intent == "CASUAL" || intent == "OUT_OF_SCOPE") && customerEmails.Asked(ctx) {
			intent = "IN_SCOPE"
		}

		// Bộ điều phối: with more than one agent for the sender, a model
		// picks the one whose job the message is, leaning towards the agent
		// already in the chat. Small talk (open cart or not) and replies to
		// the backend's own question stay with the current agent at no AI
		// cost.
		// A complaint (HANDOVER) is routed only when complaint cases send it
		// to an agent; otherwise it goes to people whoever holds the chat.
		routeComplaint := !groupAccess.Internal && classified == "HANDOVER" && !explicitCustomerStaffRequest && customercases.EnabledFor(matchedChannel.Metadata) && payload.SignatureVerified
		if agentPlan.NeedsRouting() && !continuation && (classified == "IN_SCOPE" || routeComplaint) {
			from := agentPlan.Selection.Agent.Key
			routeReason := agentPlan.Route(ctx, matchedChannel.TenantID, agentRouterAsk(cfg, matchedChannel.TenantID), intentClassifierInput(history(), userText)+turnContext)
			log.Printf("[agents] channel %s sender %s: coordinator %s -> %s (%s) %s",
				matchedChannel.ID, payload.Sender.ID, from, agentPlan.Selection.Agent.Key, agentPlan.Selection.Reason, routeReason)
		}
		agentPlan.Remember(ctx, workKey, sessionTTL)

		// The prompt this turn starts from: the answering agent's.
		basePrompt := agentPlan.BasePrompt()

		// Complaint cases: a complaint goes to the bot, which records it as a
		// case (complaint_record) and answers the customer itself. The guide
		// rides on the system prompt, so without one the plain handover path
		// stays; an agent without complaint_record leaves complaints to it too.
		// Only a webhook with a verified Zalo signature may write cases:
		// otherwise anyone who knows the URL could file them as any customer.
		complaintCases := !groupAccess.Internal && customercases.EnabledFor(matchedChannel.Metadata) && payload.SignatureVerified &&
			strings.TrimSpace(basePrompt) != "" && agentPlan.UsesRule(engine.PromptComplaintBot)
		// A group's cases belong to the group, whoever writes in it.
		caseSubjectType, caseSubjectID := memTurn.Subject()
		// turnID ties the complaint reports the bot makes in this turn (via
		// the signed token) to this turn. It comes from the Zalo message id,
		// so a retried message is the same turn and does not report twice.
		// An explicit customer request has its own recipient when configured.
		// Keep complaint classification for all other HANDOVER intents so
		// trusted product-defect/case fallback remains unchanged.
		var caseState customercases.ComplaintTurn
		var caseLookupErr error
		complaintHandover := intent == "HANDOVER" && !explicitCustomerStaffRequest
		if complaintCases {
			handover := complaintHandover
			if handover {
				log.Printf("[cases] HANDOVER from %s goes to the bot to record a case", payload.Sender.ID)
				intent = "IN_SCOPE"
			}
			alert := engine.HandoverAlert{
				TenantID:    matchedChannel.TenantID,
				Channel:     *matchedChannel,
				ZaloUserID:  payload.Sender.ID,
				ZaloGroupID: matchedGroup.ZaloGroupID,
				ChatGroup:   matchedGroup.Name,
				Message:     userText,
			}
			if isCustomer {
				alert.CustomerName = customerName
				alert.CustomerCode = customerCode
			}
			if isWhitelisted {
				alert.Staff, alert.CustomerName, alert.CustomerCode = true, whitelistRec.Name, ""
			}
			// This turn's own alert, not deduplicated against the user's
			// earlier handover alerts.
			alert.DedupeKey = "turn:" + turnID
			// Only unrecorded requests may need a general handover. Saved
			// complaints have already exhausted their own notification route.
			defer func() {
				if !handover || staffHandoverEligible || caseState.Recorded || caseLookupErr != nil {
					return
				}
				// A turn that will run again records its case or hands
				// over then: only its last attempt falls back to staff.
				if turnRunsAgain(ctx, taskErr) {
					return
				}
				bg := context.WithoutCancel(ctx)
				if state, err := customercases.LookupComplaintTurn(bg, matchedChannel.TenantID, turnID); err != nil || state.Recorded {
					return
				}
				outcome := runHandoverOrderAction(bg, userText, &agentPlan)
				if handled, err := finishHandoverOrderAction(bg, outcome); handled {
					if err != nil {
						log.Printf("[handover-order] send complaint fallback reply: %v", err)
					}
					return
				}
				alert.StaffAction = joinHandoverEvidence(alert.StaffAction, outcome.StaffEvidence)
				if liveHandoverEligible && len(rawNativeMentions) > 0 {
					deliverTaggedCustomerHandover(bg, alert, "turn:"+turnID)
					return
				}
				if turnTier == agents.TierPrivate && outcome.StaffEvidence == "" && !conversationturn.HumanRequested(userText) {
					// Staff in their own chat are told there what is missing
					// (staffComplaintNeedCode): no colleague has to step in.
					return
				}
				engine.NotifyHandover(bg, adapter, alert, engine.HandoverTracking{
					SourceGroupID: matchedGroup.ZaloGroupID,
				})
			}()
		}

		unansweredEnabled := meta.UnansweredHandoverEnabled && payload.SignatureVerified && !complaintHandover && publicChat
		// A verified customer the bot failed to answer goes to staff: the
		// same destination as unanswered questions.
		aiFailureHandover := engine.AIFailureHandoverEnabled(matchedChannel.Metadata) && payload.SignatureVerified && publicChat
		handoverHistory := intentClassifierInput(history(), userText)
		var replyHistory string
		if matchedGroup.ZaloGroupID != "" {
			handoverHistory = renderGroupLines(recentGroupLines(ctx, sessionKey))
			if groupAssistant && !stockQuantityFollowup {
				replyHistory = handoverHistory
			}
		}
		if matchedGroup.ZaloGroupID == "" || stockQuantityFollowup {
			var recent strings.Builder
			for _, turn := range history() {
				fmt.Fprintf(&recent, "%s: %s\n", turn.Speaker, engine.UntrustedText(turn.Text))
			}
			replyHistory = recent.String()
		}
		handoverHistory += turnContext
		if groupAssistant {
			// Every message joins the group log the classifier reads. Messages
			// that will not reach Langflow as a question are also queued for
			// it, so the next answer knows what the group said meanwhile.
			rememberGroupLine(ctx, sessionKey, newGroupLine(groupName, groupRole, userText), intent != "IN_SCOPE", sessionTTL)
		}

		if intent == "HANDOVER" {
			deliverStaffRequest = explicitCustomerStaffRequest
			outcome := runHandoverOrderAction(ctx, userText, &agentPlan)
			if handled, err := finishHandoverOrderAction(ctx, outcome); handled || err != nil {
				return err
			}
			log.Printf("[worker] message classified as HANDOVER. Closing session and sending handover message.")
			teardownSession(ctx, sessionKey, matchedGroup.ZaloGroupID)
			// Tell staff before promising the customer that staff will call.
			// Without a configured alert group nobody would be told, so the
			// customer gets an honest reply instead of an empty promise.
			alert := newHandoverAlert(userText, "")
			var work engine.ZaloHandoverWork
			if !deliverStaffRequest && (liveHandoverEligible || staffHandoverEligible) {
				work = prepareZaloOAHandoverWork(ctx, zaloOAHandoverScope(*matchedChannel, matchedGroup.ZaloGroupID,
					payload.Sender.ID, turnID, "normal"), userText, handoverHistory, "", true)
			} else {
				work = engine.ZaloHandoverWork{
					Context: engine.DescribeZaloHandover(ctx, matchedChannel.TenantID, userText, handoverHistory),
					Route:   "normal", NeedsAlert: true,
				}
			}
			work.Context.StaffAction = joinHandoverEvidence(work.Context.StaffAction, outcome.StaffEvidence)
			suppressTaggedWorkAlerts = liveHandoverEligible && len(rawNativeMentions) > 0 && !work.Matched
			saved := trackInternalWork(work.Ref, userText, handoverHistory, work.Context.StaffAction, zaloOAInternalWorkOptions{
				handover: true, requireWork: staffHandoverEligible, suppressAlert: staffHandoverEligible || deliverStaffRequest || suppressTaggedWorkAlerts,
			})
			if staffHandoverEligible && (saved.ID == "" || saved.WorkRef == "") {
				if trackWorkErr != nil {
					return trackWorkErr
				}
				return fmt.Errorf("could not save required staff handover for Zalo OA turn %s", turnID)
			}
			attachmentNotice := casework.AttachmentNotice(saved, workAttachments)
			if work.Matched && !work.NeedsAlert && trackedResult.Event.Kind != "opened" {
				if attachmentNotice != "" {
					deliverHandoverWork(&work, alert, saved, "normal", attachmentNotice)
				}
				return nil
			}
			confirmed, hasDestination := deliverHandoverWork(&work, alert, saved, "normal", attachmentNotice)
			work.Complete(ctx, confirmed)
			handoverMsg := workReply(&work, confirmed, hasDestination, "normal")
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, handoverMsg)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, handoverMsg)
			}
			if sendErr != nil && staffHandoverEligible {
				return fmt.Errorf("failed to send staff handover reply to Zalo: %w", sendErr)
			}
			if sendErr != nil {
				log.Printf("[worker] failed to send handover message: %v", sendErr)
			}
			return nil
		}

		// An explicitly tagged employee request can need tracking even when the
		// assistant also replies. The work classifier checks the actual request.
		arrivalAnswered := false
		if !complaintHandover && len(nativeMentions) > 0 {
			defer func() {
				if !arrivalAnswered {
					trackInternalWork("", userText, handoverHistory, "", zaloOAInternalWorkOptions{})
				}
			}()
		}

		if quietGroupCasualTurn(intent, matchedGroup.ZaloGroupID) {
			trackInternalWork("", userText, handoverHistory, "", zaloOAInternalWorkOptions{evaluateNew: true})
			if staffHandoverEligible && errors.Is(trackWorkErr, engine.ErrInternalWorkPersistence) {
				// Staff work retries; others' chatter tracks work best-effort.
				return trackWorkErr
			}
			// In a customer group the owner and staff also talk to each other
			// ("dạ", "ok anh", "chiều giao nhé"). Answering that chatter floods
			// the group, so the bot stays silent and leaves closing to the idle
			// timeout or end keyword.
			log.Printf("[worker] group %s: ignoring small talk from %s without closing the session", matchedGroup.ZaloGroupID, payload.Sender.ID)
			return nil
		}
		// In a 1:1 chat small talk goes to the agent like any other turn. The
		// agent sees the whole conversation, so it can answer "cảm ơn" in a
		// word and treat a short "đúng rồi" as the yes to its own question,
		// which a canned refusal from a classifier that reads one message
		// cannot do. How it answers small talk is up to the system prompt.
		// A long run of small talk is answered more cheaply (casual_budget.go).
		// Only a task's first attempt applies the budget: a retry answers as
		// before this feature, so it can never skew or wipe a newer run.
		// A message with a file goes to the agent, which is told what it says.
		if matchedGroup.ZaloGroupID == "" && turnContext == "" && !zaloOATurnHasFile(payload) && casualBudgetActive(ctx) {
			casual := runCasualBudget(ctx, casualBudgetTurn{
				TenantID: matchedChannel.TenantID, ChannelMetadata: matchedChannel.Metadata, WorkKey: workKey,
				TurnID: casualTurnID(ctx, payload.Message.MsgID), Who: payload.Sender.ID, TimeoutMinutes: meta.SessionTimeout,
				Intent: intent, Recent: history, Message: userText, Staff: isWhitelisted,
				Deadline: func() time.Time { return casualCallDeadline(turnStart, time.Now()) },
			})
			if casual.Called && (casual.Reply.Result.HasUsage || casual.Reply.Result.ReportedCostUSD != nil) {
				casualAgentType := "public"
				if isWhitelisted {
					casualAgentType = "private"
				}
				go logChatbotAIUsage(matchedChannel.TenantID, matchedChannel.ID, payload.Sender.ID, whitelistRec.Name, casualAgentType, "", "", engine.PromptCasualReply, casual.Reply.Result, casual.Reply.Prompt, casual.Reply.Text)
			}
			switch casual.Decision {
			case casualDecisionBusiness:
				// Business from here on, including the variant-line lock.
				intent, classified = "IN_SCOPE", "IN_SCOPE"
			case casualDecisionQuiet:
				return nil
			case casualDecisionSend:
				// The switch may have been turned off while the model wrote.
				if on, err := agents.Enabled(ctx, matchedChannel.TenantID); err != nil || !on {
					return err
				}
				// Always as plain text: never let model output become a
				// Zalo message template.
				if err := adapter.SendTextMessage(ctx, payload.Sender.ID, casual.Reply.Text); err != nil {
					return fmt.Errorf("failed to send small-talk reply to Zalo: %w", err)
				}
				return nil
			}
		}

		if intent == "OUT_OF_SCOPE" && !staffHandoverEligible {
			if canWaitForStaff {
				return enqueueZaloScopeWait(ctx, asynqClient, scopeWait, turnID)
			}
			if err := sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, botOutOfScopeMessage); err != nil {
				return fmt.Errorf("failed to send out-of-scope reply to Zalo: %w", err)
			}
			return nil
		}

		var savedProductRequest models.CustomerCase
		notifyUnansweredHelp := func(question, reason, orderEvidence, productAction string, permissionFollowUp bool) (string, error) {
			alert := newHandoverAlert(question, reason)
			var saved models.CustomerCase
			summaryCtx := ctx
			if permissionFollowUp {
				alert.StaffAction = engine.ZaloERPPermissionHandoverAction
				saved = trackInternalWork("", question, handoverHistory, alert.StaffAction,
					zaloOAInternalWorkOptions{permissionFollowUp: true, requireWork: staffHandoverEligible, suppressAlert: staffHandoverEligible})
				if saved.ID == "" || saved.WorkRef == "" {
					return "", fmt.Errorf("could not save ERP permission handover for Zalo OA turn %s", turnID)
				}
				// The optional summary must leave time to send the saved work to staff.
				if deadline, ok := ctx.Deadline(); ok {
					var cancel context.CancelFunc
					summaryCtx, cancel = context.WithDeadline(ctx, deadline.Add(-4*time.Second))
					defer cancel()
				}
			}
			var work engine.ZaloHandoverWork
			if (liveHandoverEligible || staffHandoverEligible) && !permissionFollowUp {
				work = prepareZaloOAHandoverWork(ctx, zaloOAHandoverScope(*matchedChannel, matchedGroup.ZaloGroupID,
					payload.Sender.ID, turnID, "unanswered"), question, handoverHistory, productAction, true)
			} else {
				work = engine.ZaloHandoverWork{Route: "unanswered", NeedsAlert: true}
				if summaryCtx.Err() == nil {
					work.Context = engine.DescribeZaloHandover(summaryCtx, matchedChannel.TenantID, question, handoverHistory)
				}
			}
			if productAction != "" {
				work.Context.StaffAction = productAction
			}
			work.Context.StaffAction = joinHandoverEvidence(work.Context.StaffAction, orderEvidence)
			if permissionFollowUp && work.Context.StaffAction != "" && work.Context.StaffAction != alert.StaffAction {
				alert.StaffAction += " " + work.Context.StaffAction
			}
			if !permissionFollowUp {
				// A model/lookup handoff is a customer handover. Technical AI
				// alerts and permission refusals still use their own routes.
				suppressTaggedWorkAlerts = liveHandoverEligible && len(rawNativeMentions) > 0 && !work.Matched &&
					(reason == "" || productAction != "")
				requireWork := staffHandoverEligible || (productAction != "" && liveHandoverEligible)
				saved = trackInternalWork(work.Ref, question, handoverHistory, work.Context.StaffAction,
					zaloOAInternalWorkOptions{handover: true, requireWork: requireWork, suppressAlert: staffHandoverEligible || productAction != "" || suppressTaggedWorkAlerts})
				if requireWork && (saved.ID == "" || saved.WorkRef == "") {
					return "", fmt.Errorf("could not save required handover for Zalo OA turn %s: %v", turnID, trackWorkErr)
				}
				if productAction != "" {
					savedProductRequest = saved
				}
			}
			attachmentNotice := casework.AttachmentNotice(saved, workAttachments)
			if work.Matched && !work.NeedsAlert && trackedResult.Event.Kind != "opened" {
				if attachmentNotice != "" {
					deliverHandoverWork(&work, alert, saved, "unanswered", attachmentNotice)
				}
				return "", nil
			}
			confirmed, hasDestination := deliverHandoverWork(&work, alert, saved, "unanswered", attachmentNotice)
			work.Complete(ctx, confirmed)
			return workReply(&work, confirmed, hasDestination, "unanswered"), nil
		}
		handoverQuestion := func() string {
			question := strings.TrimSpace(userText)
			if question == "" {
				return "Tin nhắn có tệp đính kèm."
			}
			return question
		}
		requestPermissionHelp := func() (string, error) {
			reply, err := notifyUnansweredHelp(handoverQuestion(), "ERP từ chối quyền tra cứu.", "", "", true)
			if err != nil {
				return "", err
			}
			if canWaitForStaff {
				return "", enqueueZaloScopeWait(ctx, asynqClient, scopeWait, turnID)
			}
			return reply, nil
		}
		var requiredStaffHandoverErr error
		requestUnansweredHelp := func(reason string, checked *orderactions.ZaloHandoverOutcome) string {
			question := handoverQuestion()
			var outcome orderactions.ZaloHandoverOutcome
			if checked != nil {
				outcome = *checked
			} else {
				outcome = runHandoverOrderAction(ctx, question, &agentPlan)
			}
			if outcome.Handled {
				if outcome.OrderDraft {
					log.Printf("[handover-order] OA order draft prepared for turn %s", turnID)
				}
				return strings.TrimSpace(outcome.Reply)
			}
			reply, err := notifyUnansweredHelp(question, reason, outcome.StaffEvidence, "", false)
			if err != nil && staffHandoverEligible {
				requiredStaffHandoverErr = err
			}
			return reply
		}
		if intent == "OUT_OF_SCOPE" {
			reply, err := notifyUnansweredHelp(userText, botOutOfScopeMessage, "", "", false)
			if err != nil || strings.TrimSpace(reply) == "" {
				return err
			}
			return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply)
		}
		sendStockFailure := func(err error) error {
			reply := stockLookupFailureMessage(err)
			if unansweredEnabled && liveHandoverEligible && errors.Is(err, errNoVisibleStock) {
				var handoffErr error
				reply, handoffErr = notifyUnansweredHelp(handoverQuestion(), "Chưa xác minh được hàng đáp ứng nhu cầu khách.", "", engine.ZaloProductRequestFallback, false)
				if handoffErr != nil {
					return handoffErr
				}
				if matchedGroup.ZaloGroupID == "" {
					reply = engine.ZaloProductRequestReply(reply, savedProductRequest)
				}
			} else if staffHandoverEligible || (unansweredEnabled && errors.Is(err, errNoVisibleStock)) {
				reply = requestUnansweredHelp("", nil)
				if requiredStaffHandoverErr != nil {
					return requiredStaffHandoverErr
				}
			}
			if strings.TrimSpace(reply) == "" {
				return nil
			}
			return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply)
		}

		if staffGated && intent == "IN_SCOPE" {
			// The bot is answering this staff member: their next messages may
			// be replies to it, so the classifier reads them for a while.
			markStaffEngaged(ctx, sessionKey, payload.Sender.ID)
		}

		// Determine which flow to run: private (internal staff) only for a
		// whitelisted sender in a 1:1 chat; public/group flow otherwise.
		flowAgentType := "public"
		if isWhitelisted && matchedGroup.ZaloGroupID == "" {
			flowAgentType = "private"
		}
		flowIDToUse, flowSource := AgentTurnFlow(agentPlan, lfCfg, flowAgentType)
		log.Printf("[worker] routing sender=%s agent=%s code=%s flow=%s (flow_source=%s key_source=%s) %s",
			payload.Sender.ID, flowAgentType, customerCode, flowIDToUse, flowSource, lfCfg.APIKeySource, agentPlan.LogFields())

		// Resolve permission context and sign JWT token
		agentType := "public"
		// Only set agentType to "private" if the user is whitelisted AND we are NOT in a GMF group chat context
		if isWhitelisted && matchedGroup.ZaloGroupID == "" {
			agentType = "private"
		}

		// The answering agent's prompt. Empty leaves the flow's own
		// SYSTEM_PROMPT global in place.
		systemPromptToUse := basePrompt
		// What was said before. Read ahead of the customer's profile, which
		// does not repeat it.
		nativeRuntime, nativeTurn := agentPlan.NativeRuntime()
		var agentHistory []chatmemory.RecentTurn
		memoryCtx := ctx
		if nativeTurn && meta.IntakeHistory.For(isWhitelisted) {
			// A collected turn has an ID of its own: its messages come last.
			chat := chatmemory.OAChat{Turn: memTurn, MessageIDs: append([]string{msgID}, payload.CollectedMsgIDs...)}
			if matchedGroup.ZaloGroupID != "" && groupAccess.GroupUpdatedMillis > 0 {
				chat.Since = time.UnixMilli(groupAccess.GroupUpdatedMillis)
			}
			var since time.Time
			if agentHistory, since = chatmemory.OAHistory(ctx, chat); matchedGroup.ZaloGroupID == "" {
				memoryCtx = chatmemory.WithHistorySince(ctx, since)
			}
			if agentHistory != nil && complaintReply != "" {
				// Told just now, before the rest of the turn is answered.
				agentHistory = append(agentHistory, chatmemory.RecentTurn{Speaker: "Bot", Text: complaintReply})
			}
		}
		systemPromptToUse = appendChatMemoryContext(memoryCtx, cfg, matchedChannel.Metadata, systemPromptToUse, memTurn)
		if canWaitForStaff && !complaintHandover && strings.TrimSpace(systemPromptToUse) != "" {
			systemPromptToUse += "\n\n" + engine.ZaloScopeWaitGuide
		}
		if groupAssistant {
			systemPromptToUse = appendGroupAssistantContext(matchedChannel.TenantID, systemPromptToUse)
		}

		permCtx, err := engine.ResolvePermissionsWithGroup(ctx, matchedChannel.TenantID, payload.Sender.ID, customerCode, agentType, matchedGroup.ID)
		if err != nil {
			return fmt.Errorf("resolve the OA turn's ERP grant: %w", err)
		}
		// Carry the full mã KH set (owners of multiple shops) into the signed token
		// so scope="own" aggregates across shops. CustomerCode remains the primary.
		permCtx.CustomerCodes = customerCodes
		if groupAccess.Internal {
			permCtx.Groups = nil
		} else if groupEvent {
			engine.LimitZaloGroupResources(&permCtx)
		}
		// Pin the exact chat so ERP-side pushed prompts go out through this OA
		// and into this conversation (group or 1:1), and land under workKey.
		permCtx.ChannelID = matchedChannel.ID
		permCtx.ZaloGroupID = matchedGroup.ZaloGroupID
		permCtx.VerifiedZaloOAInbox = verifiedInboxStaffUser != "" && matchedGroup.ZaloGroupID == ""
		if agentType == agents.TierPrivate && isWhitelisted {
			permCtx.WebDealerPromotionOAStaffID = zaloOAPromotionCatalogStaffID(payload, *matchedChannel,
				zaloCreds, matchedGroup.ZaloGroupID, whitelistRec)
		}
		permCtx.GroupChat = groupEvent
		kiotVietRuntime := nativeTurn || (lfCfg.APIURLSource == engine.LangflowSourceTenant && lfCfg.APIKeySource == engine.LangflowSourceTenant)
		if payload.SignatureVerified && agentType == agents.TierPublic && matchedChannel.ChannelType == "zalo_oa" &&
			matchedGroup.ZaloGroupID == "" && isCustomer && customerRec.KiotVietBranchID > 0 &&
			kiotVietRuntime && agentPlan.Allows(agents.ToolReconcileKiotVietInvoices) {
			permCtx.VerifiedZaloCustomerID = customerRec.ID
		}
		permCtx.TurnID = turnID
		if agentPlan.Allows("order_cart_update") {
			permCtx.CartReplyModel = zaloOACartReplyModel(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, messageText, payload)
		}
		if allowed, _ := orderactions.WriteScope(&permCtx, orderactions.ResourceOrderCreate); allowed && agentPlan.Allows("order_cart_checkout") {
			checkoutText := ""
			if payload.SignatureVerified {
				checkoutText = payload.Message.Text
			}
			permCtx.CartTurn = engine.NewCartTurn(ctx, turnID, checkoutText)
		}
		permCtx.Complaints = complaintCases
		if complaintCases && groupEvent {
			// A customer group's complaints file under the CRM group and the
			// primary mã KH this turn was answered for, as on personal Zalo.
			permCtx.ComplaintCRMGroupID, permCtx.ComplaintCustomerCode = groupAccess.CRMGroupID, groupAccess.CustomerCodes[0]
		}
		if complaintCases && len(nativeMentions) <= 20 {
			permCtx.ComplaintMentions = nativeMentions
		}
		if complaintCases {
			if evidence := zaloOACaseEvidence(payload).ForPermissionToken(); len(evidence.Messages) > 0 {
				permCtx.ComplaintEvidence = &evidence
			}
		}
		if unansweredEnabled && intent == "IN_SCOPE" && classified != "OUT_OF_SCOPE" {
			permCtx.UnansweredLookupID = uuid.NewString()
			if liveHandoverEligible {
				permCtx.ERPReadAttemptID = uuid.NewString()
			}
		}
		if staffHandoverEligible && intent == "IN_SCOPE" {
			permCtx.ERPReadAttemptID = uuid.NewString()
		}
		if n, ok := asynq.GetRetryCount(ctx); ok && n > 0 {
			permCtx.Retry = true
		}
		if !groupAccess.Internal && agentPlan.UsesRule(engine.PromptOrderCart) {
			systemPromptToUse = appendOrderCartContext(ctx, matchedChannel.TenantID, workKey, &permCtx, systemPromptToUse)
		}
		if permCtx.VerifiedZaloOAInbox {
			permCtx.InternalWorkTurnID, permCtx.InternalWorkTurnAt = turnID, zaloOATurnStart(payload)
		}
		// A verified staff member's own chat with the bot: the token names
		// them, so the long-term memory (package agentmemory) is theirs.
		if agentType == agents.TierPrivate && isWhitelisted && matchedGroup.ZaloGroupID == "" {
			permCtx.StaffID, permCtx.StaffUserID = whitelistRec.ID, strings.TrimSpace(whitelistRec.UserID)
		}
		permCtx.Assistants, permCtx.SecondBrain = assistants, secondBrain
		// The token names the answering agent: the ERP MCP server then lists
		// and serves only its tools.
		agentPlan.Sign(&permCtx)
		if groupAccess.Internal {
			permCtx.RestrictToKnowledge()
		}
		// The reply rules follow the tools and guides the turn was signed with.
		agentPlan = agentPlan.ForGrant(&permCtx)
		if payload.SignatureVerified && engine.IncomingStockToolAllowed(&permCtx) {
			permCtx.ArrivalAttemptID = uuid.NewString()
		}
		// Đồng nghiệp: a verified staff member chatting with the agent that
		// holds the internal work tools. The guide comes with those tools, never
		// without them: a member's turn that Đồng nghiệp serves (dongNghiepMCPScope).
		if permCtx.VerifiedZaloOAInbox && dongNghiepStaffTurn && agentPlan.Allows(agents.ToolInternalWorkCommit) {
			systemPromptToUse = engine.AppendInternalWorkGuide(systemPromptToUse, matchedChannel.TenantID, whitelistRec.Name, time.Now())
			systemPromptToUse = engine.AppendProposedDueGuide(ctx, systemPromptToUse, matchedChannel.TenantID, matchedChannel.ID)
			systemPromptToUse = engine.AppendQuotedWorkGuide(systemPromptToUse, matchedChannel.TenantID, quotedWorks)
		} else if staff.Known() && staff.UserID == "" && agentPlan.UsesRule(engine.PromptInternalWorkGuide) &&
			(verifiedInbox || verifiedCollectedZaloOAInbox(payload, *matchedChannel, zaloCreds, activeSessionID)) {
			systemPromptToUse = engine.AppendInternalWorkUnlinked(systemPromptToUse, matchedChannel.TenantID)
		}
		// Sales missions: a customer the manager gave the agent a lot to sell
		// to. Only a signed customer turn answered by an agent with the mission
		// tools; the brief holds no floor price (package salesmissions).
		if payload.SignatureVerified && agentPlan.UsesRule(engine.PromptSalesMissionGuide) {
			systemPromptToUse = salesmissions.AppendPrompt(ctx, matchedChannel.TenantID, &permCtx, systemPromptToUse)
		}
		reconciliationSkillID, reconciliationGuide, reconciliationCurrent := beginZaloOAReconciliationSkill(
			ctx, cfg, *matchedChannel, zaloCreds, payload, &permCtx,
		)
		if reconciliationSkillID != "" {
			defer endReconciliationSkill(ctx, reconciliationSkillID)
		}
		catalogImageGuide := ""
		if payload.SignatureVerified && intent == "IN_SCOPE" && !complaintHandover &&
			agentPlan.Allows(agents.ToolSearchProductByImage) &&
			catalogimage.Configured(cfg, matchedChannel.TenantID) {
			_, conversationID := memTurn.Subject()
			recentImages := recentCatalogImageToolMessages(ctx, matchedChannel.TenantID, matchedChannel.ID,
				conversationID, payload.Sender.ID, webhookTime(payload.Timestamp), turnTier == agents.TierPrivate)
			recentImages = append(recentImages, recentOAOutboundCatalogImages(ctx, payload, zaloCreds, matchedChannel.ExternalID, matchedGroup.ZaloGroupID)...)
			sort.SliceStable(recentImages, func(i, j int) bool { return recentImages[i].SentAt.After(recentImages[j].SentAt) })
			var cleanup func()
			catalogImageGuide, cleanup = catalogimage.PrepareTurn(ctx, cfg, &permCtx, workKey,
				catalogImageToolMessages(payload, recentImages))
			defer cleanup()
		}
		if complaintCases {
			systemPromptToUse = appendComplaintContext(ctx, matchedChannel.TenantID, matchedChannel.ID, caseSubjectType, caseSubjectID, customerCode, systemPromptToUse)
			if turnTier == agents.TierPrivate {
				systemPromptToUse += "\n\n" + engine.TaskPromptText(matchedChannel.TenantID, engine.PromptComplaintStaff)
			}
		}
		// Resolve a bare-number reply ("1"/"2"/"3") against the most recently
		// presented numbered menu (inventory ten_dong_bo_web options). On a valid
		// pick, rewrite userText to the stored postback and fall through to the
		// button-intercept handlers below — no Langflow round-trip. An out-of-range
		// number re-prompts while keeping the menu so the user can pick again.
		if db.RedisClient != nil && !stockQuantityFollowup && len(quotedWorks) == 0 {
			pendingKey := workKey + engine.PendingOptionsSuffix
			if raw, err := db.RedisClient.Get(ctx, pendingKey).Result(); err == nil && raw != "" {
				var pendingOptions []string
				if jsonErr := json.Unmarshal([]byte(raw), &pendingOptions); jsonErr == nil {
					if postback, matched, inRange := engine.ResolveNumericSelection(userText, pendingOptions); matched {
						if inRange {
							db.RedisClient.Del(ctx, pendingKey)
							log.Printf("[stock-pick] numeric reply %q resolved to postback %q (workKey=%s, %d pending options)", userText, postback, workKey, len(pendingOptions))
							userText = postback
							if continuation := engine.ProductVariantLineContinuation(postback); continuation != "" {
								userText = continuation
							}
						} else {
							msg := "Vui lòng chọn một số trong danh sách."
							if matchedGroup.ZaloGroupID != "" {
								_ = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, msg)
							} else {
								_ = adapter.SendMessage(ctx, payload.Sender.ID, msg)
							}
							return nil
						}
					}
				}
			}
		}

		// Intercept Zalo OA interactive button clicks
		noAgentTool := func() error {
			return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, "Trợ lý này chưa được cấp công cụ cho thao tác đó.")
		}
		productAllowed, _, productGroups := permCtx.IsResourceAllowed("products")
		productBrands, allProductBrands := permCtx.ResolveBrandFilter("products")
		canReadVariants := productAllowed && agentPlan.Allows("search_product_variants")
		filterAgentVariants := func(products []map[string]interface{}) []map[string]interface{} {
			visible := products[:0]
			for _, product := range products {
				group := getMapString(product, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group")
				brand := getMapString(product, "NHAN_HIEU_NAME", "nhan_hieu_name", "brand")
				if engine.WarehouseProductAllowed(group, brand, productGroups, productBrands, allProductBrands) {
					visible = append(visible, product)
				}
			}
			return visible
		}
		// A. Choose Flow Type: dongsp or skucuthe
		if strings.HasPrefix(userText, "#choose_flow_type:dongsp:") {
			if !agentPlan.Allows("inventory_by_line") {
				return noAgentTool()
			}
			allowed, _, groups := permCtx.IsResourceAllowed("inventory")
			if !allowed {
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, "Tài khoản của anh/chị chưa có quyền xem tồn kho.")
			}
			keyword := strings.TrimPrefix(userText, "#choose_flow_type:dongsp:")
			matchedProducts, errSearch := searchProductsByWebNameFromCache(ctx, matchedChannel.TenantID, keyword)
			if errSearch != nil {
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, botUnavailableMessage)
			}
			brands, allBrands := permCtx.ResolveBrandFilter("inventory")
			visible := matchedProducts[:0]
			for _, product := range matchedProducts {
				group := getMapString(product, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh")
				brand := getMapString(product, "NHAN_HIEU_NAME", "nhan_hieu_name")
				if engine.WarehouseProductAllowed(group, brand, groups, brands, allBrands) {
					visible = append(visible, product)
				}
			}
			if len(visible) == 0 {
				return sendStockFailure(errNoVisibleStock)
			}

			// Group the matched products by TEN_DONG_BO_WEB (synced web name);
			// fall back to MA_CHA when a product has no web name so legacy SKUs
			// still appear.
			webGroups := engine.RankProductWebGroups(visible)

			buttons := make([]channels.ZaloOAButton, 0, 3)
			for i, g := range webGroups {
				if i >= 3 {
					break
				}
				var btnPayload string
				if g.IsFallback && len(g.ParentCodes) > 0 {
					btnPayload = "#show_macha_options:" + g.ParentCodes[0]
				} else {
					btnPayload = "#show_macha_options_by_web:" + g.WebName
				}
				buttons = append(buttons, channels.ZaloOAButton{
					Title:   g.WebName,
					Payload: btnPayload,
				})
			}

			// Exactly one matching product line → don't ask. Rewrite userText to
			// that option's postback and fall through to #show_macha_options* below,
			// which sums inventory directly (sumInventoryByMaChaAndWebName).
			if len(buttons) == 1 {
				userText = buttons[0].Payload
			} else {
				prompt := fmt.Sprintf("Tôi tìm thấy các dòng sản phẩm khớp với '%s'. Bạn muốn kiểm tra tồn kho dòng nào?", keyword)

				// Zalo OA hiện không support template_type "list" trên /message/cs
				// (luôn trả -233). Fallback về plain text đánh số; lưu các postback
				// để khách gõ "1"/"2"/"3" là resolve được ở intercept phía trên.
				// Re-enable channels.BuildV3ListTemplatePayload nếu Zalo confirm hỗ trợ.
				text := channels.BuildButtonOptionsAsText(prompt, buttons)
				engine.StorePendingOptions(ctx, workKey, buttons, meta.SessionTimeout)
				var sendErr error
				if matchedGroup.ZaloGroupID != "" {
					sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, text)
				} else {
					sendErr = adapter.SendMessage(ctx, payload.Sender.ID, text)
				}
				_ = sendErr
				return nil
			}
		}

		if strings.HasPrefix(userText, "#choose_flow_type:skucuthe:") {
			if !agentPlan.Allows("inventory_by_sku") {
				return noAgentTool()
			}
			keyword := strings.TrimPrefix(userText, "#choose_flow_type:skucuthe:")
			// Lock the chosen line so the follow-up color/size free-text turn is
			// scoped to exactly this line. Without the lock the Agent re-derives a
			// bare model code from prose history ("FF901") that spans sibling lines
			// ("LS2 FF901" vs "LS2 FF901 Carbon") and answers for both. Consumed
			// (single-use) on the next free-text turn before Langflow (see below).
			engine.StoreAwaitingVariantLine(ctx, workKey, keyword, meta.SessionTimeout)
			reply := fmt.Sprintf("Bạn muốn xem tồn kho cụ thể của màu và size nào cho dòng sản phẩm %s?\nVui lòng nhập thông tin (Ví dụ: %s màu đỏ size L).", keyword, keyword)
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, reply)
			}
			_ = sendErr
			return nil
		}

		// Stock disambiguation pick (deterministic, no Agent round-trip). When the
		// customer picks a product line from the `products` web-groups list by
		// number, the numeric-reply intercept above rewrote "1"/"2" to
		// #stockpick_web:<web_name>. Present the EXACT-web dòng-vs-SKU picker
		// (mirrors inventory Branch-0) so the follow-up sums by the exact web name
		// — it never re-LIKEs ("LS2 FF901" vs "LS2 FF901 Carbon") and never
		// re-enters Langflow. Fixes the prefix-collision loop + duplicate prose.
		if strings.HasPrefix(userText, engine.StockPickWebPrefix) {
			pickIntent, webName := engine.ParseStockPickWeb(userText)

			// Intent continuation: if the question that produced this list was a
			// PRICE ask, the customer wants a price for the line they just picked —
			// not the dòng-vs-SKU stock picker. Answer the exact-web price range
			// directly (deterministic, no Langflow round-trip) and stop. Any other
			// or ambiguous intent falls through to the stock picker, matching the
			// system prompt's "ambiguous → stock" default. The intent travels
			// inside the postback (baked at list-build time from the Agent's
			// classification), so the pick replays it verbatim — no keyword guess.
			if pickIntent == engine.StockPickIntentPrice {
				if !agentPlan.Allows("search_products") || !productAllowed {
					return noAgentTool()
				}
				if priceReply, priceErr := priceRangeReplyByWebName(ctx, matchedChannel.TenantID, &permCtx, webName); priceErr == nil && priceReply != "" {
					var sendErr error
					if matchedGroup.ZaloGroupID != "" {
						sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, priceReply)
					} else {
						sendErr = adapter.SendMessage(ctx, payload.Sender.ID, priceReply)
					}
					if sendErr != nil {
						log.Printf("[worker] failed to send stockpick_web price reply: %v", sendErr)
					}
					return nil
				}
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, "Dạ em chưa xác nhận được giá của dòng đã chọn từ dữ liệu hiện có ạ.")
			}

			prompt, buttons := engine.BuildExactWebStockPicker(webName)
			allowedButtons := buttons[:0]
			for _, button := range buttons {
				tool := "inventory_by_line"
				if strings.HasPrefix(button.Payload, "#choose_flow_type:skucuthe:") {
					tool = "inventory_by_sku"
				}
				if agentPlan.Allows(tool) {
					allowedButtons = append(allowedButtons, button)
				}
			}
			buttons = allowedButtons
			if len(buttons) == 0 {
				return noAgentTool()
			}
			text := channels.BuildButtonOptionsAsText(prompt, buttons)
			engine.StorePendingOptions(ctx, workKey, buttons, meta.SessionTimeout)
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, text)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, text)
			}
			if sendErr != nil {
				log.Printf("[worker] failed to send stockpick_web picker: %v", sendErr)
			}
			return nil
		}

		// 1. Parent Code Options Selection (#show_macha_options:<MA_CHA>)
		if strings.HasPrefix(userText, "#show_macha_options:") {
			if !agentPlan.Allows("inventory_by_line") {
				return noAgentTool()
			}
			maCha := strings.TrimPrefix(userText, "#show_macha_options:")
			allowed, _, groups := permCtx.IsResourceAllowed("inventory")
			if !allowed {
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, "Tài khoản của anh/chị chưa có quyền xem tồn kho.")
			}
			brands, allBrands := permCtx.ResolveBrandFilter("inventory")
			// Fetch variants
			childProducts, err := getProductsByMaChaFromCache(ctx, matchedChannel.TenantID, maCha)
			if err != nil {
				return sendStockFailure(err)
			}

			// Extract unique web sync names
			webNamesMap := make(map[string]bool)
			var webNames []string
			for _, p := range childProducts {
				group := getMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group")
				brand := getMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name")
				if !engine.WarehouseProductAllowed(group, brand, groups, brands, allBrands) {
					continue
				}
				wName := getMapString(p, "TEN_DONG_BO_WEB", "ten_dong_bo_web")
				if wName != "" && !webNamesMap[wName] {
					webNamesMap[wName] = true
					webNames = append(webNames, wName)
				}
			}

			if len(webNames) == 0 {
				// No web names found, perform direct realtime inventory lookup for this MA_CHA
				stock, details, err := sumInventoryByParentWithDKCopy(ctx, matchedChannel.TenantID, &permCtx, maCha)
				if err != nil {
					return sendStockFailure(err)
				}
				reply := fmt.Sprintf("Tồn khả dụng dòng %s tại Kho Tổng: %g\n\nChi tiết:\n%s", maCha, stock, strings.Join(details, "\n"))
				if agentType != "private" {
					reply = publicLineStockReply(maCha, stock)
				}
				if matchedGroup.ZaloGroupID != "" {
					_ = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
				} else {
					_ = adapter.SendMessage(ctx, payload.Sender.ID, reply)
				}
				return nil
			}

			// Limit to top 3 web name options
			if len(webNames) > 3 {
				webNames = webNames[:3]
			}

			if len(webNames) == 1 {
				// Only 1 option, run stock lookup immediately
				stock, details, err := sumInventoryByMaChaAndWebName(ctx, matchedChannel.TenantID, &permCtx, maCha, webNames[0])
				if err != nil {
					return sendStockFailure(err)
				}
				reply := fmt.Sprintf("Tồn khả dụng của %s tại Kho Tổng: %g\n\nChi tiết:\n%s", webNames[0], stock, strings.Join(details, "\n"))
				if agentType != "private" {
					reply = publicLineStockReply(webNames[0], stock)
				}
				if matchedGroup.ZaloGroupID != "" {
					_ = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
				} else {
					_ = adapter.SendMessage(ctx, payload.Sender.ID, reply)
				}
				return nil
			}

			// Construct Zalo rich message with buttons (oa.query.hide)
			buttons := make([]channels.ZaloOAButton, 0, len(webNames))
			for _, wName := range webNames {
				btnPayload := map[string]string{
					"MA_CHA":   maCha,
					"WEB_NAME": wName,
				}
				btnPayloadJSON, _ := json.Marshal(btnPayload)
				buttons = append(buttons, channels.ZaloOAButton{
					Title:   wName,
					Payload: "#check_stock_webname:" + string(btnPayloadJSON),
				})
			}
			prompt := fmt.Sprintf("Dòng sản phẩm '%s' có các tùy chọn đồng bộ sau. Vui lòng chọn một tùy chọn để kiểm tra tồn kho:", maCha)

			// Zalo OA list template fallback to plain text — see flow_type prompt above.
			text := channels.BuildButtonOptionsAsText(prompt, buttons)
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, text)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, text)
			}
			_ = sendErr
			return nil
		}

		// 1b. Inventory by Web Name (#show_macha_options_by_web:<TEN_DONG_BO_WEB>)
		// Resolve the selected web name to its parent codes, then fetch
		// inventory for all eligible SKUs belonging to those parents.
		if strings.HasPrefix(userText, "#show_macha_options_by_web:") {
			if !agentPlan.Allows("inventory_by_line") {
				return noAgentTool()
			}
			if allowed, _, _ := permCtx.IsResourceAllowed("inventory"); !allowed {
				reply := "Tài khoản của anh/chị chưa có quyền xem tồn kho."
				if matchedGroup.ZaloGroupID != "" {
					_ = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
				} else {
					_ = adapter.SendMessage(ctx, payload.Sender.ID, reply)
				}
				return nil
			}
			webName := strings.TrimPrefix(userText, "#show_macha_options_by_web:")
			log.Printf("[stock-pick] entering inventory-by-web for web=%q (tenant=%s)", webName, matchedChannel.TenantID)
			var maChas []string
			err := db.DB.WithContext(ctx).Model(&models.CachedProduct{}).
				Where("tenant_id = ? AND ten_dong_bo_web = ? AND ma_cha <> ''", matchedChannel.TenantID, webName).
				Distinct().Pluck("ma_cha", &maChas).Error
			if err != nil {
				log.Printf("[stock-pick] failed to resolve parent codes for web=%q: %v", webName, err)
				return sendStockFailure(err)
			}

			stockCtx, cancel := context.WithTimeout(ctx, engine.WarehouseAvailabilityTimeout)
			defer cancel()
			var totalStock float64
			var details []string
			var okCount, errCount int
			for _, mc := range maChas {
				stock, lines, sumErr := sumInventoryByMaChaAndWebName(stockCtx, matchedChannel.TenantID, &permCtx, mc, "")
				if errors.Is(sumErr, errNoVisibleStock) {
					continue
				}
				if sumErr != nil {
					errCount++
					log.Printf("[zalo_webhook] inventory error ma_cha=%s web=%s: %v", mc, webName, sumErr)
					continue
				}
				okCount++
				totalStock += stock
				details = append(details, lines...)
			}

			// A read error can hide eligible stock. Parents with no eligible
			// SKUs do not contribute to the scoped total.
			if errCount > 0 {
				return sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, botUnavailableMessage)
			}
			if okCount == 0 {
				return sendStockFailure(errNoVisibleStock)
			}

			log.Printf("[stock-pick] inventory-by-web web=%q done: %d ma_cha ok, %d failed, total=%.1f, %d detail lines", webName, okCount, errCount, totalStock, len(details))
			// Concise customer reply: chỉ tổng tồn cả dòng + gợi ý hỏi tiếp theo
			// màu/size (khách public chỉ nhận trạng thái còn/hết hàng).
			reply := fmt.Sprintf("Tồn khả dụng của dòng %s tại Kho Tổng là %g. Anh/chị cần tồn theo màu/size cụ thể nào thì nhắn em nhé.", webName, totalStock)
			if agentType != "private" {
				reply = publicLineStockReply(webName, totalStock)
			}
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, reply)
			}
			if sendErr != nil {
				log.Printf("[stock-pick] FAILED to deliver inventory-by-web reply web=%q (%d chars): %v", webName, len(reply), sendErr)
			}
			return nil
		}

		// 2. Web Synchronized Name Selection (#check_stock_webname:<JSON>)
		if strings.HasPrefix(userText, "#check_stock_webname:") {
			if !agentPlan.Allows("inventory_by_line") {
				return noAgentTool()
			}
			payloadStr := strings.TrimPrefix(userText, "#check_stock_webname:")
			var parsed struct {
				MaCha   string `json:"MA_CHA"`
				WebName string `json:"WEB_NAME"`
			}
			if err := json.Unmarshal([]byte(payloadStr), &parsed); err != nil {
				_ = adapter.SendMessage(ctx, payload.Sender.ID, "Dữ liệu yêu cầu không hợp lệ.")
				return nil
			}

			stock, _, err := sumInventoryByMaChaAndWebName(ctx, matchedChannel.TenantID, &permCtx, parsed.MaCha, parsed.WebName)
			if err != nil {
				return sendStockFailure(err)
			}

			// Concise reply: khách public chỉ nhận trạng thái còn/hết hàng.
			reply := fmt.Sprintf("Tồn khả dụng của dòng %s tại Kho Tổng là %g. Anh/chị cần tồn theo màu/size cụ thể nào thì nhắn em nhé.", parsed.WebName, stock)
			if agentType != "private" {
				reply = publicLineStockReply(parsed.WebName, stock)
			}
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, reply)
			}
			if sendErr != nil {
				log.Printf("[stock-pick] FAILED to deliver check_stock_webname reply web=%q ma_cha=%q (%d chars): %v", parsed.WebName, parsed.MaCha, len(reply), sendErr)
			}
			return nil
		}

		// A. "Xem theo màu" button click
		if strings.HasPrefix(userText, "#xem_mau_size:") {
			if !agentPlan.Allows("inventory_by_sku") {
				return noAgentTool()
			}
			parts := strings.Split(strings.TrimPrefix(userText, "#xem_mau_size:"), ":")
			maChaName := parts[0]
			if len(parts) > 1 {
				maChaName = parts[1]
			}
			reply := fmt.Sprintf("Bạn muốn xem tồn kho cụ thể của màu và size nào cho dòng sản phẩm %s?\nVui lòng nhập thông tin (Ví dụ: %s màu đỏ size L).", maChaName, maChaName)
			var err error
			if matchedGroup.ZaloGroupID != "" {
				err = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
			} else {
				err = adapter.SendMessage(ctx, payload.Sender.ID, reply)
			}
			_ = err
			return nil
		}

		// B. "Xem theo toàn dòng" button click
		var clickPayload struct {
			MaCha     string `json:"MA_CHA"`
			MaChaName string `json:"MA_CHA_NAME"`
		}
		if strings.HasPrefix(userText, "{") && json.Unmarshal([]byte(userText), &clickPayload) == nil && clickPayload.MaCha != "" {
			if !agentPlan.Allows("inventory_by_line") {
				return noAgentTool()
			}
			displayName := clickPayload.MaCha
			if clickPayload.MaChaName != "" {
				displayName = clickPayload.MaChaName
			}

			totalStock, err := sumInventoryByMaCha(ctx, matchedChannel.TenantID, &permCtx, clickPayload.MaCha)
			if err != nil {
				if !errors.Is(err, errNoVisibleStock) {
					log.Printf("[worker] error summing inventory: %v", err)
				}
				return sendStockFailure(err)
			}

			reply := fmt.Sprintf("Tồn khả dụng của dòng %s (mã %s) tại Kho Tổng là %g.", displayName, clickPayload.MaCha, totalStock)
			if agentType != "private" {
				reply = publicLineStockReply(fmt.Sprintf("%s (mã %s)", displayName, clickPayload.MaCha), totalStock)
			}
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, reply)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, reply)
			}
			_ = sendErr
			return nil
		}

		// 3. Show Product Variants Selection (#show_product_variants:<MA_CHA>)
		if strings.HasPrefix(userText, "#show_product_variants:") {
			if !canReadVariants {
				return noAgentTool()
			}
			maCha := engine.RealParentOf(strings.TrimPrefix(userText, "#show_product_variants:"))
			childProducts, err := getProductsByMaChaFromCache(ctx, matchedChannel.TenantID, maCha, engine.ExcludeDKCopies)
			childProducts = filterAgentVariants(childProducts)
			if err != nil || len(childProducts) == 0 {
				_ = adapter.SendMessage(ctx, payload.Sender.ID, "Không tìm thấy thông tin chi tiết của dòng sản phẩm.")
				return nil
			}

			if len(childProducts) == 1 {
				p := childProducts[0]
				sku := getMapString(p, "MA", "code", "ma")
				sendProductDetailsDirectly(ctx, adapter, matchedChannel.TenantID, sku, matchedGroup.ZaloGroupID, payload.Sender.ID, &permCtx)
				return nil
			}

			buttons := make([]channels.ZaloOAButton, 0, 4)
			for i, p := range childProducts {
				if i >= 4 { // Zalo template supports max 4 buttons
					break
				}
				sku := getMapString(p, "MA", "code", "ma")
				t1 := getMapString(p, "THUOC_TINH_1", "thuoc_tinh_1")
				t2 := getMapString(p, "THUOC_TINH_2", "thuoc_tinh_2")

				btnTitle := sku
				if t1 != "" && t2 != "" {
					btnTitle = fmt.Sprintf("%s (%s/%s)", sku, t1, t2)
				} else if t1 != "" {
					btnTitle = fmt.Sprintf("%s (%s)", sku, t1)
				} else if t2 != "" {
					btnTitle = fmt.Sprintf("%s (%s)", sku, t2)
				}

				buttons = append(buttons, channels.ZaloOAButton{
					Title:   btnTitle,
					Payload: "#show_product_detail:" + sku,
				})
			}
			prompt := fmt.Sprintf("Dòng sản phẩm '%s' có các tùy chọn màu/size sau. Vui lòng chọn một tùy chọn để xem chi tiết sản phẩm:", maCha)

			// Zalo OA list template fallback to plain text — see flow_type prompt above.
			text := channels.BuildButtonOptionsAsText(prompt, buttons)
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, text)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, text)
			}
			_ = sendErr
			return nil
		}

		// 3b. Show Product Variants By Web Name (#show_web_variants:<TEN_DONG_BO_WEB>)
		// Triggered when the user taps a web-name option from the products
		// flow. Renders the variant SKUs (color/size) across every MA_CHA in
		// the line so the user sees the full catalog for that product line.
		if strings.HasPrefix(userText, "#show_web_variants:") {
			if !canReadVariants {
				return noAgentTool()
			}
			webName := strings.TrimPrefix(userText, "#show_web_variants:")
			childProducts, err := getProductsByWebNameFromCache(ctx, matchedChannel.TenantID, webName)
			childProducts = filterAgentVariants(childProducts)
			if err != nil || len(childProducts) == 0 {
				_ = adapter.SendMessage(ctx, payload.Sender.ID, fmt.Sprintf("Không tìm thấy sản phẩm nào trong dòng '%s'.", webName))
				return nil
			}

			if len(childProducts) == 1 {
				p := childProducts[0]
				sku := getMapString(p, "MA", "code", "ma")
				sendProductDetailsDirectly(ctx, adapter, matchedChannel.TenantID, sku, matchedGroup.ZaloGroupID, payload.Sender.ID, &permCtx)
				return nil
			}

			buttons := make([]channels.ZaloOAButton, 0, 4)
			for i, p := range childProducts {
				if i >= 4 { // Zalo template supports max 4 buttons
					break
				}
				sku := getMapString(p, "MA", "code", "ma")
				t1 := getMapString(p, "THUOC_TINH_1", "thuoc_tinh_1")
				t2 := getMapString(p, "THUOC_TINH_2", "thuoc_tinh_2")

				btnTitle := sku
				if t1 != "" && t2 != "" {
					btnTitle = fmt.Sprintf("%s (%s/%s)", sku, t1, t2)
				} else if t1 != "" {
					btnTitle = fmt.Sprintf("%s (%s)", sku, t1)
				} else if t2 != "" {
					btnTitle = fmt.Sprintf("%s (%s)", sku, t2)
				}

				buttons = append(buttons, channels.ZaloOAButton{
					Title:   btnTitle,
					Payload: "#show_product_detail:" + sku,
				})
			}
			prompt := fmt.Sprintf("Dòng sản phẩm '%s' có các tùy chọn màu/size sau. Vui lòng chọn một tùy chọn để xem chi tiết sản phẩm:", webName)
			if len(childProducts) > 4 {
				prompt = fmt.Sprintf("Dòng sản phẩm '%s' có %d biến thể. Hiển thị 4 lựa chọn đầu — nhập từ khóa cụ thể hơn (vd. màu/size) để xem hết:", webName, len(childProducts))
			}

			// Zalo OA list template fallback to plain text — see flow_type prompt above.
			text := channels.BuildButtonOptionsAsText(prompt, buttons)
			var sendErr error
			if matchedGroup.ZaloGroupID != "" {
				sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, text)
			} else {
				sendErr = adapter.SendMessage(ctx, payload.Sender.ID, text)
			}
			_ = sendErr
			return nil
		}

		// 4. Show Product Detail Selection (#show_product_detail:<SKU>)
		if strings.HasPrefix(userText, "#show_product_detail:") {
			if !canReadVariants {
				return noAgentTool()
			}
			sku := strings.TrimPrefix(userText, "#show_product_detail:")
			sendProductDetailsDirectly(ctx, adapter, matchedChannel.TenantID, sku, matchedGroup.ZaloGroupID, payload.Sender.ID, &permCtx)
			return nil
		}

		// STOCK-pick continuation lock. The customer chose "🔍 xem theo mã SKU
		// cụ thể" for a specific line at the skucuthe step, then typed color/size
		// as free text. That reply matches no #postback above and reaches Langflow.
		// Inject the locked line as a hard input constraint so the Agent scopes
		// resolution to the EXACT line the customer picked (exact_web_name=true)
		// instead of re-deriving a bare model code that spans sibling lines.
		// Single-use: consumed here so it never leaks into unrelated later turns.
		// Small talk ("cảm ơn" before the color and size) leaves it for the
		// actual answer.
		asked := userText // without the constraint below, which is for the agent alone
		if !strings.HasPrefix(userText, "#") && classified != "CASUAL" && !stockQuantityFollowup && len(quotedWorks) == 0 && agentPlan.Allows("inventory_by_sku") {
			if lockedLine := engine.TakeAwaitingVariantLine(ctx, workKey); lockedLine != "" {
				log.Printf("[stock-pick] variant-line lock active: scoping %q to chosen line %q (workKey=%s)", userText, lockedLine, workKey)
				userText = fmt.Sprintf("%s [DÒNG ĐÃ CHỌN: %s — chỉ tra tồn kho đúng dòng này bằng exact_web_name=true; KHÔNG mở rộng sang dòng khác]", userText, lockedLine)
			}
		}

		permissionToken, err := engine.SignPermissionToken(permCtx, cfg.EncryptionKey)
		if err != nil {
			return fmt.Errorf("sign the OA turn's permission token: %w", err)
		}

		// Per-sender Langflow memory: in a group, scope the session_id to the sender
		// so each employee's short-term chat memory stays separate (the history
		// retriever already filters by zalo_user_id; this isolates Langflow's
		// built-in chat memory too). With the feature off, this is the unchanged
		// group/1:1 session UUID.
		langflowSessionID := activeSessionID
		if matchedGroup.ZaloGroupID != "" && engine.PerSenderGroupSessions() && !groupAssistant {
			langflowSessionID = activeSessionID + ":" + payload.Sender.ID
		}

		// Group assistant mode: one Langflow conversation per group. The input
		// carries the group messages Langflow has not seen and who is asking.
		langflowInput := userText
		var unseenGroup []groupLine
		var unseenGroupRaw []string
		if groupAssistant {
			unseenGroup, unseenGroupRaw = unseenGroupLines(ctx, sessionKey)
			langflowInput = groupAssistantInput(unseenGroup, groupName, groupRole, userText)
		}
		if permCtx.UnansweredLookupID != "" {
			langflowInput, systemPromptToUse = engine.AddZaloReplyGuide(langflowInput, systemPromptToUse,
				engine.TaskPromptText(matchedChannel.TenantID, engine.PromptUnansweredHandover))
		}

		if reconciliationGuide != "" {
			langflowInput += "\n\nTin nhắn mới nhất đã xác thực: " + reconciliationCurrent
			langflowInput, systemPromptToUse = engine.AddZaloReplyGuide(langflowInput, systemPromptToUse, reconciliationGuide)
		}

		if permCtx.Retry && permCtx.CartTurn != nil {
			if cart, _, open := orderactions.OpenCart(ctx, matchedChannel.TenantID, workKey); open && cart.CheckoutTurnID == permCtx.CartTurn.ID {
				draft, pending, err := orderactions.Pending(ctx, matchedChannel.TenantID, workKey)
				if err != nil {
					// Before the model runs: retry instead of drafting the cart again.
					return err
				}
				if pending && draft.ID == cart.DraftID &&
					draft.ZaloUserID == payload.Sender.ID && draft.ZaloGroupID == matchedGroup.ZaloGroupID {
					owed, err := retryCartConfirmation(ctx, draft.ID)
					if err != nil {
						return err
					}
					if owed {
						return deliverOAOrderDraftFallback(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, draft.Summary, draft)
					}
				}
			}
		}

		// Drop any stale prompt-delivery receipt so this turn's [RICH_MESSAGE_SENT]
		// is judged only on what the ERP handler did during THIS Langflow call.
		engine.ClearPromptDelivery(ctx, workKey)

		// The ERP MCP server authenticates the bot with the agent token that
		// matches this flow (public vs private) and scopes data with the signed
		// permission token; both reach Langflow as request-scoped global variables.
		erpAgentToken := erpAgentTokenFor(matchedChannel.TenantID, agentType)
		if erpAgentToken == "" && permCtx.VerifiedZaloCustomerID != "" {
			erpAgentToken, err = engine.SignKnowledgePreviewToken(cfg.EncryptionKey, matchedChannel.TenantID, agentType)
			if err != nil {
				return fmt.Errorf("sign KiotViet MCP credential: %w", err)
			}
		}

		promotionForTurn := payload.SignatureVerified && intent == "IN_SCOPE" && !complaintHandover
		promotion := engine.PromotionTurnGuidance{
			MissingDealerCode: agentType == agents.TierPublic && customerCode == "" && len(customerCodes) == 0,
		}
		rules := TurnRules{
			TenantID: matchedChannel.TenantID, Plan: agentPlan,
			KnowledgeImages: payload.SignatureVerified && agentPlan.UsesRule(engine.PromptKnowledgeImages),
			AllowQuiet:      matchedGroup.ZaloGroupID != "" || outboundBatchContext != "",
		}
		if promotionForTurn {
			rules.Promotion = &promotion
		}
		if promotionForTurn && permissionToken != "" && erpAgentToken != "" {
			if len(promotionLookup) > 0 && promotionLookup[0] != nil {
				promotion = promotionLookup[0](ctx, &permCtx)
			}
			rules.ERP = &permCtx
		}

		var adviceImages []models.ProductAdvisoryImage
		if intent == "IN_SCOPE" && !complaintHandover && !strings.HasPrefix(userText, "#") && agentPlan.UsesRule(engine.PromptProductAdvice) {
			rules.ProductAdvice = true
			advice, adviceErr := productAdviceForTurn(ctx, &permCtx, input, func() []chatmemory.RecentTurn {
				if matchedGroup.ZaloGroupID != "" {
					return chatmemory.RecentTurnsForSender(ctx, sessionID, msgID, input, payload.Sender.ID, 2)
				}
				return history()
			})
			if adviceErr != nil {
				log.Printf("[product-advisory] catalog lookup for channel %s failed: %v", matchedChannel.ID, adviceErr)
			}
			rules.Advice, adviceImages = productAdviceContext(advice, payload.SignatureVerified)
			if adviceErr == nil && rules.Advice != "" {
				engine.RecordUnansweredLookup(ctx, &permCtx)
			}
		}

		if replyHistory = strings.TrimSpace(replyHistory); replyHistory != "" {
			rules.ReplyContext = "\n\n<tin_gan_day>\n" + replyHistory + "\n</tin_gan_day>"
		}
		rules.ReplyContext += turnContext + catalogImageGuide
		if !isWhitelisted && agentType == agents.TierPublic && agentPlan.UsesRule(engine.PromptGuestKnowledge) && !complaintHandover {
			rules.ReplyContext += "\n\n" + engine.KnowledgeGrounding(matchedChannel.TenantID)
		}
		if staffHandoverEligible && !complaintHandover {
			rules.ReplyContext += "\n\nKhi nhân viên gọi bot giao việc và trợ lý thiếu quyền, công cụ hoặc khả năng xử lý, chỉ trả đúng " +
				engine.ZaloScopeWaitMarker + ". Không dùng ký hiệu này khi có thể xử lý, cần hỏi thêm dữ kiện hoặc nhận được lời cảm ơn."
		}
		if files := zaloOAChatFiles(ctx, cfg, *matchedChannel, matchedGroup.ZaloGroupID, groupAccess.GroupUpdatedMillis, payload, isWhitelisted); files != "" {
			rules.ReplyContext += "\n\n" + files
			// Reading files takes from the lock's lease, as images do.
			if lockToken != "" {
				if held, err := engine.ExtendSessionLock(ctx, lockKey, lockToken); !held {
					return fmt.Errorf("session lock not renewed after reading files (sender=%s): %v", payload.Sender.ID, err)
				}
			}
		}
		rules.Memory = agentmemory.PromptBlock(ctx, &permCtx, agentmemory.TurnScope{
			CustomerCodes:  permCtx.CustomerCodes,
			GuidesOnDemand: agentPlan.GuidesOnDemand() && permCtx.AgentGuideID != "",
		})
		rules.Assistants = agenttask.AssistantsPrompt(ctx, &permCtx)
		var setup agents.Setup
		rules.OnReplyGuide = func(parts []agents.PromptPart) {
			setup = agentPlan.Setup(turnTier, rules.AllowQuiet, rules.PersonalZalo, parts)
		}
		langflowInput, systemPromptToUse = AddTurnRules(langflowInput, systemPromptToUse, rules, nil)
		// botFailureReply tells staff the bot failed this customer (an error
		// on the last attempt, or an empty answer) and, when the channel
		// hands such turns over, passes the question to them; it returns
		// what the customer is told.
		botFailureReply := func(failure error, empty bool) string {
			provider, model := "langflow", flowIDToUse
			if strings.HasPrefix(flowSource, "native:") {
				provider, model = agentPlan.Selection.Agent.Provider, agentPlan.Selection.Agent.Model
				if model == "" {
					model = flowSource
				}
			}
			customer := whitelistRec.Name
			if isCustomer && customerName != "" {
				customer = customerName
			}
			if customer == "" {
				customer = payload.Sender.ID
			}
			// Addressed staff failures use the durable handover below. Do not let
			// the generic monitor notify the same staff before that work exists.
			if !staffHandoverEligible {
				engine.ReportAIFailure(ctx, engine.AIFailure{
					TenantID: matchedChannel.TenantID, ChannelID: matchedChannel.ID, Task: engine.AIFailureBotTask,
					Provider: provider, Model: model, Err: failure, Empty: empty, Urgent: !empty, Customer: customer,
					SourceGroupID: matchedGroup.ZaloGroupID,
				})
			}
			fallback := botUnavailableMessage
			if empty {
				fallback = botEmptyAnswerMessage
			}
			if !aiFailureHandover && !staffHandoverEligible {
				return fallback
			}
			reason := "Bot gặp lỗi kỹ thuật nên chưa trả lời được."
			if empty {
				reason = "Bot không trả về câu trả lời."
			}
			return requestUnansweredHelp(reason, nil)
		}

		// 2. Answer the turn. An agent on the native runtime calls its own
		// model and MCP tools directly, with the same prompt, tokens and
		// conversation; everything else calls Langflow (passing Zalo Sender ID
		// as zaloUserID, customerCode, and permissionToken).
		var lfRes engine.LangflowResult
		agentCtx := agentsession.WithAsk(agents.WithSetup(ctx, setup), asked, "")
		if turnTier == agents.TierPrivate && matchedGroup.ZaloGroupID == "" {
			agentCtx = withSePayCollectedOAInbox(agentCtx, payload, *matchedChannel, zaloCreds, activeSessionID)
		}
		agentInput := agents.RunInput{
			Agent: agentPlan.Selection.Agent, Tier: turnTier, SessionID: langflowSessionID, SenderID: payload.Sender.ID,
			Input: langflowInput, SystemPrompt: systemPromptToUse,
			PermissionToken: permissionToken, AgentToken: erpAgentToken, CustomerCode: customerCode,
		}
		if agentInput.AgentToken == "" && vaultTurnNeedsCredential(&permCtx, agentPlan, nativeTurn, kiotVietRuntime) {
			// The vault is not in the ERP. As on personal Zalo, a company
			// without an ERP code for staff still has the tools that check the
			// signed turn themselves; ERP reads stay shut.
			if agentInput.AgentToken, err = engine.SignKnowledgePreviewToken(cfg.EncryptionKey, matchedChannel.TenantID, agentType); err != nil {
				return fmt.Errorf("sign the second brain MCP credential: %w", err)
			}
		}
		runLangflow := func(flow engine.LangflowConfig, flowID string) (engine.LangflowResult, error) {
			in := agentInput
			in.FlowID = flowID
			return agents.RunZaloSePayLangflow(agentCtx, langflowClient, flow, in, cfg.EncryptionKey)
		}
		if nativeTurn {
			flowIDToUse, flowSource = "", "native:"+agentPlan.Selection.Agent.Key
			if agentInput.History = agentHistory; agentHistory == nil {
				// A group's conversation is this sender's thread in it, as for
				// the classifier.
				historySender := ""
				if matchedGroup.ZaloGroupID != "" {
					historySender = payload.Sender.ID
				}
				agentInput.History = chatmemory.ConversationTurns(ctx, sessionID, msgID, input, historySender, turnTier == agents.TierPrivate)
			}
			// The run may outlast the lock's lease (native.DefaultTurnTimeout).
			keepLock, lockErr := engine.KeepSessionLock(ctx, lockKey, lockToken)
			if lockErr != nil && !isLastAttempt(ctx) {
				return fmt.Errorf("session lock not renewed before the agent's run (sender=%s): %w", payload.Sender.ID, lockErr)
			}
			defer keepLock()
			var runRes agents.RunResult
			runRes, err = nativeRuntime.Run(agentCtx, agentInput)
			keepLock()
			lfRes = langflowResultFromRun(runRes)
		} else {
			lfRes, err = runLangflow(lfCfg, flowIDToUse)
		}
		// Self-heal: a per-channel Langflow override that Langflow rejects (bad
		// key / deleted flow) must not take the whole bot down while the AI
		// Engine settings are fine. Retry once with the tenant config.
		if err != nil && engine.IsLangflowConfigError(err) && lfCfg.UsesChannelOverride() && !lfCfg.Equivalent(lfTenantCfg, flowAgentType) && !nativeTurn {
			fallbackFlow, fallbackSource := AgentTurnFlow(agentPlan, lfTenantCfg, flowAgentType)
			log.Printf("[worker] WARNING channel %s Langflow override rejected (%v); falling back to AI Engine config flow=%s (source=%s). Clear the Langflow fields on this channel to silence this.",
				matchedChannel.ID, err, fallbackFlow, fallbackSource)
			if fallbackFlow != "" && lfTenantCfg.APIURL != "" {
				lfRes, err = runLangflow(lfTenantCfg, fallbackFlow)
				flowIDToUse, flowSource = fallbackFlow, fallbackSource
				lfCfg = lfTenantCfg
			}
		}
		if groupEvent {
			latest, ok, err := engine.CurrentZaloGroupChannel(ctx, *matchedChannel, matchedGroup.ZaloGroupID)
			if err != nil {
				return fmt.Errorf("recheck Zalo OA group channel: %w", err)
			}
			if !ok {
				return nil
			}
			matches, err := groupAccess.StillMatches(ctx, latest, matchedGroup.ZaloGroupID, payload.Sender.ID)
			if err != nil {
				return fmt.Errorf("recheck Zalo OA group access: %w", err)
			}
			if !matches {
				return nil
			}
			matchedChannel = &latest
		} else if on, err := agents.Enabled(ctx, matchedChannel.TenantID); err != nil {
			return fmt.Errorf("recheck the AI Agents switch: %w", err)
		} else if !on {
			return nil
		}
		if reconciliationSkillID != "" {
			skillResult := finishReconciliationSkill(ctx, cfg, reconciliationSkillID)
			if skillResult.Handled {
				if skillResult.Reply != "" {
					if sendErr := sendChatReply(ctx, adapter, skillResult.GroupID, skillResult.SenderID, skillResult.Reply); sendErr != nil {
						return fmt.Errorf("send reconciliation summary reply: %w", sendErr)
					}
				}
				return nil
			}
		}
		if err == nil && len(lfRes.SePayReportPNG) == 0 {
			lfRes.Text = EnforceArrivalHandover(ctx, userText, lfRes.Text, rules.ERP, permissionToken, erpAgentToken)
		}
		permissionHandover := engine.ZaloERPReadBlocked(ctx, &permCtx)
		if complaintCases {
			caseState, caseLookupErr = customercases.LookupComplaintTurn(ctx, matchedChannel.TenantID, turnID)
			if caseLookupErr != nil {
				return fmt.Errorf("check complaint before handover: %w", caseLookupErr)
			}
		}
		if err != nil && caseState.Recorded {
			// Use the normal, verified receipt path after a successful tool call.
			lfRes.Text = caseRecordedReply
			lfRes.SePayReportPNG = nil
			err = nil
		}
		if err != nil && !permissionHandover && agents.NoteDraftText(ctx, matchedChannel.TenantID, secondBrain) != "" {
			// The note was drafted before the agent failed: it is shown below.
			log.Printf("[second-brain] channel %s: the agent failed after it drafted a note: %v", matchedChannel.ID, err)
			lfRes.Text, lfRes.SePayReportPNG, err = "", nil, nil
		}
		if err != nil && !permissionHandover {
			// Retry transient failures, but never leave the customer in silence:
			// on the last attempt tell them the bot could not answer.
			// Permanent failures get the fallback immediately.
			if noteTurnOver(ctx, err, secondBrain) || isLastAttempt(ctx) || engine.IsPermanentLangflowError(err) || errors.Is(err, agents.ErrPermanent) {
				log.Printf("[zalo-drop] reason=langflow_error sender=%s flow=%s flow_source=%s key_source=%s err=%v", payload.Sender.ID, flowIDToUse, flowSource, lfCfg.APIKeySource, err)
				reply := botFailureReply(err, false)
				if requiredStaffHandoverErr != nil {
					return requiredStaffHandoverErr
				}
				if noted := engine.QuotedWorkNoted(quotedWorks); noted != "" {
					reply = noted
				} else if secondBrain != nil {
					reply = agents.NoteTurnFailed(secondBrain)
				}
				if !isWhitelisted && zaloColleague(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, meta, payload).Answered() {
					reply = engine.QuotedWorkNoted(quotedWorks) // staff answered the customer by hand
				}
				if strings.TrimSpace(reply) != "" {
					if sendErr := sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply); sendErr != nil {
						log.Printf("[worker] failed to send langflow-error fallback: %v", sendErr)
					}
				}
				return fmt.Errorf("langflow error: %w: %w", err, asynq.SkipRetry)
			}
			log.Printf("[worker] langflow error (will retry) sender=%s flow=%s: %v", payload.Sender.ID, flowIDToUse, err)
			return fmt.Errorf("langflow error: %w", err)
		}
		knowledgeText, knowledgeImageIDs := engine.ParseKnowledgeImageReply(lfRes.Text, engine.MaxKnowledgeReplyImages)
		knowledgeText, recentArrivalImagesRequested := ParseRecentArrivalImageRequest(knowledgeText)
		modelText, adviceImage := parseAdviceImage(knowledgeText, adviceImages)
		arrivalMatched := ArrivalAnswered(ctx, &permCtx, modelText)
		recentArrivalImages, recentArrivalImagesErr := RecentArrivalImagesForTurn(ctx, &permCtx, recentArrivalImagesRequested)
		if recentArrivalImagesErr != nil {
			log.Printf("[recent-arrival] could not resolve product images for channel %s: %v", matchedChannel.ID, recentArrivalImagesErr)
		}
		modelReplyText := normalizeLangflowReply(modelText)
		replyText := modelReplyText
		// "" unless a staff member who may train the vault had a note drafted.
		noteDraft := agents.NoteDraftText(ctx, matchedChannel.TenantID, secondBrain)
		if groupAssistant {
			markGroupLinesSeen(ctx, sessionKey, unseenGroupRaw)
		}

		// Record AI spend for this chatbot turn (non-blocking). Tokens come from
		// the Langflow response when present, else are estimated from text length.
		// matchedGroup.ID is "" for 1:1 chats; whitelistRec.Name is "" for customers.
		go func(res engine.LangflowResult) {
			if !nativeTurn {
				res = langflowClient.ResolveRunUsage(context.Background(), lfCfg.APIURL, lfCfg.APIKey, flowIDToUse, res)
			}
			logChatbotAIUsage(matchedChannel.TenantID, matchedChannel.ID, payload.Sender.ID, whitelistRec.Name, agentType, matchedGroup.ID, agentPlan.AgentKey(), "", res, systemPromptToUse+langflowInput, res.Text)
		}(lfRes)

		// A receipt from this turn is authoritative even when the model omits
		// the marker, returns an empty answer, or describes the picker in prose.
		rich := strings.Contains(replyText, "[RICH_MESSAGE_SENT]")
		delivered, undelivered, known := engine.TakePromptDelivery(ctx, workKey)
		if known || (rich && !permissionHandover) {
			switch {
			case delivered:
				log.Printf("[worker] suppressing model reply after ERP picker delivery")
			case undelivered != "":
				var confirmation *models.OrderAction
				if orderactions.UsesShortConfirmation(undelivered) {
					draft, ok, err := orderactions.Pending(ctx, matchedChannel.TenantID, workKey)
					if err != nil {
						// The model has run and its receipt is taken: a retry
						// would run the turn twice. Send nothing.
						return fmt.Errorf("check the undelivered order draft: %w: %w", err, asynq.SkipRetry)
					}
					if ok && draft.Summary == undelivered && draft.ZaloUserID == payload.Sender.ID && draft.ZaloGroupID == matchedGroup.ZaloGroupID {
						confirmation = draft
					} else {
						log.Printf("[order_draft] fallback confirmation is no longer current")
						return nil
					}
				}
				if err := deliverOAOrderDraftFallback(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, undelivered, confirmation); err != nil {
					return err
				}
			case !known:
				log.Printf("[worker] suppressing model marker without an ERP delivery receipt (sender=%s)", payload.Sender.ID)
			}
			sendZaloOANoteDraft(ctx, adapter, *matchedChannel, payload.Sender.ID, secondBrain, noteDraft)
			engine.StoreAwaitingFollowup(ctx, workKey, meta.SessionTimeout)
			return nil // an email written beside is shown under the next answer: one question at a time
		}
		var emailDrafts CustomerEmailDrafts
		if noteDraft == "" { // else, as beside an order, under the next answer
			emailDrafts = customerEmails.Drafted(ctx, permCtx.InternalWorkTurnID)
		}
		if caseState.Recorded && (!caseState.Notified || strings.TrimSpace(replyText) == "" || engine.IsZaloScopeWaitReply(replyText)) {
			replyText = caseRecordedReply
			adviceImage = models.ProductAdvisoryImage{}
			knowledgeImageIDs = nil
			recentArrivalImages = nil
			lfRes.SePayReportPNG = nil
		}
		if permissionHandover {
			adviceImage = models.ProductAdvisoryImage{}
			knowledgeImageIDs = nil
			if caseState.Recorded {
				replyText = caseRecordedReply
			} else {
				var handoverErr error
				replyText, handoverErr = requestPermissionHelp()
				if handoverErr != nil {
					return handoverErr
				}
			}
		} else if !staffHandoverEligible && engine.IsZaloScopeWaitReply(replyText) {
			if canWaitForStaff && !complaintHandover {
				return enqueueZaloScopeWait(ctx, asynqClient, scopeWait, turnID)
			}
			return nil
		} else if engine.IsZaloQuietReply(replyText) {
			if emailDrafts.None() && noteDraft == "" {
				return nil
			}
			replyText = ""
		}
		if !permissionHandover && strings.TrimSpace(replyText) == "" && emailDrafts.None() && noteDraft == "" {
			log.Printf("[zalo-drop] reason=langflow_empty sender=%s flow=%s", payload.Sender.ID, flowIDToUse)
			if reply := botFailureReply(nil, true); strings.TrimSpace(reply) != "" {
				if sendErr := sendChatReply(ctx, adapter, matchedGroup.ZaloGroupID, payload.Sender.ID, reply); sendErr != nil {
					log.Printf("[worker] failed to send empty-answer fallback: %v", sendErr)
				}
			}
			if requiredStaffHandoverErr != nil {
				return requiredStaffHandoverErr
			}
			return nil
		}
		firstLine, nextLines, _ := strings.Cut(strings.TrimSpace(modelText), "\n")
		actionLine, _, _ := strings.Cut(strings.TrimSpace(nextLines), "\n")
		productAction, isProductRequest := engine.ZaloProductRequestAction(customercases.StripRefs(actionLine))
		isProductRequest = isProductRequest && strings.Trim(strings.TrimSpace(firstLine), "*`") == unansweredHandoverAction
		plainHandover := isUnansweredHandoverAction(modelText)
		lookupMiss := !permissionHandover && (isProductRequest || plainHandover) && engine.HasZaloProductLookupMiss(ctx, &permCtx)
		action := !permissionHandover && ((isProductRequest && lookupMiss) || plainHandover ||
			(staffHandoverEligible && (engine.IsZaloScopeWaitReply(replyText) || complaintHandover)))

		if !action && strings.Contains(replyText, unansweredHandoverAction) {
			replyText = botEmptyAnswerMessage
			adviceImage = models.ProductAdvisoryImage{}
			knowledgeImageIDs = nil
		}
		if action {
			actionResolved := false
			replyText = botEmptyAnswerMessage
			adviceImage = models.ProductAdvisoryImage{}
			knowledgeImageIDs = nil
			if caseState.Recorded {
				replyText = caseRecordedReply
				actionResolved = true
			} else if lookupMiss {
				if productAction == "" {
					productAction = engine.ZaloProductRequestFallback
				}
				var err error
				replyText, err = notifyUnansweredHelp(handoverQuestion(), "Chưa xác minh được hàng đáp ứng nhu cầu khách.", "", productAction, false)
				if err != nil {
					return err
				}
				actionResolved = true
			} else if engine.HasUnansweredLookup(ctx, &permCtx) {
				replyText = requestUnansweredHelp("", nil)
				actionResolved = true
			} else if unansweredEnabled {
				outcome := runHandoverOrderAction(ctx, userText, &agentPlan)
				if outcome.Handled || outcome.StaffEvidence != "" {
					replyText = requestUnansweredHelp("", &outcome)
					actionResolved = true
				}
			}
			if staffHandoverEligible && !actionResolved {
				// A trusted employee can explicitly assign work which has no MCP
				// receipt (for example, prepare a document). The marker is enough
				// only inside this addressed staff scope; customer evidence gates
				// above remain unchanged.
				replyText = requestUnansweredHelp("", nil)
			}
		}
		if requiredStaffHandoverErr != nil {
			return requiredStaffHandoverErr
		}
		arrivalAnswered = arrivalMatched && !permissionHandover && !action && !complaintHandover && replyText == modelReplyText && replyText != botEmptyAnswerMessage
		if !caseState.Recorded && !arrivalAnswered && staffHandoverEligible && !action && !complaintHandover && strings.TrimSpace(replyText) != "" {
			// A tagged staff request can describe human work even when the model
			// returned an ordinary answer instead of the handover marker. Let the
			// internal-work classifier decide; when it creates work, use the
			// configured Việc nội bộ assignee/stream route after the durable
			// reference exists. Do not implicitly broadcast ordinary staff work
			// through the customer handover group.
			saved := trackInternalWork("", userText, handoverHistory, "",
				zaloOAInternalWorkOptions{evaluateNew: true, suppressAlert: true})
			if errors.Is(trackWorkErr, engine.ErrInternalWorkPersistence) {
				return trackWorkErr
			}
			if saved.ID != "" && saved.WorkRef != "" {
				settings := engine.ParseInternalWorkAlertSettings(matchedChannel.Metadata)
				var notified bool
				if settings.Enabled {
					notified = notifyZaloOAInternalWork(ctx, *matchedChannel, settings, saved)
				} else if strings.TrimSpace(meta.HandoverAlertGroupID) != "" {
					handoff := engine.ZaloHandoverWork{NeedsAlert: true}
					notified, _ = deliverHandoverWork(&handoff, newHandoverAlert(userText, ""), saved, "unanswered", "")
				}
				replyText = zaloOAStaffWorkReply(saved, notified)
				adviceImage = models.ProductAdvisoryImage{}
				knowledgeImageIDs = nil
			}
		}
		if strings.TrimSpace(replyText) == "" && emailDrafts.None() && noteDraft == "" {
			return nil
		}

		// Only the saved receipt for this verified 1:1 turn may reach the customer.
		if complaintCases {
			if cleaned := customercases.StripRefs(replyText); cleaned != replyText {
				log.Printf("[cases] removed a case reference from the reply to %s", payload.Sender.ID)
				replyText = cleaned
				if strings.TrimSpace(replyText) == "" {
					replyText = caseRecordedReply
					adviceImage = models.ProductAdvisoryImage{}
					knowledgeImageIDs = nil
				}
			}
			if matchedGroup.ZaloGroupID == "" && isCustomer && !isWhitelisted {
				if code := customercases.TurnReceiptCode(ctx, matchedChannel.TenantID, matchedChannel.ID, payload.Sender.ID, turnID); code != "" {
					replyText += "\nMã tiếp nhận #" + code + "."
				}
			}
		}
		if matchedGroup.ZaloGroupID == "" && liveHandoverEligible {
			replyText = engine.ZaloProductRequestReply(replyText, savedProductRequest)
		}
		modelAnswers := replyText == modelReplyText
		if !action && !permissionHandover { // else it is ours, and may be an order to confirm as it was staged
			replyText = channels.ZaloPlainText(replyText)
		}
		if !action && !permissionHandover && !caseState.Recorded && replyText != botEmptyAnswerMessage && strings.TrimSpace(replyText) != "" {
			// What the agent says about a work, beside how its card stands.
			if status := engine.QuotedWorkStatus(ctx, matchedChannel.TenantID, quotedWorks); status != "" {
				replyText = strings.TrimSpace(replyText) + "\n\n" + status
			}
		}
		replyText = emailDrafts.Under(replyText)

		// Handover and work classification may have waited on another model.
		// Recheck that this chat still gets the answer before storing or sending
		// it: AI Agents on and, in a group, the sender and the ERP data used;
		// in a 1:1 chat that runs personal assistants or trains the second
		// brain, whose they are.
		sendRecheck := func(ctx context.Context) (bool, error) {
			if groupEvent {
				return currentOAGroupReplyAllowed(ctx, *matchedChannel, groupAccess, &permCtx)
			}
			if ok, err := zaloOAAssistantsStill(ctx, *matchedChannel, payload.Sender.ID, permCtx.Assistants); err != nil || !ok {
				return false, err
			}
			if ok, err := zaloOATrainerStill(ctx, *matchedChannel, payload.Sender.ID, permCtx.SecondBrain); err != nil || !ok {
				return false, err
			}
			return agents.Enabled(ctx, matchedChannel.TenantID)
		}
		allowed, err := sendRecheck(ctx)
		if err != nil {
			return fmt.Errorf("recheck Zalo OA reply: %w", err)
		}
		if !allowed {
			return nil
		}
		// A staff member may have answered a customer while the agent wrote. Only
		// words are kept back: what the turn did or asks to choose is told, and so
		// is all of a turn that may have agreed a price.
		if modelAnswers && !isWhitelisted && !action && !permissionHandover && !caseState.Recorded && noteDraft == "" && emailDrafts.None() &&
			zaloColleague(ctx, *matchedChannel, zaloCreds, matchedGroup.ZaloGroupID, meta, payload).Answered() &&
			!zaloTurnLeavesChoice(ctx, matchedChannel.TenantID, workKey) && !salesmissions.Negotiating(ctx, matchedChannel.TenantID, customerCodes) {
			log.Printf("[intake] channel %s keeps its answer to message %s back: staff answered it", matchedChannel.ID, payload.Message.MsgID)
			return nil
		}
		// A send held up by a token refresh asks the same question again.
		ctx = channels.WithSendRecheck(ctx, sendRecheck)
		// replyText stays what the agent said: its pictures depend on it.
		firstText, noteText := withZaloOANoteDraft(replyText, noteDraft)

		// Legacy raw history in Astra (see the user message above). The reply
		// is recorded in chat memory by the adapter when it is sent.
		if cfg.AstraRawChatHistoryWrite {
			go func() {
				err := engine.SaveChatMessage(context.Background(), meta.AstraDBAPIEndpoint, meta.AstraDBToken, meta.AstraDBKeyspace, meta.AstraDBCollection, engine.ChatMessage{
					ZaloUserID: payload.Sender.ID,
					SessionID:  activeSessionID,
					Role:       "assistant",
					Content:    firstText,
				}, astraEmbedder)
				if err != nil {
					log.Printf("[worker] failed to save assistant message to Astra DB: %v", err)
				}
			}()
		}

		// 3. Send message back to Zalo
		var sendErr error
		if matchedGroup.ZaloGroupID != "" {
			sendErr = adapter.SendGroupMessage(ctx, matchedGroup.ZaloGroupID, firstText)
		} else {
			sendErr = adapter.SendTextMessage(ctx, payload.Sender.ID, firstText)
		}
		if errors.Is(sendErr, channels.ErrSendNoLongerAllowed) {
			return nil
		}
		if errors.Is(sendErr, channels.ErrPartiallySent) {
			// Part of the reply is in the chat: a retry would repeat it.
			return fmt.Errorf("failed to send the rest of a reply to Zalo: %w: %w", sendErr, asynq.SkipRetry)
		}
		if sendErr != nil {
			return fmt.Errorf("failed to send reply to Zalo: %w", sendErr)
		}
		if err := customerEmails.Shown(ctx, emailDrafts.IDs(), time.Now()); err != nil {
			log.Printf("[customer-email] channel %s: note what was shown: %v", matchedChannel.ID, err)
		}
		if matchedGroup.ZaloGroupID == "" && noteText != "" {
			if err := adapter.SendTextMessage(ctx, payload.Sender.ID, noteText); errors.Is(err, channels.ErrSendNoLongerAllowed) {
				return nil
			} else if err != nil {
				// The first message reached Zalo. A retry would repeat it.
				return fmt.Errorf("failed to send the note draft to Zalo: %w: %w", err, asynq.SkipRetry)
			}
		}
		if len(lfRes.SePayReportPNG) > 0 && !action && !permissionHandover && modelAnswers {
			reportAuthorizer, _ := agents.RuntimeFor(agents.RuntimeNative)
			if err := sendZaloOASePayReport(channels.WithSendRecheck(agentCtx, sendRecheck), adapter, reportAuthorizer, agentInput, matchedGroup.ZaloGroupID, lfRes.SePayReportPNG); err != nil {
				log.Printf("[sepay] OA report image delivery unavailable for channel %s", matchedChannel.ID)
			}
			return nil
		}
		if payload.SignatureVerified && !action && !permissionHandover && modelAnswers && replyText != botEmptyAnswerMessage {
			for _, image := range recentArrivalImages {
				if err := sendAdviceImage(ctx, adapter, matchedChannel.TenantID, payload.Sender.ID, matchedGroup.ZaloGroupID, image); err != nil {
					log.Printf("[recent-arrival] image %s failed for channel %s: %v", image.ID, matchedChannel.ID, err)
				}
			}
		}
		knowledgeImageAttempted := false
		if !recentArrivalImagesRequested && rules.KnowledgeImages && replyText != botEmptyAnswerMessage && len(knowledgeImageIDs) > 0 {
			var err error
			knowledgeImageAttempted, err = sendKnowledgeImage(ctx, adapter, matchedChannel.TenantID, agentType, payload.Sender.ID, matchedGroup.ZaloGroupID, knowledgeImageIDs)
			if err != nil {
				log.Printf("[knowledge] image delivery failed for channel %s: %v", matchedChannel.ID, err)
			}
		}
		if !recentArrivalImagesRequested && !knowledgeImageAttempted && adviceImage.ID != "" && replyText != botEmptyAnswerMessage {
			if err := sendAdviceImage(ctx, adapter, matchedChannel.TenantID, payload.Sender.ID, matchedGroup.ZaloGroupID, adviceImage); err != nil {
				log.Printf("[product-advisory] image %s failed for channel %s: %v", adviceImage.ID, matchedChannel.ID, err)
			}
		}

		if groupAssistant {
			rememberGroupLine(ctx, sessionKey, newGroupLine("Bot", groupRoleBot, replyText), false, sessionTTL)
		}
		log.Printf("[worker] successfully replied to user %s via Langflow", payload.Sender.ID)
		return nil
	}
}

// waitForZaloSessionLock polls for up to 30 seconds so queued turns can reuse
// the state created by the turn ahead of them.
func waitForZaloSessionLock(ctx context.Context, key string) (string, error) {
	return waitZaloLock(ctx, key, zaloLockWait)
}

const (
	zaloLockWait = 30 * time.Second
	// zaloLastLockWait outlasts a turn ahead with the longest native run.
	zaloLastLockWait = native.DefaultTurnTimeout + engine.SessionLockTTL
)

// waitForZaloTurnLock is waitForZaloSessionLock for a customer's message. A
// wait that ends without the lock uses up one of the message's few attempts
// (ZaloWebhookMaxRetry), and after the last nobody answers it: the last one
// waits until the turn ahead, a native agent's too, must be over.
func waitForZaloTurnLock(ctx context.Context, key string) (string, error) {
	return waitZaloLock(ctx, key, zaloTurnLockWait(isLastAttempt(ctx)))
}

func zaloTurnLockWait(lastAttempt bool) time.Duration {
	if lastAttempt {
		return zaloLastLockWait
	}
	return zaloLockWait
}

func waitZaloLock(ctx context.Context, key string, wait time.Duration) (string, error) {
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if token, ok := engine.AcquireSessionLock(waitCtx, key); ok {
			return token, nil
		}
		select {
		case <-ticker.C:
		case <-waitCtx.Done():
			return "", fmt.Errorf("waiting for Zalo session lock %s: %w", key, waitCtx.Err())
		}
	}
}

func openZaloSession(ctx context.Context, sessionKey, workKey, groupID string, ttl time.Duration) (string, bool, error) {
	if db.RedisClient == nil {
		return uuid.NewString(), true, nil
	}
	if workKey != sessionKey {
		// Per-sender locks allow parallel turns, but the session ID is shared.
		// Keep the activation lock outside the keys reset when opening a group.
		key := "zalo_activation_lock:" + sessionKey
		token, err := waitForZaloSessionLock(ctx, key)
		if err != nil {
			return "", false, err
		}
		defer engine.ReleaseSessionLock(context.WithoutCancel(ctx), key, token)
		id, err := db.RedisClient.Get(ctx, sessionKey).Result()
		if err == nil && id != "" {
			return id, false, nil
		}
		if err != nil && !errors.Is(err, redis.Nil) {
			return "", false, fmt.Errorf("read current Zalo session: %w", err)
		}
	}

	// The key is reused across conversations. Clear stale flow state before
	// publishing the new session ID.
	var err error
	if groupID != "" && engine.PerSenderGroupSessions() {
		err = engine.ResetGroupSessionForOpen(ctx, groupID)
	} else {
		err = engine.ClearSessionState(ctx, sessionKey)
	}
	if err != nil {
		return "", false, fmt.Errorf("reset state before opening Zalo session: %w", err)
	}
	id := uuid.NewString()
	if err := db.RedisClient.Set(ctx, sessionKey, id, ttl).Err(); err != nil {
		return "", false, fmt.Errorf("store new Zalo session: %w", err)
	}
	return id, true, nil
}

// teardownSession clears a finished session's Redis state. When per-sender group
// sessions are enabled, a group's flow-state sidecars live under
// "...:group:<gid>:user:<sender>", so a single ClearSessionState(base) would
// miss every member's sidecars; wipe the whole group instead (the base
// activation key is group-level, so ending it ends the session for everyone).
// For 1:1 chats — and whenever the feature is off — this falls back to the exact
// ClearSessionState(sessionKey), i.e. today's behaviour byte-for-byte.
func teardownSession(ctx context.Context, sessionKey, zaloGroupID string) error {
	if zaloGroupID != "" && engine.PerSenderGroupSessions() {
		_, err := engine.ClearGroupSessionState(ctx, zaloGroupID)
		if err != nil {
			log.Printf("[worker] failed to clear group session state for group %s: %v", zaloGroupID, err)
		}
		return err
	}
	err := engine.ClearSessionState(ctx, sessionKey)
	if err != nil {
		log.Printf("[worker] failed to clear session state for key %s: %v", sessionKey, err)
	}
	return err
}

// oaTimeoutNoticeOn reports whether a Zalo OA channel sends a message when a
// session closes after the idle timeout. Unset means on.
func oaTimeoutNoticeOn(meta ChannelMetadata) bool {
	return meta.SessionTimeoutNotice == nil || *meta.SessionTimeoutNotice
}

// HandleSessionTimeoutTask processes the session timeout delayed task
func HandleSessionTimeoutTask(cfg *config.Config) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var payload SessionTimeoutPayload
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return fmt.Errorf("json.Unmarshal failed: %v: %w", err, asynq.SkipRetry)
		}

		log.Printf("[worker] processing session timeout check for session %s (key: %s)", payload.SessionID, payload.SessionKey)

		if db.RedisClient == nil {
			log.Printf("[worker] RedisClient is nil, cannot process session timeout")
			return nil
		}

		val, err := db.RedisClient.Get(ctx, payload.SessionKey).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			// Redis could not tell: retry before anything is torn down.
			return fmt.Errorf("read Zalo OA session: %w", err)
		}
		if err != nil || val == "" {
			// Session already expired or deleted, nothing to do
			log.Printf("[worker] session %s already expired or deleted from Redis", payload.SessionID)
			return nil
		}

		if val != payload.SessionID {
			// The session key now holds a different session ID (a new session was started)
			log.Printf("[worker] session ID mismatch (current: %s, task: %s), skipping timeout", val, payload.SessionID)
			return nil
		}

		// Check remaining TTL. If it has been extended, skip timeout.
		ttl, err := db.RedisClient.TTL(ctx, payload.SessionKey).Result()
		if err != nil {
			return fmt.Errorf("failed to get session TTL: %w", err)
		}

		if ttl > engine.ChatSessionIdleWindow {
			log.Printf("[worker] session %s was extended (remaining TTL: %v), skipping timeout", payload.SessionID, ttl)
			return nil
		}

		// A delayed timeout must honor the group's current classification and
		// sender access. The group may have been archived or reclassified, or the
		// sender may have become staff, since the session opened.
		var ch models.Channel
		noticeAllowed := true
		if payload.ZaloGroupID != "" {
			ch, noticeAllowed, err = currentOAGroupTimeoutAccess(ctx, payload)
			if err != nil {
				return fmt.Errorf("revalidate Zalo OA timeout group access: %w", err)
			}
		}

		perSenderGroup := payload.ZaloGroupID != "" && engine.PerSenderGroupSessions()

		// Load the 1:1 channel before the teardown: a database error retries
		// the whole timeout instead of closing the session quietly.
		if ch.ID == "" && !payload.Quiet {
			err := db.DB.WithContext(ctx).Where("id = ? AND is_active = true", payload.ChannelID).First(&ch).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				log.Printf("[worker] channel not found or inactive: %v", err)
				// Closed with the same fence as below: a session extended or
				// replaced during the read above is kept.
				if _, err := closeIdleZaloOASession(ctx, payload.SessionKey, payload.SessionID, perSenderGroup); err != nil {
					return fmt.Errorf("close the idle Zalo OA session: %w", err)
				}
				return nil
			}
			if err != nil {
				return fmt.Errorf("load Zalo OA channel for session timeout: %w", err)
			}
			// With AI Agents off no bot says goodbye (a group was asked above).
			if noticeAllowed, err = agentswitch.Enabled(db.DB.WithContext(ctx), ch.TenantID); err != nil {
				return fmt.Errorf("read the AI Agents switch for session timeout: %w", err)
			}
		}

		// Close the session: delete the session key AND every sidecar
		// flow-state key so an idle timeout leaves nothing for the next
		// conversation to resume (matches the end-keyword / HANDOVER / CASUAL
		// teardown). The customer may have written while the checks above
		// ran, so this happens in one Redis step, and only while the key
		// still holds this session and is still idle: a session that was
		// just extended or replaced is never torn down.
		closed, err := closeIdleZaloOASession(ctx, payload.SessionKey, payload.SessionID, perSenderGroup)
		if err != nil {
			return fmt.Errorf("close the idle Zalo OA session: %w", err)
		}
		if !closed {
			log.Printf("[worker] session %s changed before its idle close, skipping timeout", payload.SessionID)
			return nil
		}
		if payload.Quiet || !noticeAllowed {
			log.Printf("[worker] closed session %s quietly after idle timeout", payload.SessionID)
			return nil
		}

		credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
		if err != nil {
			log.Printf("[worker] failed to decrypt credentials for channel %s: %v", payload.ChannelID, err)
			return nil
		}

		var zaloCreds channels.ZaloOACredentials
		if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
			log.Printf("[worker] failed to unmarshal credentials: %v", err)
			return nil
		}

		// Read the channel's current settings, so turning the message off or
		// editing it applies to sessions that are already open.
		// The payload's text is only a fallback for unreadable metadata.
		timeoutMsg := payload.TimeoutMessage
		var meta ChannelMetadata
		if ch.Metadata == "" || json.Unmarshal([]byte(ch.Metadata), &meta) == nil {
			if !oaTimeoutNoticeOn(meta) {
				log.Printf("[worker] closed session %s after idle timeout; timeout message is off", payload.SessionID)
				return nil
			}
			timeoutMsg = strings.TrimSpace(meta.SessionTimeoutMessage)
		}
		if timeoutMsg == "" {
			timeoutMsg = cfg.ChatbotSessionTimeoutMessage
		}

		adapter := zalotoken.NewAdapter(ch.ID, zaloCreds, cfg.EncryptionKey)

		// The goodbye belongs to the session it closed. Asked right before
		// the send, and again before a resend after a token refresh.
		still := func(ctx context.Context) (bool, error) {
			return zaloOAGoodbyeStillWanted(ctx, payload)
		}
		if wanted, err := still(ctx); err != nil || !wanted {
			if err != nil {
				// The session is already closed, so a retry would find
				// nothing to close: the goodbye is dropped, not sent unchecked.
				return fmt.Errorf("recheck the Zalo OA idle goodbye: %w: %w", err, asynq.SkipRetry)
			}
			log.Printf("[worker] session %s: the chat moved on, idle goodbye not sent", payload.SessionID)
			return nil
		}
		sendCtx := channels.WithSendRecheck(ctx, still)

		var sendErr error
		if payload.ZaloGroupID != "" {
			sendErr = adapter.SendGroupMessage(sendCtx, payload.ZaloGroupID, timeoutMsg)
		} else {
			sendErr = adapter.SendMessage(sendCtx, payload.ZaloUserID, timeoutMsg)
		}

		if errors.Is(sendErr, channels.ErrSendNoLongerAllowed) {
			log.Printf("[worker] session %s: the chat moved on during the send, idle goodbye dropped", payload.SessionID)
			return nil
		}
		if sendErr != nil {
			log.Printf("[worker] failed to send session timeout message: %v", sendErr)
			return sendErr
		}

		log.Printf("[worker] successfully sent timeout message and closed session %s", payload.SessionID)
		return nil
	}
}

// allowedBrandSet returns the set of permitted brand (nhãn hiệu) names, lowercased,
// for a resource — or nil when there is no brand restriction (all brands allowed).
// A nil set makes brandAllowedBySet a no-op so legacy inventory sums are unchanged.
func allowedBrandSet(permCtx *engine.GroupPermissionContext, resource string) map[string]struct{} {
	if permCtx == nil {
		return nil
	}
	brands, allBrands := permCtx.ResolveBrandFilter(resource)
	if allBrands || len(brands) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(brands))
	for _, b := range brands {
		if v := strings.ToLower(strings.TrimSpace(b)); v != "" {
			set[v] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// brandAllowedBySet reports whether a product's brand passes the boundary.
// nil/empty set = no restriction → always allowed (exact, case-insensitive match).
func brandAllowedBySet(set map[string]struct{}, brand string) bool {
	if len(set) == 0 {
		return true
	}
	_, ok := set[strings.ToLower(strings.TrimSpace(brand))]
	return ok
}

func sumInventoryByMaCha(ctx context.Context, tenantID string, permCtx *engine.GroupPermissionContext, maCha string) (float64, error) {
	// 1. Fetch child products from Astra DB
	childProducts, err := getProductsByMaChaFromCache(ctx, tenantID, maCha)
	if err != nil {
		return 0, err
	}

	// 2. Fetch allowed product groups + brand boundary for "inventory" resource
	canView, _, allowedGroups := permCtx.IsResourceAllowed("inventory")
	if !canView {
		return 0, fmt.Errorf("inventory access denied")
	}
	allowedBrands, allBrands := permCtx.ResolveBrandFilter("inventory")

	// Collect original-case SKUs (ERP MA_HANG is case-sensitive). Dedup, preserve
	// first-seen order.
	var allowedSKUs []string
	seen := make(map[string]struct{})
	for _, p := range childProducts {
		sku := strings.TrimSpace(getMapString(p, "MA", "code", "ma"))
		group := getMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group")

		brand := getMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name")
		if engine.WarehouseProductAllowed(group, brand, allowedGroups, allowedBrands, allBrands) && sku != "" {
			if _, dup := seen[sku]; dup {
				continue
			}
			seen[sku] = struct{}{}
			allowedSKUs = append(allowedSKUs, sku)
		}
	}

	if len(allowedSKUs) == 0 {
		return 0, errNoVisibleStock
	}

	// 3. Load ERP credentials
	cfg, _ := config.Load()
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return 0, err
	}

	if erpURL == "" {
		return 0, fmt.Errorf("Cloudify inventory URL is not configured")
	}

	client := &pkg.CloudifyClient{
		BaseURL:  erpURL,
		DB:       erpDB,
		Login:    erpLogin,
		Password: erpPassword,
	}

	totals, err := engine.WarehouseAvailableStock(ctx, client, allowedSKUs)
	if err != nil {
		return 0, err
	}
	var totalStock float64
	for _, sku := range allowedSKUs {
		totalStock += totals[sku]
	}

	return totalStock, nil
}

func getProductsByMaChaFromCache(ctx context.Context, tenantID, maCha string, scopes ...func(*gorm.DB) *gorm.DB) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	err := db.DB.WithContext(ctx).Scopes(scopes...).
		Where("tenant_id = ? AND ma_cha = ?", tenantID, maCha).
		Limit(100).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query failed: %w", err)
	}

	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		})
	}
	return results, nil
}

func sendProductDetailsDirectly(ctx context.Context, adapter *channels.ZaloOAAdapter, tenantID, sku, zaloGroupID, senderID string, permissions *engine.GroupPermissionContext) {
	var p models.CachedProduct
	if err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).Where("tenant_id = ? AND ma = ?", tenantID, sku).First(&p).Error; err != nil {
		log.Printf("[worker] error finding cached product details: %v", err)
		_ = adapter.SendMessage(ctx, senderID, "Không tìm thấy thông tin chi tiết cho mã SKU: "+sku)
		return
	}
	allowed, _, groups := permissions.IsResourceAllowed("products")
	brands, allBrands := permissions.ResolveBrandFilter("products")
	if !allowed || !engine.WarehouseProductAllowed(p.LIST_TEN_NHOM_VTHH, p.NHAN_HIEU_NAME, groups, brands, allBrands) {
		_ = sendChatReply(ctx, adapter, zaloGroupID, senderID, "Không tìm thấy thông tin chi tiết cho mã SKU: "+sku)
		return
	}

	// Format price nicely
	priceStr := "Liên hệ"
	if p.DON_GIA_BAN > 0 {
		priceStr = fmt.Sprintf("%.0fđ", p.DON_GIA_BAN)
	}

	// Format weight
	weightStr := "1.0 kg" // default fallback

	// Construct detail message
	name := p.TEN_DONG_BO_WEB
	if name == "" {
		name = p.TEN
	}

	var detailMsg strings.Builder
	detailMsg.WriteString("Thông tin chi tiết sản phẩm:\n")
	detailMsg.WriteString(fmt.Sprintf("- Mã sản phẩm/SKU: %s\n", p.MA))
	detailMsg.WriteString(fmt.Sprintf("- Tên sản phẩm: %s\n", name))
	detailMsg.WriteString(fmt.Sprintf("- Đơn giá bán: %s\n", priceStr))
	detailMsg.WriteString(fmt.Sprintf("- Đơn vị tính (DVT): %s\n", p.DVT))
	detailMsg.WriteString(fmt.Sprintf("- Trọng lượng: %s\n", weightStr))
	if p.THUOC_TINH_1 != "" {
		detailMsg.WriteString(fmt.Sprintf("- Thuộc tính 1: %s\n", p.THUOC_TINH_1))
	}
	if p.THUOC_TINH_2 != "" {
		detailMsg.WriteString(fmt.Sprintf("- Thuộc tính 2: %s\n", p.THUOC_TINH_2))
	}

	reply := detailMsg.String()
	if zaloGroupID != "" {
		_ = adapter.SendGroupMessage(ctx, zaloGroupID, reply)
	} else {
		_ = adapter.SendMessage(ctx, senderID, reply)
	}
}

// priceRangeReplyByWebName builds a price-range reply for ONE exact product-line
// web name, reading the local product cache (the same source the `products`
// resource uses) and the canonical engine price formatter. Variants the caller
// is not permitted to see (product-group scope) are excluded. Returns "" when no
// priced variant is visible, so the caller can fall back to the stock picker
// instead of sending an empty or misleading reply.
func priceRangeReplyByWebName(ctx context.Context, tenantID string, permCtx *engine.GroupPermissionContext, webName string) (string, error) {
	var products []models.CachedProduct
	err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).
		Where("tenant_id = ? AND ten_dong_bo_web = ?", tenantID, webName).
		Limit(200).Find(&products).Error
	if err != nil {
		return "", fmt.Errorf("price cache query failed: %w", err)
	}
	if len(products) == 0 {
		return "", nil
	}

	_, _, allowedGroups := permCtx.IsResourceAllowed("products")
	brandSet := allowedBrandSet(permCtx, "products")
	prices := make([]float64, 0, len(products))
	for _, p := range products {
		if !isProductGroupAllowed(p.LIST_TEN_NHOM_VTHH, allowedGroups) {
			continue
		}
		if !brandAllowedBySet(brandSet, p.NHAN_HIEU_NAME) {
			continue
		}
		if p.DON_GIA_BAN > 0 {
			prices = append(prices, p.DON_GIA_BAN)
		}
	}
	if len(prices) == 0 {
		return "", nil
	}

	minP, maxP := engine.PriceRangeOfPrices(prices)
	label := engine.FormatPriceRange(minP, maxP)
	return fmt.Sprintf("Giá %s: %s. Nếu anh/chị cần giá đúng theo màu + size cụ thể thì cho mình biết nhé.", webName, label), nil
}

// isProductGroupAllowed reports whether a product's group falls within the
// permitted product groups. An empty allow-list means all groups are allowed
// (no group restriction configured). Match is case-insensitive substring, the
// same rule sumInventoryByMaChaAndWebName applies.
func isProductGroupAllowed(group string, allowedGroups []string) bool {
	if len(allowedGroups) == 0 {
		return true
	}
	gLower := strings.ToLower(group)
	for _, allowed := range allowedGroups {
		if strings.Contains(gLower, strings.ToLower(allowed)) {
			return true
		}
	}
	return false
}

func getMapString(m map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if val, ok := m[k]; ok && val != nil {
			if s, ok := val.(string); ok {
				return s
			}
			return fmt.Sprintf("%v", val)
		}
	}
	return ""
}

func getMapFloat(m map[string]interface{}, keys ...string) float64 {
	for _, k := range keys {
		if val, ok := m[k]; ok && val != nil {
			switch v := val.(type) {
			case float64:
				return v
			case float32:
				return float64(v)
			case int:
				return float64(v)
			case int64:
				return float64(v)
			case string:
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					return f
				}
			}
		}
	}
	return 0
}

func loadCloudifyCredentials(tenantID string, cfg *config.Config) (erpURL, erpDB, erpLogin, erpPassword string, err error) {
	settings := map[string]*string{
		"erp_api_url":      &erpURL,
		"erp_api_db":       &erpDB,
		"erp_api_username": &erpLogin,
	}
	for key, dst := range settings {
		var s models.AppSetting
		if e := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&s).Error; e == nil {
			*dst = strings.TrimSpace(s.ValuePlain)
		}
	}

	var pwSetting models.AppSetting
	if e := db.DB.Where("tenant_id = ? AND setting_key = 'erp_api_password'", tenantID).First(&pwSetting).Error; e == nil {
		if len(pwSetting.ValueEncrypted) > 0 {
			decrypted, decErr := pkg.Decrypt(pwSetting.ValueEncrypted, cfg.EncryptionKey)
			if decErr != nil {
				err = fmt.Errorf("decrypt ERP password: %w", decErr)
				return
			}
			erpPassword = string(decrypted)
		} else {
			erpPassword = pwSetting.ValuePlain
		}
	}

	return
}

// classifyMessageIntent labels a message outside group assistant mode.
// history, when set, loads the last turns of the session so the model can tell
// a reply to the bot's own question from small talk. It is only called when
// the model is, so the fast paths below cost no database read.
func classifyMessageIntent(ctx context.Context, tenantID, message string, history func() []chatmemory.RecentTurn, batchContext, senderRule string, businessRouting bool) (string, error) {
	// 0. Fast-path: structural disambiguation reply (digit 1–9 or SPxxxxxx[_TL])
	//    must not be re-classified by the LLM. The classifier prompt teaches
	//    short tokens like "1"/"dạ"/"ok" as CASUAL and skip the customer's pick.
	if isDisambiguationReply(message) {
		return "IN_SCOPE", nil
	}
	// Everything else is the classifier's call (MCP-first: no keyword lists).
	var recent []chatmemory.RecentTurn
	if history != nil {
		recent = history()
	}
	content, err := classifyWithTaskPrompt(ctx, tenantID, engine.PromptIntentClassifier, intentClassifierInput(recent, message)+batchContext, businessRouting, senderRule)
	if err != nil || content == "" {
		return "IN_SCOPE", err
	}
	return parseMessageIntent(content, message), nil
}

// classifyWithTaskPrompt asks the tenant's AI provider to label input with
// the given task prompt and returns the raw answer. It returns "" without an
// error when no provider is configured, so each caller picks its own fallback.
func classifyWithTaskPrompt(ctx context.Context, tenantID, promptKey, input string, businessRouting bool, rules ...string) (string, error) {
	// Resolve the tenant's AI provider (settings → key → model → base URL).
	cfg, _ := config.Load()
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, promptKey)
	if err != nil {
		return "", err
	}
	if resolved.Client == nil {
		return "", nil
	}
	systemPrompt := engine.BuildTaskPrompt(tenantID, promptKey, nil)
	if businessRouting {
		systemPrompt += "\n\n" + engine.TaskPromptText(tenantID, engine.PromptBusinessScope)
	}
	if promptKey == engine.PromptIntentClassifier || promptKey == engine.PromptGroupClassifier {
		systemPrompt += "\n\n" + engine.ZaloTurnClassificationGuide + "\n\n" + engine.TenantToolText(ctx, tenantID, engine.PromptToolArrivalClassify, nil)
	}
	for _, rule := range rules {
		if rule != "" {
			systemPrompt += "\n\n" + rule
		}
	}

	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := resolved.Client.AnalyzeChat(testCtx, systemPrompt, input)
	engine.RecordAITask(ctx, tenantID, promptKey, resolved, resp, err)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

// classifyGroupMessage decides whether the bot answers a message in group
// assistant mode. The classifier sees the recent group log, so members
// talking to each other stay CASUAL (silent). Without a working classifier
// the bot answers only obvious business questions: answering every message
// in a busy group would be worse than missing one.
func classifyGroupMessage(ctx context.Context, tenantID, workKey string, recent []groupLine, name, role, message, batchContext string, businessRouting bool) string {
	if isDisambiguationReply(message) && hasPendingOptions(ctx, workKey) {
		return "IN_SCOPE"
	}
	content, err := classifyWithTaskPrompt(ctx, tenantID, engine.PromptGroupClassifier, groupClassifierInput(recent, name, role, message)+batchContext, businessRouting)
	if err != nil {
		log.Printf("[group-assistant] classifier error: %v; staying silent", err)
	}
	if label := parseGroupIntent(content); label != "" {
		return label
	}
	return "CASUAL"
}

// parseGroupIntent reads the group classifier's label as given. Unlike
// parseMessageIntent it does not turn questions into IN_SCOPE: in a group
// most questions are for other members. "" means no usable answer.
func parseGroupIntent(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		if idx := strings.LastIndex(content, "```"); idx != -1 {
			content = content[:idx]
		}
		content = strings.TrimSpace(content)
	}
	var parsed struct {
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		parsed.Label = content
	}
	switch label := strings.ToUpper(strings.TrimSpace(parsed.Label)); label {
	case "IN_SCOPE", "HANDOVER", "CASUAL", "OUT_OF_SCOPE":
		return label
	}
	return ""
}

func parseMessageIntent(content, message string) string {
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		if idx := strings.LastIndex(content, "```"); idx != -1 {
			content = content[:idx]
		}
		content = strings.TrimSpace(content)
	}

	var parsed struct {
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		parsed.Label = content // Accept bare labels as well as the requested JSON.
	}

	switch label := strings.ToUpper(strings.TrimSpace(parsed.Label)); label {
	case "HANDOVER":
		return label
	case "CASUAL", "OUT_OF_SCOPE":
		// These are product categories, even when the classifier assumes
		// the requested category is outside the bot's current permissions.
		text := strings.ToLower(message)
		if strings.Contains(text, "mũ nguyên đầu") || strings.Contains(text, "mũ nửa đầu") {
			return "IN_SCOPE"
		}
		if label == "OUT_OF_SCOPE" || !strings.ContainsAny(message, "?？") {
			return label
		}
	}
	return "IN_SCOPE"
}

func parseAttachmentText(atts []ZaloWebhookAttachment) string {
	var sb strings.Builder
	for _, att := range atts {
		switch att.Type {
		case "location":
			sb.WriteString(fmt.Sprintf("\n[Vị trí: vĩ độ %s, kinh độ %s]", att.Payload.Coordinates.Latitude, att.Payload.Coordinates.Longitude))
		case "file":
			sb.WriteString("\n[Tệp đính kèm]")
		case "link":
			// Check if description contains business card JSON
			if strings.Contains(att.Payload.Description, "phone") && strings.Contains(att.Payload.Description, "qrCodeUrl") {
				var bizCard struct {
					Phone     string `json:"phone"`
					QRCodeURL string `json:"qrCodeUrl"`
				}
				if err := json.Unmarshal([]byte(att.Payload.Description), &bizCard); err == nil {
					sb.WriteString(fmt.Sprintf("\n[Danh thiếp: SĐT %s, QR: %s]", bizCard.Phone, bizCard.QRCodeURL))
					continue
				}
			}
			sb.WriteString(fmt.Sprintf("\n[Liên kết: %s - %s]", att.Payload.Description, att.Payload.URL))
		}
	}
	return sb.String()
}

// logChatbotAIUsage records the estimated (or real) AI spend for a single Zalo
// OA chatbot turn. It never blocks the reply path: failures are only logged.
// When the Langflow response carried real token usage it is used verbatim;
// otherwise tokens are estimated from text length (a lower bound, since history
// and RAG context injected inside Langflow are invisible to the backend).
func logChatbotAIUsage(tenantID, channelID, senderID, senderName, agentType, groupID, agentKey, task string, res engine.LangflowResult, promptText, replyText string) {
	provider, model := res.Provider, res.Model
	inTok, outTok := res.InputTokens, res.OutputTokens

	if !res.HasUsage {
		inTok = ai.EstimateTokens(promptText)
		outTok = ai.EstimateTokens(replyText)
	}

	// GMF (public) customers aren't in the whitelist, so senderName arrives empty.
	// Bake their display name in now (zalo_customers, else whitelist) so the
	// per-employee cost chart shows a name — and keeps showing it even if the
	// customer is later deleted, since the log row already carries the name.
	if senderName == "" && senderID != "" {
		senderName = resolveSenderDisplayName(tenantID, senderID)
	}

	usage := models.AIUsageLog{
		ID:               pkg.NewUUID(),
		TenantID:         tenantID,
		Source:           "chatbot",
		ChannelID:        channelID,
		SenderExternalID: senderID,
		SenderName:       senderName,
		AgentType:        agentType,
		GroupID:          groupID,
		AgentKey:         agentKey,
		Task:             task,
		Provider:         provider,
		Model:            model,
		InputTokens:      inTok,
		OutputTokens:     outTok,
		CostUSD:          res.UsageResponse(inTok, outTok).UsageCostUSD(),
		CreatedAt:        time.Now(),
	}
	if err := db.DB.Create(&usage).Error; err != nil {
		log.Printf("[worker] failed to log chatbot AI usage for tenant %s: %v", tenantID, err)
	}
}

// resolveSenderDisplayName looks up a friendly name for a Zalo user ID,
// preferring the whitelist (NV employee) over zalo_customers (GMF). Returns ""
// when neither has a name, leaving the caller to keep the raw ID.
func resolveSenderDisplayName(tenantID, zaloUserID string) string {
	var wl models.ZaloWhitelist
	if err := db.DB.Select("name").
		Where("tenant_id = ? AND zalo_user_id = ? AND name <> ''", tenantID, zaloUserID).
		First(&wl).Error; err == nil && wl.Name != "" {
		return wl.Name
	}

	var cust models.ZaloCustomer
	if err := db.DB.Select("name").
		Where("tenant_id = ? AND zalo_user_id = ? AND name <> ''", tenantID, zaloUserID).
		First(&cust).Error; err == nil && cust.Name != "" {
		return cust.Name
	}

	return ""
}

// extractInventoryQueryKeyword uses LLM to identify if the message is asking for stock, and extracts the keyword.
func extractInventoryQueryKeyword(ctx context.Context, tenantID, message string) (bool, string, error) {
	resolved, err := engine.ResolveTaskClient(tenantID, engine.PromptInventoryKeyword)
	if err != nil {
		log.Printf("[worker] Failed to get AI client for extractInventoryQueryKeyword: %v", err)
		return false, "", nil
	}

	systemPrompt := engine.BuildTaskPrompt(tenantID, engine.PromptInventoryKeyword, nil)

	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	resp, err := resolved.Client.AnalyzeChat(testCtx, systemPrompt, message)
	engine.RecordAITask(ctx, tenantID, engine.PromptInventoryKeyword, resolved, resp, err)
	if err != nil {
		return false, "", err
	}

	content := strings.TrimSpace(resp.Content)
	if strings.HasPrefix(content, "```") {
		if idx := strings.Index(content, "\n"); idx != -1 {
			content = content[idx+1:]
		}
		if idx := strings.LastIndex(content, "```"); idx != -1 {
			content = content[:idx]
		}
		content = strings.TrimSpace(content)
	}

	var parsed struct {
		IsInventoryQuery bool   `json:"is_inventory_query"`
		Keyword          string `json:"keyword"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return false, "", nil
	}

	return parsed.IsInventoryQuery, parsed.Keyword, nil
}

// searchProductsByWebNameFromCache finds products in Astra DB with filter on TEN_DONG_BO_WEB column
func searchProductsByWebNameFromCache(ctx context.Context, tenantID, keyword string) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	likePattern := "%" + keyword + "%"
	// No _DK filter here: this lookup only feeds the stock picker, and _DK
	// SKUs hold real stock.
	err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND (ten_dong_bo_web LIKE ? OR ma LIKE ? OR ten LIKE ? OR ma_cha LIKE ?)", tenantID, likePattern, likePattern, likePattern, likePattern).
		Limit(100).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query failed: %w", err)
	}

	// Fallback to LLM fuzzy matching if SQL LIKE returned no results
	if len(products) == 0 {
		matchedMaCha, llmErr := engine.MatchProductCodeWithLLM(ctx, tenantID, keyword)
		if llmErr != nil {
			log.Printf("[worker] LLM fuzzy matching failed for keyword '%s': %v", keyword, llmErr)
		} else if matchedMaCha != "" {
			log.Printf("[worker] LLM fuzzy matched keyword '%s' to ma_cha '%s'", keyword, matchedMaCha)
			// Query again using the matched parent product code
			err = db.DB.WithContext(ctx).
				Where("tenant_id = ? AND ma_cha = ?", tenantID, matchedMaCha).
				Limit(100).
				Find(&products).Error
			if err != nil {
				return nil, fmt.Errorf("local MySQL cache query (LLM fallback) failed: %w", err)
			}
		}
	}

	var results []map[string]interface{}
	for _, p := range products {
		results = append(results, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		})
	}
	return results, nil
}

// sumInventoryByParentWithDKCopy sums a line picked by parent code (no web
// name) together with its "_DK" copy parent. The picker hides the copy as a
// line of its own, but its SKUs hold real stock that belongs to this line.
// Only this call site adds the copy: the by-web-name sum already reads every
// parent of the web name, copy included.
func sumInventoryByParentWithDKCopy(ctx context.Context, tenantID string, permCtx *engine.GroupPermissionContext, maCha string) (float64, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, engine.WarehouseAvailabilityTimeout)
	defer cancel()
	stock, details, err := sumInventoryByMaChaAndWebName(ctx, tenantID, permCtx, maCha, "")
	if err != nil && !errors.Is(err, errNoVisibleStock) {
		return 0, nil, err
	}
	dkParent := engine.DKCopyParentOf(maCha)
	if dkParent == strings.TrimSpace(maCha) {
		return stock, details, err
	}
	copyStock, copyDetails, copyErr := sumInventoryByMaChaAndWebName(ctx, tenantID, permCtx, dkParent, "")
	if copyErr != nil && !errors.Is(copyErr, errNoVisibleStock) {
		return 0, nil, copyErr
	}
	if err != nil && copyErr != nil {
		return 0, nil, errNoVisibleStock
	}
	return stock + copyStock, append(details, copyDetails...), nil
}

// sumInventoryByMaChaAndWebName aggregates realtime inventory by MA_CHA and optionally WEB_NAME
func sumInventoryByMaChaAndWebName(ctx context.Context, tenantID string, permCtx *engine.GroupPermissionContext, maCha string, webName string) (float64, []string, error) {
	var products []models.CachedProduct
	q := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma_cha = ?", tenantID, maCha)
	if webName != "" {
		q = q.Where("ten_dong_bo_web = ?", webName).Limit(100)
	}
	err := q.Find(&products).Error
	if err != nil {
		return 0, nil, fmt.Errorf("local MySQL cache query failed: %w", err)
	}
	// A parent picked within one web line also owns that line's SKUs under
	// its "_DK" copy parent, which pickers no longer list on their own. The
	// no-web-name case is left to its callers: the by-web postback already
	// sums every parent of the line, and sumInventoryByParentWithDKCopy adds
	// the copy for a bare parent pick.
	if dkParent := engine.DKCopyParentOf(maCha); webName != "" && dkParent != strings.TrimSpace(maCha) {
		var copies []models.CachedProduct
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma_cha = ?", tenantID, dkParent).
			Where("ten_dong_bo_web = ?", webName).Limit(100).Find(&copies).Error; err != nil {
			return 0, nil, fmt.Errorf("local MySQL cache query failed: %w", err)
		}
		seen := make(map[string]struct{}, len(products))
		for _, p := range products {
			seen[p.MA] = struct{}{}
		}
		for _, p := range copies {
			if _, dup := seen[p.MA]; !dup {
				seen[p.MA] = struct{}{}
				products = append(products, p)
			}
		}
	}
	childProducts := make([]map[string]interface{}, len(products))
	for i, p := range products {
		childProducts[i] = map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		}
	}

	// 2. Fetch allowed product groups + brand boundary for "inventory" resource
	canView, _, allowedGroups := permCtx.IsResourceAllowed("inventory")
	if !canView {
		return 0, nil, fmt.Errorf("inventory access denied")
	}
	allowedBrands, allBrands := permCtx.ResolveBrandFilter("inventory")

	// allowedSKU pairs an original-case SKU with its display name. Original case
	// matters: the ERP MA_HANG lookup is case-sensitive, so the code we send must
	// not be lowercased. Dedup on the SKU; preserve first-seen order so replies
	// are stable.
	type allowedSKU struct{ Code, Name string }
	var allowedSKUs []allowedSKU
	seen := make(map[string]struct{})
	for _, p := range childProducts {
		sku := strings.TrimSpace(getMapString(p, "MA", "code", "ma"))
		group := getMapString(p, "LIST_TEN_NHOM_VTHH", "list_ten_nhom_vthh", "group")
		name := getMapString(p, "TEN", "ten_hang", "ten")

		brand := getMapString(p, "NHAN_HIEU_NAME", "nhan_hieu_name")
		if engine.WarehouseProductAllowed(group, brand, allowedGroups, allowedBrands, allBrands) && sku != "" {
			if _, dup := seen[sku]; dup {
				continue
			}
			seen[sku] = struct{}{}
			if name == "" {
				name = sku
			}
			allowedSKUs = append(allowedSKUs, allowedSKU{Code: sku, Name: name})
		}
	}

	if len(allowedSKUs) == 0 {
		return 0, nil, errNoVisibleStock
	}

	// 3. Load ERP credentials
	cfg, _ := config.Load()
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return 0, nil, err
	}

	if erpURL == "" {
		return 0, nil, fmt.Errorf("Cloudify inventory URL is not configured")
	}

	client := &pkg.CloudifyClient{
		BaseURL:  erpURL,
		DB:       erpDB,
		Login:    erpLogin,
		Password: erpPassword,
	}

	skus := make([]string, 0, len(allowedSKUs))
	for _, sku := range allowedSKUs {
		skus = append(skus, sku.Code)
	}
	totals, err := engine.WarehouseAvailableStock(ctx, client, skus)
	if err != nil {
		return 0, nil, err
	}

	var totalStock float64
	var details []string
	for _, sku := range allowedSKUs {
		stock := totals[sku.Code]
		totalStock += stock
		details = append(details, fmt.Sprintf("- %s: %g", sku.Name, stock))
		log.Printf("[stock-pick] warehouse=%s ma_cha=%s sku=%s stock=%.1f", engine.MainWarehouseCode, maCha, sku.Code, stock)
	}

	return totalStock, details, nil
}

// getProductsByWebNameFromCache returns every cached product whose
// ten_dong_bo_web equals webName for the given tenant. Used by the web-name
// option flow to expand a single "product line" selection into the underlying
// MA_CHA list / variant SKUs.
func getProductsByWebNameFromCache(ctx context.Context, tenantID, webName string) ([]map[string]interface{}, error) {
	var products []models.CachedProduct
	err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies).
		Where("tenant_id = ? AND ten_dong_bo_web = ?", tenantID, webName).
		Limit(100).
		Find(&products).Error
	if err != nil {
		return nil, fmt.Errorf("local MySQL cache query (by web name) failed: %w", err)
	}

	results := make([]map[string]interface{}, 0, len(products))
	for _, p := range products {
		results = append(results, map[string]interface{}{
			"MA":                 p.MA,
			"ma":                 p.MA,
			"code":               p.MA,
			"ma_hang":            p.MA,
			"product_code":       p.MA,
			"TEN_DONG_BO_WEB":    p.TEN_DONG_BO_WEB,
			"TEN":                p.TEN,
			"ten":                p.TEN,
			"ten_hang":           p.TEN,
			"THUOC_TINH_1":       p.THUOC_TINH_1,
			"THUOC_TINH_2":       p.THUOC_TINH_2,
			"DON_GIA_BAN":        p.DON_GIA_BAN,
			"LINK_ANH":           p.LINK_ANH,
			"NHAN_HIEU_NAME":     p.NHAN_HIEU_NAME,
			"LIST_TEN_NHOM_VTHH": p.LIST_TEN_NHOM_VTHH,
			"KHO":                p.KHO,
			"MA_CHA":             p.MA_CHA,
			"ma_cha":             p.MA_CHA,
			"DVT":                p.DVT,
		})
	}
	return results, nil
}

// closeIdleZaloOASessionScript deletes the session key and its sidecars
// (KEYS[2..]) only while the key still holds this session and has not been
// extended past the timeout window.
var closeIdleZaloOASessionScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
	return 0
end
local ttl = redis.call('PTTL', KEYS[1])
if ttl > tonumber(ARGV[2]) then
	return 0
end
redis.call('DEL', unpack(KEYS))
return 1
`)

// closeIdleZaloOASession reports whether it closed the session, with its
// flow state. A group's session is shared by its members; with per-sender
// sessions (perSenderGroup) each member's flow state hangs off its own key,
// beside the group's shared state. The session ends for all of them, so all
// of it goes in the same step (as the group-wide clear does), never the lock
// of a turn in flight. Keys are listed before the close: a
// scan error retries the timeout with the session still open.
func closeIdleZaloOASession(ctx context.Context, sessionKey, sessionID string, perSenderGroup bool) (bool, error) {
	keys := engine.SessionStateKeys(sessionKey)
	if perSenderGroup {
		sidecars, err := engine.GroupSessionSidecarKeys(ctx, sessionKey)
		if err != nil {
			return false, err
		}
		keys = append(keys, sidecars...)
	}
	n, err := closeIdleZaloOASessionScript.Run(ctx, db.RedisClient, keys, sessionID, engine.ChatSessionIdleWindow.Milliseconds()).Int()
	return n == 1, err
}

// zaloOAGoodbyeStillWanted: no newer session started in the chat since the
// idle close, and a group still admits the sender as its customer. A Redis
// or database error is returned as such.
func zaloOAGoodbyeStillWanted(ctx context.Context, payload SessionTimeoutPayload) (bool, error) {
	_, err := db.RedisClient.Get(ctx, payload.SessionKey).Result()
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, redis.Nil) {
		return false, err
	}
	if payload.ZaloGroupID == "" {
		return true, nil
	}
	_, allowed, err := currentOAGroupTimeoutAccess(ctx, payload)
	return allowed, err
}

// currentOAGroupTimeoutAccess: whether the group's idle goodbye may still be
// sent. A channel that is gone or off closes the session quietly; a database
// error is returned as such, so the timeout is retried before anything is
// torn down.
func currentOAGroupTimeoutAccess(ctx context.Context, payload SessionTimeoutPayload) (models.Channel, bool, error) {
	var ch models.Channel
	err := db.DB.WithContext(ctx).Where("id = ? AND channel_type = ? AND is_active = true", payload.ChannelID, "zalo_oa").First(&ch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ch, false, nil
	}
	if err != nil {
		return ch, false, err
	}
	latest, enabled, err := engine.CurrentZaloGroupChannel(ctx, ch, payload.ZaloGroupID)
	if err != nil || !enabled {
		return latest, false, err
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, latest, payload.ZaloGroupID, payload.ZaloUserID)
	return latest, err == nil && access.Allowed && !access.Staff && !access.Internal, err
}

// currentOAGroupReplyAllowed: the channel still serves the group, the sender
// keeps the turn's arrival access and the ERP data the answer used. A database
// error is returned as such, so the turn is retried rather than dropped.
func currentOAGroupReplyAllowed(ctx context.Context, ch models.Channel, access engine.ZaloGroupAccess, p *engine.GroupPermissionContext) (bool, error) {
	latest, ok, err := engine.CurrentZaloGroupChannel(ctx, ch, p.ZaloGroupID)
	if err != nil || !ok {
		return false, err
	}
	matches, err := access.StillMatches(ctx, latest, p.ZaloGroupID, p.ZaloUserID)
	if err != nil || !matches {
		return false, err
	}
	if len(p.Groups) == 0 {
		return true, nil
	}
	return engine.CurrentZaloGroupERPGrant(ctx, p, access.CRMGroupID)
}
