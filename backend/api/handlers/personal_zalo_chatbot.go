package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

const (
	personalZaloTextLimit = 2000
	// personalZaloNoteReserve is what is left of the gateway's wait to show a
	// note draft, or to say that there is none, once the model ran out of time.
	personalZaloNoteReserve    = 8 * time.Second
	personalZaloRequestTimeout = 45 * time.Second
)

var personalZaloUIDPattern = regexp.MustCompile(`^[0-9]{1,64}$`)

// personalZaloGlobalIDPattern is the gateway's rule for an ID all accounts share.
var personalZaloGlobalIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

type personalZaloChatbotRequest struct {
	SchemaVersion     string    `json:"schema_version" binding:"required,oneof=personal-zalo-chatbot-v1 personal-zalo-chatbot-v2 personal-zalo-chatbot-v3 personal-zalo-internbot-v1"`
	RequestID         string    `json:"request_id" binding:"required,max=64"`
	TenantID          string    `json:"tenant_id" binding:"required,max=36"`
	ChannelID         string    `json:"channel_id" binding:"required,max=36"`
	AccountExternalID string    `json:"account_external_id" binding:"required"`
	ThreadID          string    `json:"thread_id" binding:"required"`
	ThreadType        string    `json:"thread_type"`
	SenderID          string    `json:"sender_id"`
	SenderChannelID   string    `json:"sender_channel_id,omitempty" binding:"max=36"` // Set when the sender is another account of the workspace,
	SenderAccountID   string    `json:"sender_account_id,omitempty" binding:"max=64"` // and this account.
	MessageID         string    `json:"message_id" binding:"required,max=128"`
	SentAt            time.Time `json:"sent_at" binding:"required"`
	Text              string    `json:"text"`
	BotMentioned      bool      `json:"bot_mentioned,omitempty"`
	GroupWakeText     *string   `json:"group_wake_text,omitempty"`
	InternbotText     string    `json:"internbot_text,omitempty"` // Group question after interpreting native Zalo tags.
	MultipleImages    bool      `json:"multiple_images,omitempty"`
	EphemeralImages   bool      `json:"ephemeral_images,omitempty"`
	// TextTooLong: Text is only the start of a 1:1 message that the gateway
	// cannot hand on whole (answerPersonalZaloLongText).
	TextTooLong bool `json:"text_too_long,omitempty"`

	SupportsInternbot bool      `json:"supports_internbot,omitempty"`
	SourceName        string    `json:"source_name,omitempty" binding:"max=128"`
	SenderName        string    `json:"sender_name,omitempty" binding:"max=128"`
	DeliveryReceipt   string    `json:"delivery_receipt" binding:"omitempty,uuid4"`
	DeliverySentAt    time.Time `json:"delivery_sent_at,omitempty"`
	DeliveryToken     string    `json:"delivery_token,omitempty" binding:"omitempty,max=4096"`
	DeliveryPart      string    `json:"delivery_part,omitempty" binding:"omitempty,oneof=text image"`
	DeliveryDigest    string    `json:"delivery_digest,omitempty" binding:"omitempty,len=64,hexadecimal"`

	ReconciliationProof string `json:"reconciliation_proof,omitempty" binding:"omitempty,uuid4"`

	Mentions []engine.InternalWorkMention `json:"mentions,omitempty"`

	ZaloReply            *engine.ZaloReply           `json:"zalo_reply,omitempty"`
	ZaloReplyChain       []personalZaloQuoteSource   `json:"zalo_reply_chain,omitempty" binding:"omitempty,max=8,dive"`
	ResolvedQuoteSources []personalZaloResolvedQuote `json:"-"`

	ImageAttachments    []personalZaloPhoto           `json:"image_attachments,omitempty" binding:"omitempty,max=4,dive"`
	SourceAttachments   []models.WorkAttachmentSource `json:"source_attachments,omitempty" binding:"omitempty,max=8,dive"`
	ImageContext        string                        `json:"-"`
	CurrentVideoContext string                        `json:"-"`
	// CurrentImageContext is what the bot read from this turn's own photos,
	// so the work recorder knows what an uncaptioned photo shows.
	CurrentImageContext  string           `json:"-"`
	WorkAttachmentNotice string           `json:"-"`
	WorkMessageID        string           `json:"-"`
	ComplaintDeliveryKey string           `json:"-"`
	WorkEvent            *casework.Result `json:"-"`
	WorkRawText          *string          `json:"-"`

	taggedHandoverEligible bool
	groupAccess            *engine.ZaloGroupAccess // Server-resolved scope, never supplied by the gateway.
	// staffSender: the sender of this 1:1 chat is staff of the channel. Set once,
	// where the turn recognises them (personalZaloOrderIdentity); every text that
	// says who is writing reads it. What they sent is fromStaff's to say, in a
	// group too.
	staffSender bool
	// sharedHistory: the agent reads the chat by the rules of every channel
	// (intake.HistorySetting, personalZaloHistory). Set where the sender is
	// recognised.
	sharedHistory bool
	// quotedWorks are the works that messages of this 1:1 staff turn reply to,
	// for the Đồng nghiệp agent; quotedWorkMessages are those messages' IDs.
	quotedWorks        []engine.QuotedWork
	quotedWorkMessages []string

	// RecentImageReads is what was read from photos in RecentMessages, by
	// message ID (personal_zalo_recent_images.go).
	RecentImageReads map[string]string `json:"-"`

	// RecentMessages contains the group history or direct chat, oldest first.
	// A collected turn can include replies sent while Internbot was waiting.
	RecentMessages []personalZaloRecentMessage `json:"recent_messages,omitempty" binding:"omitempty,max=30,dive"`
	// ManualReplyAt is when a staff member last wrote by hand in this 1:1 chat,
	// on Zalo or on the Tin nhắn page; zero when the gateway knows of none.
	ManualReplyAt time.Time `json:"manual_reply_at,omitempty"`

	SupportsInternbotCollection bool                        `json:"supports_internbot_collection,omitempty"`
	SupportsTurnCollection      bool                        `json:"supports_turn_collection,omitempty"`
	TurnCollectionMode          string                      `json:"turn_collection_mode,omitempty" binding:"omitempty,oneof=chatbot internbot"`
	TurnMessages                []personalZaloRecentMessage `json:"turn_messages,omitempty" binding:"omitempty,max=15,dive"`
	// InternbotTurnMessages is one customer's collected speaking turn, oldest
	// first and including the request's anchor message as the final entry. Only
	// the Internbot protocol accepts it.
	InternbotTurnMessages []personalZaloRecentMessage `json:"internbot_turn_messages,omitempty" binding:"omitempty,max=15,dive"`
	// TurnCalls has the collected messages with Zalo tags. BotMentioned above
	// says that one of them tags the bot, GroupWakeText is the anchor's.
	TurnCalls []personalZaloTurnCall `json:"turn_calls,omitempty" binding:"omitempty,max=15"`
}

// personalZaloTurnCall says whether a collected message tags the bot, or else
// what it reads without its tags, where a typed bot name is looked for.
type personalZaloTurnCall struct {
	MessageID    string  `json:"message_id"`
	BotMentioned bool    `json:"bot_mentioned,omitempty"`
	WakeText     *string `json:"wake_text,omitempty"`
}

type personalZaloRecentMessage struct {
	MessageID   string    `json:"message_id" binding:"max=128"`
	SenderID    string    `json:"sender_id" binding:"max=64"`
	SenderName  string    `json:"sender_name" binding:"max=128"`
	FromAccount bool      `json:"from_account"`
	Text        string    `json:"text" binding:"max=2000"`
	SentAt      time.Time `json:"sent_at"`

	ZaloReply      *engine.ZaloReply         `json:"zalo_reply,omitempty"`
	ZaloReplyChain []personalZaloQuoteSource `json:"zalo_reply_chain,omitempty" binding:"omitempty,max=8,dive"`

	CatalogImageAttachments []personalZaloPhoto `json:"catalog_image_attachments,omitempty" binding:"omitempty,max=4,dive"`

	Mentions []engine.InternalWorkMention `json:"mentions,omitempty"`

	ImageAttachments  []personalZaloPhoto           `json:"image_attachments,omitempty" binding:"omitempty,max=4,dive"`
	SourceAttachments []models.WorkAttachmentSource `json:"source_attachments,omitempty" binding:"omitempty,max=8,dive"`

	// ReplyTo is the message a history message replied to (Zalo reply), id only.
	ReplyTo string `json:"reply_to,omitempty" binding:"max=128"`
}

// NewPersonalZaloChatbotHandler receives live turns from the
// authenticated gateway. The gateway owns the Zalo session and sends the reply.
func NewPersonalZaloChatbotHandler(cfg *config.Config) gin.HandlerFunc {
	return newPersonalZaloChatbotHandler(cfg, time.Now)
}

func newPersonalZaloChatbotHandler(cfg *config.Config, now func() time.Time) gin.HandlerFunc {
	ai := newPersonalZaloAI(cfg)
	activationKeys := append([]string{agentswitch.SettingKey}, erpActivationKeys...)
	if cfg.RedisURL != "" {
		if opt, err := asynq.ParseRedisURI(cfg.RedisURL); err == nil {
			ai.queue = asynq.NewClient(opt)
		}
	}

	return func(c *gin.Context) {
		var req personalZaloChatbotRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		if c.GetString("internal_request_id") != req.RequestID {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
			return
		}
		if req.ReconciliationProof != "" {
			if personalZaloReconciliationPreflight(c.Request.Context(), req) {
				c.Status(http.StatusNoContent)
			} else {
				c.JSON(http.StatusForbidden, gin.H{"error": "reconciliation_forbidden"})
			}
			return
		}
		// Keep the exact current bubble separate from a collected turn. The
		// reconciliation parser must never interpret history or transformed text
		// as a fresh request to send a customer document.
		currentText := strings.TrimSpace(req.Text)
		preflight := req.DeliveryToken != "" || req.DeliveryPart != "" || req.DeliveryDigest != ""
		if req.Text == "" && !req.BotMentioned && len(req.ImageAttachments) == 0 && len(req.SourceAttachments) == 0 && !preflight && req.DeliveryReceipt == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		req.Text = strings.TrimSpace(req.Text)
		internbotOnly := req.SchemaVersion == personalZaloInternbotProtocol
		if internbotOnly {
			if !req.SupportsInternbot || preflight || req.DeliveryReceipt != "" {
				c.Status(http.StatusNoContent)
				return
			}
			req.SchemaVersion = personalZaloDirectProtocol
			if req.ThreadType == personalZaloThreadGroup {
				req.SchemaVersion = "personal-zalo-chatbot-v2"
			}
		}
		if req.TextTooLong {
			// The gateway sends a little more than fits, so that a CQA which
			// does not know the mark turns the message down.
			req.Text = req.Text[:personalZaloTextBoundary(req.Text, personalZaloTextLimit)]
		}
		var validSourceAttachments bool
		req.SourceAttachments, validSourceAttachments = normalizePersonalZaloWorkAttachments(req.SourceAttachments, req.MessageID)
		validText := (req.Text != "" || req.BotMentioned || personalZaloHasPhoto(req.ImageAttachments) || len(req.SourceAttachments) > 0 ||
			preflight || req.DeliveryReceipt != "") &&
			personalZaloTextBoundary(req.Text, personalZaloTextLimit) == len(req.Text) && validSourceAttachments
		validRequest := normalizePersonalZaloChatbotRequest(&req)
		if len(req.TurnMessages) > 0 {
			req.InternbotTurnMessages = req.TurnMessages
		}
		validInternbotTurn := normalizePersonalZaloInternbotTurn(&req, internbotOnly)
		maxAge := 2 * time.Minute
		if len(req.InternbotTurnMessages) > 0 {
			maxAge = 8 * time.Minute
		}
		age := now().Sub(req.SentAt)
		if !validText || !validRequest || !validInternbotTurn ||
			!personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
			((req.BotMentioned || req.GroupWakeText != nil) && req.ThreadType != personalZaloThreadGroup) ||
			(req.GroupWakeText != nil && personalZaloTextBoundary(*req.GroupWakeText, personalZaloTextLimit) != len(*req.GroupWakeText)) ||
			(req.ThreadType == personalZaloThreadUser && req.SchemaVersion != personalZaloDirectProtocol) ||
			(preflight && (req.ThreadType != personalZaloThreadUser || req.DeliveryToken == "" || req.DeliveryPart == "" || req.DeliveryDigest == "")) ||
			(!preflight && req.DeliveryReceipt == "" && (age > maxAge || age < -30*time.Second)) ||
			(req.DeliveryReceipt != "" && req.ThreadType == personalZaloThreadUser && req.DeliverySentAt.IsZero()) {
			c.Status(http.StatusNoContent)
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), personalZaloRequestTimeout)
		defer cancel()
		if stopPersonalZaloSibling(c, ctx, req) {
			return
		}
		if req.TextTooLong && !preflight && req.DeliveryReceipt == "" {
			if status := ai.answerPersonalZaloLongText(c, ctx, req, internbotOnly); !c.Writer.Written() {
				c.Status(status)
			}
			return
		}
		if capturePersonalZaloSePayReply(c, ctx, cfg, &req, &currentText) {
			return
		}
		var groupAccess engine.ZaloGroupAccess
		if enforcePersonalZaloGroupAccess(c, ctx, req, &groupAccess) {
			return
		}
		internbotBase := c.Request.Context()
		if req.ThreadType == personalZaloThreadGroup {
			bindPersonalGroupHistory(&req, &groupAccess)
			initial := req
			check := func(checkCtx context.Context, source string) (bool, error) {
				channel := models.Channel{ID: initial.ChannelID, ExternalID: initial.AccountExternalID}
				latest, allowed, err := personalZaloInternalWorkChannel(checkCtx, channel, initial, source)
				if err != nil || !allowed {
					return false, err
				}
				return groupAccess.StillMatches(checkCtx, latest, initial.ThreadID, initial.SenderID)
			}
			ctx = engine.WithZaloGroupWorkCheck(ctx, check)
			internbotBase = engine.WithZaloGroupWorkCheck(internbotBase, check)
		}
		if req.ThreadType == personalZaloThreadUser && req.DeliveryReceipt == "" {
			if preflight && checkPersonalZaloSalesAssignmentDelivery(c, ctx, cfg.EncryptionKey, req) {
				return
			}
			if !preflight && !internbotOnly && req.TurnCollectionMode == "" && handlePersonalZaloSalesAssignment(c, ctx, cfg, req, currentText, now()) {
				return
			}
			if !preflight && !internbotOnly {
				// Đồng nghiệp: keep the files and tags of a staff message for
				// the agent's internal_work tools. The agent answers the text.
				if err := notePersonalZaloDongNghiep(ctx, req, now()); err != nil {
					log.Printf("[dong-nghiep] personal Zalo channel %s: keep sent files and tags: %v", req.ChannelID, err)
				}
			}
		}
		if req.SupportsInternbot && !preflight && req.DeliveryReceipt == "" {
			// The gateway waits 55 seconds. Keep the normal AI budget and leave
			// time for Internbot to save and return its supervisor draft.
			requestDeadline, _ := ctx.Deadline()
			internbotCtx, cancelInternbot := context.WithDeadline(internbotBase, requestDeadline.Add(internbotDeliveryReserve))
			handled := ai.handleInternbotTurn(c, internbotCtx, req, currentText)
			cancelInternbot()
			if handled {
				return
			}
			// Staff wrote by hand before CQA saw this message. In a 1:1 chat
			// where they go first it is theirs to answer for now, not dropped.
			if internbotOnly && (req.ThreadType != personalZaloThreadUser || !req.SupportsTurnCollection || len(req.TurnMessages) > 0) {
				c.Status(http.StatusNoContent)
				return
			}
		}
		if req.TurnCollectionMode == "internbot" {
			c.Status(http.StatusNoContent)
			return
		}
		if req.DeliveryReceipt != "" {
			// The same on every channel: an Internbot shows them to staff too.
			if handled, err := acknowledgeCustomerEmails(ctx, req, now()); err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			} else if handled {
				c.Status(http.StatusNoContent)
				return
			}
		}
		channel, enabled, err := personalZaloChatbotChannel(ctx, req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_settings_unavailable"})
			return
		}
		if !enabled {
			if preflight {
				// Internbot answers linked staff 1:1 directly.
				ai.checkPersonalZaloInternbotStaffDelivery(c, ctx, req)
				return
			}
			c.Status(http.StatusNoContent)
			return
		}
		settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, ai.settingKeys...)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_settings_unavailable"})
			return
		}
		if !personalZaloChatbotMasterEnabled(settings) {
			c.Status(http.StatusNoContent)
			return
		}

		if channel.ExternalID != req.AccountExternalID {
			c.Status(http.StatusNoContent)
			return
		}
		approved, err := personalZaloThreadApproved(ctx, req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_approval_unavailable"})
			return
		}
		if !approved {
			c.Status(http.StatusNoContent)
			return
		}
		if preflight {
			checkPersonalZaloDelivery(c, ctx, cfg.EncryptionKey, channel, req, settings)
			return
		}
		if !groupAccess.Internal && !internbotOnly {
			if err := capturePersonalZaloFollowUpReply(ctx, channel, req, groupAccess); err != nil {
				log.Printf("[campaign-follow-up] could not record personal Zalo reply for tenant %s: %v", channel.TenantID, err)
			}

		}

		sessionConfig, err := parsePersonalZaloSessionConfig(channel, cfg)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_session_unavailable"})
			return
		}
		if groupAccess.Internal {
			sessionConfig.GroupStaffCallOnly = true
		}
		if req.DeliveryReceipt != "" {
			if _, err := acknowledgePersonalZaloOrder(ctx, req, now()); err != nil {
				c.Status(http.StatusServiceUnavailable)
				return
			}
			if req.ThreadType == personalZaloThreadGroup {
				confirmPersonalZaloGroupReply(ctx, sessionConfig, req)
			}
			c.Status(http.StatusNoContent)
			return
		}
		overtaken := intake.Speak
		if internbotOnly {
			overtaken = req.colleague(sessionConfig).Yield()
			if overtaken == intake.Speak || conversationturn.HumanRequested(req.Text) || !personalZaloCanCollectTurn(ctx, sessionConfig, req) {
				c.Status(http.StatusNoContent)
				return
			}
		}
		// Before anything can keep this message waiting: the sender is not
		// silent while it is collected and answered.
		sessionHold := ai.holdPersonalZaloSession(ctx, sessionConfig, req, personalZaloTurnHolder, groupAccess.Staff)
		defer sessionHold.release(ctx)
		if internbotOnly {
			wait := conversationturn.ContinuationWait
			if overtaken == intake.Now {
				wait = time.Second // calls the bot: answered as soon as the gateway comes back
			}
			sessionHold.collecting = true
			c.JSON(http.StatusAccepted, gin.H{"conversation_defer": personalZaloDeferral(sessionConfig, req, wait, overtaken == intake.Wait)})
			return
		}
		verificationReply, handled, err := handlePersonalZaloIdentityVerification(ctx, channel, req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_verification_unavailable"})
			return
		}
		if handled {
			if verificationReply == "" {
				c.Status(http.StatusNoContent)
				return
			}
			writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, gin.H{"reply": verificationReply}, personalZaloERPIdentity{}, personalZaloDirectGrant{})
			return
		}
		req.Text = redactPersonalZaloPairingCodes(req.Text)
		var identity personalZaloERPIdentity
		if req.ThreadType == personalZaloThreadUser {
			identity, err = personalZaloOrderIdentity(ctx, channel, req)
			if err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_verification_unavailable"})
				return
			}
			req.staffSender = identity.AgentType == agents.TierPrivate
			sessionConfig.KeywordWithText = intake.ParseMode(settings[intake.SessionSetting].ValuePlain).For(req.staffSender)
			req.sharedHistory = intake.ParseMode(settings[intake.HistorySetting].ValuePlain).For(req.staffSender)
			if sessionConfig.SessionWelcomeMessage == cfg.ChatbotSessionWelcomeMessage {
				sessionConfig.SessionWelcomeMessage = personalZaloDirectGreeting(identity.AgentType)
			}
			// Staff replying to what the bot told them about a work, session or
			// not. Đồng nghiệp, where it serves them, answers with the work at
			// hand; elsewhere the reply is noted on the work.
			if identity.AgentType == agents.TierPrivate && !personalZaloReplyIsOperational(req, sessionConfig) {
				settlesElse, err := personalZaloSettlesSomethingElse(ctx, req, identity.StaffUserID, currentText)
				if err == nil && !settlesElse {
					err = readPersonalZaloQuotedWorks(ctx, &req)
				}
				var reply string
				var whole bool
				if err == nil {
					reply, whole, err = answerPersonalZaloWorkAlert(ctx, &req, personalZaloBotListening(ctx, req))
				}
				if err != nil {
					log.Printf("[internal-work-alert] reply on personal Zalo %s not noted: %v", channel.ID, err)
					personalZaloRetryTurn(c, "internal_work_unavailable")
					return
				}
				if whole {
					writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, gin.H{"reply": reply}, identity, personalZaloDirectGrant{})
					return
				}
				if reply != "" {
					sendPersonalZaloWorkAlertAck(ctx, channel, req, reply)
					currentText = strings.TrimSpace(req.Text)
				}
			}
			// The person in charge of a sales mission answering the bot.
			if reply := personalZaloSalesManagerReply(ctx, req, identity); reply.Handled {
				if reply.Ack == "" {
					c.Status(http.StatusNoContent)
				} else {
					writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, gin.H{"reply": reply.Ack}, identity, personalZaloDirectGrant{})
				}
				go reply.FollowUp(context.WithoutCancel(ctx))
				return
			}
		} else if !groupAccess.Internal {
			identity, err = personalZaloGroupIdentity(channel, req, groupAccess)
			if err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_erp_group_unavailable"})
				return
			}
		}
		groupStaff := groupAccess.Staff
		if req.ThreadType == personalZaloThreadGroup {
			req.sharedHistory = intake.ParseMode(settings[intake.HistorySetting].ValuePlain).For(groupStaff)
		}
		// Staff reporting on the group's work, in an internal group that takes it.
		if handlePersonalZaloGroupWork(c, ctx, cfg, channel, req, sessionConfig) {
			return
		}
		// A product complaint owns this turn before quoted or general
		// internal-work handlers can attach it to a staff task.
		req.taggedHandoverEligible = req.ThreadType == personalZaloThreadGroup && !groupStaff && identity.AgentType != agents.TierPrivate
		if req.taggedHandoverEligible {
			attempted, attemptErr := engine.TaggedZaloHandoverAttempted(ctx, channel, personalZaloTaggedHandoverTurnID(req))
			if attemptErr != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_handover_receipt_unavailable"})
				return
			}
			if attempted {
				c.Status(http.StatusNoContent)
				return
			}
		}
		if !groupAccess.Internal && len(req.quotedWorks) == 0 {
			if reply, grant, handled := readPersonalZaloOrderReply(ctx, cfg, req, identity, settings, currentText); handled {
				if reply == "" {
					c.Status(http.StatusNoContent)
				} else if req.ThreadType == personalZaloThreadUser {
					response := gin.H{"reply": reply}
					if identity.AgentType == agents.TierPrivate {
						// An email written beside the order is next.
						drafts := personalZaloCustomerEmails(req).Drafted(ctx, dongNghiepTurnID(req))
						response["reply"] = drafts.Under(reply)
						if receipt := stageCustomerEmails(ctx, req, drafts); receipt != "" {
							response["delivery_receipt"] = receipt
						}
					}
					writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, response, identity, grant)
				} else {
					writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, gin.H{"reply": reply}, identity, grant)
				}
				return
			}
		}
		if ai.queue != nil && groupStaff && !req.BotMentioned {
			if err := notePersonalZaloScopeWaitStaff(ctx, req); err != nil {
				log.Printf("[personal-zalo] could not record group staff activity for channel %s: %v", channel.ID, err)
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_staff_activity_unavailable"})
				return
			}
		}
		// A customer approving a new-order notice sent to this CRM group is
		// recorded as on OA, before the agent sees the message.
		if req.ThreadType == personalZaloThreadGroup && !groupStaff && identity.CRMGroupID != "" {
			confirmation, err := workers.CapturePersonalOrderConfirmation(ctx, cfg, personalZaloOrderReply(channel, req, identity.CRMGroupID))
			if err != nil {
				log.Printf("[cloudify-orders] could not record personal Zalo confirmation for channel %s: %v", channel.ID, err)
			}
			if confirmation.Handled {
				if confirmation.Reply == "" {
					c.Status(http.StatusNoContent)
				} else {
					writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, gin.H{"reply": confirmation.Reply}, identity, personalZaloDirectGrant{})
				}
				return
			}
		}
		canCheckDefect := !groupAccess.Internal && !groupStaff && identity.AgentType != agents.TierPrivate &&
			!personalZaloLegacyOrderCommand.MatchString(currentText) &&
			!orderactions.IsZaloHandoverOrderChoice(currentText) &&
			!intake.Is(req.Text, sessionConfig.SessionKeyword) &&
			!intake.Is(req.Text, sessionConfig.SessionEndKeyword)
		// Staff who write by hand in this chat go first. What they write to the
		// bot themselves may be work they give it: that waits, but is done.
		colleague := req.colleague(sessionConfig).Yield()
		if colleague == intake.Leave && req.staffSender {
			colleague = intake.Speak
		}
		waitForTurn := func(wait time.Duration) {
			sessionHold.collecting = true
			c.JSON(http.StatusAccepted, gin.H{"conversation_defer": personalZaloDeferral(sessionConfig, req, wait, colleague == intake.Wait,
				agents.SaveOrders(ctx, req.TenantID, personalZaloSecondBrain(ctx, req, identity))...)})
		}
		canCollectTurn := req.SupportsTurnCollection && len(req.TurnMessages) == 0 && !conversationturn.HumanRequested(req.Text) &&
			personalZaloCanCollectTurn(ctx, sessionConfig, req)
		deferDefectCheck := canCollectTurn && !personalZaloHasQuotedWorkCandidate(req)
		if canCheckDefect && canCollectTurn && !deferDefectCheck && colleague == intake.Wait && personalZaloReportsDefect(ctx, req) {
			// A complaint that answers a message waits for staff like any other.
			waitForTurn(conversationturn.ContinuationWait)
			return
		}
		if canCheckDefect && !deferDefectCheck && handlePersonalZaloProductDefect(c, ctx, cfg, channel, req, identity, sessionConfig) {
			// A complaint after the keyword opens the chat like any other
			// question: what the customer adds next needs no keyword.
			if req.ThreadType == personalZaloThreadUser && sessionConfig.KeywordWithText && intake.HasKeyword(sessionConfig.SessionKeyword) {
				if turn, err := planPersonalZaloTurn(ctx, sessionConfig, req, false); err != nil {
					log.Printf("[personal-zalo] channel %s: cannot open the session of a complaint: %v", channel.ID, err)
				} else {
					sessionHold.use(ctx, turn)
				}
			}
			return
		}
		guest := req.ThreadType == personalZaloThreadUser && identity.AgentType == ""
		addressed := req.ThreadType == personalZaloThreadUser || personalZaloGroupMessageAddressed(req, sessionConfig)
		_, hasStaffRequestRecipient := engine.ReadZaloStaffRecipient(channel.Metadata, engine.MetaStaffRequestZaloRecipient)
		hasStaffTags := req.taggedHandoverEligible && len(personalZaloTurnMentions(req)) > 0
		taggedStaffRequest := hasStaffTags && conversationturn.TaggedHumanRequested(req.Text)
		staffRequestCandidate := (hasStaffRequestRecipient || taggedStaffRequest) && !guest && !groupStaff &&
			identity.AgentType != agents.TierPrivate && (taggedStaffRequest || addressed || sessionConfig.GroupAssistantMode) &&
			(personalZaloHandoverRequested(req.Text) || taggedStaffRequest) &&
			!intake.Is(req.Text, sessionConfig.SessionKeyword) &&
			!intake.Is(req.Text, sessionConfig.SessionEndKeyword)
		if !staffRequestCandidate && len(req.quotedWorks) == 0 && personalZaloHasQuotedWorkCandidate(req) && !orderactions.IsZaloHandoverOrderChoice(currentText) &&
			!personalZaloReplyIsOperational(req, sessionConfig) &&
			personalZaloWorkReplyHasNoPendingInteraction(ctx, req) {
			// Staff talking in the group rather than to the bot are recorded
			// too, without a word from it: a note a colleague wrote in the
			// open raises no alert, only new work does.
			record := personalZaloRecordQuotedWork
			if groupStaff {
				record = personalZaloRecordStaffQuotedWork
			}
			if !groupStaff || (!addressed && personalZaloStaffTalksToGroup(ctx, req, sessionConfig)) {
				turn := req
				matched, outcomes, matchErr := record(ctx, channel, &req, "personal_zalo")
				if groupStaff && len(outcomes) > 0 {
					rememberPersonalZaloRecordedLines(ctx, sessionConfig, turn, req, matched)
				}
				for _, outcome := range outcomes {
					if groupStaff && outcome.Event.Kind == "followup" {
						continue
					}
					notifyPersonalZaloWorkEvent(ctx, cfg, channel, req, outcome)
				}
				if matchErr != nil {
					personalZaloRetryTurn(c, "internal_work_unavailable")
					return
				}
				if matched {
					c.Status(http.StatusNoContent)
					return
				}
				currentText = strings.TrimSpace(req.Text)
			}
		}
		// Specialist agents: the channel's team picks who answers. A team
		// with no agent for this sender leaves the chat to people.
		agentPlan := personalZaloAgentPlan(ctx, req, identity)
		if agentPlan.Mode == agents.ModeSilent {
			if canCheckDefect && deferDefectCheck && handlePersonalZaloProductDefect(c, ctx, cfg, channel, req, identity, sessionConfig) {
				return
			}
			log.Printf("[agents] personal Zalo channel %s: no agent serves this sender here; staying silent (%s)", req.ChannelID, agentPlan.LogFields())
			if req.ThreadType == personalZaloThreadGroup {
				staffCalled := groupStaff && req.Text != "" &&
					personalZaloGroupMessageAddressed(req, sessionConfig) &&
					!intake.Is(req.Text, sessionConfig.SessionKeyword) &&
					!intake.Is(req.Text, sessionConfig.SessionEndKeyword)
				required := staffCalled && personalZaloHandoverRequested(req.Text)
				useHandover := staffCalled && (required || !engine.ParseInternalWorkAlertSettings(channel.Metadata).Enabled)
				outcome, workErr := recordPersonalZaloInternalWork(ctx, channel, req, "personal_zalo", "",
					personalZaloHandoverHistory(ctx, channel, req), "", personalZaloInternalWorkOptions{
						handover: required, requireWork: required, suppressAlert: useHandover,
					})
				work := outcome.Work
				if outcome.Event.Kind == "followup" {
					notifyPersonalZaloWorkEvent(ctx, cfg, channel, req, outcome)
					c.Status(http.StatusNoContent)
					return
				}
				if useHandover && work.ID != "" && work.DisplayRef() != "" {
					writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req,
						gin.H{"reply": sendPersonalZaloStaffWork(ctx, cfg, channel, req, work, "", "")}, identity, personalZaloDirectGrant{})
					return
				}
				if required || (staffCalled && errors.Is(workErr, engine.ErrInternalWorkPersistence)) {
					personalZaloRetryTurn(c, "internal_work_unavailable")
					return
				}
			}
			c.Status(http.StatusNoContent)
			return
		}
		if colleague == intake.Leave {
			log.Printf("[intake] personal Zalo channel %s stays silent on message %s: staff answered it", req.ChannelID, req.MessageID)
			c.Status(http.StatusNoContent)
			return
		}
		var choiceEvidence string
		if identity.AgentType == agents.TierPublic && orderactions.IsZaloHandoverOrderChoice(currentText) {
			var choiceTurn personalZaloGroupTurn
			if req.ThreadType == personalZaloThreadGroup {
				if groupStaff {
					c.Status(http.StatusNoContent)
					return
				}
				choiceTurn = preparePersonalZaloGroupTurn(ctx, channel, sessionConfig, req, groupStaff, true, nil)
			}
			grant, outcome := personalZaloHandoverOrderAction(ctx, cfg, req, identity, settings, agentPlan, personalZaloDirectGrant{}, false)
			if outcome.Handled {
				reply := strings.TrimSpace(outcome.Reply)
				if reply == "" {
					c.Status(http.StatusNoContent)
					return
				}
				response := gin.H{"reply": reply}
				if outcome.OrderDraft {
					if receipt := stagePersonalZaloOrderDelivery(ctx, grant.erpPermissions, req, reply); receipt != "" {
						response["delivery_receipt"] = receipt
					} else {
						response["reply"] = personalZaloOrderDeliveryUnavailable
					}
				}
				if req.ThreadType == personalZaloThreadGroup && choiceTurn.Speaker != "" && sessionConfig.GroupAssistantMode {
					receipt, _ := response["delivery_receipt"].(string)
					if receipt = awaitPersonalZaloGroupDelivery(ctx, req, choiceTurn, response["reply"].(string), receipt); receipt != "" {
						response["delivery_receipt"] = receipt
					}
				}
				if req.ThreadType == personalZaloThreadUser {
					writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, response, identity, grant)
				} else {
					writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, response, identity, grant)
				}
				return
			}
			choiceEvidence = outcome.StaffEvidence
		}
		// Bill the collection decision and the eventual response to the same chat.
		usageAgentType := "public"
		if identity.AgentType == "private" && req.ThreadType == personalZaloThreadUser {
			usageAgentType = "private"
		}
		usage := engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName,
			AgentType: usageAgentType, AgentKey: agentPlan.AgentKey()}
		ctx = engine.WithAIUsageScope(ctx, usage)
		if req.SupportsTurnCollection && len(req.TurnMessages) == 0 && len(req.quotedWorks) == 0 && !staffRequestCandidate && !conversationturn.HumanRequested(req.Text) && choiceEvidence == "" &&
			personalZaloCanCollectTurn(ctx, sessionConfig, req) && !personalZaloSavesNoteNow(ctx, req, identity) {
			var wait time.Duration
			if colleague == intake.Wait {
				wait = conversationturn.ContinuationWait
			} else if !groupStaff && usageAgentType == "public" {
				wait = personalZaloCollectionWait(ctx, channel, req)
			} else {
				continues := personalZaloTurnContinues(req)
				if continues && personalZaloAnsweredSince(req) && personalZaloSecondBrain(ctx, req, identity) != nil {
					// Who trains the vault answers one question of the bot after
					// another: that is no second part of the message before.
					continues = false
				}
				wait = conversationturn.Wait(req.Text, continues)
			}
			waitForTurn(wait)
			return
		}
		if usageAgentType == agents.TierPrivate {
			if err := notePersonalZaloSentFiles(ctx, req); err != nil {
				log.Printf("[my-assistants] channel %s: remember sent files: %v", req.ChannelID, err)
				personalZaloRetryTurn(c, "sent_files_unavailable")
				return
			}
		}
		if req.ThreadType == personalZaloThreadGroup && personalZaloPhotoTurnClaimed(ctx, req) {
			// Uncaptioned photos that a complaint recorded from another
			// member's message already carries: that turn answered for them.
			c.Status(http.StatusNoContent)
			return
		}
		resolvePersonalZaloQuoteSources(ctx, &req)
		ctx = engine.WithLangflowUsageLog(ctx, req.TenantID, usage)
		var existingWork engine.ZaloHandoverWork
		var existingOutcome casework.Result
		workChecked := false
		matchExistingWork := func() bool {
			if workChecked {
				return existingOutcome.Event.ID != ""
			}
			workChecked = true
			if staffRequestCandidate || len(req.quotedWorks) > 0 || !personalZaloMayMatchExistingWork(ctx, sessionConfig, req, guest, groupStaff, addressed) {
				return false
			}
			target, err := engine.VerifiedInternalWorkTarget(ctx, engine.InternalWorkTurn{
				TenantID: req.TenantID, ChannelID: channel.ID, ThreadType: req.ThreadType, ThreadID: req.ThreadID,
				MessageIDs: personalZaloInternalWorkMessageIDs(req), LinkEvidence: personalZaloCaseEvidence(req),
			})
			if err != nil || target.ID == "" {
				return false
			}
			outcome, err := recordPersonalZaloInternalWork(ctx, channel, req, "personal_zalo", target.WorkRef,
				personalZaloHandoverHistory(ctx, channel, req), "", personalZaloInternalWorkOptions{onlyUpdateCaseID: target.ID})
			if err != nil || outcome.Event.Kind != "followup" || outcome.Work.ID != target.ID {
				return false
			}
			existingOutcome = outcome
			// Redis may supply optional wording after CRM committed the update.
			if cached := preparePersonalZaloExistingHandover(ctx, channel, req); cached.Matched && cached.Ref == target.WorkRef {
				existingWork = cached
			}
			existingWork.Matched = true
			return true
		}
		if addressed {
			matchExistingWork()
		}
		var inferredComplaint bool
		groupTurn := preparePersonalZaloGroupTurn(ctx, channel, sessionConfig, req, groupStaff, addressed, func(ctx context.Context, tenantID, input string) bool {
			if matchExistingWork() {
				return true
			}
			req.ImageContext = personalZaloImageContext(ctx, cfg, &req)
			reply, handover := workers.PersonalZaloGroupNeedsReply(ctx, tenantID, input+req.ImageContext)
			inferredComplaint = handover
			return reply
		})
		staffGroupComplaint := groupTurn.Staff && addressed
		staffRequest := (staffGroupComplaint || (groupTurn.Staff && choiceEvidence != "")) &&
			(req.Text != "" || len(personalZaloWorkAttachments(req)) > 0)
		complaintEligible := !groupAccess.Internal && len(req.quotedWorks) == 0 && customercases.EnabledFor(channel.Metadata) && (!groupTurn.Staff || staffGroupComplaint) && req.Text != ""
		canRouteGuest := !guest || agentPlan.KeepGuestCandidates(complaintEligible)
		if !canRouteGuest {
			log.Printf("[agents] personal Zalo channel %s: no agent of team %s can answer this guest", req.ChannelID, agentPlan.Selection.Team.ID)
		}
		canRouteComplaint := complaintEligible && (agentPlan.Allows(agents.ToolComplaintRecord) || (addressed && agentPlan.NeedsRouting()))
		identity.SecondBrain = personalZaloSecondBrain(ctx, req, identity)
		notePersonalZaloTold(ctx, req, identity.SecondBrain)
		// Who trains the second brain may be telling how customers are handed to
		// staff: there the agent tells, not the words.
		requestedHandover := (staffRequestCandidate && taggedStaffRequest) ||
			(identity.SecondBrain == nil && len(req.quotedWorks) == 0 && personalZaloHandoverRequested(req.Text) && (addressed || (groupTurn.Inferred && !groupTurn.Staff)))
		explicitStaffRequest := requestedHandover && staffRequestCandidate
		handover := existingWork.Matched || choiceEvidence != "" || ((!canRouteComplaint || explicitStaffRequest) && !guest && requestedHandover)
		directSessionRequired := req.ThreadType == personalZaloThreadUser && intake.HasKeyword(sessionConfig.SessionKeyword)
		var turn personalZaloTurn
		// A customer in a sales negotiation: a bare counter-offer is part of
		// the deal, and it opens the 1:1 session without the keyword, as on
		// the OA.
		negotiating := req.ThreadType == personalZaloThreadUser && identity.AgentType == agents.TierPublic &&
			salesmissions.Negotiating(ctx, req.TenantID, personalZaloIdentityCodes(req, identity))
		if guest && !directSessionRequired {
			turn = personalZaloTurn{RunFlow: true, FlowScope: personalZaloLegacyFlowScope(req)}
		} else if directSessionRequired || !handover {
			if directSessionRequired && intake.Is(req.Text, sessionConfig.SessionEndKeyword) {
				agenttask.EndChat(ctx, personalZaloAssistants(ctx, req, identity))
			}
			turn, err = planPersonalZaloTurnFor(ctx, sessionConfig, req, groupTurn.Inferred, func() bool {
				// So does a staff member's answer to a message about their work,
				// to what their assistant wrote here, to the note draft shown
				// here, or to an email that waits for their yes.
				return negotiating || len(req.quotedWorks) > 0 || (identity.AgentType == agents.TierPrivate && personalZaloCustomerEmails(req).Asked(ctx)) ||
					agenttask.WroteHere(ctx, personalZaloAssistants(ctx, req, identity), sessionConfig.sessionTTL()) || personalZaloAnswersNoteDraft(ctx, req, identity)
			})
			if err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_session_unavailable"})
				return
			}
			sessionHold.use(ctx, turn)
		}
		if directSessionRequired && !turn.RunFlow && !existingWork.Matched {
			if turn.Reply == "" {
				c.Status(http.StatusNoContent)
				return
			}
			// A session keyword takes precedence if it also matches a handover phrase.
			handover = false
		}
		// Read before the agent works: the question this message answers is
		// gone once it has.
		senderRule := personalZaloSenderRule(ctx, req, identity)
		// 1:1 small talk: the same classifier and budget as the OA.
		var smallTalk workers.DirectSmallTalkResult
		if turn.RunFlow && !handover && !guest && !negotiating && !existingWork.Matched && choiceEvidence == "" && len(req.quotedWorks) == 0 {
			smallTalk = personalZaloDirectSmallTalk(ctx, channel, sessionConfig, req, identity, senderRule)
		}
		smallTalkHandled := smallTalk.Quiet || smallTalk.Reply != ""
		promoteComplaint := !existingWork.Matched && !explicitStaffRequest && !guest && canRouteComplaint && addressed && !turn.RunFlow && turn.Reply == "" &&
			!intake.Is(req.Text, sessionConfig.SessionEndKeyword) &&
			(requestedHandover || workers.PersonalZaloComplaintNeedsHandover(ctx, req.TenantID, req.Text, senderRule))
		if addressed && canRouteGuest && !handover && !smallTalkHandled && (turn.RunFlow || promoteComplaint) {
			agentPlan = routePersonalZaloAgent(ctx, cfg, req, identity.AgentType, agentPlan, sessionConfig.SessionTimeoutMinutes)
		}
		complaints := !explicitStaffRequest && complaintEligible && agentPlan.Allows(agents.ToolComplaintRecord)
		if !complaints && !guest && requestedHandover && (!directSessionRequired || turn.RunFlow) {
			handover = true
		}
		if complaints && promoteComplaint {
			requestedHandover = true
			turn = personalZaloTurn{RunFlow: true, FlowScope: personalZaloLegacyFlowScope(req)}
		}
		if handover && req.ImageContext == "" && (len(req.ResolvedQuoteSources) > 0 || personalZaloHasVideo(personalZaloWorkAttachments(req))) {
			req.ImageContext = personalZaloImageContext(ctx, cfg, &req)
		}
		generation := personalZaloAIResult{reply: turn.Reply, handover: handover, complaint: complaints && turn.RunFlow && !existingWork.Matched}
		handoverReason, staffAction := "", choiceEvidence
		canHandover := addressed || !groupTurn.Staff
		scopeWaitEligible := !groupTurn.Staff && identity.AgentType != agents.TierPrivate
		canHandOverERPRefusal := identity.AgentType == agents.TierPublic && (staffRequest ||
			(!groupTurn.Staff && personalZaloHasHandoverDestination(channel)))
		permissionFollowUp, scopeWaitRequested, productRequest, modelStaffWork := false, false, false, false
		outOfTime := false // a failed turn of who trains the vault: only the answer is left to do
		if smallTalkHandled && !handover {
			generation = personalZaloAIResult{reply: smallTalk.Reply}
		} else if turn.RunFlow && !handover {
			if addressed {
				req.ImageContext = personalZaloImageContext(ctx, cfg, &req)
			}
			flowCtx, permissionHandoverCtx := ctx, ctx
			if canHandOverERPRefusal {
				// Keep the existing model timeout. A confirmed refusal can use the
				// remaining gateway budget to save work and notify staff.
				deadline, _ := ctx.Deadline()
				var cancelPermissionHandover context.CancelFunc
				permissionHandoverCtx, cancelPermissionHandover = context.WithDeadline(c.Request.Context(), deadline.Add(8*time.Second))
				defer cancelPermissionHandover()
			}
			if generation.complaint {
				// Reserve time to recheck the channel and notify staff on timeout.
				deadline, _ := ctx.Deadline()
				var cancelFlow context.CancelFunc
				flowCtx, cancelFlow = context.WithDeadline(ctx, deadline.Add(-10*time.Second))
				defer cancelFlow()
			}
			var history personalZaloHistory
			if groupTurn.Conversation == "" {
				history = readPersonalZaloHistory(ctx, channel, req, identity)
			}
			memory := personalZaloChatMemory(chatmemory.WithHistorySince(ctx, history.Since), cfg, channel, req, identity, models.ChatSessionSourcePersonalZalo)
			conversation := groupTurn.Conversation
			if conversation == "" {
				lines := history.Lines
				if !req.sharedHistory {
					lines = internbotConversationLines(ctx, channel, req)
				} else if _, native := agentPlan.NativeRuntime(); native && history.Turns != nil {
					lines = nil // it reads them as its conversation
				}
				conversation = personalZaloReplyConversation(req, groupTurn.Staff, personalZaloGroupClassifierHistory(lines), nil)
			} else {
				conversation += req.ImageContext
			}
			generation, err = ai.generate(ctx, flowCtx, channel, req, settings, personalZaloAIOptions{
				scope: turn.FlowScope, identity: identity, senderRule: senderRule, guest: guest, complaint: generation.complaint,
				canHandover: canHandover, staffGroupComplaint: staffGroupComplaint, staffRequest: staffRequest, plan: agentPlan,
				memory: memory, conversation: conversation, history: history.Turns, currentText: currentText,
				reconciliationMode: personalZaloReconciliationChatbot, scopeWait: scopeWaitEligible,
			})
			if errors.Is(err, errPersonalZaloReconciliationHandled) || errors.Is(err, errPersonalZaloGroupScopeChanged) {
				c.Status(http.StatusNoContent)
				return
			}
			if generation.settingsError {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_settings_unavailable"})
				return
			}
			permissionFollowUp = canHandOverERPRefusal && generation.orderSummary == "" &&
				engine.ZaloERPReadBlocked(permissionHandoverCtx, generation.grant.erpPermissions)
			if permissionFollowUp {
				ctx = permissionHandoverCtx
			}
			quotedNoted := err != nil && engine.QuotedWorkNoted(req.quotedWorks) != ""
			noteFailed := err != nil && identity.SecondBrain != nil && generation.orderSummary == "" && !quotedNoted
			if noteFailed && generation.complaint {
				// Only a complaint that was recorded is followed up: the text
				// of a lesson may name a customer too.
				caseTurnID := generation.caseTurnID
				if caseTurnID == "" {
					caseTurnID = personalZaloComplaintTurnID(req)
				}
				lookupCtx, cancelLookup := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				recorded, lookupErr := customercases.LookupComplaintTurn(lookupCtx, req.TenantID, caseTurnID)
				cancelLookup()
				noteFailed = lookupErr == nil && !recorded.Recorded
				generation.complaint = !noteFailed
			}
			if err != nil && !generation.complaint && !staffRequest {
				reportPersonalZaloAIFailure(ctx, req, generation.agent, err)
			}
			if noteFailed {
				// Who trains the vault is told so, or shown the draft that was
				// made in time. What they teach is not for whoever takes over
				// the customers of this channel.
				if ctx.Err() != nil {
					outOfTime = true
					var cancelNote context.CancelFunc
					ctx, cancelNote = context.WithTimeout(context.WithoutCancel(ctx), personalZaloNoteReserve)
					defer cancelNote()
				}
				generation.reply, generation.images, generation.handover = "", personalZaloImageSelection{}, false
				if agents.NoteDraftText(ctx, req.TenantID, identity.SecondBrain) == "" {
					generation.reply = agents.NoteTurnFailed(identity.SecondBrain)
				}
				permissionFollowUp, err = false, nil
			}
			if quotedNoted {
				// The message is on its work, whatever became of the agent.
				if ctx.Err() != nil {
					outOfTime = true
					var cancelNoted context.CancelFunc
					ctx, cancelNoted = context.WithTimeout(context.WithoutCancel(ctx), personalZaloNoteReserve)
					defer cancelNoted()
				}
				generation = personalZaloAIResult{reply: engine.QuotedWorkNoted(req.quotedWorks)}
				permissionFollowUp, err = false, nil
			}
			if err != nil && (!generation.complaint || staffRequest) && !permissionFollowUp {
				// A customer the bot failed goes to staff, as when they ask
				// for a person, when the channel has someone to hand to.
				if !staffRequest && (guest || !(addressed || !groupTurn.Staff) || !personalZaloAIFailureHandover(channel.Metadata)) {
					c.JSON(http.StatusBadGateway, gin.H{"error": "chatbot_reply_failed"})
					return
				}
				if staffRequest {
					generation.handover, generation.reply, err = true, "", nil
				} else {
					generation, err = personalZaloAIResult{handover: true}, nil
				}
				handoverReason = personalZaloAIFailureReason
				if ctx.Err() != nil {
					// The flow used up the turn's time: keep enough to
					// recheck the channel and reach staff.
					var cancelHandover context.CancelFunc
					ctx, cancelHandover = context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
					defer cancelHandover()
				}
			}
			staffScopeRefusal := staffRequest && engine.IsZaloScopeWaitReply(generation.reply)
			var markerScopeWait bool
			generation.reply, markerScopeWait = takePersonalZaloScopeWaitReply(generation.reply,
				scopeWaitEligible, generation.complaint, generation.handover)
			scopeWaitRequested = markerScopeWait || (ai.queue != nil && guest && !canRouteGuest && !generation.complaint &&
				generation.reply == engine.GuestKnowledgeUnavailableReply &&
				workers.GuestScopeWaitNeedsStaff(flowCtx, req.TenantID, req.Text, personalZaloQuotedContext(req)))
			if staffScopeRefusal {
				generation.handover, generation.reply = true, ""
				generation.images = personalZaloImageSelection{}
			} else if scopeWaitRequested {
				generation.reply = ""
				generation.images = personalZaloImageSelection{}
			} else if engine.IsZaloQuietReply(generation.reply) {
				generation.reply = ""
			}
			if modelHandover, action := parsePersonalZaloHandover(generation.reply); modelHandover {
				generation.reply = ""
				if canHandover {
					staffAction = action
					if next, ok := engine.ZaloProductRequestAction(action); ok {
						if !permissionFollowUp && (staffRequest || hasStaffTags || personalZaloHasHandoverDestination(channel)) &&
							engine.HasZaloProductLookupMiss(ctx, generation.grant.erpPermissions) {
							staffAction, productRequest, generation.handover = next, true, true
						} else {
							staffAction, generation.reply = "", engine.ZaloProductRequestUnconfirmed
						}
					} else if generation.complaint || staffRequest || hasStaffTags || personalZaloHasHandoverDestination(channel) {
						generation.handover = true
						modelStaffWork = action != "" && len(personalZaloTurnMentions(req)) > 0
					}
				}
			}
		}
		reply, imageSelection, directGrant := generation.reply, generation.images, generation.grant
		// "" unless a staff member who may train the vault had a note drafted.
		noteDraft := agents.NoteDraftText(ctx, req.TenantID, directGrant.secondBrain)
		inferredComplaint = inferredComplaint || smallTalk.Label == "HANDOVER"
		arrivalAnswered := !inferredComplaint && !requestedHandover && !generation.handover && !permissionFollowUp &&
			!scopeWaitRequested && generation.orderSummary == "" && workers.ArrivalAnswered(ctx, directGrant.erpPermissions, reply)
		handover, complaintTurn := generation.handover, generation.complaint
		if generation.orderSummary != "" {
			reply, handover, complaintTurn = generation.orderSummary, false, false
			imageSelection = personalZaloImageSelection{}
		}
		flowErr := err
		reply = strings.TrimSpace(reply)
		var emailDrafts workers.CustomerEmailDrafts
		if identity.AgentType == agents.TierPrivate && generation.orderSummary == "" && noteDraft == "" {
			// Beside an order or a note that waits for a yes too, an email is
			// shown under the next answer: one question at a time.
			emailDrafts = personalZaloCustomerEmails(req).Drafted(ctx, dongNghiepTurnID(req))
		}
		if !complaintTurn && !handover && !permissionFollowUp && !scopeWaitRequested && reply == "" && noteDraft == "" && emailDrafts.None() && !(staffRequest && turn.RunFlow) {
			if _, err := personalZaloTrackInternalWork(ctx, cfg, channel, req, "personal_zalo",
				personalZaloHandoverScope(channel, req).InternalWorkReference(),
				personalZaloHandoverHistory(ctx, channel, req), staffAction, personalZaloInternalWorkOptions{handover: staffAction != ""}); err != nil && staffRequest {
				// Staff work retries; a customer's or ambient turn tracks
				// work best-effort, as on Zalo OA.
				personalZaloRetryTurn(c, "internal_work_unavailable")
				return
			}
			c.Status(http.StatusNoContent)
			return
		}

		// A channel or tenant can be paused while Langflow is generating.
		latestChannel, enabled, err := personalZaloChatbotChannel(ctx, req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_settings_unavailable"})
			return
		}
		if !enabled {
			c.Status(http.StatusNoContent)
			return
		}
		approved, err = personalZaloThreadApproved(ctx, req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_approval_unavailable"})
			return
		}
		if !approved {
			c.Status(http.StatusNoContent)
			return
		}
		settings, err = loadPersonalZaloChatbotSettings(ctx, req.TenantID, activationKeys...)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "chatbot_settings_unavailable"})
			return
		}
		if !personalZaloChatbotMasterEnabled(settings) {
			c.Status(http.StatusNoContent)
			return
		}
		if req.ThreadType == personalZaloThreadGroup {
			matches, err := groupAccess.StillMatches(ctx, latestChannel, req.ThreadID, req.SenderID)
			if err != nil {
				personalZaloRetryTurn(c, "group_access_unavailable")
				return
			}
			if !matches {
				c.Status(http.StatusNoContent)
				return
			}
		}
		if identity.AgentType != "" {
			latestIdentity, err := personalZaloOrderIdentity(ctx, latestChannel, req)
			if err != nil || latestIdentity.AgentType != identity.AgentType || latestIdentity.ID != identity.ID ||
				latestIdentity.OrderScope != identity.OrderScope ||
				!directGrant.stillAuthorized(ctx, req, latestIdentity, settings) {
				c.Status(http.StatusNoContent)
				return
			}
		}
		if groupTurn.Speaker != "" {
			latestSession, err := parsePersonalZaloSessionConfig(latestChannel, cfg)
			if err != nil || (groupTurn.Inferred && !latestSession.GroupAssistantMode) ||
				(groupTurn.Inferred && groupTurn.Staff && latestSession.GroupStaffCallOnly && !sessionConfig.GroupStaffCallOnly) {
				c.Status(http.StatusNoContent)
				return
			}
			sessionConfig = latestSession
		}
		permissionFollowUp = permissionFollowUp && (staffRequest || personalZaloHasHandoverDestination(latestChannel))
		var caseState customercases.ComplaintTurn
		caseTurnID := generation.caseTurnID
		if complaintTurn {
			if caseTurnID == "" {
				caseTurnID = personalZaloComplaintTurnID(req)
			}
			caseState, err = customercases.LookupComplaintTurn(ctx, req.TenantID, caseTurnID)
			if err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "complaint_status_unavailable"})
				return
			}
			permissionFollowUp = permissionFollowUp && !caseState.Recorded
			if staffRequest && (handover || requestedHandover) && !caseState.Recorded {
				handover, complaintTurn = true, false
			}
		}
		if permissionFollowUp {
			handover, complaintTurn = true, false
			reply, handoverReason, staffAction = "", "", engine.ZaloERPPermissionHandoverAction
			imageSelection = personalZaloImageSelection{}
		}
		if productRequest && complaintTurn && !inferredComplaint {
			complaintTurn = caseState.Recorded
		}
		if complaintTurn {
			if !customercases.EnabledFor(latestChannel.Metadata) {
				c.Status(http.StatusNoContent)
				return
			}
			var discardImages, complaintOrderDraft bool
			var complaintGrant personalZaloDirectGrant
			caseReq := req
			if generation.caseText != "" {
				caseReq.Text = generation.caseText
			}
			reply, discardImages, complaintGrant, complaintOrderDraft = finishPersonalZaloComplaint(ctx, cfg, latestChannel, caseReq, caseState, senderRule, reply, staffAction,
				inferredComplaint || requestedHandover || handover, staffGroupComplaint, arrivalAnswered, func(lookupCtx context.Context) (personalZaloDirectGrant, orderactions.ZaloHandoverOutcome) {
					return personalZaloHandoverOrderAction(lookupCtx, cfg, req, identity, settings, agentPlan, directGrant, false)
				})
			if req.ThreadType == personalZaloThreadUser && identity.Customer.ID != "" && reply != "" {
				if code := customercases.TurnReceiptCode(ctx, req.TenantID, latestChannel.ID, req.SenderID, caseTurnID); code != "" {
					suffix := "\nMã tiếp nhận #" + code + "."
					limit := personalZaloTextLimit - len([]rune(suffix))
					if cut := personalZaloTextBoundary(reply, limit); cut < len(reply) {
						reply = strings.TrimSpace(reply[:personalZaloTextBoundary(reply, limit-1)]) + "…"
					}
					reply += suffix
				}
			}
			if complaintGrant.turnID != "" {
				directGrant = complaintGrant
			}
			if complaintOrderDraft {
				generation.orderSummary = strings.TrimSpace(reply)
			}
			handover = false
			if discardImages {
				imageSelection = personalZaloImageSelection{}
			} else if staffRequest {
				// A normal request on a complaint-enabled channel can still be
				// classified as internal work when no complaint was recorded.
				complaintTurn = caseState.Recorded
			}
		}
		productRequest = productRequest && handover && !complaintTurn && !permissionFollowUp && !scopeWaitRequested
		if handover && !productRequest && !permissionFollowUp && !existingWork.Matched && choiceEvidence == "" {
			var outcome orderactions.ZaloHandoverOutcome
			directGrant, outcome = personalZaloHandoverOrderAction(ctx, cfg, req, identity, settings, agentPlan, directGrant, false)
			if outcome.Handled {
				reply = strings.TrimSpace(outcome.Reply)
				handover = false
				imageSelection = personalZaloImageSelection{}
				if outcome.OrderDraft {
					generation.orderSummary = reply
				} else {
					generation.orderSummary = ""
				}
			} else {
				staffAction = joinZaloHandoverOrderEvidence(staffAction, outcome.StaffEvidence)
			}
		}
		recipient, configured := engine.ReadZaloStaffRecipient(latestChannel.Metadata, engine.MetaStaffRequestZaloRecipient)
		taggedHandover := handover && hasStaffTags && handoverReason != personalZaloAIFailureReason && !permissionFollowUp && !existingWork.Matched
		deliverStaffRequest := handover && explicitStaffRequest && (configured || hasStaffTags)
		workOutcome := existingOutcome
		trackedWork := existingOutcome.Work
		staffWork := staffRequest && (turn.RunFlow || handover) && generation.orderSummary == ""
		// Explicit handovers use the handover recipient. An ordinary classified
		// task can use its configured assignee or stream instead.
		deliverStaffWork := staffWork && (handover || !engine.ParseInternalWorkAlertSettings(latestChannel.Metadata).Enabled)
		requireWork := productRequest || (handover && (staffWork || modelStaffWork))
		if !outOfTime && !arrivalAnswered && len(req.quotedWorks) == 0 && workOutcome.Event.ID == "" && !complaintTurn && !(staffRequest && generation.orderSummary != "") {
			ref := existingWork.Ref
			if ref == "" {
				ref = personalZaloHandoverScope(latestChannel, req).InternalWorkReference()
			}
			var workErr error
			workOutcome, workErr = recordPersonalZaloInternalWork(ctx, latestChannel, req, "personal_zalo", ref,
				personalZaloHandoverHistory(ctx, latestChannel, req), staffAction,
				personalZaloInternalWorkOptions{handover: handover, permissionFollowUp: permissionFollowUp,
					requireWork: requireWork, suppressAlert: deliverStaffWork || deliverStaffRequest || taggedHandover ||
						(productRequest && personalZaloHasHandoverDestination(latestChannel))})
			trackedWork = workOutcome.Work
			hasSavedWork := trackedWork.ID != "" && trackedWork.DisplayRef() != ""
			// A customer's handover keeps its own fallback reply ("chưa chuyển
			// được tin này") when its work cannot be saved; staff work retries.
			if (!hasSavedWork && (requireWork || permissionFollowUp)) ||
				(staffWork && errors.Is(workErr, engine.ErrInternalWorkPersistence)) {
				personalZaloRetryTurn(c, "internal_work_unavailable")
				return
			}
			req.WorkAttachmentNotice = casework.AttachmentNotice(trackedWork, personalZaloWorkAttachments(req))
			if deliverStaffWork && hasSavedWork {
				handover = true
			}
		}
		if workOutcome.Event.Kind == "followup" && !deliverStaffRequest && !taggedHandover {
			notifyPersonalZaloWorkEvent(ctx, cfg, latestChannel, req, workOutcome)
			if existingWork.Matched {
				reply = customercases.StripRefs(existingWork.CustomerReply)
			}
		} else if handover {
			if staffWork {
				reply = sendPersonalZaloStaffWork(ctx, cfg, latestChannel, req, trackedWork, handoverReason, staffAction)
			} else if existingWork.Matched && workOutcome.Event.Kind == "opened" {
				req.WorkEvent = &workOutcome
				prepared := engine.ZaloHandoverWork{NeedsAlert: true}
				reply = sendPersonalZaloHandoverWork(ctx, cfg, latestChannel, req,
					handoverReason, staffAction, &prepared, trackedWork, false)
			} else if existingWork.Matched {
				reply = sendPersonalZaloPreparedHandover(ctx, cfg, latestChannel, req, existingWork, trackedWork)
			} else {
				closePersonalZaloSession(ctx, req)
				clearPersonalZaloStaffFollowup(ctx, req)
				if deliverStaffRequest || taggedHandover {
					var selected *engine.ZaloStaffRecipient
					if configured {
						selected = &recipient
					}
					reply = sendPersonalZaloHandoverWorkTo(ctx, cfg, latestChannel, req, handoverReason, staffAction, nil, trackedWork, !deliverStaffRequest, selected)
				} else {
					reply = sendPersonalZaloHandover(ctx, cfg, latestChannel, req, trackedWork, handoverReason, staffAction, permissionFollowUp)
				}
			}
		}
		if permissionFollowUp && !staffWork {
			if err := schedulePersonalZaloScopeWait(ai.queue, req, latestChannel); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "scope_wait_unavailable"})
				return
			}
			c.Status(http.StatusNoContent)
			return
		}
		if scopeWaitRequested {
			if err := schedulePersonalZaloScopeWait(ai.queue, req, latestChannel); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "scope_wait_unavailable"})
				return
			}
			c.Status(http.StatusNoContent)
			return
		}
		if productRequest && req.ThreadType == personalZaloThreadUser {
			reply = engine.ZaloProductRequestReply(reply, trackedWork)
		}
		reply, recentArrivalImagesRequested := workers.ParseRecentArrivalImageRequest(reply)
		if generation.orderSummary == "" { // an order is confirmed as it was staged
			reply = channels.ZaloPlainText(reply)
		}
		if generation.aboutWorks && generation.orderSummary == "" { // an order is confirmed as it was staged, alone
			reply = withQuotedWorkStatus(reply, engine.QuotedWorkStatus(ctx, req.TenantID, req.quotedWorks), true, noteDraft != "")
		}
		reply = emailDrafts.Under(reply)
		if reply == "" && noteDraft == "" && flowErr != nil && identity.SecondBrain != nil {
			reply = agents.NoteTurnFailed(identity.SecondBrain)
		}
		if reply == "" && noteDraft == "" {
			if flowErr != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "chatbot_reply_failed"})
				return
			}
			c.Status(http.StatusNoContent)
			return
		}

		if generation.orderSummary == "" {
			reply = agents.AddNoteDraft(reply, noteDraft)
		}
		if personalZaloTextBoundary(reply, personalZaloTextLimit) < len(reply) {
			reply = strings.TrimSpace(reply[:personalZaloTextBoundary(reply, personalZaloTextLimit-1)]) + "…"
		}
		response := gin.H{"reply": reply}
		if !handover && !complaintTurn && len(imageSelection.sepayReportPNG) > 0 {
			if image, ok := personalZaloSePayImage(ctx, cfg.EncryptionKey, req, identity.AgentType, agentPlan.Selection.Agent.ID, imageSelection.sepayReportPNG); ok {
				response["images"] = []personalZaloKnowledgeImage{image}
			}
		} else if !handover {
			images := personalZaloRecentArrivalReplyImages(ctx, directGrant.erpPermissions, recentArrivalImagesRequested)
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloProductReplyImages(ctx, directGrant.advicePermissions, imageSelection.products)
			}
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloKnowledgeReplyImages(ctx, req.TenantID, identity.AgentType, imageSelection.knowledgeIDs)
			}
			if len(images) > 0 {
				response["images"] = images
			}
		}
		if generation.orderSummary != "" {
			if receipt := stagePersonalZaloOrderDelivery(ctx, directGrant.erpPermissions, req, reply); receipt != "" {
				response["delivery_receipt"] = receipt
			} else {
				response["reply"] = personalZaloOrderDeliveryUnavailable
			}
			// An order can only be confirmed as it was staged, alone. The note
			// draft waits, and this line fits: personalZaloOrderReplyLimit.
			if noteDraft != "" {
				response["reply"] = response["reply"].(string) + "\n\n" + agents.NoteDraftWaits
			}
		} else if receipt := stageCustomerEmails(ctx, req, emailDrafts); receipt != "" {
			response["delivery_receipt"] = receipt
		}
		if !handover && req.ThreadType == personalZaloThreadGroup && groupTurn.Speaker != "" && sessionConfig.GroupAssistantMode {
			receipt, _ := response["delivery_receipt"].(string)
			if receipt := awaitPersonalZaloGroupDelivery(ctx, req, groupTurn, response["reply"].(string), receipt); receipt != "" {
				response["delivery_receipt"] = receipt
			}
		}
		if req.ThreadType == personalZaloThreadUser {
			writePersonalZaloDirectReply(c, cfg.EncryptionKey, req, response, identity, directGrant)
			return
		}
		writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, response, identity, directGrant)
	}
}

// The classifier already supplied a durable case and summary. Use the inbound
// turn for delivery deduplication, without opening a second handover record.
func sendPersonalZaloStaffWork(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	work models.CustomerCase, reason, action string,
) string {
	prepared := engine.ZaloHandoverWork{NeedsAlert: true}
	reply := sendPersonalZaloHandoverWork(ctx, cfg, channel, req, reason, action, &prepared, work, false)
	if reply == personalZaloHandoverUnavailable {
		return "Dạ, em đã lưu việc trong CQA. Em chưa gửi được thông báo cho người phụ trách ạ."
	}
	return reply
}

func personalZaloMayMatchExistingWork(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest,
	guest, staff, addressed bool,
) bool {
	if guest || staff {
		return false
	}
	conversationEligible := addressed || (req.ThreadType == personalZaloThreadGroup && session.GroupAssistantMode)
	return conversationEligible && personalZaloCanCollectTurn(ctx, session, req)
}

// personalZaloDeferral tells the gateway to wait for more of the turn. Words in
// endsNow are a turn of their own, as the session's keywords are.
func personalZaloDeferral(session personalZaloSessionConfig, req personalZaloChatbotRequest, wait time.Duration, forStaff bool, endsNow ...string) gin.H {
	deferral := gin.H{
		"mode": "chatbot", "idle_ms": wait.Milliseconds(), "max_wait_ms": conversationturn.MaxWait.Milliseconds(),
		"immediate_keywords": append(strings.Split(session.SessionKeyword+";"+session.SessionEndKeyword, ";"), endsNow...),
	}
	if session.ColleagueQuietMinutes > 0 && req.ThreadType == personalZaloThreadUser {
		// Names, even none, tell the gateway to leave it to CQA what staff
		// answered by hand. Who calls the bot while it waits for them has it
		// answer now.
		names := []string{}
		if forStaff {
			names = intake.BotNames(session.GroupBotNames)
		}
		deferral["call_names"] = names
	}
	return deferral
}

func personalZaloCanCollectTurn(ctx context.Context, session personalZaloSessionConfig, req personalZaloChatbotRequest) bool {
	if _, verify := personalZaloVerificationCommand(req.Text); verify {
		return false
	}
	if _, numeric, _ := engine.ResolveNumericSelection(req.Text, nil); numeric {
		return false
	}
	if intake.Is(req.Text, session.SessionKeyword) || intake.Is(req.Text, session.SessionEndKeyword) {
		return false
	}
	return personalZaloWorkReplyHasNoPendingInteraction(ctx, req)
}

func personalZaloWorkReplyHasNoPendingInteraction(ctx context.Context, req personalZaloChatbotRequest) bool {
	if db.RedisClient == nil {
		return true
	}
	groupID := ""
	if req.ThreadType == personalZaloThreadGroup {
		groupID = req.ThreadID
	}
	workKey := engine.BuildSessionKey(req.ChannelID, req.SenderID, groupID)
	keys := []string{
		workKey + engine.PendingOptionsSuffix,
		workKey + engine.AwaitingVariantLineSuffix,
		workKey + engine.AwaitingFollowupSuffix,
		workKey + engine.AwaitingOrderCustomerSuffix,
		workKey + engine.AwaitingDebtCustomerSuffix,
	}
	active, err := db.RedisClient.Get(ctx, personalZaloSessionKey(req)).Result()
	if err == nil && active != "" {
		keys = append(keys, personalZaloSessionFlowScope(req, active)+personalZaloStockMenuSuffix)
	}
	pending, err := db.RedisClient.Exists(ctx, keys...).Result()
	return err == nil && pending == 0
}

type personalZaloKnowledgeImage struct {
	ID            string `json:"id"`
	DeliveryToken string `json:"delivery_token,omitempty"`
	Ephemeral     bool   `json:"ephemeral,omitempty"`
	channels.ZaloImage
	product bool
}

func personalZaloKnowledgeReplyImages(ctx context.Context, tenantID, audience string, imageIDs []string) []personalZaloKnowledgeImage {
	rows, err := engine.LoadPersonalZaloKnowledgeImages(ctx, tenantID, audience, imageIDs)
	if err != nil {
		log.Printf("[personal-zalo] failed to load knowledge image tenant=%s: %v", tenantID, err)
		return nil
	}
	byID := make(map[string]models.KnowledgeDocumentImage, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	var images []personalZaloKnowledgeImage
	for _, id := range imageIDs {
		row, ok := byID[id]
		if !ok {
			continue
		}
		attachment, err := channels.PrepareZaloImage(row.Data)
		if err != nil {
			log.Printf("[personal-zalo] failed to prepare knowledge image %s: %v", row.ID, err)
			continue
		}
		current, err := engine.LoadDeliverableKnowledgeReplyImageMetadata(ctx, tenantID, audience, row.ID)
		if err != nil {
			log.Printf("[personal-zalo] failed to recheck knowledge image %s: %v", row.ID, err)
		}
		if len(current) == 0 {
			continue
		}
		images = append(images, personalZaloKnowledgeImage{ID: row.ID, ZaloImage: attachment})
	}
	return images
}

func personalZaloChatbotChannel(ctx context.Context, req personalZaloChatbotRequest) (models.Channel, bool, error) {
	var channel models.Channel
	err := db.DB.WithContext(ctx).Select("id", "tenant_id", "channel_type", "external_id", "metadata", "is_active").
		Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND personal_zalo_auto_reply_enabled = ?",
			req.ChannelID, req.TenantID, "personal_zalo_import", true, true).
		Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return channel, false, nil
	}
	if err != nil {
		return channel, false, err
	}
	if channel.ExternalID != "" && channel.ExternalID != req.AccountExternalID {
		return channel, false, nil
	}
	metadata, err := decodeMetadataObject(channel.Metadata)
	if err != nil {
		return channel, false, err
	}
	if mode, _ := metadata["chatbot_mode"].(string); mode == "internbot" {
		return channel, false, nil
	}
	scope, _ := metadata["sync_scope"].(string)
	if req.ThreadType == personalZaloThreadGroup {
		enabled, _ := metadata["personal_zalo_group_reply_enabled"].(bool)
		if !enabled || scope == "direct" {
			return channel, false, nil
		}

		blocked, err := personalZaloGroupBlocked(ctx, req.TenantID, req.ThreadID)
		return channel, err == nil && !blocked, err
	}
	return channel, scope != "group", nil
}

func loadPersonalZaloChatbotSettings(ctx context.Context, tenantID string, keys ...string) (map[string]models.AppSetting, error) {
	var rows []models.AppSetting
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	settings := make(map[string]models.AppSetting, len(rows))
	for _, row := range rows {
		settings[row.SettingKey] = row
	}
	return settings, nil
}

// personalZaloChatbotMasterEnabled reads the tenant's AI Agents switch from
// settings loaded with agentswitch.SettingKey.
func personalZaloChatbotMasterEnabled(settings map[string]models.AppSetting) bool {
	return agentswitch.On(settings[agentswitch.SettingKey].ValuePlain)
}

func personalZaloTextBoundary(text string, limit int) int {
	for index, r := range text {
		limit -= utf16.RuneLen(r)
		if limit < 0 {
			return index
		}
	}
	return len(text)
}
