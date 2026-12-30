// Package kitesurftest is a small stand-in for Cloudflare Browser Run in tests.
package kitesurftest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
)

// Two accounts that the server accepts.
var (
	Key      = kitesurf.Key{AccountID: "0123456789abcdef0123456789abcdef", APIToken: "kitesurf-test-token"}
	OtherKey = kitesurf.Key{AccountID: "fedcba9876543210fedcba9876543210", APIToken: "kitesurf-other-token"}
)

type Server struct {
	Client kitesurf.Client

	mu     sync.Mutex
	status int
	reason string
	opened int
}

func New(t *testing.T) *Server {
	s := &Server{}
	api := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(api.Close)
	s.Client = kitesurf.Client{Base: "ws" + strings.TrimPrefix(api.URL, "http")}
	return s
}

// Refuse answers the next connection with an HTTP status.
func (s *Server) Refuse(status int, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.reason = status, reason
}

// Opened counts the browsers that were opened.
func (s *Server) Opened() int { s.mu.Lock(); defer s.mu.Unlock(); return s.opened }

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	status, reason := s.status, s.reason
	s.status, s.reason = 0, ""
	s.mu.Unlock()
	if status != 0 {
		http.Error(w, reason, status)
		return
	}
	known := false
	for _, key := range []kitesurf.Key{Key, OtherKey} {
		known = known || r.Header.Get("Authorization") == key.Authorization() &&
			r.URL.Path == "/accounts/"+key.AccountID+"/browser-run/devtools/browser" && r.URL.RawQuery == "browser=kitesurf"
	}
	if !known {
		http.Error(w, `{"success":false,"errors":[{"message":"Authentication error"}]}`, http.StatusUnauthorized)
		return
	}
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	s.mu.Lock()
	s.opened++
	s.mu.Unlock()
	_ = conn.WriteJSON(map[string]any{"method": "Target.targetCreated", "params": map[string]any{}})
	for {
		var command struct {
			ID int `json:"id"`
		}
		if conn.ReadJSON(&command) != nil {
			return
		}
		_ = conn.WriteJSON(map[string]any{"id": command.ID, "result": map[string]string{"product": "Kitesurf"}})
	}
}
