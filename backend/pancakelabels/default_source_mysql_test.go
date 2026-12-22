package pancakelabels

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestMySQLDefaultSource(t *testing.T) {
	database := testDatabase(t)
	pageA := seed(t, database)
	create := func(value any) {
		t.Helper()
		if err := database.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	page := func(id, tenantID string) models.Channel {
		channel := pageA
		channel.ID, channel.TenantID, channel.ExternalID, channel.Name = id, tenantID, id, id
		create(&channel)
		return channel
	}
	setMeta := func(channel models.Channel, enabled bool) {
		t.Helper()
		if err := database.Save(&models.MessengerLabelState{ChannelID: channel.ID, TenantID: channel.TenantID, Enabled: enabled, Rules: "[]", Catalog: "[]", SyncStatus: "never"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	setPancake := func(channel models.Channel, enabled bool) {
		t.Helper()
		if err := database.Save(&models.PancakeLabelState{ChannelID: channel.ID, TenantID: channel.TenantID, Enabled: enabled, Rules: "[]", Catalog: "[]", SyncStatus: "never"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	want := func(step, tenantID, source string) {
		t.Helper()
		got, err := DefaultSource(database, tenantID)
		if err != nil || got != source {
			t.Fatalf("%s: got %q, %v; want %q", step, got, err, source)
		}
	}

	want("nothing enabled", pageA.TenantID, "meta")
	setPancake(pageA, false)
	want("Pancake configured but off", pageA.TenantID, "meta")
	setPancake(pageA, true)
	want("Pancake enabled", pageA.TenantID, "pancake")

	pageB := page("page-b", pageA.TenantID)
	setMeta(pageB, true)
	want("one Page each", pageA.TenantID, "meta")
	setPancake(page("page-c", pageA.TenantID), true)
	want("Pancake on more Pages", pageA.TenantID, "pancake")

	other := models.Tenant{ID: "tenant-other", Name: "Other", Slug: "other", Settings: "{}"}
	create(&other)
	setMeta(page("page-other", other.ID), true)
	want("another company", other.ID, "meta")
	want("not affected by another company", pageA.TenantID, "pancake")

	if err := database.Model(&models.Channel{}).Where("id IN ?", []string{pageA.ID, "page-c"}).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	want("paused Pages do not count", pageA.TenantID, "meta")
}
