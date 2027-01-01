package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloquote"
)

type oaReplyRedisFixture map[string][]string

func (f oaReplyRedisFixture) DialHook(next redis.DialHook) redis.DialHook { return next }
func (f oaReplyRedisFixture) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func TestZaloOAQuoteFollowsArchivedChainAndKeepsMediaScoped(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rows := map[string]models.Message{
		"masu": {
			ExternalMessageID: "masu", ConversationID: "conversation", ContentType: "text",
			Content: "nhờ kho soạn giúp chị 1 áo XL", SenderName: "Masu", SentAt: now.Add(-time.Hour),
			RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"product-photo"}}}`,
		},
		"product-photo": {
			ExternalMessageID: "product-photo", ConversationID: "conversation", ContentType: "image",
			SenderName: "Bbi - Châu", SentAt: now.Add(-2 * time.Hour), RawData: `{}`,
			Attachments: `[{"type":"image","url":"https://photo.zdn.vn/apollo.jpg"}]`,
		},
	}
	queries := installZaloOAQuoteFixture(t, rows)

	payload := zaloTurnTestPayload("user_send_group_text", "customer", "current", "đổi 1 áo XL", true)
	payload.AppID, payload.OAID, payload.Recipient.ID = "app", "oa", "group"
	payload.Message.QuoteMsgID = "masu"
	payload.Timestamp = strconv.FormatInt(now.UnixMilli(), 10)
	attachZaloOAReplyContext(t.Context(), models.Channel{ID: "channel", TenantID: "tenant", ExternalID: "oa"},
		channels.ZaloOACredentials{AppID: "app"}, "group", &payload)

	if len(payload.ResolvedReplies) != 1 || payload.ResolvedReplies[0].MessageID != "masu" {
		t.Fatalf("direct replies = %+v", payload.ResolvedReplies)
	}
	if len(payload.ResolvedReplyChain) != 2 || payload.ResolvedReplyChain[0].MessageID != "masu" ||
		payload.ResolvedReplyChain[1].MessageID != "product-photo" || payload.ResolvedReplyChain[1].ReplyMessageID != "masu" {
		t.Fatalf("reply chain = %+v", payload.ResolvedReplyChain)
	}
	if len(payload.ResolvedReplyMedia) != 1 || payload.ResolvedReplyMedia[0].MessageID != "product-photo" ||
		len(payload.ResolvedReplyMedia[0].Images) != 1 || payload.ResolvedReplyMedia[0].Images[0].URL != "https://photo.zdn.vn/apollo.jpg" {
		t.Fatalf("reply media = %+v", payload.ResolvedReplyMedia)
	}
	context := zaloOAReplyContext(payload)
	if !strings.Contains(context, `Tin "current" trả lời tin gốc "masu" của Masu`) ||
		!strings.Contains(context, `Tin "masu" trả lời tin gốc "product-photo" của Bbi - Châu`) {
		t.Fatalf("reply context = %s", context)
	}
	joined := strings.Join(*queries, "\n")
	for _, scope := range []string{"messages.tenant_id", "conversations.channel_id", "conversations.external_conversation_id", "messages.sent_at"} {
		if !strings.Contains(joined, scope) {
			t.Fatalf("archived lookup missing %s: %s", scope, joined)
		}
	}
}

func TestZaloOAQuoteChainStopsAtRecallAndCycle(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rows := map[string]models.Message{
		"first": {
			ExternalMessageID: "first", ConversationID: "conversation", ContentType: "text", Content: "tin đầu",
			SentAt: now.Add(-time.Hour), RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"recalled"}}}`,
		},
		"recalled": {
			ExternalMessageID: "recalled", ConversationID: "conversation", ContentType: "image",
			SentAt: now.Add(-2 * time.Hour), RawData: `{"deleted":true,"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"first"}}}`,
			Attachments: `[{"type":"image","url":"https://photo.zdn.vn/private.jpg"}]`,
		},
	}
	installZaloOAQuoteFixture(t, rows)
	chain, media := resolveZaloOAReplyChain(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "first", "current", now, true)
	if len(chain) != 2 || chain[1].MessageID != "recalled" || chain[1].Text != "" {
		t.Fatalf("chain = %+v", chain)
	}
	if len(media) != 0 {
		t.Fatalf("recalled media leaked: %+v", media)
	}
}

func TestZaloOAQuoteChainPreservesMissingNestedParentID(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	installZaloOAQuoteFixture(t, map[string]models.Message{
		"first": {
			ExternalMessageID: "first", ConversationID: "conversation", ContentType: "text", Content: "tin đầu",
			SentAt:  now.Add(-time.Hour),
			RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"missing-parent"}}}`,
		},
	})
	chain, _ := resolveZaloOAReplyChain(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "first", "current", now, true)
	if len(chain) != 2 || chain[1].MessageID != "missing-parent" || chain[1].ReplyMessageID != "first" || chain[1].Text != "" {
		t.Fatalf("chain = %+v", chain)
	}
}

func TestZaloOAQuoteChainDoesNotCrossConversation(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	installZaloOAQuoteFixture(t, map[string]models.Message{
		"first": {ExternalMessageID: "first", ConversationID: "conversation", ContentType: "text", Content: "private", SentAt: now.Add(-time.Minute)},
	})
	chain, media := resolveZaloOAReplyChain(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"other-group", "first", "current", now, true)
	if len(chain) != 0 || len(media) != 0 {
		t.Fatalf("cross-conversation data leaked: chain=%+v media=%+v", chain, media)
	}
}

func TestZaloOAQuoteChainStopsAtCycleAndDepthLimit(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rows := make(map[string]models.Message)
	for i := 0; i < engine.ZaloReplyMaxDepth+2; i++ {
		id := fmt.Sprintf("message-%d", i)
		next := fmt.Sprintf("message-%d", i+1)
		rows[id] = models.Message{
			ExternalMessageID: id, ConversationID: "conversation", ContentType: "text", Content: id,
			SentAt:  now.Add(-time.Duration(i+1) * time.Minute),
			RawData: fmt.Sprintf(`{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":%q}}}`, next),
		}
	}
	last := fmt.Sprintf("message-%d", engine.ZaloReplyMaxDepth+1)
	lastRow := rows[last]
	lastRow.RawData = `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"message-0"}}}`
	rows[last] = lastRow
	installZaloOAQuoteFixture(t, rows)
	chain, _ := resolveZaloOAReplyChain(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "message-0", "current", now, true)
	if len(chain) != engine.ZaloReplyMaxDepth {
		t.Fatalf("chain length = %d, want %d", len(chain), engine.ZaloReplyMaxDepth)
	}
}

func TestZaloOAQuoteChainStopsAtCycle(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	installZaloOAQuoteFixture(t, map[string]models.Message{
		"a": {ExternalMessageID: "a", ConversationID: "conversation", ContentType: "text", Content: "A", SentAt: now.Add(-time.Minute),
			RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"b"}}}`},
		"b": {ExternalMessageID: "b", ConversationID: "conversation", ContentType: "text", Content: "B", SentAt: now.Add(-2 * time.Minute),
			RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"quote_msg_id":"a"}}}`},
	})
	chain, _ := resolveZaloOAReplyChain(t.Context(), models.Channel{ID: "channel", TenantID: "tenant"},
		"group", "a", "current", now, true)
	if len(chain) != 2 || chain[0].MessageID != "a" || chain[1].MessageID != "b" {
		t.Fatalf("chain = %+v", chain)
	}
}

func TestDescribeZaloOAReplyMediaKeepsEvidenceInsideQuotedMessage(t *testing.T) {
	payload := ZaloWebhookPayload{
		ResolvedReplies:    []engine.ZaloReply{{MessageID: "photo", ReplyMessageID: "current"}},
		ResolvedReplyChain: []engine.ZaloReply{{MessageID: "photo", ReplyMessageID: "current", Text: strings.Repeat("mô tả dài ", 150)}},
		ResolvedReplyMedia: []zaloOAReplyMedia{{
			MessageID: "photo",
			Images:    []zaloOAReplyImage{{URL: "https://photo.zdn.vn/apollo.jpg", Description: "Áo LS2 Apollo Man màu đen"}},
			Documents: []zaloquote.Document{{URL: "https://do55.dlfl.me/unknown.bin", Name: "ghi-chu.bin"}},
		}},
	}
	describeZaloOAReplyMedia(t.Context(), "tenant", "channel", &payload, false)
	if payload.ResolvedReplies[0].Text != "" {
		t.Fatalf("direct reply was mutated: %+v", payload.ResolvedReplies)
	}
	context := zaloOAReplyContext(payload)
	if !strings.Contains(context, `Tin gốc "photo" — [Ảnh trong tin được trích dẫn: Áo LS2 Apollo Man màu đen]`) || !strings.Contains(context, "ghi-chu.bin") {
		t.Fatalf("quoted media context = %s", context)
	}
}

func TestZaloOAReplyContextKeepsNewestDirectEdgesWithinBudget(t *testing.T) {
	payload := ZaloWebhookPayload{
		ResolvedReplies: []engine.ZaloReply{
			{MessageID: "direct-old", ReplyMessageID: "reply-old"},
			{MessageID: "direct-new", ReplyMessageID: "reply-new"},
		},
	}
	for i := 0; i < 12; i++ {
		payload.ResolvedReplyChain = append(payload.ResolvedReplyChain, engine.ZaloReply{
			MessageID: fmt.Sprintf("ancestor-%d", i), ReplyMessageID: fmt.Sprintf("child-%d", i), Text: strings.Repeat("x", 500),
		})
	}
	payload.ResolvedReplyChain = append(payload.ResolvedReplyChain,
		engine.ZaloReply{MessageID: "direct-old", ReplyMessageID: "reply-old", Text: strings.Repeat("o", 500)},
		engine.ZaloReply{MessageID: "direct-new", ReplyMessageID: "reply-new", Text: strings.Repeat("n", 500)})
	context := zaloOAReplyContext(payload)
	for _, id := range []string{"direct-old", "direct-new"} {
		if !strings.Contains(context, id) {
			t.Fatalf("direct edge %s was dropped: %s", id, context)
		}
	}
}

// In their own chat staff ask for things to be done with what they quote, so the
// bot reads all of it, and no more of what that one answered.
func TestZaloOAStaffQuoteIsReadWhole(t *testing.T) {
	long := strings.Repeat("Mũ đạt chuẩn va đập. ", 80) + "Hết tin."
	direct := engine.ZaloReply{MessageID: "original", ReplyMessageID: "reply", Text: long}
	older := engine.ZaloReply{MessageID: "older", ReplyMessageID: "original", Text: strings.Replace(long, "Hết tin", "Hết tin trước", 1)}
	for name, payload := range map[string]ZaloWebhookPayload{
		"a chain": {ResolvedReplies: []engine.ZaloReply{direct}, ResolvedReplyChain: []engine.ZaloReply{direct, older}},
		"one":     {ResolvedReplies: []engine.ZaloReply{direct}},
	} {
		if got := zaloOAReplyContext(payload); strings.Contains(got, "Hết tin") {
			t.Errorf("%s, a customer's = %s", name, got)
		}
		payload.WholeQuotes = true
		if got := zaloOAReplyContext(payload); !strings.Contains(got, "Hết tin.") || strings.Contains(got, "Hết tin trước") {
			t.Errorf("%s, a staff member's = %s", name, got)
		}
		if payload.ResolvedReplies[0].Whole {
			t.Errorf("%s: the payload was changed", name)
		}
	}
}

// What the company or its staff wrote is stored as it was, to be sent on.
func TestZaloOAArchivedInboundKeepsOurLines(t *testing.T) {
	var payload ZaloWebhookPayload
	payload.Message.Text = " Giá:\n- FF901 <mới>\nMật khẩu: abc123 "
	if got := zaloOAArchivedInbound(payload, "1", time.Now(), true).Text; got != "Giá:\n- FF901 <mới>\n"+engine.PersonalZaloSecretHidden {
		t.Errorf("ours = %q", got)
	}
	if got := zaloOAArchivedInbound(payload, "1", time.Now(), false).Text; strings.ContainsAny(got, "\n<>") || strings.Contains(got, "abc123") {
		t.Errorf("a customer's = %q", got)
	}
}

func TestZaloOAArchivedReplyMediaReadsWebhookAttachmentShape(t *testing.T) {
	media := zaloOAArchivedReplyMedia(models.Message{
		ExternalMessageID: "media", ConversationID: "conversation",
		Attachments: `[{"type":"image","payload":{"url":"https://photo.zdn.vn/apollo.jpg","description":"Apollo đen"}},` +
			`{"type":"file","payload":{"url":"https://do55.dlfl.me/order.pdf","name":"Đơn hàng.pdf"}}]`,
	})
	if len(media.Images) != 1 || media.Images[0].URL != "https://photo.zdn.vn/apollo.jpg" || media.Images[0].Description != "Apollo đen" ||
		len(media.Documents) != 1 || media.Documents[0].Name != "Đơn hàng.pdf" || media.Documents[0].ConversationID != "conversation" {
		t.Fatalf("media = %+v", media)
	}
}

func installZaloOAQuoteFixture(t *testing.T, rows map[string]models.Message) *[]string {
	t.Helper()
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previousDB
		_ = pool.Close()
	})
	var queries []string
	err = database.Callback().Query().After("gorm:query").Register("test:oa-quote-chain", func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.SQL.String())
		row, ok := tx.Statement.Dest.(*models.Message)
		if !ok {
			return
		}
		conversationScoped := false
		for _, value := range tx.Statement.Vars {
			if value == "group" {
				conversationScoped = true
				break
			}
		}
		if !conversationScoped {
			_ = tx.AddError(gorm.ErrRecordNotFound)
			return
		}
		for id, fixture := range rows {
			matches := 0
			for _, value := range tx.Statement.Vars {
				if value == id {
					matches++
				}
			}
			// The original message id is bound once for equality and once for
			// the binary equality guard. The child reply id is bound only once.
			if matches >= 2 {
				*row = fixture
				return
			}
		}
		_ = tx.AddError(gorm.ErrRecordNotFound)
	})
	if err != nil {
		t.Fatal(err)
	}
	return &queries
}
func (f oaReplyRedisFixture) ProcessHook(_ redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error {
		if rows, ok := cmd.(*redis.StringSliceCmd); ok && cmd.Name() == "zrangebyscore" {
			rows.SetVal(f[fmt.Sprint(cmd.Args()[1])])
			return nil
		}
		return fmt.Errorf("unexpected Redis fixture command: %s", cmd.Name())
	}
}

func TestZaloOAQuoteResolvesSignedStaffMessageInSameGroup(t *testing.T) {
	const app, oa, group, originalID = "app", "oa", "group", "original"
	const intended = "Chốt giao lại hàng chiều nay"
	now := time.Now().UnixMilli()
	entry := func(id, text string, at int64) string {
		t.Helper()
		body, err := json.Marshal(zaloOAOutboundText{
			ID: id, Staff: true, zaloOATimedText: zaloOATimedText{Text: text, SentAtMS: at},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	client := redis.NewClient(&redis.Options{Addr: "unused.invalid"})
	client.AddHook(oaReplyRedisFixture{
		zaloOAOutboundKey(app, oa, "group", group): {
			entry(originalID, intended, now-1), entry("other-id", "Sai tin gốc", now-1),
			entry(originalID, "Tin tương lai", now+1),
		},
		zaloOAOutboundKey(app, oa, "group", "other"): {entry(originalID, "Sai nhóm", now-1)},
	})
	previousDB, previousRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = nil, client
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = client.Close()
	})

	event := zaloTurnTestPayload("user_send_group_text", "customer", "reply", "Dạ em xác nhận", true)
	event.AppID, event.OAID, event.Recipient.ID = app, oa, group
	event.Message.QuoteMsgID, event.Timestamp = originalID, strconv.FormatInt(now, 10)
	creds := channels.ZaloOACredentials{AppID: app}
	ch := models.Channel{ID: "channel", TenantID: "tenant", ExternalID: oa}
	quoted := event
	attachZaloOAReplyContext(t.Context(), ch, creds, group, &quoted)
	got := zaloOAReplyContext(quoted)
	if !strings.Contains(got, `Tin "reply" trả lời tin gốc "original" của Nhân viên qua OA Manager: `+intended) ||
		strings.Contains(got, "Tin tương lai") || strings.Contains(got, "Sai tin gốc") {
		t.Fatalf("unexpected quote context: %s", got)
	}

	for name, change := range map[string]func(*ZaloWebhookPayload){
		"unsigned":    func(p *ZaloWebhookPayload) { p.SignatureVerified = false },
		"wrong app":   func(p *ZaloWebhookPayload) { p.AppID = "other" },
		"wrong OA":    func(p *ZaloWebhookPayload) { p.OAID = "other" },
		"wrong group": func(p *ZaloWebhookPayload) { p.Recipient.ID = "other" },
		"direct":      func(p *ZaloWebhookPayload) { p.EventName = "user_send_text" },
	} {
		t.Run(name, func(t *testing.T) {
			payload := event
			change(&payload)
			attachZaloOAReplyContext(t.Context(), ch, creds, group, &payload)
			if got := zaloOAReplyContext(payload); got != "" {
				t.Fatalf("out-of-scope reply context: %s", got)
			}
		})
	}
}

func TestZaloOAQuotePrefersSyncedImageWhenZaloURLExpired(t *testing.T) {
	const path = "tenant/conversation/picture.jpg"
	const expiredURL = "https://photo.zdn.vn/old.jpg"
	media := zaloOAArchivedReplyMedia(models.Message{
		ExternalMessageID: "photo", ConversationID: "conversation",
		Attachments: `[{"type":"photo","url":"` + expiredURL + `","local_path":"` + path + `"},` +
			`{"type":"file","name":"quote.txt","local_path":"tenant/conversation/quote.txt"}]`,
	})
	if len(media.Images) != 1 || media.Images[0].LocalPath != path || len(media.Documents) != 1 || !media.Documents[0].OASync {
		t.Fatalf("missing OA local paths: %+v", media)
	}
	media.Documents = nil
	previousRead, previousDescribe, previousDownload := readZaloOASyncedPhoto, describeImage, downloadImage
	t.Cleanup(func() {
		readZaloOASyncedPhoto, describeImage, downloadImage = previousRead, previousDescribe, previousDownload
	})
	readZaloOASyncedPhoto = func(tenant, conversation, localPath string) (ai.ImageInput, error) {
		if tenant != "tenant" || conversation != "conversation" || localPath != path {
			t.Errorf("invalid local source scope: %s %s %s", tenant, conversation, localPath)
		}
		return ai.ImageInput{MediaType: "image/jpeg", Data: []byte("archived")}, nil
	}
	describeImage = func(_ context.Context, _, _ string, photo ai.ImageInput, _ string, _ bool) (string, error) {
		if string(photo.Data) != "archived" {
			t.Errorf("did not send archive bytes to the reader")
		}
		return "Ảnh lưu từ trước", nil
	}
	downloadImage = func(context.Context, string) (ai.ImageInput, error) {
		t.Error("downloaded from Zalo even though the local copy was available")
		return ai.ImageInput{}, fmt.Errorf("expired")
	}
	payload := ZaloWebhookPayload{
		ResolvedReplyChain: []engine.ZaloReply{{MessageID: "photo", ReplyMessageID: "current"}},
		ResolvedReplyMedia: []zaloOAReplyMedia{media},
	}
	describeZaloOAReplyMedia(t.Context(), "tenant", "channel", &payload, false)
	if got := zaloOAReplyContext(payload); !strings.Contains(got, `Tin gốc "photo" — [Ảnh trong tin được trích dẫn: Ảnh lưu từ trước]`) {
		t.Fatalf("missing image text: %s", got)
	}
}
