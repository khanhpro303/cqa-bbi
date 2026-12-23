package handlers

import (
	"reflect"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestConversationMentionRefsPreferStoredIDsAndMatchOlderMessagesByName(t *testing.T) {
	roster := []models.CRMGroupZaloMember{
		{SenderID: "3", Name: "Bbi - Châu"}, {SenderID: "4", Name: "Cao"}, {SenderID: "5", Name: "Nam"}, {SenderID: "6", Name: "Nam"},
	}
	message := func(id, content, raw string) models.Message {
		return models.Message{ID: id, SenderType: "customer", Content: content, RawData: raw}
	}
	sender := message("sender", "chào", `{"sender_uid":"2"}`)
	sender.SenderName = "Cao Trinh"
	system := message("system", "@Cao Trinh đã vào nhóm", "{}")
	system.SenderType = "system"
	refs := conversationMentionRefs([]models.Message{
		sender, system,
		message("stored", "@Mia nhé", `{"sender_uid":"2","zalo_mentions":[{"user_id":"9","tag":"@Mia"},{"user_id":"bad","tag":"@X"},{"user_id":"8","tag":"no"}]}`),
		message("old", "@Bbi - Châu Mũ 3/4, @Cao Trinh  ơi", "{}"),
		message("learned", "nhờ @Mia xem", "{}"),
		message("shared", "@Nam ơi", "{}"),
		message("email", "gửi a@Cao Trinh", "{}"),
		message("longer-word", "@Cao Trinhh ơi", "{}"),
		message("longer-name", "@Cao Minh ơi", "{}"),
		message("numbered", "@Cao Trinh 2 ơi", "{}"),
		message("one-word", "@Cao xem đơn", "{}"),
		message("end", "xong @Cao", "{}"),
	}, roster)
	want := map[string][]mentionRef{
		"stored":   {{UserID: "9", Tag: "@Mia"}},
		"old":      {{UserID: "3", Tag: "@Bbi - Châu"}, {UserID: "2", Tag: "@Cao Trinh"}},
		"learned":  {{UserID: "9", Tag: "@Mia"}},
		"one-word": {{UserID: "4", Tag: "@Cao"}},
		"end":      {{UserID: "4", Tag: "@Cao"}},
	}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("mention refs = %#v", refs)
	}
}
