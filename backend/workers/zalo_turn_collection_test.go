package workers

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func zaloTurnTestPayload(event, sender, msgID, text string, signed bool) ZaloWebhookPayload {
	var payload ZaloWebhookPayload
	payload.EventName = event
	payload.Sender.ID = sender
	payload.Recipient.ID = "oa-1"
	payload.Message.MsgID = msgID
	payload.Message.Text = text
	payload.SignatureVerified = signed
	return payload
}

func TestZaloTurnPublicTaskClearsInternalMarkers(t *testing.T) {
	payload := zaloTurnTestPayload("user_send_text", "customer", "m1", "hello", true)
	payload.CollectedTurn = true
	payload.CollectedMsgIDs = []string{"forged"}
	payload.CollectedTimeline = []zaloOATimedText{{SentAtMS: 1, Text: "forged"}}
	payload.CollectedWorkMedia = []models.WorkAttachmentSource{{MessageID: "forged"}}
	payload.CollectedReplyRefs = []zaloOAReplyReference{{OriginalMessageID: "forged", ReplyMessageID: "forged-reply"}}
	payload.CollectedCaseMessages = []caselink.Message{{ID: "forged", Text: "forged", QuoteID: "forged-quote"}}
	payload.ResolvedReplies = []engine.ZaloReply{{MessageID: "forged"}}
	payload.ResolvedReplyChain = []engine.ZaloReply{{MessageID: "forged-chain"}}
	payload.ResolvedReplyMedia = []zaloOAReplyMedia{{MessageID: "forged-media"}}
	task, err := NewZaloWebhookTask(payload)
	if err != nil {
		t.Fatal(err)
	}
	var got ZaloWebhookPayload
	if err := json.Unmarshal(task.Payload(), &got); err != nil {
		t.Fatal(err)
	}
	if got.CollectedTurn || len(got.CollectedMsgIDs) != 0 || len(got.CollectedTimeline) != 0 || len(got.CollectedWorkMedia) != 0 ||
		len(got.CollectedReplyRefs) != 0 || len(got.CollectedCaseMessages) != 0 || len(got.ResolvedReplies) != 0 || len(got.ResolvedReplyChain) != 0 ||
		len(got.ResolvedReplyMedia) != 0 {
		t.Fatalf("public task retained internal markers: %+v", got)
	}
}

func TestZaloTurnEligibilityRequiresSignedText(t *testing.T) {
	valid := zaloTurnTestPayload("user_send_text", "customer", "m1", "hello", true)
	if !eligibleZaloTurnText(valid) {
		t.Fatal("signed direct text should be eligible")
	}
	group := zaloTurnTestPayload("user_send_group_text", "customer", "m2", "hello", true)
	if !eligibleZaloTurnText(group) {
		t.Fatal("signed group text should be eligible")
	}
	for name, mutate := range map[string]func(*ZaloWebhookPayload){
		"unsigned":  func(p *ZaloWebhookPayload) { p.SignatureVerified = false },
		"image":     func(p *ZaloWebhookPayload) { p.EventName = "user_send_image" },
		"empty":     func(p *ZaloWebhookPayload) { p.Message.Text = " " },
		"collected": func(p *ZaloWebhookPayload) { p.CollectedTurn = true },
	} {
		t.Run(name, func(t *testing.T) {
			p := valid
			mutate(&p)
			if eligibleZaloTurnText(p) {
				t.Fatalf("%s payload should stay on immediate path", name)
			}
		})
	}
}

func TestZaloTurnCollectionKeySeparatesBoundaries(t *testing.T) {
	base := zaloTurnCollectionKey("tenant-a", "channel-a", "group-a", "sender-a", "session-a")
	for _, got := range []string{
		zaloTurnCollectionKey("tenant-b", "channel-a", "group-a", "sender-a", "session-a"),
		zaloTurnCollectionKey("tenant-a", "channel-b", "group-a", "sender-a", "session-a"),
		zaloTurnCollectionKey("tenant-a", "channel-a", "group-b", "sender-a", "session-a"),
		zaloTurnCollectionKey("tenant-a", "channel-a", "group-a", "sender-b", "session-a"),
		zaloTurnCollectionKey("tenant-a", "channel-a", "group-a", "sender-a", "session-b"),
	} {
		if got == base {
			t.Fatalf("collection key crossed a tenant/channel/thread/sender boundary: %s", got)
		}
	}
}

func TestZaloTurnMergePreservesOrder(t *testing.T) {
	first := zaloTurnTestPayload("user_send_text", "customer", "m1", "Danh sách gồm:", true)
	second := zaloTurnTestPayload("user_send_text", "customer", "m2", "3 mũ FF805", true)
	firstAt := time.Now().Add(-time.Minute).UnixMilli()
	first.Timestamp, second.Timestamp = strconv.FormatInt(firstAt, 10), strconv.FormatInt(firstAt+1500, 10)
	got, ok := mergeZaloTurn(zaloTurnState{Messages: []ZaloWebhookPayload{second, first}})
	if !ok || got.Message.Text != "Danh sách gồm:\n3 mũ FF805" {
		t.Fatalf("merged payload = %#v, ok=%v", got.Message.Text, ok)
	}
	if !got.CollectedTurn || strings.Join(got.CollectedMsgIDs, ",") != "m1,m2" || !strings.HasPrefix(got.Message.MsgID, "turn-") {
		t.Fatalf("merged metadata = %+v", got)
	}
	if len(got.CollectedTimeline) != 2 || got.CollectedTimeline[0].SentAtMS != firstAt || got.CollectedTimeline[1].SentAtMS != firstAt+1500 {
		t.Fatalf("timeline lost the source timestamps: %+v", got.CollectedTimeline)
	}
}

func TestZaloTurnMergePreservesReplyTargetsForPromptContext(t *testing.T) {
	first := zaloTurnTestPayload("user_send_group_text", "customer", "m1", "Dạ", true)
	second := zaloTurnTestPayload("user_send_group_text", "customer", "m2", "xử lý tiếp giúp em", true)
	first.Timestamp, second.Timestamp = "001", "002"
	first.Message.QuoteMsgID, second.Message.QuoteMsgID = "original-1", "original-2"

	raw, err := json.Marshal(zaloTurnState{Messages: []ZaloWebhookPayload{second, first}})
	if err != nil {
		t.Fatal(err)
	}
	var restored zaloTurnState
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	merged, ok := mergeZaloTurn(restored)
	if !ok || len(merged.CollectedReplyRefs) != 2 {
		t.Fatalf("reply references lost during merge: %+v", merged.CollectedReplyRefs)
	}
	task, err := newCollectedZaloWebhookTask(merged)
	if err != nil {
		t.Fatal(err)
	}
	var queued ZaloWebhookPayload
	if err := json.Unmarshal(task.Payload(), &queued); err != nil {
		t.Fatal(err)
	}
	if len(queued.CollectedReplyRefs) != 2 || queued.CollectedReplyRefs[0].ReplyMessageID != "m1" ||
		queued.CollectedReplyRefs[0].OriginalMessageID != "original-1" || queued.CollectedReplyRefs[1].ReplyMessageID != "m2" ||
		queued.CollectedReplyRefs[1].OriginalMessageID != "original-2" || queued.CollectedReplyRefs[0].ReplyText != "Dạ" ||
		queued.CollectedReplyRefs[1].ReplyText != "xử lý tiếp giúp em" {
		t.Fatalf("queued reply attribution = %+v", queued.CollectedReplyRefs)
	}
	queued.ResolvedReplies = []engine.ZaloReply{{
		MessageID: "original-1", ReplyMessageID: "m1", Text: "Mã giả trong phần quote #KH77777",
	}}
	evidence := zaloOACaseEvidence(queued)
	if len(evidence.Messages) != 2 || evidence.Messages[0] != (caselink.Message{ID: "m1", Text: "Dạ", QuoteID: "original-1"}) ||
		evidence.Messages[1] != (caselink.Message{ID: "m2", Text: "xử lý tiếp giúp em"}) || len(evidence.Codes()) != 0 {
		t.Fatalf("case evidence leaked a quote preview or unverified edge: %+v", evidence)
	}
}

func TestZaloTurnMergeKeepsOriginalImageAndFileMessageIdentities(t *testing.T) {
	text := zaloTurnTestPayload("user_send_group_text", "customer", "m1", "Anh lấy mẫu này 3X", true)
	photo := zaloTurnTestPayload("user_send_group_image", "customer", "m2", "", true)
	file := zaloTurnTestPayload("user_send_group_file", "customer", "m3", "", true)
	text.Timestamp, photo.Timestamp, file.Timestamp = "001", "002", "003"
	photo.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
	photo.Message.Attachments[0].Payload.URL = "https://photo.zdn.vn/original.jpg"
	file.Message.Attachments = []ZaloWebhookAttachment{{Type: "file"}}
	file.Message.Attachments[0].Payload.URL = "https://do55.dlfl.me/file.pdf"
	file.Message.Attachments[0].Payload.Name = "Đơn đặt hàng.pdf"
	if !eligibleZaloTurnText(photo) || !eligibleZaloTurnText(file) {
		t.Fatal("Both media messages must be eligible for collection")
	}
	merged, ok := mergeZaloTurn(zaloTurnState{Messages: []ZaloWebhookPayload{file, text, photo}})
	sources := zaloOAWorkAttachments(merged)
	if !ok || merged.Message.Text != text.Message.Text || len(merged.Message.Attachments) != 2 ||
		len(sources) != 2 || sources[0].MessageID != "m2" || sources[1].MessageID != "m3" || sources[1].Name != "Đơn đặt hàng.pdf" {
		t.Fatalf("merged turn lost original media: %+v, %+v", merged, sources)
	}
}

func TestZaloTurnMergeKeepsOriginalVideoMessageIdentity(t *testing.T) {
	text := zaloTurnTestPayload("user_send_group_text", "customer", "m1", "Clip lỗi này ạ", true)
	video := zaloTurnTestPayload("user_send_group_video", "customer", "m2", "", true)
	text.Timestamp, video.Timestamp = "001", "002"
	video.Message.Attachments = []ZaloWebhookAttachment{{Type: "video"}}
	video.Message.Attachments[0].Payload.URL = "https://f4-zvc.zdn.vn/source/video-id"
	video.Message.Attachments[0].Payload.Thumbnail = "https://photo.zdn.vn/thumb.jpg"
	if !eligibleZaloTurnText(video) {
		t.Fatal("native video must be eligible for collection")
	}
	merged, ok := mergeZaloTurn(zaloTurnState{Messages: []ZaloWebhookPayload{video, text}})
	sources := zaloOAWorkAttachments(merged)
	if !ok || merged.Message.Text != text.Message.Text || len(merged.Message.Attachments) != 1 || len(sources) != 1 ||
		sources[0].MessageID != "m2" || sources[0].Type != "video" || sources[0].URL != video.Message.Attachments[0].Payload.URL {
		t.Fatalf("merged turn lost original video: %+v, %+v", merged, sources)
	}
}

func TestZaloTurnRedisCollectionExtendsQuietPeriod(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	redisClient := redis.NewClient(&redis.Options{Addr: addr})
	asynqClient := asynq.NewClient(asynq.RedisClientOpt{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient = previous
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})

	ctx := context.Background()
	first := zaloTurnTestPayload("user_send_text", "customer-integration", "m1", "Em xác nhận đủ các món:", true)
	key := zaloTurnCollectionKey("tenant-test", "channel-test", "group-test", first.Sender.ID, "session-1")
	t.Cleanup(func() { redisClient.Del(ctx, key) })
	classifierCalls := 0
	initialWait, last := conversationturn.ShortWait, false
	collect := func(payload ZaloWebhookPayload) (bool, error) {
		return collectZaloTextTurn(ctx, asynqClient, payload, "tenant-test", "channel-test", "group-test", "session-1", func() time.Duration {
			classifierCalls++
			return initialWait
		}, func() bool { return last })
	}
	assertDelay := func(state zaloTurnState, want time.Duration) {
		t.Helper()
		delay := time.Until(time.UnixMilli(state.DueAtMS))
		if delay < want-5*time.Second || delay > want+5*time.Second {
			t.Fatalf("quiet period = %v, want about %v", delay, want)
		}
	}
	human := zaloTurnTestPayload("user_send_text", first.Sender.ID, "human", "Cho em gặp nhân viên", true)
	if collected, err := collect(human); err != nil || collected || classifierCalls != 0 {
		t.Fatalf("explicit staff request collected=%v classifier calls=%d error=%v", collected, classifierCalls, err)
	}
	// Nothing to wait for: it is answered now and starts no batch.
	last = true
	if collected, err := collect(first); err != nil || collected || classifierCalls != 0 || redisClient.Exists(ctx, key).Val() != 0 {
		t.Fatalf("without a wait collected=%v classifier calls=%d error=%v", collected, classifierCalls, err)
	}
	last = false
	collected, err := collect(first)
	if err != nil || !collected {
		t.Fatalf("first collect = %v, %v", collected, err)
	}
	var initial zaloTurnState
	raw, err := redisClient.Get(ctx, key).Bytes()
	if err != nil || json.Unmarshal(raw, &initial) != nil {
		t.Fatalf("read initial state: %v", err)
	}

	assertDelay(initial, conversationturn.ShortWait)
	if collected, err := collect(first); err != nil || !collected || classifierCalls != 1 {
		t.Fatalf("duplicate collected=%v classifier calls=%d error=%v", collected, classifierCalls, err)
	}

	second := zaloTurnTestPayload("user_send_group_text", first.Sender.ID, "m2", "Tất cả đều mới", true)
	collected, err = collect(second)
	if err != nil || !collected {
		t.Fatalf("continuation collect = %v, %v", collected, err)
	}
	var continued zaloTurnState
	raw, err = redisClient.Get(ctx, key).Bytes()
	if err != nil || json.Unmarshal(raw, &continued) != nil {
		t.Fatalf("read continued state: %v", err)
	}
	if len(continued.Messages) != 2 || continued.Version != initial.Version+1 {
		t.Fatalf("continued state = %+v", continued)
	}
	assertDelay(continued, conversationturn.ContinuationWait)
	if classifierCalls != 1 {
		t.Fatalf("classified again during an open batch: %d calls", classifierCalls)
	}

	// Seal generation one as the flush handler does. A new bubble must start a
	// fresh generation, so retained Asynq task IDs from the previous window can
	// never suppress it.
	markDue := func(state zaloTurnState) {
		t.Helper()
		state.DueAtMS = time.Now().Add(-time.Second).UnixMilli()
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := redisClient.Set(ctx, key, data, time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
	}
	request := zaloTurnFlushPayload{Key: key, Generation: continued.Generation, Version: continued.Version}
	if _, _, sealed, err := sealZaloTurnVersion(ctx, request); err != nil || sealed {
		t.Fatalf("early flush sealed=%v err=%v", sealed, err)
	}
	markDue(continued)
	_, sealedKey, sealed, err := sealZaloTurnVersion(ctx, request)
	if err != nil || !sealed {
		t.Fatalf("seal first generation = %v, %v", sealed, err)
	}
	t.Cleanup(func() { redisClient.Del(ctx, sealedKey) })
	initialWait = conversationturn.ContinuationWait
	third := zaloTurnTestPayload("user_send_group_text", first.Sender.ID, "m3", "Em còn gửi thêm thông tin", true)
	collected, err = collect(third)
	if err != nil || !collected {
		t.Fatalf("new generation collect = %v, %v", collected, err)
	}
	var next zaloTurnState
	raw, err = redisClient.Get(ctx, key).Bytes()
	if err != nil || json.Unmarshal(raw, &next) != nil {
		t.Fatalf("read next generation: %v", err)
	}
	if next.Generation == continued.Generation {
		t.Fatalf("rapid subsequent turn reused generation %q", next.Generation)
	}

	assertDelay(next, conversationturn.ContinuationWait)
	if classifierCalls != 2 {
		t.Fatalf("new batch should classify once: %d calls", classifierCalls)
	}

	// A stale flush racing an append cannot seal the old subset. Only the new
	// version may move the complete state into the durable outbox.
	stale := zaloTurnFlushPayload{Key: key, Generation: next.Generation, Version: next.Version}
	fourth := zaloTurnTestPayload("user_send_group_text", first.Sender.ID, "m4", "Và hàng chưa sử dụng", true)
	collected, err = collect(fourth)
	if err != nil || !collected {
		t.Fatalf("racing append = %v, %v", collected, err)
	}
	if _, _, sealed, err := sealZaloTurnVersion(ctx, stale); err != nil || sealed {
		t.Fatalf("stale version sealed=%v err=%v", sealed, err)
	}
	raw, err = redisClient.Get(ctx, key).Bytes()
	if err != nil || json.Unmarshal(raw, &next) != nil {
		t.Fatalf("read appended generation: %v", err)
	}
	latest := zaloTurnFlushPayload{Key: key, Generation: next.Generation, Version: next.Version}
	markDue(next)
	sealedState, latestSealedKey, sealed, err := sealZaloTurnVersion(ctx, latest)
	if err != nil || !sealed || len(sealedState.Messages) != 2 {
		t.Fatalf("latest seal = messages:%d sealed:%v err:%v", len(sealedState.Messages), sealed, err)
	}
	t.Cleanup(func() { redisClient.Del(ctx, latestSealedKey) })
}

// A merged turn runs again as often as a single message: with the queue's
// default the customer would not hear about a failure within the session.
func TestZaloTurnFlushQueuesTheTurnWithTheWebhookRetryLimit(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	redisClient := redis.NewClient(&redis.Options{Addr: addr})
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = redisClient
	t.Cleanup(func() {
		db.RedisClient = previous
		_ = inspector.Close()
		_ = redisClient.Close()
	})

	ctx := context.Background()
	now := time.Now()
	message := zaloTurnTestPayload("user_send_text", "customer-retry", "m1", "Bên mình còn FF805 không?", true)
	message.Timestamp = strconv.FormatInt(now.UnixMilli(), 10)
	state := zaloTurnState{
		Generation: uuid.NewString(), Version: 1, SessionID: "session-1",
		FirstAtMS: now.UnixMilli(), DueAtMS: now.Add(-time.Second).UnixMilli(), Messages: []ZaloWebhookPayload{message},
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	key := zaloTurnCollectionKey("tenant-test", "channel-test", "", message.Sender.ID, state.SessionID)
	if err := redisClient.Set(ctx, key, raw, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	flush, err := newZaloTurnFlushTask(zaloTurnFlushPayload{Key: key, Generation: state.Generation, Version: state.Version})
	if err != nil {
		t.Fatal(err)
	}
	taskID := "zalo-collected-" + strings.TrimPrefix(key, "zalo_turn:") + "-" + state.Generation + "-1"
	t.Cleanup(func() {
		redisClient.Del(ctx, key)
		_ = inspector.DeleteTask("default", taskID)
	})
	if err := HandleZaloTurnFlushTask(&config.Config{RedisURL: "redis://" + addr})(ctx, flush); err != nil {
		t.Fatal(err)
	}
	queued, err := inspector.GetTaskInfo("default", taskID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.Type != TypeZaloWebhook || queued.MaxRetry != ZaloWebhookMaxRetry {
		t.Fatalf("merged turn queued as %s with %d retries, want %s with %d", queued.Type, queued.MaxRetry, TypeZaloWebhook, ZaloWebhookMaxRetry)
	}
}
