package workers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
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
}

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
	return asynq.NewTask(TypeZaloWebhook, raw), nil
}

func eligibleZaloTurnText(payload ZaloWebhookPayload) bool {
	if payload.CollectedTurn || !payload.SignatureVerified || strings.TrimSpace(payload.Message.Text) == "" || len(payload.Message.Attachments) != 0 {
		return false
	}
	return payload.EventName == "user_send_text" || payload.EventName == "user_send_group_text"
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

func collectZaloTextTurn(ctx context.Context, client *asynq.Client, payload ZaloWebhookPayload, tenantID, channelID, groupID, sessionID string) (bool, error) {
	if client == nil || db.RedisClient == nil || !eligibleZaloTurnText(payload) {
		return false, nil
	}
	textBytes := len(payload.Message.Text)
	if textBytes > conversationturn.MaxTextBytes {
		return false, nil
	}
	key := zaloTurnCollectionKey(tenantID, channelID, groupID, payload.Sender.ID, sessionID)
	now := time.Now()
	var state zaloTurnState
	accepted := true
	err := db.RedisClient.Watch(ctx, func(tx *redis.Tx) error {
		raw, err := tx.Get(ctx, key).Bytes()
		continuing := err == nil
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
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
			if len(state.Messages) >= conversationturn.MaxMessages || state.TextBytes+textBytes > conversationturn.MaxTextBytes {
				state.DueAtMS = now.UnixMilli()
				state.Version++
				accepted = false
			} else {
				state.Messages = append(state.Messages, payload)
				state.TextBytes += textBytes
				state.Version++
			}
		} else {
			wait := conversationturn.Wait(payload.Message.Text, false)
			if wait <= 0 {
				return redis.Nil
			}
			state = zaloTurnState{Generation: uuid.NewString(), Version: 1, SessionID: sessionID, FirstAtMS: now.UnixMilli(), Messages: []ZaloWebhookPayload{payload}, TextBytes: textBytes}
		}

		if accepted {
			wait := conversationturn.Wait(payload.Message.Text, continuing)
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
	}, key)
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

func mergeZaloTurn(state zaloTurnState) (ZaloWebhookPayload, bool) {
	if len(state.Messages) == 0 {
		return ZaloWebhookPayload{}, false
	}
	messages := append([]ZaloWebhookPayload(nil), state.Messages...)
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].Timestamp < messages[j].Timestamp })
	payload := messages[len(messages)-1]
	parts := make([]string, 0, len(state.Messages))
	ids := make([]string, 0, len(state.Messages))
	timeline := make([]zaloOATimedText, 0, len(state.Messages))
	for _, message := range messages {
		if text := strings.TrimSpace(message.Message.Text); text != "" {
			parts = append(parts, text)
			timeline = append(timeline, zaloOATimedText{SentAtMS: webhookTime(message.Timestamp).UnixMilli(), Text: text})
		}
		if id := strings.TrimSpace(message.Message.MsgID); id != "" {
			ids = append(ids, id)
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
	payload.CollectedTurn = true
	payload.CollectedMsgIDs = ids
	payload.CollectedSessionID = state.SessionID
	payload.CollectedTimeline = timeline
	sum := sha256.Sum256([]byte(strings.Join(ids, "\x00") + "\x00" + text))
	payload.Message.MsgID = "turn-" + hex.EncodeToString(sum[:16])
	return payload, text != ""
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
