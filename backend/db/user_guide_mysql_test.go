package db

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestMarkGuideSeenByCurrentUsersRunsOnceMySQL(t *testing.T) {
	database := promptMigrationTestDatabase(t)
	if err := database.AutoMigrate(&models.User{}, &models.ActivityLog{}, &models.DataMigration{}); err != nil {
		t.Fatal(err)
	}
	previousDB := DB
	DB = database
	t.Cleanup(func() { DB = previousDB })

	add := func(name string, tokenVersion int, actions ...string) string {
		t.Helper()
		user := models.User{ID: pkg.NewUUID(), Email: name + "@example.test", PasswordHash: "x", TokenVersion: tokenVersion}
		if err := database.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		for _, action := range actions {
			if err := database.Create(&models.ActivityLog{ID: pkg.NewUUID(), UserID: user.ID, Action: action}).Error; err != nil {
				t.Fatal(err)
			}
		}
		return user.ID
	}
	seen := func(id string) bool {
		t.Helper()
		var user models.User
		if err := database.First(&user, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return user.GuideSeenAt != nil
	}

	password := add("password", 0, "user.login")
	facebook := add("facebook", 0, "user.login_facebook")
	clearedLog := add("cleared-log", 3)
	neverSignedIn := add("never", 0, "user.login_failed")
	if err := markGuideSeenByCurrentUsers(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{password: true, facebook: true, clearedLog: true, neverSignedIn: false} {
		if got := seen(id); got != want {
			t.Errorf("user %s: guide seen = %v, want %v", id, got, want)
		}
	}

	// A person who joins later gets the guide, even after they signed in and the
	// app restarted.
	joined := add("joined", 1, "user.login")
	if err := markGuideSeenByCurrentUsers(); err != nil {
		t.Fatal(err)
	}
	if seen(joined) {
		t.Error("a restart marked the guide as seen for a new user")
	}
}
