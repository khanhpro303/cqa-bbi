package customercases

import (
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// What staff post in a customer group is not the customer's evidence, except
// when that same person reports the complaint for the customer.
func TestStaffPhotosAreNotCustomerEvidenceMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := t.Context()
	tenantID, channelID := setupTenant(t)
	group, convID, now := "g-"+pkg.NewUUID()[:8], pkg.NewUUID(), time.Now()
	if err := db.DB.Create(&models.Conversation{ID: convID, TenantID: tenantID, ChannelID: channelID, ExternalConversationID: group,
		Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	for i, m := range []struct{ sender, senderType, source string }{
		{"customer", "customer", "customer"},
		{"lan", "agent", "staff"},
		{"minh", "agent", "staff"},
		{"oa", "agent", "chatbot"},
	} {
		if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: "m-" + m.sender,
			SenderType: m.senderType, SenderExternalID: m.sender, ContentType: "image", SentAt: now.Add(time.Duration(i-5) * time.Minute),
			Attachments: `[{"type":"image","url":"https://f1.zdn.vn/` + m.sender + `.jpg"}]`,
			RawData:     `{"cqa_source":"` + m.source + `","webhook":{"cqa_signature_verified":true}}`, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}

	chat := PhotoChat{TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: group}
	since := now.Add(-time.Hour)
	for _, tc := range []struct {
		reporter string
		want     []string
	}{
		{"customer", []string{"m-customer"}},
		{"another-customer", []string{"m-customer"}},
		{"lan", []string{"m-customer", "m-lan"}},
	} {
		var got []string
		for _, photo := range RecentChatPhotos(ctx, chat, tc.reporter, since, since) {
			got = append(got, photo.MessageID)
			if photo.Own != (photo.MessageID == "m-"+tc.reporter) {
				t.Errorf("reported by %s: %s own = %v", tc.reporter, photo.MessageID, photo.Own)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("photos when %s reports = %v, want %v", tc.reporter, got, tc.want)
		}
	}

	for sender, want := range map[string]string{"": "m-customer", "customer": "m-customer", "lan": "m-lan"} {
		images := conversationImages(ctx, tenantID, convID, sender, since, now)
		if len(images) != 1 || images[0].SourceMessageID != want {
			t.Errorf("images of %q = %+v, want only %s", sender, images, want)
		}
	}
}
