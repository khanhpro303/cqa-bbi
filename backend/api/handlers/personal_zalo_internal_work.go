package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
)

const personalZaloWorkAttachmentLimit = 8

func normalizePersonalZaloWorkAttachments(attachments []models.WorkAttachmentSource, messageID string) ([]models.WorkAttachmentSource, bool) {
	if len(attachments) > personalZaloWorkAttachmentLimit {
		return nil, false
	}
	result := make([]models.WorkAttachmentSource, 0, len(attachments))
	for _, attachment := range attachments {
		attachment.Type = strings.TrimSpace(attachment.Type)
		attachment.URL = strings.TrimSpace(attachment.URL)
		attachment.Name = strings.TrimSpace(attachment.Name)
		if (attachment.Type != "image" && attachment.Type != "video" && attachment.Type != "file") ||
			(attachment.Type == "video" && !channels.AllowedZaloVideoURL(attachment.URL)) ||
			(attachment.Type != "video" && !channels.AllowedPersonalZaloAttachmentURL(attachment.URL)) ||
			(attachment.MessageID != "" && attachment.MessageID != messageID) ||
			personalZaloTextBoundary(attachment.Name, 255) != len(attachment.Name) {
			return nil, false
		}
		attachment.MessageID = messageID
		attachment.Name = path.Base(strings.ReplaceAll(attachment.Name, "\\", "/"))
		if attachment.Name == "." || attachment.Name == "/" || attachment.Name == ".." {
			attachment.Name = ""
		}
		if slices.ContainsFunc(result, func(saved models.WorkAttachmentSource) bool {
			return saved.MessageID == attachment.MessageID && saved.Type == attachment.Type && saved.URL == attachment.URL
		}) {
			continue
		}
		result = append(result, attachment)
	}
	return result, true
}

func personalZaloWorkAttachments(req personalZaloChatbotRequest) []models.WorkAttachmentSource {
	var result []models.WorkAttachmentSource
	add := func(messageID string, attachments []models.WorkAttachmentSource, photos []personalZaloPhoto) {
		if len(attachments) == 0 {
			for _, photo := range photos {
				attachments = append(attachments, models.WorkAttachmentSource{MessageID: messageID, Type: "image", URL: photo.URL})
			}
		}
		for _, attachment := range attachments {
			if len(result) == personalZaloWorkAttachmentLimit {
				return
			}
			if !slices.ContainsFunc(result, func(saved models.WorkAttachmentSource) bool {
				return saved.MessageID == attachment.MessageID && saved.Type == attachment.Type && saved.URL == attachment.URL
			}) {
				result = append(result, attachment)
			}
		}
	}
	if len(req.InternbotTurnMessages) > 0 {
		for _, message := range req.InternbotTurnMessages {
			attachments, photos := message.SourceAttachments, message.ImageAttachments
			if message.MessageID == req.MessageID {
				if len(attachments) == 0 {
					attachments = req.SourceAttachments
				}
				if len(photos) == 0 {
					photos = req.ImageAttachments
				}
			}
			add(message.MessageID, attachments, photos)
		}
		return result
	}
	add(req.MessageID, req.SourceAttachments, req.ImageAttachments)
	return result
}

func personalZaloHasVideo(attachments []models.WorkAttachmentSource) bool {
	return slices.ContainsFunc(attachments, func(attachment models.WorkAttachmentSource) bool { return attachment.Type == "video" })
}

var trackPersonalZaloInternalWork = engine.TrackInternalWorkOutcome

type personalZaloInternalWorkOptions struct {
	handover           bool
	permissionFollowUp bool
	requireWork        bool
	suppressAlert      bool
	onlyUpdateCaseID   string
}

// personalZaloInternalWorkChannel reloads every mutable boundary immediately
// before a group work write. AI classification and history construction may
// outlive a channel toggle, thread approval or CRM membership change.
func personalZaloInternalWorkChannel(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, source string) (models.Channel, bool, error) {
	if req.ThreadType != personalZaloThreadGroup {
		return channel, true, nil
	}
	var latest models.Channel
	switch source {
	case "internbot":
		var mode personalZaloInternbotConfig
		var err error
		latest, mode, err = personalZaloInternbotChannel(ctx, req)
		if err != nil {
			return latest, false, err
		}
		eligible, err := personalZaloInternbotEligible(ctx, latest, req, mode)
		if err != nil || !eligible {
			return latest, false, err
		}
	default:
		var enabled bool
		var err error
		latest, enabled, err = personalZaloChatbotChannel(ctx, req)
		if err != nil || !enabled {
			return latest, false, err
		}
		approved, err := personalZaloThreadApproved(ctx, req)
		if err != nil || !approved {
			return latest, false, err
		}
	}
	// The tenant's master switch stops every bot, Chatbot and Internbot alike.
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, agentswitch.SettingKey)
	if err != nil || !personalZaloChatbotMasterEnabled(settings) {
		return latest, false, err
	}
	if latest.ID != channel.ID || latest.ExternalID != channel.ExternalID {
		return latest, false, nil
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, latest, req.ThreadID, req.SenderID)
	return latest, err == nil && access.Allowed, err
}

// personalZaloTrackInternalWork records the turn's work. A storage fault
// (engine.ErrInternalWorkPersistence, also a failed group recheck) is
// returned for the caller to answer personalZaloRetryTurn.
func personalZaloTrackInternalWork(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, source, ref, history, action string, options personalZaloInternalWorkOptions) (models.CustomerCase, error) {
	result, err := recordPersonalZaloInternalWork(ctx, channel, req, source, ref, history, action, options)
	if result.Event.Kind == "followup" {
		notifyPersonalZaloWorkEvent(ctx, cfg, channel, req, result)
	}
	if errors.Is(err, engine.ErrInternalWorkPersistence) {
		return result.Work, err
	}
	return result.Work, nil
}

// personalZaloRetryTurn answers a turn CQA could not finish for a passing
// fault (storage, a group recheck that could not run): nothing was sent and
// the gateway asks again (retry: true). Every surface retries such a turn.
func personalZaloRetryTurn(c *gin.Context, code string) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"error": code, "retry": true})
}

// personalZaloTurnMentions lists the sender's tags in the order the messages
// were sent. In a collected turn the anchor is the last message; its
// top-level tags stand in only where its entry carries none.
func personalZaloTurnMentions(req personalZaloChatbotRequest) []engine.InternalWorkMention {
	var mentions []engine.InternalWorkMention
	anchorSeen := false
	for _, message := range req.InternbotTurnMessages {
		if message.SenderID != req.SenderID || message.FromAccount {
			continue
		}
		if message.MessageID == req.MessageID {
			anchorSeen = true
			if len(message.Mentions) == 0 {
				mentions = append(mentions, req.Mentions...)
				continue
			}
		}
		mentions = append(mentions, message.Mentions...)
	}
	if !anchorSeen {
		mentions = append(mentions, req.Mentions...)
	}
	return mentions
}

// personalZaloComplaintMentionLimit bounds the distinct tags a complaint
// grant carries; later tags are dropped, never the whole list.
const personalZaloComplaintMentionLimit = 20

func personalZaloComplaintMentions(req personalZaloChatbotRequest) []engine.InternalWorkMention {
	if req.ThreadType != personalZaloThreadGroup {
		return nil
	}
	var mentions []engine.InternalWorkMention
	seen := map[string]bool{}
	for _, mention := range personalZaloTurnMentions(req) {
		if mention.UserID == req.AccountExternalID || !engine.ValidInternalWorkZaloID(mention.UserID) || seen[mention.UserID] {
			continue
		}
		seen[mention.UserID] = true
		mentions = append(mentions, mention)
		if len(mentions) == personalZaloComplaintMentionLimit {
			break
		}
	}
	return mentions
}

func buildPersonalZaloWorkTurn(channel models.Channel, req personalZaloChatbotRequest, attachments []models.WorkAttachmentSource, source, ref, history, action string, options personalZaloInternalWorkOptions) engine.InternalWorkTurn {
	text := redactPersonalZaloInternbotSecrets(req.Text)
	if req.fromStaff() {
		attachments = casework.StaffAttachments(attachments)
	}
	hasVideo := personalZaloHasVideo(attachments)
	if strings.TrimSpace(text) == "" {
		text = "[Ảnh đính kèm]"
		if hasVideo {
			text = "[Video đính kèm]"
		} else if slices.ContainsFunc(attachments, func(attachment models.WorkAttachmentSource) bool { return attachment.Type == "file" }) {
			text = "[Tệp đính kèm]"
		}
	}
	replyContext := personalZaloQuotedContext(req)
	history = strings.TrimSuffix(history, replyContext)
	if hasVideo && req.CurrentVideoContext != "" {
		text += "\n" + req.CurrentVideoContext
	}
	// What the turn's photos show: without it an uncaptioned photo is only
	// "[Ảnh đính kèm]" and the work is named after older chat lines.
	if req.CurrentImageContext != "" && slices.ContainsFunc(attachments, func(attachment models.WorkAttachmentSource) bool { return attachment.Type == "image" }) {
		text += "\n" + req.CurrentImageContext
	}
	return engine.InternalWorkTurn{
		TenantID: req.TenantID, ChannelID: channel.ID, ThreadType: req.ThreadType, ThreadID: req.ThreadID,
		SenderID: req.SenderID, TurnID: personalZaloInternalWorkTurnID(req), Source: source, Ref: ref,
		Text: text, History: history, ReplyContext: replyContext, LinkEvidence: personalZaloCaseEvidence(req),
		StaffAction: action, ReporterName: req.SenderName,
		Attachments: attachments,
		Mentions:    personalZaloTurnMentions(req), MessageIDs: personalZaloInternalWorkMessageIDs(req),
		Handover: options.handover || options.permissionFollowUp, EvaluateNew: req.ThreadType == personalZaloThreadGroup,
		PermissionFollowUp: options.permissionFollowUp, RequireWork: options.requireWork,
		SuppressAlert: options.suppressAlert, At: time.Now(),
	}
}

func recordPersonalZaloInternalWork(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, source, ref, history, action string, options personalZaloInternalWorkOptions) (casework.Result, error) {
	attachments := personalZaloWorkAttachments(req)
	if (strings.TrimSpace(req.Text) == "" && len(attachments) == 0) || ctx.Err() != nil {
		return casework.Result{}, ctx.Err()
	}
	latest, allowed, err := personalZaloInternalWorkChannel(ctx, channel, req, source)
	if err != nil {
		// Could not tell: a storage fault the caller retries, never "no work".
		return casework.Result{}, fmt.Errorf("%w: recheck the chat: %w", engine.ErrInternalWorkPersistence, err)
	}
	if !allowed {
		return casework.Result{}, nil
	}
	workParent := context.WithoutCancel(ctx)
	if options.permissionFollowUp || options.requireWork || options.suppressAlert {
		workParent = ctx
	}
	workCtx, cancel := context.WithTimeout(workParent, 16*time.Second)
	defer cancel()
	turn := buildPersonalZaloWorkTurn(latest, req, attachments, source, ref, history, action, options)
	var work casework.Result
	if options.onlyUpdateCaseID != "" {
		work, err = engine.TrackInternalWorkFollowup(workCtx, turn, options.onlyUpdateCaseID)
	} else {
		work, err = trackPersonalZaloInternalWork(workCtx, turn)
	}
	if err != nil {
		log.Printf("[internal-work] %s channel %s: %v", source, channel.ID, err)
		return casework.Result{}, err
	}
	return work, nil
}

var recordPersonalZaloInternalWorkReply = engine.RecordInternalWorkReplyOutcome

// personalZaloCaseEvidence keeps native message metadata separate from the model's
// annotated text and retrieved context.
func personalZaloCaseEvidence(req personalZaloChatbotRequest) caselink.Evidence {
	messages := req.InternbotTurnMessages
	if len(messages) == 0 && req.WorkMessageID == "" {
		messages = req.TurnMessages
	}
	var evidence caselink.Evidence
	add := func(id, text string, reply *engine.ZaloReply) {
		if strings.TrimSpace(id) == "" {
			return
		}
		message := caselink.Message{ID: id, Text: redactPersonalZaloInternbotSecrets(text)}
		if reply != nil && engine.ValidZaloReplyID(reply.MessageID) && reply.MessageID != id {
			message.QuoteID = reply.MessageID
		}
		evidence.Messages = append(evidence.Messages, message)
	}
	if len(messages) == 0 {
		text := req.Text
		if req.WorkRawText != nil {
			text = *req.WorkRawText
		}
		add(personalZaloInternalWorkTurnID(req), text, req.ZaloReply)
		return evidence
	}
	for _, message := range messages {
		if message.SenderID == req.SenderID && !message.FromAccount {
			add(message.MessageID, message.Text, message.ZaloReply)
		}
	}
	return evidence
}

func personalZaloInternalWorkMessageIDs(req personalZaloChatbotRequest) []string {
	seen := make(map[string]struct{}, len(req.InternbotTurnMessages)+1)
	ids := make([]string, 0, len(req.InternbotTurnMessages)+1)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, message := range req.InternbotTurnMessages {
		add(message.MessageID)
	}
	add(personalZaloInternalWorkTurnID(req))
	return ids
}

func personalZaloInternalWorkTurnID(req personalZaloChatbotRequest) string {
	if id := strings.TrimSpace(req.WorkMessageID); id != "" {
		return id
	}
	return req.MessageID
}

type personalZaloQuotedTurn struct {
	req      personalZaloChatbotRequest
	original string
}

// personalZaloQuotedTurns returns each message of the turn that natively quotes
// another one, with only its own text, tags and attachments.
func personalZaloQuotedTurns(req personalZaloChatbotRequest) []personalZaloQuotedTurn {
	turns := make([]personalZaloQuotedTurn, 0, len(req.InternbotTurnMessages)+1)
	seen := make(map[string]struct{}, len(req.InternbotTurnMessages)+1)
	appendTurn := func(turnReq personalZaloChatbotRequest, quote *engine.ZaloReply) {
		if quote == nil || !engine.ValidZaloReplyID(quote.MessageID) || turnReq.MessageID == "" {
			return
		}
		key := turnReq.MessageID + "\x00" + quote.MessageID
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		turns = append(turns, personalZaloQuotedTurn{req: turnReq, original: quote.MessageID})
	}
	for _, message := range req.InternbotTurnMessages {
		member := req
		member.MessageID, member.Text, member.SentAt = message.MessageID, message.Text, message.SentAt
		member.SenderID, member.SenderName = message.SenderID, message.SenderName
		member.ZaloReply = message.ZaloReply
		member.Mentions = message.Mentions
		member.ImageAttachments, member.SourceAttachments = message.ImageAttachments, message.SourceAttachments
		member.InternbotTurnMessages, member.TurnMessages = nil, nil
		if member.MessageID == req.MessageID {
			if len(member.Mentions) == 0 {
				member.Mentions = req.Mentions
			}
			if len(member.ImageAttachments) == 0 {
				member.ImageAttachments = req.ImageAttachments
			}
			if len(member.SourceAttachments) == 0 {
				member.SourceAttachments = req.SourceAttachments
			}
			if req.ZaloReply != nil {
				member.ZaloReply = req.ZaloReply
			}
		}
		appendTurn(member, member.ZaloReply)
	}
	appendTurn(req, req.ZaloReply)
	return turns
}

// personalZaloRecordQuotedWork follows the native reply relationship directly
// to a durable internal-work event. The database lookup is scoped to the exact
// channel and conversation, so an old reply can update its original open work
// after the short-lived handover matcher has expired.
func personalZaloRecordQuotedWork(ctx context.Context, channel models.Channel, req *personalZaloChatbotRequest, source string) (bool, []casework.Result, error) {
	return personalZaloRecordQuotes(ctx, channel, req, source, false)
}

// personalZaloRecordStaffQuotedWork is personalZaloRecordQuotedWork for staff
// talking in a group: a quote that says nothing about the work is not matched,
// so it stays in the turn as the ordinary message it is.
func personalZaloRecordStaffQuotedWork(ctx context.Context, channel models.Channel, req *personalZaloChatbotRequest, source string) (bool, []casework.Result, error) {
	return personalZaloRecordQuotes(ctx, channel, req, source, true)
}

func personalZaloRecordQuotes(ctx context.Context, channel models.Channel, req *personalZaloChatbotRequest, source string, recordedOnly bool) (bool, []casework.Result, error) {
	if req == nil {
		return false, nil, nil
	}
	turns := personalZaloQuotedTurns(*req)
	sourceMessages := max(len(req.InternbotTurnMessages), 1)

	matchedMessages := make(map[string]bool, len(turns))
	var outcomes []casework.Result
	for _, quoted := range turns {
		attachments := personalZaloWorkAttachments(quoted.req)
		if quoted.req.fromStaff() {
			attachments = casework.StaffAttachments(attachments)
		}
		text := strings.TrimSpace(redactPersonalZaloInternbotSecrets(quoted.req.Text))
		if text == "" && len(attachments) > 0 {
			text = "[Ảnh đính kèm]"
			if slices.ContainsFunc(attachments, func(attachment models.WorkAttachmentSource) bool { return attachment.Type == "file" }) {
				text = "[Tệp đính kèm]"
			}
		}
		out, err := recordPersonalZaloInternalWorkReply(ctx, engine.InternalWorkTurn{
			TenantID: quoted.req.TenantID, ChannelID: channel.ID,
			ThreadType: quoted.req.ThreadType, ThreadID: quoted.req.ThreadID,
			SenderID: quoted.req.SenderID, TurnID: quoted.req.MessageID, Source: source,
			Text: text, ReporterName: quoted.req.SenderName, Attachments: attachments,
			Mentions:   quoted.req.Mentions,
			MessageIDs: []string{quoted.req.MessageID}, At: quoted.req.SentAt,
			LinkEvidence: caselink.Evidence{Messages: []caselink.Message{{ID: quoted.req.MessageID, Text: strings.TrimSpace(redactPersonalZaloInternbotSecrets(quoted.req.Text)), QuoteID: quoted.original}}},
			LoadContext: func() (string, string) {
				member := quoted.req
				resolvePersonalZaloQuoteSources(ctx, &member)
				return strings.Join(internbotConversationLines(ctx, channel, member), "\n"), personalZaloQuotedContext(member)
			},
		}, quoted.original, "")
		if err != nil {
			return false, outcomes, err
		}
		if out.Matched && (out.Event.ID != "" || !recordedOnly) {
			matchedMessages[quoted.req.MessageID] = true
		}
		if out.Event.ID != "" {
			outcomes = append(outcomes, casework.Result{Work: out.Work, Event: out.Event, Repeated: out.Repeated})
		}
	}
	matched := len(matchedMessages)
	if matched > 0 && matched < sourceMessages && len(req.InternbotTurnMessages) > 0 {
		dropPersonalZaloTurnMessages(req, matchedMessages)
	}
	// A collected turn can contain a reply to old work and a separate fresh
	// request. Record the exact linked bubbles, then let the remaining turn keep
	// flowing unless every source bubble was matched to durable work.
	return matched > 0 && matched == sourceMessages, outcomes, nil
}

// dropPersonalZaloTurnMessages takes messages that are already dealt with out of
// a collected turn, at least one of which stays. MessageID and SentAt remain the
// anchor's even when the anchor itself is dropped: the gateway's delivery
// checks are bound to them.
func dropPersonalZaloTurnMessages(req *personalZaloChatbotRequest, done map[string]bool) {
	remaining := make([]personalZaloRecentMessage, 0, len(req.InternbotTurnMessages))
	parts := make([]string, 0, len(req.InternbotTurnMessages))
	for _, message := range req.InternbotTurnMessages {
		if done[message.MessageID] {
			continue
		}
		remaining = append(remaining, message)
		// The turn's text had its pairing codes hidden; the messages have not.
		if text := strings.TrimSpace(redactPersonalZaloPairingCodes(message.Text)); text != "" {
			parts = append(parts, text)
		}
	}
	req.InternbotTurnMessages = remaining
	req.Text = strings.Join(parts, "\n")
	req.WorkMessageID = remaining[len(remaining)-1].MessageID
	if done[req.MessageID] {
		req.ZaloReply = nil
		req.InternbotText = ""
		req.Mentions = nil
		req.ImageAttachments = nil
		req.SourceAttachments = nil
	}
}

func personalZaloHasQuotedWorkCandidate(req personalZaloChatbotRequest) bool {
	if req.ZaloReply != nil && engine.ValidZaloReplyID(req.ZaloReply.MessageID) {
		return true
	}
	return slices.ContainsFunc(req.InternbotTurnMessages, func(message personalZaloRecentMessage) bool {
		return message.ZaloReply != nil && engine.ValidZaloReplyID(message.ZaloReply.MessageID)
	})
}

func personalZaloReplyIsOperational(req personalZaloChatbotRequest, session personalZaloSessionConfig) bool {
	if req.DeliveryReceipt != "" || req.DeliveryToken != "" || req.ReconciliationProof != "" ||
		personalZaloLegacyOrderCommand.MatchString(strings.TrimSpace(req.Text)) {
		return true
	}
	if _, verification := personalZaloVerificationCommand(req.Text); verification {
		return true
	}
	return intake.Is(req.Text, session.SessionKeyword) ||
		intake.Is(req.Text, session.SessionEndKeyword)
}

func internbotNoticeReference(notice internbotWorkNotice) string {
	prefix := "Việc #"
	if notice.Update {
		prefix = "Cập nhật việc #"
	}
	text, ok := strings.CutPrefix(notice.Text, prefix)
	if !ok {
		return ""
	}
	ref, _, _ := strings.Cut(text, " — ")
	return ref
}
