package handlers

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Insights khách labels each memory row with its channel and bot: Zalo OA,
// personal Zalo chatbot or Internbot (from the channel's mode, or the
// session's own source when the channel changed mode since).
func TestChatMemoryChannelLabelsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	const tenant = "cm-channels-tenant"
	createFacebookOAuthTenant(t, database, tenant)
	channels := []models.Channel{
		{ID: "cm-oa", TenantID: tenant, ChannelType: "zalo_oa", Name: "BBI OA", Metadata: "{}", CredentialsEncrypted: []byte("x")},
		{ID: "cm-pz", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "1", Name: "Zalo Hoa", Metadata: "{}", CredentialsEncrypted: []byte("x")},
		{ID: "cm-ib", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "2", Name: "Zalo Lan", Metadata: `{"chatbot_mode":"internbot"}`, CredentialsEncrypted: []byte("x")},
		{ID: "cm-fb", TenantID: tenant, ChannelType: "facebook", Name: "Page", Metadata: "{}", CredentialsEncrypted: []byte("x")},
	}
	for _, ch := range channels {
		if err := database.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
	}
	list, byID := chatMemoryChannels(tenant)
	got, _ := json.Marshal(list)
	want := `[{"id":"cm-oa","name":"BBI OA","kind":"zalo_oa"},{"id":"cm-pz","name":"Zalo Hoa","kind":"personal_zalo"},{"id":"cm-ib","name":"Zalo Lan","kind":"internbot"}]`
	var gotList, wantList []chatMemoryChannel
	json.Unmarshal(got, &gotList)
	json.Unmarshal([]byte(want), &wantList)
	if len(gotList) != 3 {
		t.Fatalf("channels = %s", got)
	}
	for _, w := range wantList {
		if byID[w.ID] != w {
			t.Fatalf("channel %s = %+v, want %+v (all: %s)", w.ID, byID[w.ID], w, got)
		}
	}

	sessions := chatSessionViews([]models.ChatSession{
		{ID: "a", ChannelID: "cm-oa"},
		{ID: "b", ChannelID: "cm-pz", Source: models.ChatSessionSourceInternbot},
		{ID: "c", ChannelID: "cm-ib", Source: models.ChatSessionSourceInternbot},
	}, byID)
	if sessions[0].ChannelKind != "zalo_oa" || sessions[1].ChannelKind != "internbot" || sessions[1].ChannelName != "Zalo Hoa" || sessions[2].ChannelKind != "internbot" {
		t.Fatalf("sessions = %+v", sessions)
	}
	body, _ := json.Marshal(chatProfileViews([]models.ChatCustomerProfile{{ID: "p", ChannelID: "cm-ib", Card: "x"}}, byID))
	var rows []map[string]interface{}
	json.Unmarshal(body, &rows)
	if rows[0]["channel_kind"] != "internbot" || rows[0]["channel_name"] != "Zalo Lan" || rows[0]["card"] != "x" {
		t.Fatalf("profile view = %s", body)
	}
}
