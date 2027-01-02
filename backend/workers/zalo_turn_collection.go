package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type zaloTurnState struct {
	Generation string               `json:"generation"`
	Version    int64                `json:"version"`
	SessionID  string               `json:"session_id"`
	FirstAtMS  int64                `json:"first_at_ms"`
	DueAtMS    int64                `json:"due_at_ms"`
	Messages   []ZaloWebhookPayload `json:"messages"`
	TextBytes  int                  `json:"text_bytes"`
	MediaBytes int                  `json:"media_bytes,omitempty"`
}

const zaloTurnMaxMediaBytes = 48 * 1024

type zaloTurnFlushPayload struct {
	Key        string `json:"key"`
	Generation string `json:"generation"`
	Version    int64  `json:"version"`
}

func zaloTurnCollectionKey(tenantID, channelID, groupID, senderID, sessionID string) string {
	threadID := groupID
	if threadID == "" {
		threadID = "direct:" + senderID
	} else {
		threadID = "group:" + threadID
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{tenantID, channelID, threadID, senderID, "session:" + sessionID}, "\x00")))
	return "zalo_turn:" + hex.EncodeToString(sum[:])
}

// zaloTurnCollecting reports whether more of the sender's turn is awaited.
func zaloTurnCollecting(ctx context.Context, channel models.Channel, groupID, senderID, sessionID string) bool {
	if db.RedisClient == nil {
		return false
	}
	n, err := db.RedisClient.Exists(ctx, zaloTurnCollectionKey(channel.TenantID, channel.ID, groupID, senderID, sessionID)).Result()
	return err == nil && n > 0
}

func newZaloTurnFlushTask(payload zaloTurnFlushPayload) (*asynq.Task, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(typeZaloTurnFlush, raw), nil
}

func newCollectedZaloWebhookTask(payload ZaloWebhookPayload) (*asynq.Task, error) {
	payload.CollectedTurn = true
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeZaloWebhook, raw, asynq.MaxRetry(ZaloWebhookMaxRetry)), nil
}

func eligibleZaloTurnText(payload ZaloWebhookPayload) bool {
	if payload.CollectedTurn || !payload.SignatureVerified {
		return false
	}
	switch payload.EventName {
	case "user_send_text", "user_send_group_text":
		return strings.TrimSpace(payload.Message.Text) != "" && len(payload.Message.Attachments) == 0
	case "user_send_file", "user_send_group_file", "user_send_image", "user_send_group_image",
		"user_send_video", "user_send_group_video":
		return len(zaloOAWorkAttachments(payload)) > 0
	}
	return false
}

// zaloTurnHasInteractiveState keeps replies to menus and backend questions on
// the existing immediate path. Reading the keys does not consume their
// single-use state; the normal handlers below still own that transition.
func zaloTurnHasInteractiveState(ctx context.Context, workKey, text string) bool {
	if db.RedisClient == nil || workKey == "" {
		return false
	}
	keys := []string{
		workKey + engine.AwaitingFollowupSuffix,
		workKey + engine.AwaitingVariantLineSuffix,
		workKey + engine.AwaitingOrderCustomerSuffix,
		workKey + engine.AwaitingDebtCustomerSuffix,
	}
	if isDisambiguationReply(text) {
		keys = append(keys, workKey+engine.PendingOptionsSuffix)
	}
	n, err := db.RedisClient.Exists(ctx, keys...).Result()
	return err == nil && n > 0
}

func zaloOACollectionWait(ctx context.Context, tenantID, sessionID, groupID string, payload ZaloWebhookPayload) time.Duration {
	message := payload.Message
	var recent []chatmemory.RecentTurn
	if groupID == "" {
		recent = chatmemory.RecentTurns(ctx, sessionID, message.MsgID, message.Text, false, 0) // asked of customer chats alone
	} else {
		recent = chatmemory.RecentTurnsForSender(ctx, sessionID, message.MsgID, message.Text, payload.Sender.ID, 0)
	}
	var conversation strings.Builder
	if len(recent) > 0 {
		conversation.WriteString("<tin_gan_day>\n")
		for _, turn := range recent {
			fmt.Fprintf(&conversation, "%s: %s\n", turn.Speaker, engine.UntrustedText(engine.RedactPersonalZaloSecrets(turn.Text)))
		}
		conversation.WriteString("</tin_gan_day>")
	}
	conversationText := conversation.String()
	if groupID != "" {
		conversationText = engine.ZaloGroupCollectionContext + conversationText
	}
	return engine.ZaloCollectionWait(ctx, tenantID, conversationText, message.Text, len(message.Attachments) > 0)
}

var errZaloCollectionNeedsWait = errors.New("first Zalo message needs a collection wait")

// collectZaloTextTurn adds payload to the turn its sender is writing. After a
// message that isLast nothing is waited for, as after a call for staff: it ends
// the turn that is being collected, or is answered now without one.
func collectZaloTextTurn(ctx context.Context, client *asynq.Client, payload ZaloWebhookPayload, tenantID, channelID, groupID, sessionID string,
	chooseInitialWait func() time.Duration, isLast func() bool,
) (bool, error) {
	if client == nil || db.RedisClient == nil || !eligibleZaloTurnText(payload) {
		return false, nil
	}
	textBytes := len(payload.Message.Text)
	media, err := json.Marshal(payload.Message.Attachments)
	if err != nil {
		return false, err
	}
	mediaBytes := 0
	if len(payload.Message.Attachments) > 0 {
		mediaBytes = len(media)
	}
	if textBytes > conversationturn.MaxTextBytes || mediaBytes > zaloTurnMaxMediaBytes {
		return false, nil
	}
	key := zaloTurnCollectionKey(tenantID, channelID, groupID, payload.Sender.ID, sessionID)
	firstAt := time.Now()
	last := conversationturn.HumanRequested(payload.Message.Text) || isLast()
	var initialWait time.Duration
	var state zaloTurnState
	accepted := true
	collect := func(tx *redis.Tx) error {
		raw, err := tx.Get(ctx, key).Bytes()
		continuing := err == nil
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		now := time.Now()
		wait := conversationturn.ContinuationWait
		if last {
			wait = 0
		}
		if continuing {
			if err := json.Unmarshal(raw, &state); err != nil {
				return err
			}
			if state.SessionID != sessionID {
				return fmt.Errorf("collected Zalo turn crossed session boundary")
			}
			for _, existing := range state.Messages {
				if existing.Message.MsgID != "" && existing.Message.MsgID == payload.Message.MsgID {
					return nil
				}
			}
			if len(state.Messages) >= conversationturn.MaxMessages || state.TextBytes+textBytes > conversationturn.MaxTextBytes ||
				state.MediaBytes+mediaBytes > zaloTurnMaxMediaBytes {
				state.DueAtMS = now.UnixMilli()
				state.Version++
				accepted = false
			} else {
				state.Messages = append(state.Messages, payload)
				state.TextBytes += textBytes
				state.MediaBytes += mediaBytes
				state.Version++
			}
		} else {
			if last {
				return redis.Nil
			}
			if initialWait == 0 {
				return errZaloCollectionNeedsWait
			}
			wait = initialWait
			state = zaloTurnState{Generation: uuid.NewString(), Version: 1, SessionID: sessionID, FirstAtMS: firstAt.UnixMilli(), Messages: []ZaloWebhookPayload{payload}, TextBytes: textBytes, MediaBytes: mediaBytes}
		}

		if accepted {
			due := now.Add(wait)
			maxDue := time.UnixMilli(state.FirstAtMS).Add(conversationturn.MaxWait)
			if due.After(maxDue) {
				due = maxDue
			}
			state.DueAtMS = due.UnixMilli()
		}
		encoded, err := json.Marshal(state)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, encoded, conversationturn.MaxAge+conversationturn.MaxWait)
			return nil
		})
		return err
	}
	err = db.RedisClient.Watch(ctx, collect, key)
	if errors.Is(err, errZaloCollectionNeedsWait) {
		// Classify only a new batch, outside the Redis transaction.
		initialWait = chooseInitialWait()
		err = db.RedisClient.Watch(ctx, collect, key)
	}
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	task, err := newZaloTurnFlushTask(zaloTurnFlushPayload{Key: key, Generation: state.Generation, Version: state.Version})
	if err != nil {
		return false, err
	}
	delay := time.Until(time.UnixMilli(state.DueAtMS))
	if delay < 0 {
		delay = 0
	}
	taskID := fmt.Sprintf("zalo-turn-%s-%s-%d", strings.TrimPrefix(key, "zalo_turn:"), state.Generation, state.Version)
	_, err = client.EnqueueContext(ctx, task, asynq.ProcessIn(delay), asynq.TaskID(taskID), asynq.Retention(conversationturn.MaxAge))
	if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return false, err
	}
	return accepted, nil
}

// withoutRecordedComplaints returns the messages of a turn that are still to be
// answered, what to tell the customer of the complaints among them and when the
// last of those was sent.
func withoutRecordedComplaints(messages []ZaloWebhookPayload) (rest []ZaloWebhookPayload, reply, at string) {
	var replies []string
	for _, message := range messages {
		if message.ComplaintReply == "" {
			rest = append(rest, message)
			continue
		}
		if at = message.Timestamp; !slices.Contains(replies, message.ComplaintReply) {
			replies = append(replies, message.ComplaintReply)
		}
	}
	return rest, strings.Join(replies, "\n"), at
}

// firstZaloComplaintReply reports whether the turn has not told the customer of
// their complaint yet: the rest of it may be tried again.
func firstZaloComplaintReply(ctx context.Context, turnID string) bool {
	first, err := db.RedisClient.SetNX(ctx, zaloComplaintToldKey(turnID), "1", conversationturn.MaxAge).Result()
	return err != nil || first
}

func zaloComplaintToldKey(turnID string) string { return "zalo_complaint_told:" + turnID }

func mergeZaloTurn(state zaloTurnState) (ZaloWebhookPayload, bool) {
	if len(state.Messages) == 0 {
		return ZaloWebhookPayload{}, false
	}
	messages := append([]ZaloWebhookPayload(nil), state.Messages...)
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].Timestamp < messages[j].Timestamp })
	rest, complaintReply, complaintAt := withoutRecordedComplaints(messages)
	onlyComplaints := len(rest) == 0
	if !onlyComplaints {
		messages = rest
	}
	payload := messages[len(messages)-1]
	payload.ComplaintReply, payload.ComplaintAt, payload.OnlyComplaints = complaintReply, complaintAt, onlyComplaints
	parts := make([]string, 0, len(state.Messages))
	ids := make([]string, 0, len(state.Messages))
	timeline := make([]zaloOATimedText, 0, len(state.Messages))
	var sources []models.WorkAttachmentSource
	var attachments []ZaloWebhookAttachment
	var replyRefs []zaloOAReplyReference
	caseMessages := make([]caselink.Message, 0, len(messages))
	for _, message := range messages {
		if message.SignatureVerified {
			caseMessages = append(caseMessages, caselink.Message{
				ID:   firstNonBlank(message.Message.MsgID, message.Message.AlternateID),
				Text: message.Message.Text, QuoteID: message.Message.QuoteMsgID,
			})
		}
		if text := strings.TrimSpace(message.Message.Text); text != "" {
			parts = append(parts, text)
			timeline = append(timeline, zaloOATimedText{SentAtMS: webhookTime(message.Timestamp).UnixMilli(), Text: text})
		}
		if id := strings.TrimSpace(message.Message.MsgID); id != "" {
			ids = append(ids, id)
		}
		if original := zaloOAWorkAttachments(message); len(original) > 0 {
			sources = append(sources, original...)
			attachments = append(attachments, message.Message.Attachments...)
		}
		if originalID := strings.TrimSpace(message.Message.QuoteMsgID); message.SignatureVerified && originalID != "" {
			replyRefs = append(replyRefs, zaloOAReplyReference{
				OriginalMessageID: originalID,
				ReplyMessageID:    message.Message.MsgID,
				ReplyTimestamp:    message.Timestamp,
				ReplyText:         message.Message.Text,
			})
		}
	}
	text := strings.Join(parts, "\n")
	if len(text) > conversationturn.MaxTextBytes {
		text = text[:conversationturn.MaxTextBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	payload.Message.Text = text
	payload.Message.Attachments = attachments
	payload.CollectedTurn = true
	payload.CollectedMsgIDs = ids
	payload.CollectedSessionID = state.SessionID
	payload.CollectedSinceMS = webhookTime(messages[0].Timestamp).UnixMilli()
	payload.CollectedTimeline = timeline
	payload.CollectedWorkMedia = casework.NormalizeAttachments(sources)
	payload.CollectedReplyRefs = replyRefs
	payload.CollectedCaseMessages = caseMessages
	payload.ResolvedReplies = nil
	payload.ResolvedReplyChain = nil
	payload.ResolvedReplyMedia = nil
	sum := sha256.Sum256([]byte(strings.Join(ids, "\x00") + "\x00" + text))
	payload.Message.MsgID = "turn-" + hex.EncodeToString(sum[:16])
	return payload, text != "" || len(payload.CollectedWorkMedia) > 0
}

// HandleZaloTurnFlushTask converts the latest version of a durable collection
// into one ordinary OA webhook task. Stale delayed tasks are harmless.
func HandleZaloTurnFlushTask(cfg *config.Config) asynq.HandlerFunc {
	var client *asynq.Client
	if cfg.RedisURL != "" {
		if opt, err := asynq.ParseRedisURI(cfg.RedisURL); err == nil {
			client = asynq.NewClient(opt)
		}
	}
	return func(ctx context.Context, task *asynq.Task) error {
		if client == nil || db.RedisClient == nil {
			return fmt.Errorf("Zalo turn flush requires Redis")
		}
		var request zaloTurnFlushPayload
		if err := json.Unmarshal(task.Payload(), &request); err != nil {
			return fmt.Errorf("decode Zalo turn flush: %v: %w", err, asynq.SkipRetry)
		}
		state, sealedKey, sealed, err := sealZaloTurnVersion(ctx, request)
		if err != nil {
			return err
		}
		if !sealed {
			if state.Generation == request.Generation && state.Version == request.Version && state.DueAtMS > time.Now().UnixMilli() {
				return errors.New("Zalo turn quiet period has not elapsed")
			}
			return nil
		}
		if time.Since(time.UnixMilli(state.FirstAtMS)) > conversationturn.MaxAge {
			return db.RedisClient.Del(ctx, sealedKey).Err()
		}
		payload, ok := mergeZaloTurn(state)
		if !ok {
			return db.RedisClient.Del(ctx, sealedKey).Err()
		}
		collectedTask, err := newCollectedZaloWebhookTask(payload)
		if err != nil {
			return err
		}
		_, err = client.EnqueueContext(ctx, collectedTask, asynq.TaskID("zalo-collected-"+strings.TrimPrefix(request.Key, "zalo_turn:")+fmt.Sprintf("-%s-%d", request.Generation, request.Version)), asynq.Retention(conversationturn.MaxAge))
		if err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
			return err
		}
		return db.RedisClient.Del(ctx, sealedKey).Err()
	}
}

func zaloTurnSealedKey(request zaloTurnFlushPayload) string {
	return request.Key + ":sealed:" + request.Generation
}

// sealZaloTurnVersion atomically moves an active collection to a durable
// outbox key before it is enqueued. A concurrent append either wins the WATCH
// and changes the version, or starts a separate generation after the rename.
func sealZaloTurnVersion(ctx context.Context, request zaloTurnFlushPayload) (zaloTurnState, string, bool, error) {
	sealedKey := zaloTurnSealedKey(request)
	if raw, err := db.RedisClient.Get(ctx, sealedKey).Bytes(); err == nil {
		var state zaloTurnState
		if err := json.Unmarshal(raw, &state); err != nil {
			return state, sealedKey, false, err
		}
		return state, sealedKey, true, nil
	} else if !errors.Is(err, redis.Nil) {
		return zaloTurnState{}, sealedKey, false, err
	}

	var state zaloTurnState
	sealed := false
	err := db.RedisClient.Watch(ctx, func(tx *redis.Tx) error {
		raw, err := tx.Get(ctx, request.Key).Bytes()
		if errors.Is(err, redis.Nil) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			return err
		}
		if state.Generation != request.Generation || state.Version != request.Version || state.DueAtMS > time.Now().UnixMilli() {
			return nil
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Rename(ctx, request.Key, sealedKey)
			pipe.Expire(ctx, sealedKey, conversationturn.MaxAge)
			return nil
		})
		if err == nil {
			sealed = true
		}
		return err
	}, request.Key)
	return state, sealedKey, sealed, err
}

// zaloOATurnStart is when the first message of a turn was sent, in Unix
// milliseconds; 0 when Zalo gave no time.
func zaloOATurnStart(payload ZaloWebhookPayload) int64 {
	if !payload.CollectedTurn {
		return max(sentTime(payload.Timestamp).UnixMilli(), 0)
	}
	var first int64
	for i, message := range payload.CollectedTimeline {
		if i == 0 || message.SentAtMS < first {
			first = message.SentAtMS
		}
	}
	return max(first, 0)
}
