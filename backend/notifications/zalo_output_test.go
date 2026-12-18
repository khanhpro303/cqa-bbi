package notifications

import (
	"encoding/json"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestZaloOutputBinding(t *testing.T) {
	ch := models.Channel{ID: "oa", TenantID: "tenant", ChannelType: "zalo_oa", IsActive: true}
	g := models.CRMGroup{ID: "crm", ChannelID: "oa", TenantID: "tenant", ZaloGroupID: "123"}
	if !matchesOAGroup(ch, g) {
		t.Fatal("bound OA group rejected")
	}
	g.ChannelID = ""
	if !matchesOAGroup(ch, g) {
		t.Fatal("legacy unbound OA group rejected")
	}
	g.ChannelID = "another"
	if matchesOAGroup(ch, g) {
		t.Fatal("cross-channel group accepted")
	}
	g.ChannelID = "oa"
	g.TenantID = "other"
	if matchesOAGroup(ch, g) {
		t.Fatal("cross-tenant group accepted")
	}
	g.TenantID = "tenant"
	ch.ChannelType = "personal_zalo_import"
	if matchesOAGroup(ch, g) {
		t.Fatal("personal account resolved via OA")
	}
}

func TestZaloOutputDeliveryIdentity(t *testing.T) {
	var out OutputConfig
	if err := json.Unmarshal([]byte(`{"type":"zalo","channel_id":"ch","group_id":"123","DeliveryKey":"spoof"}`), &out); err != nil || out.DeliveryKey != "" {
		t.Fatalf("injected delivery key: %+v %v", out, err)
	}
	if out.GroupID != "123" || out.ChannelID != "ch" {
		t.Fatal("lost saved output")
	}
}
