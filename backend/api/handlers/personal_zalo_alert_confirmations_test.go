package handlers

import (
	"errors"
	"reflect"
	"testing"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

func TestPersonalZaloAlertConfirmationsRequireAdminForNewGroup(t *testing.T) {
	channel := models.Channel{Metadata: `{"personal_zalo_handover_group_id":"101","personal_zalo_alert_confirmed_groups":["101","404"]}`}
	settings := func() map[string]any {
		return map[string]any{
			personalzaloalerts.HandoverGroupKey:   "101",
			personalzaloalerts.ConfirmedGroupsKey: []string{"404", "202", "101", "202"},
			customercases.MetaStreams: []customercases.Stream{
				{Key: "warranty", Name: "Warranty", PersonalZaloGroupID: "202"},
			},
		}
	}
	if err := normalizePersonalZaloAlertConfirmations(channel, settings(), false); !errors.Is(err, errPersonalZaloAlertConfirmationForbidden) {
		t.Fatalf("a member editor cannot attest to a new group: %v", err)
	}
	admin := settings()
	if err := normalizePersonalZaloAlertConfirmations(channel, admin, true); err != nil {
		t.Fatal(err)
	}
	if confirmed := admin[personalzaloalerts.ConfirmedGroupsKey]; !reflect.DeepEqual(confirmed, []string{"101", "202"}) {
		t.Fatalf("confirmed groups must match selected destinations, got %v", confirmed)
	}
	member := settings()
	delete(member, customercases.MetaStreams)
	if err := normalizePersonalZaloAlertConfirmations(channel, member, false); err != nil {
		t.Fatalf("a member can keep an existing confirmation: %v", err)
	}
	if confirmed := member[personalzaloalerts.ConfirmedGroupsKey]; !reflect.DeepEqual(confirmed, []string{"101"}) {
		t.Fatalf("obsolete confirmations were not cleared: %v", confirmed)
	}
}
