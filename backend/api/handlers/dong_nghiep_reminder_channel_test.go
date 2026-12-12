package handlers

import (
	"mime/multipart"
	"testing"

	"github.com/vietbui/chat-quality-agent/casework"
)

func TestDongNghiepReminderChannelMatchesIDAndQualifiedName(t *testing.T) {
	options := []managedReminderChannel{
		{ID: "fixture-oa", Name: "BBI", ChannelType: "zalo_oa"},
		{ID: "fixture-personal", Name: "BBI", ChannelType: "personal_zalo_import"},
		{ID: "fixture-chau", Name: "Báo Châu", ChannelType: "personal_zalo_import"},
	}
	for _, tt := range []struct{ query, id, code string }{
		{query: "fixture-personal", id: "fixture-personal"},
		{query: "BBI", code: "reminder_channel_ambiguous"},
		{query: "OA BBI", id: "fixture-oa"},
		{query: "Zalo cá nhân BBI", id: "fixture-personal"},
		{query: "bao CHAU", id: "fixture-chau"},
		{query: "BB", code: "reminder_channel_not_found"},
	} {
		t.Run(tt.query, func(t *testing.T) {
			channel, code := matchDongNghiepReminderChannel(options, tt.query)
			if channel.ID != tt.id || code != tt.code {
				t.Fatalf("channel=%q code=%q, want channel=%q code=%q", channel.ID, code, tt.id, tt.code)
			}
		})
	}
}

func TestManagedWorkFormAcceptsOneReminderChannel(t *testing.T) {
	form := &multipart.Form{Value: map[string][]string{
		"client_request_id":   {"request-1"},
		"assignee_ids":        {"staff"},
		"title":               {"Giao việc"},
		"reminder_channel_id": {"  fixture-oa  "},
	}}
	input, err := parseManagedWorkForm(form, casework.ManagedWorkScope{})
	if err != nil || input.ReminderChannelID != "fixture-oa" {
		t.Fatalf("reminder channel = %q, err = %v", input.ReminderChannelID, err)
	}
	form.Value["reminder_channel_id"] = append(form.Value["reminder_channel_id"], "fixture-other")
	if _, err := parseManagedWorkForm(form, casework.ManagedWorkScope{}); err != casework.ErrManagedInvalid {
		t.Fatalf("duplicate channel error = %v", err)
	}
}
