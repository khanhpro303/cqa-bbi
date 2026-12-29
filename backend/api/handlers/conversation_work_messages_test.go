package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestConversationWorkMessagesMatchOlderOAEvents(t *testing.T) {
	work := models.CustomerCase{TenantID: "tenant", ChannelID: "oa", SubjectType: "group", SubjectID: "group"}
	events := []models.CustomerCaseEvent{{
		ZaloUserID: "sender", TurnID: casework.LegacyMessageTurnID(work, "sender", "old-provider-id", true),
	}}
	messages := []models.Message{
		{ID: "unrelated", ExternalMessageID: "unrelated-id", SenderExternalID: "sender"},
		{ID: "same-id-wrong-sender", ExternalMessageID: "old-provider-id", SenderExternalID: "other"},
		{ID: "old", ExternalMessageID: "old-provider-id"},
		{ID: "reply", ExternalMessageID: "reply-provider-id", SenderExternalID: "sender"},
	}
	got := matchConversationWorkMessages(work, "zalo_oa", messages, []string{"reply-provider-id"}, events)
	if want := []string{"old", "reply"}; !slices.Equal(got, want) {
		t.Fatalf("related messages = %v, want %v", got, want)
	}
}

func TestConversationWorkMessagesFollowNativeRepliesMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{},
		&models.Conversation{}, &models.Message{}); err != nil {
		t.Fatal(err)
	}
	const tenant, channel, group = "work-sources", "personal", "group"
	createFacebookOAuthTenant(t, database, tenant)
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	fixtures := []any{
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import",
			Name: "Zalo", ExternalID: "account", CredentialsEncrypted: []byte("test"), Metadata: "{}"},
		&[]models.Conversation{
			{ID: "conversation", TenantID: tenant, ChannelID: channel, ExternalConversationID: "group:" + group, Metadata: "{}"},
			{ID: "other-conversation", TenantID: tenant, ChannelID: channel, ExternalConversationID: "group:other", Metadata: "{}"},
		},
		&[]models.Message{
			{ID: "first", TenantID: tenant, ConversationID: "conversation", ExternalMessageID: "zalo-first", SenderType: "customer", SenderExternalID: "customer", SentAt: at, Attachments: "[]", RawData: "{}"},
			{ID: "unrelated", TenantID: tenant, ConversationID: "conversation", ExternalMessageID: "zalo-unrelated", SenderType: "customer", SenderExternalID: "customer", SentAt: at.Add(time.Hour), Attachments: "[]", RawData: "{}"},
			{ID: "update", TenantID: tenant, ConversationID: "conversation", ExternalMessageID: "zalo-update", SenderType: "customer", SenderExternalID: "customer", SentAt: at.Add(24 * time.Hour), Attachments: "[]", RawData: "{}"},
			{ID: "latest", TenantID: tenant, ConversationID: "conversation", ExternalMessageID: "zalo-latest", SenderType: "customer", SenderExternalID: "customer", SentAt: at.Add(48 * time.Hour), Attachments: "[]", RawData: "{}"},
			{ID: "other-first", TenantID: tenant, ConversationID: "other-conversation", ExternalMessageID: "zalo-first", SenderType: "customer", SenderExternalID: "customer", SentAt: at, Attachments: "[]", RawData: "{}"},
		},
	}
	for _, row := range fixtures {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	// Open the work as if it predates durable source links. A native reply
	// learns the original message ID and links both subsequent replies.
	work, err := casework.Save(ctx, casework.Input{
		TenantID: tenant, ChannelID: channel, ThreadType: "group", ThreadID: group,
		SenderID: "customer", TurnID: "zalo-first", Source: "internbot", Title: "Nhờ soạn hàng", At: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"zalo-update", "zalo-latest"} {
		result, err := casework.RecordReply(ctx, casework.ReplyInput{
			TenantID: tenant, ChannelID: channel, ThreadType: "group", ThreadID: group,
			SenderID: "customer", TurnID: id, Source: "internbot", Text: "Cập nhật số lượng",
			OriginalMessageID: "zalo-first", MessageIDs: []string{id}, At: at.Add(time.Duration(i+1) * 24 * time.Hour),
		})
		if err != nil || !result.Updated || result.Work.ID != work.ID {
			t.Fatalf("reply %s = %+v, %v", id, result, err)
		}
	}
	if err := database.Model(&work).Update("assignee_id", "assignee").Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "member")
		c.Set("user_id", c.GetHeader("X-Test-User"))
	})
	router.GET("/conversations/:conversationId/messages", GetConversationMessages)
	for _, tc := range []struct {
		name, conversation, user, query string
		want                            []string
	}{
		{"assigned staff", "conversation", "assignee", "?work_id=" + work.ID, []string{"first", "update", "latest"}},
		{"a part of the transcript", "conversation", "assignee", "?limit=1&work_id=" + work.ID, []string{"first", "update", "latest"}},
		{"an earlier part", "conversation", "assignee", "?limit=1&before=latest&work_id=" + work.ID, []string{"first", "update", "latest"}},
		{"different staff", "conversation", "someone-else", "?work_id=" + work.ID, []string{}},
		{"different conversation", "other-conversation", "assignee", "?work_id=" + work.ID, []string{}},
		{"normal transcript", "conversation", "assignee", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/conversations/"+tc.conversation+"/messages"+tc.query, nil)
			req.Header.Set("X-Test-User", tc.user)
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			var response struct {
				Messages []json.RawMessage `json:"messages"`
				WorkIDs  []string          `json:"work_message_ids"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil || res.Code != http.StatusOK || len(response.Messages) == 0 {
				t.Fatalf("transcript = %d %s, %v", res.Code, res.Body.String(), err)
			}
			if strings.HasPrefix(tc.query, "?limit=1&work_id") && !strings.Contains(string(response.Messages[0]), `"id":"latest"`) {
				t.Errorf("opened at %s", response.Messages[0])
			}
			if !slices.Equal(response.WorkIDs, tc.want) || (response.WorkIDs == nil) != (tc.want == nil) {
				t.Fatalf("work_message_ids = %v, want %v", response.WorkIDs, tc.want)
			}
		})
	}
}
