package pkg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A partner search ends with its caller's deadline, whether the login or the
// search itself is what hangs.
func TestSearchPartnersContextEndsAtTheDeadline(t *testing.T) {
	for _, hangs := range []string{"/web/session/authenticate", "/rest_api/private/partner/search"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == hangs {
				select {
				case <-r.Context().Done():
				case <-time.After(10 * time.Second):
				}
				return
			}
			_, _ = w.Write([]byte(`{"result":{"uid":1,"session_id":"fixture"}}`))
		}))
		client := &CloudifyClient{BaseURL: server.URL, DB: "db", Login: "user", Password: "x", SessionScope: t.Name() + hangs}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		started := time.Now()
		if _, err := client.SearchPartnersContext(ctx, "Huy", 5); err == nil {
			t.Errorf("%s hangs: no error", hangs)
		}
		if took := time.Since(started); took > 5*time.Second {
			t.Errorf("%s hangs: the search took %s", hangs, took)
		}
		cancel()
		server.CloseClientConnections()
		server.Close()
	}
}
