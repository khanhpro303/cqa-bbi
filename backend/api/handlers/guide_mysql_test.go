package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestGuideOpensOnlyUntilAnsweredMySQL(t *testing.T) {
	f := newRoleFixture(t)
	gin.SetMode(gin.TestMode)
	as := func(user, method, path string) *httptest.ResponseRecorder {
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("user_id", f.users[user]) })
		r.GET("/profile", GetProfile)
		r.PUT("/profile/guide", MarkGuideSeen)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s = %d: %s", method, path, w.Code, w.Body)
		}
		return w
	}
	seen := func(user string) bool {
		var profile struct {
			GuideSeen *bool `json:"guide_seen"`
		}
		if err := json.Unmarshal(as(user, http.MethodGet, "/profile").Body.Bytes(), &profile); err != nil || profile.GuideSeen == nil {
			t.Fatalf("profile without guide_seen: %v", err)
		}
		return *profile.GuideSeen
	}
	answeredAt := func() string {
		var user models.User
		if err := db.DB.First(&user, "id = ?", f.users["member"]).Error; err != nil || user.GuideSeenAt == nil {
			t.Fatalf("no answer stored: %v", err)
		}
		return user.GuideSeenAt.String()
	}

	if seen("member") {
		t.Fatal("a new user has already seen the guide")
	}
	as("member", http.MethodPut, "/profile/guide")
	if !seen("member") || seen("admin") {
		t.Fatal("the answer must count for this user only")
	}
	first := answeredAt()
	as("member", http.MethodPut, "/profile/guide")
	if again := answeredAt(); again != first {
		t.Fatalf("replaying the guide moved the first answer from %s to %s", first, again)
	}
}
