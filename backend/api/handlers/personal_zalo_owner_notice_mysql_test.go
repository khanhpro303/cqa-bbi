package handlers

import (
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func ownerNoticeFilterDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("MySQL integration requires CQA_TEST_MYSQL_DSN")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName, cfg.ParseTime = "", true
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := "cqa_owner_reply_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if err := admin.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE `" + name + "`") })
	cfg.DBName = name
	database, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.CloudifyOwnerNoticeMessage{}); err != nil {
		t.Fatal(err)
	}
	return database
}

func TestFilterPersonalZaloOwnerNoticeReplyKeepsSeparateCareQuestionMySQL(t *testing.T) {
	database := ownerNoticeFilterDatabase(t)
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })

	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	channel := models.Channel{ID: "personal", TenantID: "tenant", ExternalID: "9001"}
	if err := cloudifyorders.RecordOwnerNoticeMessage(t.Context(), database, channel, "111", strings.Repeat("a", 64), "owner-msg", now); err != nil {
		t.Fatal(err)
	}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "personal", AccountExternalID: "9001",
		ThreadType: personalZaloThreadUser, ThreadID: "111", SenderID: "111",
		MessageID: "care", SentAt: now.Add(2 * time.Minute),
		Text: "Dạ em thấy rồi\nBên mình còn LS2 size L không?",
		InternbotTurnMessages: []personalZaloRecentMessage{
			{MessageID: "notice-reply", SenderID: "111", Text: "Dạ em thấy rồi", SentAt: now.Add(time.Minute), ZaloReply: &engine.ZaloReply{MessageID: "owner-msg"}},
			{MessageID: "care", SenderID: "111", Text: "Bên mình còn LS2 size L không?", SentAt: now.Add(2 * time.Minute)},
		},
	}
	req.TurnMessages = append([]personalZaloRecentMessage(nil), req.InternbotTurnMessages...)
	ignored, err := filterPersonalZaloOwnerNoticeReplies(t.Context(), channel, &req)
	if err != nil || ignored {
		t.Fatalf("mixed turn ignored=%v err=%v", ignored, err)
	}
	if len(req.InternbotTurnMessages) != 1 || req.InternbotTurnMessages[0].MessageID != "care" ||
		len(req.TurnMessages) != 1 || req.Text != "Bên mình còn LS2 size L không?" {
		t.Fatalf("filtered request = text %q, internbot %#v, turns %#v", req.Text, req.InternbotTurnMessages, req.TurnMessages)
	}

	care := req.InternbotTurnMessages[0]
	quote := personalZaloRecentMessage{MessageID: "last-quote", SenderID: "111", Text: "Dạ em nhận rồi",
		SentAt: now.Add(3 * time.Minute), ZaloReply: &engine.ZaloReply{MessageID: "owner-msg"}}
	req.MessageID, req.SentAt, req.ZaloReply = quote.MessageID, quote.SentAt, quote.ZaloReply
	req.Text = care.Text + "\n" + quote.Text
	req.InternbotTurnMessages = []personalZaloRecentMessage{care, quote}
	req.TurnMessages = req.InternbotTurnMessages
	ignored, err = filterPersonalZaloOwnerNoticeReplies(t.Context(), channel, &req)
	if err != nil || ignored || req.Text != care.Text || req.MessageID != care.MessageID || !req.SentAt.Equal(care.SentAt) ||
		req.ZaloReply != nil || req.replyBindingMessageID != quote.MessageID || !req.replyBindingSentAt.Equal(quote.SentAt) {
		t.Fatalf("mixed turn with quoted anchor ignored=%v err=%v request=%+v", ignored, err, req)
	}
}

func TestFilterPersonalZaloOwnerNoticeReplyIgnoresExactQuotedBubbleMySQL(t *testing.T) {
	database := ownerNoticeFilterDatabase(t)
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	channel := models.Channel{ID: "personal", TenantID: "tenant", ExternalID: "9001"}
	if err := cloudifyorders.RecordOwnerNoticeMessage(t.Context(), database, channel, "111", strings.Repeat("b", 64), "owner-msg", now); err != nil {
		t.Fatal(err)
	}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "personal", AccountExternalID: "9001",
		ThreadType: personalZaloThreadUser, ThreadID: "111", SenderID: "111",
		MessageID: "reply", SentAt: now.Add(time.Minute), Text: "Dạ",
		ZaloReply: &engine.ZaloReply{MessageID: "owner-msg"},
	}
	ignored, err := filterPersonalZaloOwnerNoticeReplies(t.Context(), channel, &req)
	if err != nil || !ignored {
		t.Fatalf("exact reply ignored=%v err=%v", ignored, err)
	}
}
