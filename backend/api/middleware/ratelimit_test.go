package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// Everyone in one office reaches the app from the same IP address: one busy
// person must not lock the others out.
func TestRateLimitCallersCountsSignedInPeopleApart(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := jwtSecret
	SetJWTSecret("0123456789abcdef0123456789abcdef")
	t.Cleanup(func() { jwtSecret = previous })

	router := gin.New()
	router.Use(RateLimitCallers(2, 3))
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })
	call := func(token string) int {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "203.0.113.7:4000"
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response.Code
	}
	token := func(userID string) string {
		signed, err := GenerateAccessToken(userID, userID+"@example.com", false)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	expect := func(what, token string, codes ...int) {
		t.Helper()
		for i, want := range codes {
			if got := call(token); got != want {
				t.Fatalf("%s, call %d: got %d, want %d", what, i+1, got, want)
			}
		}
	}

	expect("first person", token("an"), 200, 200, 200, 429)
	expect("second person, same office", token("binh"), 200, 200, 200, 429)
	// Asking whether a route is open uses nothing up.
	probing := httptest.NewRequest(http.MethodGet, "/", nil)
	probing = probing.WithContext(context.WithValue(probing.Context(), probeKey{}, &probe{}))
	probing.Header.Set("Authorization", "Bearer "+token("chi"))
	for range 5 {
		response := httptest.NewRecorder()
		if router.ServeHTTP(response, probing); response.Code != http.StatusOK {
			t.Fatalf("a probe got %d", response.Code)
		}
	}
	expect("the person probed for", token("chi"), 200, 200, 200, 429)
	// A made-up token earns no bucket of its own.
	expect("signed out", "", 200)
	expect("bad token", "not-a-token", 200, 429)
	expect("signed out again", "", 429)
}
