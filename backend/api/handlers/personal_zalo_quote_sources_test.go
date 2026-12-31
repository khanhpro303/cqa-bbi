package handlers

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloQuoteSourcesFollowArchivedChainIntoBothBotPrompts(t *testing.T) {
	now := time.Now()
	const path = "tenant/conversation/personal-zalo/original.png"
	rows := map[string]models.Message{
		"20": {ExternalMessageID: "20", SenderName: "Nhân viên", ContentType: "text", Content: "Dùng món trong hình này",
			SentAt: now.Add(-48 * time.Hour), RawData: `{"zalo_reply":{"message_id":"10"}}`},
		"10": {ExternalMessageID: "10", ConversationID: "conversation", ContentType: "image",
			SentAt: now.Add(-49 * time.Hour), Attachments: `[{"type":"image","local_path":"` + path + `"}]`},
	}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", MessageID: "30", SentAt: now,
		Text: "Cho em đổi món này", ZaloReply: &engine.ZaloReply{MessageID: "20", Text: "Đoạn xem trước"},
		ZaloReplyChain: []personalZaloQuoteSource{{ZaloReply: engine.ZaloReply{MessageID: "20"}}},
	}
	req.ResolvedQuoteSources = personalZaloQuoteSources(req, func(id string) (models.Message, bool) {
		row, ok := rows[id]
		return row, ok
	})
	stubPersonalPhotoReader(t, "Ảnh cho thấy sản phẩm mã TEST-182", func(photos []zaloimage.PersonalPhoto) {
		if len(photos) != 1 || photos[0].LocalPath != path || photos[0].ConversationID != "conversation" {
			t.Fatalf("wrong archived photo passed to reader: %+v", photos)
		}
	})
	req.ImageContext = personalZaloImageContext(t.Context(), &config.Config{}, &req)
	for _, prompt := range []string{
		personalZaloReplyConversation(req, false, nil, nil),
		personalZaloGroupClassifierInput("Chatbot", req, false, nil, nil),
		internbotGroupClassifierInput(req, nil),
	} {
		for _, evidence := range []string{`Tin "30" trả lời tin gốc "20"`, `Tin "20" trả lời tin gốc "10"`, `Ảnh trong tin gốc "10": Ảnh cho thấy sản phẩm mã TEST-182`} {
			if !strings.Contains(prompt, evidence) || strings.Contains(prompt, path) {
				t.Fatalf("incorrect context: %s", prompt)
			}
		}
	}
	if req.Text != "Cho em đổi món này" || len(personalZaloWorkAttachments(req)) != 0 {
		t.Fatalf("source media became an attachment or command on the current message: %+v", req)
	}
}

func TestPersonalZaloQuoteVideoReachesBotContextWithoutExposingSourceURL(t *testing.T) {
	previous := describePersonalZaloVideo
	t.Cleanup(func() { describePersonalZaloVideo = previous })
	describePersonalZaloVideo = func(_ context.Context, _ *config.Config, _, _, sourceURL, caption string, _ bool) (string, error) {
		if sourceURL != testPersonalVideoURL || caption != "Kiểm tra giúp em clip này" {
			t.Fatalf("unexpected quoted video request: %q, %q", sourceURL, caption)
		}
		return "Clip quay kiện hàng bị móp góc.", nil
	}
	now := time.Now()
	wire := personalZaloQuoteSource{
		ZaloReply: engine.ZaloReply{MessageID: "20", Text: "Clip gốc"},
		SentAt:    now.Add(-time.Minute),
		SourceAttachments: []models.WorkAttachmentSource{{
			MessageID: "20", Type: "video", URL: testPersonalVideoURL,
		}},
	}
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", MessageID: "30", SentAt: now,
		Text: "Kiểm tra giúp em clip này", ZaloReply: &engine.ZaloReply{MessageID: "20"},
		ZaloReplyChain: []personalZaloQuoteSource{wire},
	}
	req.ResolvedQuoteSources = personalZaloQuoteSources(req, func(string) (models.Message, bool) {
		return models.Message{}, false
	})
	req.ImageContext = personalZaloImageContext(t.Context(), &config.Config{}, &req)
	if !strings.Contains(req.ImageContext, "Clip quay kiện hàng bị móp góc.") || strings.Contains(req.ImageContext, testPersonalVideoURL) ||
		req.CurrentVideoContext != "" ||
		len(personalZaloWorkAttachments(req)) != 0 {
		t.Fatalf("quoted video context leaked its URL or became current work media: %+v, %q", req.ResolvedQuoteSources, req.ImageContext)
	}
}

func TestPersonalZaloQuoteChainUsesStoredLinkAndStopsAtUnavailableParent(t *testing.T) {
	now := time.Now()
	wire := []personalZaloQuoteSource{
		{ZaloReply: engine.ZaloReply{MessageID: "20"}}, // Oversized gateway requests retain IDs and recall markers.
		{ZaloReply: engine.ZaloReply{MessageID: "10"}, Unavailable: true},
	}
	req := personalZaloChatbotRequest{MessageID: "30", SentAt: now, ZaloReply: &engine.ZaloReply{MessageID: "20"}, ZaloReplyChain: wire}
	lookup := func(id string) (models.Message, bool) {
		if id == "10" {
			t.Fatal("a stale archive must not override a gateway recall")
		}
		return models.Message{Content: "Tin tham khảo", ContentType: "text", SentAt: now.Add(-time.Minute),
			RawData: `{"zalo_reply":{"message_id":"10"}}`}, true
	}
	sources := personalZaloQuoteSources(req, lookup)
	if len(sources) != 2 || sources[0].Text != "Tin tham khảo" || sources[1].MessageID != "10" || sources[1].Text != "" {
		t.Fatalf("unexpected sources: %+v", sources)
	}
}

func TestPersonalZaloQuoteChainKeepsNativePreviewWhenArchiveMisses(t *testing.T) {
	direct := &engine.ZaloReply{MessageID: "80", Text: "Tin xem trước từ Zalo"}
	source := personalZaloQuoteSource{ZaloReply: *direct}
	got := resolvePersonalZaloQuoteChain("90", time.Now(), direct, []personalZaloQuoteSource{source}, func(string) (models.Message, bool) {
		return models.Message{}, false
	})
	if len(got) != 1 || got[0].Text != direct.Text {
		t.Fatalf("missing native direct quote preview: %+v", got)
	}
}

func TestPersonalZaloQuoteChainWithLegacyGatewayDoesNotReadUnverifiedArchive(t *testing.T) {
	direct := &engine.ZaloReply{MessageID: "80"}
	got := resolvePersonalZaloQuoteChain("90", time.Now(), direct, nil, func(string) (models.Message, bool) {
		t.Fatal("legacy gateway cannot indicate a not-yet-synced recall")
		return models.Message{}, false
	})
	if len(got) != 1 || got[0].Text != "" || got[0].ReplyMessageID != "90" {
		t.Fatalf("legacy context not preserved: %+v", got)
	}
}

func TestPersonalZaloQuoteChainRejectsCyclesAndCapsDepth(t *testing.T) {
	now := time.Now()
	direct := &engine.ZaloReply{MessageID: "100"}
	supplied := []personalZaloQuoteSource{{ZaloReply: *direct}}
	cycle := func(string) (models.Message, bool) {
		return models.Message{SentAt: now, RawData: `{"zalo_reply":{"message_id":"200"}}`}, true
	}
	if got := resolvePersonalZaloQuoteChain("200", now, direct, supplied, cycle); len(got) != 1 || got[0].MessageID != "100" {
		t.Fatalf("cycle followed: %+v", got)
	}
	count := 100
	long := func(string) (models.Message, bool) {
		count++
		return models.Message{SentAt: now, RawData: fmt.Sprintf(`{"zalo_reply":{"message_id":"%d"}}`, count)}, true
	}
	if got := resolvePersonalZaloQuoteChain("200", now, direct, supplied, long); len(got) != engine.ZaloReplyMaxDepth {
		t.Fatalf("expected bounded chain, got %d", len(got))
	}
}

func TestMySQLPersonalZaloQuoteArchiveUsesExactConversation(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.AutoMigrate(&models.Conversation{}, &models.Message{}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	t.Cleanup(func() { db.DB = previous })
	err = database.Transaction(func(tx *gorm.DB) error {
		db.DB = tx
		tenant, otherTenant := uuid.NewString(), uuid.NewString()
		channel, otherChannel := uuid.NewString(), uuid.NewString()
		for _, item := range []models.Tenant{{ID: tenant, Name: "Quote fixture", Slug: tenant, Settings: `{}`}, {ID: otherTenant, Name: "Other fixture", Slug: otherTenant, Settings: `{}`}} {
			if err := tx.Create(&item).Error; err != nil {
				return err
			}
		}
		for _, item := range []models.Channel{
			{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "130", CredentialsEncrypted: []byte("fixture"), Metadata: `{}`},
			{ID: otherChannel, TenantID: otherTenant, ChannelType: "personal_zalo_import", ExternalID: "140", CredentialsEncrypted: []byte("fixture"), Metadata: `{}`},
		} {
			if err := tx.Create(&item).Error; err != nil {
				return err
			}
		}
		convID := uuid.NewString()
		now := time.Now().Truncate(time.Millisecond)
		for _, conversation := range []models.Conversation{
			{ID: convID, TenantID: tenant, ChannelID: channel, ExternalConversationID: "group:123", Metadata: `{}`},
			{ID: uuid.NewString(), TenantID: tenant, ChannelID: channel, ExternalConversationID: "group:124", Metadata: `{}`},
			{ID: uuid.NewString(), TenantID: otherTenant, ChannelID: otherChannel, ExternalConversationID: "group:123", Metadata: `{}`},
		} {
			if err := tx.Create(&conversation).Error; err != nil {
				return err
			}
			message := models.Message{ID: uuid.NewString(), TenantID: conversation.TenantID, ConversationID: conversation.ID, ExternalMessageID: "70",
				SenderType: "agent", Content: conversation.ID, ContentType: "text", SentAt: now.Add(-time.Minute), RawData: `{}`, Attachments: `[]`}
			if err := tx.Create(&message).Error; err != nil {
				return err
			}
		}
		req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel, ThreadType: "group", ThreadID: "123"}
		row, ok := personalZaloQuoteArchive(t.Context(), req)("70")
		if !ok || row.Content != convID {
			return fmt.Errorf("wrong archived quote relation: %v, %q", ok, row.Content)
		}
		if err := tx.Create(&models.Message{ID: uuid.NewString(), TenantID: tenant, ConversationID: convID,
			ExternalMessageID: "recall:123:70", SenderType: "agent", SentAt: now, RawData: `{}`, Attachments: `[]`}).Error; err != nil {
			return err
		}
		row, ok = personalZaloQuoteArchive(t.Context(), req)("70")
		if !ok || !personalZaloQuoteDeleted(row) {
			return fmt.Errorf("quote archive did not recognize the recall")
		}
		t.Run("a recalled file is not read", func(t *testing.T) {
			file := func(id, sender string, ago time.Duration) personalZaloRecentMessage {
				return personalZaloRecentMessage{MessageID: id, SenderID: sender, SentAt: now.Add(-ago), SourceAttachments: []models.WorkAttachmentSource{
					{MessageID: id, Type: "file", URL: "https://file.zdn.vn/" + id, Name: id + ".xlsx"},
					{MessageID: id, Type: "image", URL: testPhotoURL},
				}}
			}
			turn := req
			turn.MessageID, turn.SenderID, turn.SentAt = "80", "khach", now
			turn.SourceAttachments = file("80", "khach", 0).SourceAttachments
			account := file("73", "khach", time.Minute)
			account.FromAccount = true
			turn.RecentMessages = []personalZaloRecentMessage{file("69", "khach", 7*time.Hour), file("70", "khach", time.Hour), file("71", "khach", time.Hour),
				file("72", "nguoi khac", time.Minute), account, file("80", "khach", 0)}
			// The archive has what the recent chat no longer reaches.
			archive := func(id, sender string, ago time.Duration, deleted bool) {
				if err := tx.Create(&models.Message{ID: uuid.NewString(), TenantID: tenant, ConversationID: convID, ExternalMessageID: id, SenderType: "customer",
					ContentType: "file", SentAt: now.Add(-ago), RawData: fmt.Sprintf(`{"sender_uid":%q,"deleted":%t}`, sender, deleted),
					Attachments: fmt.Sprintf(`[{"type":"file","url":"https://file.zdn.vn/%s","name":"%s.xlsx"}]`, id, id)}).Error; err != nil {
					t.Fatal(err)
				}
			}
			archive("60", "khach", 2*time.Hour, false)
			archive("61", "nguoi khac", 2*time.Hour, false)
			archive("62", "khach", 2*time.Hour, true)
			archive("63", "khach", 2*time.Hour, false)
			archive("recall:123:63", "khach", time.Hour, false)
			archive("64", "khach", 5*time.Hour, false)
			archive("65", "khach", 7*time.Hour, false)
			archive("71", "khach", time.Hour, false)
			turn.groupAccess = &engine.ZaloGroupAccess{GroupUpdatedMillis: now.Add(-3 * time.Hour).UnixMilli()}
			var got []string
			for _, f := range personalZaloSentFiles(t.Context(), turn, now) {
				got = append(got, fmt.Sprint(f.Name, " ", f.Current))
			}
			if want := []string{"80.xlsx true", "71.xlsx false", "60.xlsx false"}; !slices.Equal(got, want) {
				t.Errorf("files = %v, want %v", got, want)
			}
			turn.groupAccess = nil
			if got := personalZaloSentFiles(t.Context(), turn, now); len(got) != 4 || got[3].Name != "64.xlsx" {
				t.Errorf("without a change of the group's customer: %+v", got)
			}
		})
		t.Run("recent photo recall takes precedence", func(t *testing.T) {
			testRedis(t)
			req.MessageID, req.SentAt = "80", now
			req.RecentMessages = []personalZaloRecentMessage{{
				MessageID: "70", Text: "[ảnh]", SentAt: now.Add(-time.Minute),
				ImageAttachments: []personalZaloPhoto{{URL: testPhotoURL}},
			}}
			rememberPersonalZaloImageReads(t.Context(), req, map[string]string{"70": "archived photo description"})
			if got := cachedPersonalZaloImageReads(t.Context(), req, req.RecentMessages); len(got) != 0 {
				t.Fatalf("recalled photo reappeared from cache: %v", got)
			}
			savedDescribe := describePersonalZaloPhotos
			called := false
			describePersonalZaloPhotos = func(context.Context, *config.Config, string, string, []zaloimage.PersonalPhoto) []string {
				called = true
				return nil
			}
			t.Cleanup(func() { describePersonalZaloPhotos = savedDescribe })
			if got := readPersonalZaloRecentImages(t.Context(), &config.Config{}, req); called || len(got) != 0 {
				t.Fatalf("recalled photo was read from a stale URL: called=%t, reads=%v", called, got)
			}
		})
		return errPersonalZaloQuoteFixtureRollback
	})
	if err != errPersonalZaloQuoteFixtureRollback {
		t.Fatal(err)
	}
}

var errPersonalZaloQuoteFixtureRollback = fmt.Errorf("roll back quote fixture")
