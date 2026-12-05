package handlers

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
)

type whitelistAvatarProfileFunc func(context.Context, string) (*channels.ZaloUserProfile, error)

func (f whitelistAvatarProfileFunc) FetchUserProfile(ctx context.Context, id string) (*channels.ZaloUserProfile, error) {
	return f(ctx, id)
}

func TestMySQLSyncZaloWhitelistAvatars(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloWhitelist{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")
	oa := models.Channel{ID: "oa", TenantID: "tenant-a", ChannelType: "zalo_oa", ExternalID: "1", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")}
	otherChannels := []models.Channel{
		{ID: "inactive", TenantID: "tenant-a", ChannelType: "zalo_oa", ExternalID: "2", Metadata: "{}", CredentialsEncrypted: []byte("test")},
		{ID: "personal", TenantID: "tenant-a", ChannelType: "personal_zalo_import", ExternalID: "3", IsActive: true, Metadata: "{}", CredentialsEncrypted: []byte("test")},
	}
	if err := database.Create(append(otherChannels, oa)).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&models.Channel{}).Where("id = ?", "inactive").UpdateColumn("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	const oldAvatar = "https://img.example/old.jpg"
	const newAvatar = "https://img.example/new.jpg"
	employees := []models.ZaloWhitelist{
		{ID: "sales-admin-2", TenantID: "tenant-a", ChannelID: "oa", ZaloUserID: "100", UserID: "system-user", Name: "Sales Admin 2", Status: "active", Avatar: oldAvatar},
		{ID: "blank", TenantID: "tenant-a", ChannelID: "oa", ZaloUserID: "101", Status: "active"},
		{ID: "temporary-error", TenantID: "tenant-a", ChannelID: "oa", ZaloUserID: "102", Status: "active", Avatar: oldAvatar},
		{ID: "pending", TenantID: "tenant-a", ChannelID: "oa", ZaloUserID: "103", Status: "pending", Avatar: oldAvatar},
		{ID: "unscoped", TenantID: "tenant-b", ChannelID: "oa", ZaloUserID: "104", Status: "active", Avatar: oldAvatar},
		{ID: "inactive", TenantID: "tenant-a", ChannelID: "inactive", ZaloUserID: "105", Status: "active", Avatar: oldAvatar},
		{ID: "personal", TenantID: "tenant-a", ChannelID: "personal", ZaloUserID: "106", Status: "active", Avatar: oldAvatar},
		{ID: "unsafe", TenantID: "tenant-a", ChannelID: "oa", ZaloUserID: "107", Status: "active", Avatar: oldAvatar},
	}
	if err := database.Create(&employees).Error; err != nil {
		t.Fatal(err)
	}

	var fetched []string
	openProfileReader := func(channel models.Channel) (zaloWhitelistProfileReader, error) {
		if channel.ID != oa.ID {
			t.Fatalf("unexpected OA: %s", channel.ID)
		}
		return whitelistAvatarProfileFunc(func(_ context.Context, id string) (*channels.ZaloUserProfile, error) {
			fetched = append(fetched, id)
			switch id {
			case "102":
				return nil, errors.New("temporary OA failure")
			case "107":
				return &channels.ZaloUserProfile{Avatar: "http://img.example/unsafe.jpg"}, nil
			default:
				return &channels.ZaloUserProfile{Avatar: newAvatar, DisplayName: "Other display name"}, nil
			}
		}), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, err := realtime.Subscribe(ctx, oa.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	syncZaloWhitelistAvatars(ctx, database, openProfileReader)
	if !reflect.DeepEqual(fetched, []string{"101", "100", "102", "107"}) {
		t.Fatalf("fetched Zalo IDs = %v", fetched)
	}
	select {
	case event := <-events:
		if event != realtime.EventZaloWhitelistUpdated {
			t.Fatalf("event = %q", event)
		}
	case <-time.After(time.Second):
		t.Fatal("whitelist update event was not delivered")
	}
	for _, original := range employees {
		var row models.ZaloWhitelist
		if err := database.Take(&row, "id = ?", original.ID).Error; err != nil {
			t.Fatal(err)
		}
		want := original.Avatar
		if row.ID == "sales-admin-2" || row.ID == "blank" {
			want = newAvatar
		}
		if row.Avatar != want || row.Name != original.Name || row.UserID != original.UserID || row.Status != original.Status {
			t.Fatalf("unexpected synced fields for %s", row.ID)
		}
	}
	syncZaloWhitelistAvatars(ctx, database, openProfileReader)
	select {
	case event := <-events:
		t.Fatalf("unchanged avatars published %q", event)
	default:
	}
}
