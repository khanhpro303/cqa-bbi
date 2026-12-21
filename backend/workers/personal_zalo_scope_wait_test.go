package workers

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/engine"
)

func TestPersonalZaloScopeWaitTaskRoundTrip(t *testing.T) {
	want := PersonalZaloScopeWaitPayload{
		TenantID: "tenant", ChannelID: "channel", AccountExternalID: "123",
		ThreadType: "group", ThreadID: "456", SenderID: "789", MessageID: "message",
		SentAt: time.Date(2026, 12, 9, 10, 0, 0, 123000000, time.UTC),
		GroupAccess: &engine.ZaloGroupAccess{
			CustomerCodes: []string{"KH01", "KH02"}, Allowed: true,
			CRMGroupID: "crm-group", GroupUpdatedMillis: 1765274400123,
		},
	}
	task, err := NewPersonalZaloScopeWaitTask(want)
	if err != nil || task.Type() != TypePersonalZaloScopeWait {
		t.Fatalf("task=%v err=%v", task, err)
	}
	var got PersonalZaloScopeWaitPayload
	if err := json.Unmarshal(task.Payload(), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip=%+v err=%v, want %+v", got, err, want)
	}
}
