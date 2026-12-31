package workers

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type oaCatalogRedisFixture map[string]string

func (oaCatalogRedisFixture) DialHook(next redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("unexpected Redis dial")
	}
}

func (fixture oaCatalogRedisFixture) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		args := cmd.Args()
		switch cmd.Name() {
		case "evalsha":
			if args[1] != storeZaloStaffReplyTime.Hash() {
				fixture[fmt.Sprint(args[3])] = fmt.Sprint(args[6])
			}
			cmd.(*redis.Cmd).SetVal(int64(1))
			return nil
		case "zrevrangebyscore":
			if row, ok := fixture[fmt.Sprint(args[1])]; ok {
				cmd.(*redis.StringSliceCmd).SetVal([]string{row})
			}
			return nil
		default:
			return next(ctx, cmd)
		}
	}
}

func (oaCatalogRedisFixture) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func TestOAStaffPhotoReferenceIsAvailableAfterFortyMinutes(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	client.AddHook(oaCatalogRedisFixture{})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	timestamp := time.Now().Truncate(time.Millisecond)
	photo := zaloTurnTestPayload("oa_send_image", "oa", "staff-photo", "", true)
	photo.AppID, photo.Recipient.ID, photo.Sender.AdminID = "app", "customer", "staff"
	photo.Timestamp = strconv.FormatInt(timestamp.UnixMilli(), 10)
	photo.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
	photo.Message.Attachments[0].Payload.URL = "https://photo.zdn.vn/catalog.jpg"
	if err := RecordZaloOAOutboundContext(t.Context(), photo); err != nil {
		t.Fatal(err)
	}
	unsigned := photo
	unsigned.SignatureVerified = false
	unsigned.Message.MsgID = "unverified-photo"
	if err := RecordZaloOAOutboundContext(t.Context(), unsigned); err != nil {
		t.Fatal(err)
	}
	question := zaloTurnTestPayload("user_send_text", "customer", "question", "Còn những màu nào?", true)
	question.AppID, question.Recipient.ID = "app", "oa"
	question.Timestamp = strconv.FormatInt(timestamp.Add(40*time.Minute).UnixMilli(), 10)
	credentials := channels.ZaloOACredentials{AppID: "app", OAId: "oa"}
	images := recentOAOutboundCatalogImages(t.Context(), question, credentials, "oa", "")
	if len(images) != 1 || images[0].ID != "staff-photo" || images[0].Sender != "nhân viên" ||
		len(images[0].URLs) != 1 || images[0].URLs[0] != photo.Message.Attachments[0].Payload.URL {
		t.Fatalf("signed outbound photo was not available after forty minutes: %+v", images)
	}
	question.Sender.ID = "different-customer"
	if images = recentOAOutboundCatalogImages(t.Context(), question, credentials, "oa", ""); len(images) != 0 {
		t.Fatalf("photo leaked between OA conversations: %+v", images)
	}
}

func TestRecentCatalogImageToolMessagesIncludesSignedStaffAndCustomerPhotos(t *testing.T) {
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
	err = database.Callback().Query().After("gorm:query").Register("test:catalog-image-history", func(tx *gorm.DB) {
		queries = append(queries, tx.Statement.SQL.String())
		switch row := tx.Statement.Dest.(type) {
		case *models.Conversation:
			row.ID = "conversation"
		case *[]struct {
			models.Message
			StaffAsker bool
		}:
			for _, message := range []models.Message{
				{ExternalMessageID: "staff-photo", SenderType: "agent", SentAt: time.Now().Add(-40 * time.Minute),
					Attachments: `[{"type":"image","url":"https://photo.zdn.vn/staff.jpg"}]`},
				{ExternalMessageID: "customer-photo", SenderType: "customer", SentAt: time.Now().Add(-time.Hour),
					Attachments: `[{"type":"image","payload":{"thumbnail":"https://photo.zdn.vn/customer.jpg"}}]`},
				{ExternalMessageID: "asker-photo", SenderType: "agent", SentAt: time.Now().Add(-2 * time.Hour),
					Attachments: `[{"type":"image","url":"https://photo.zdn.vn/asker.jpg"}]`},
			} {
				*row = append(*row, struct {
					models.Message
					StaffAsker bool
				}{message, message.ExternalMessageID == "asker-photo"})
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	messages := recentCatalogImageToolMessages(t.Context(), "tenant", "channel", "group", "customer-id", time.Now(), false)
	if len(messages) != 3 || messages[2].Sender != "Người nhắn (nhân viên)" || messages[0].ID != "staff-photo" || messages[0].Sender != "nhân viên" ||
		messages[1].ID != "customer-photo" || messages[1].Sender != "khách" || messages[1].URLs[0] != "https://photo.zdn.vn/customer.jpg" {
		t.Fatalf("messages = %+v", messages)
	}
	sql := strings.Join(queries, "\n")
	if !strings.Contains(sql, "cqa_signature_verified") || !strings.Contains(sql, "sender_external_id") ||
		!strings.Contains(sql, "external_conversation_id") {
		t.Fatalf("history queries are not scoped to signed conversation images: %s", sql)
	}
}

func TestCatalogImageToolMessagesKeepsScopedRecentAndCurrentImages(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	payload := ZaloWebhookPayload{EventName: "user_send_image", SignatureVerified: true,
		Timestamp: strconv.FormatInt(now.UnixMilli(), 10)}
	payload.Message.MsgID = "current"
	payload.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
	payload.Message.Attachments[0].Payload.URL = "https://photo.zdn.vn/current.jpg"

	recent := []catalogimage.Message{
		{ID: "staff-photo", Sender: "nhân viên", URLs: []string{"https://photo.zdn.vn/old.jpg"}, SentAt: now.Add(-40 * time.Minute)},
		// The current message is already present in chat memory. It must not
		// appear twice in the turn registry.
		{ID: "current", Sender: "khách", URLs: []string{"https://photo.zdn.vn/current.jpg"}, SentAt: now},
	}
	messages := catalogImageToolMessages(payload, recent)
	if len(messages) != 2 {
		t.Fatalf("messages = %+v", messages)
	}
	if messages[0].ID != "current" || messages[0].URLs[0] != payload.Message.Attachments[0].Payload.URL ||
		!messages[0].SentAt.Equal(now) {
		t.Errorf("current message = %+v", messages[0])
	}
	if messages[1].ID != recent[0].ID || messages[1].Sender != "nhân viên" ||
		messages[1].URLs[0] != recent[0].URLs[0] || !messages[1].SentAt.Equal(recent[0].SentAt) {
		t.Errorf("recent message = %+v", messages[1])
	}
}

func TestCatalogImageToolMessagesKeepsCurrentWithoutChatMemory(t *testing.T) {
	payload := ZaloWebhookPayload{EventName: "user_send_image", SignatureVerified: true}
	payload.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
	payload.Message.Attachments[0].Payload.Thumbnail = "https://photo.zdn.vn/current-thumb.jpg"

	messages := catalogImageToolMessages(payload, nil)
	if len(messages) != 1 || messages[0].ID == "" || messages[0].URLs[0] != payload.Message.Attachments[0].Payload.Thumbnail {
		t.Fatalf("messages = %+v", messages)
	}
}
