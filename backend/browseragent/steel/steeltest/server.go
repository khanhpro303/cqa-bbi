// Package steeltest is a small stand-in for the Steel API in tests.
package steeltest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/vietbui/chat-quality-agent/browseragent/steel"
)

// Keys of two Steel accounts.
const (
	Key      = "steel-test-key"
	OtherKey = "steel-other-key"
)

type Browser struct {
	ID, ProfileID string
	Saves, Live   bool
	// Stale tells that the browser started before the last save was done.
	Stale     bool
	Page      string
	TimeoutMS int64
}

// profile changes like at Steel: a save after the first one shows only in its
// time, once it is done.
type profile struct {
	status string
	saves  int
	saving bool
}

type Server struct {
	Client steel.Client
	// Endpoint is the browser address each session returns.
	Endpoint string

	mu       sync.Mutex
	refuse   int
	down     bool
	before   func()
	browsers []Browser
	profiles map[string]profile
}

func New(t *testing.T) *Server {
	s := &Server{Endpoint: "wss://connect.steel.example/", profiles: map[string]profile{}}
	api := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(api.Close)
	s.Client = steel.Client{Base: api.URL}
	return s
}

// Refuse makes Steel answer the next new browser with an HTTP status.
func (s *Server) Refuse(status int) { s.mu.Lock(); s.refuse = status; s.mu.Unlock() }

// Down makes Steel answer every request with an error.
func (s *Server) Down(down bool) { s.mu.Lock(); s.down = down; s.mu.Unlock() }

// BeforeCreate runs once while Steel is about to open the next browser.
func (s *Server) BeforeCreate(run func()) { s.mu.Lock(); s.before = run; s.mu.Unlock() }

// SetProfile finishes a save with the given status. An empty one means that
// Steel dropped the profile.
func (s *Server) SetProfile(id, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if status == "" {
		delete(s.profiles, id)
		return
	}
	s.profiles[id] = profile{status: status, saves: s.profiles[id].saves + 1}
}

func (s *Server) Profile(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profiles[id].status
}

func (s *Server) Browsers() []Browser {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Browser{}, s.browsers...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if run := s.before; run != nil && r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
		s.before = nil
		s.mu.Unlock()
		run()
		s.mu.Lock()
	}
	defer s.mu.Unlock()
	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if s.down {
		reply(http.StatusBadGateway, nil)
		return
	}
	if key := r.Header.Get("steel-api-key"); key != Key && key != OtherKey {
		reply(http.StatusUnauthorized, map[string]string{"code": "invalid_api_key"})
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	if parts[0] == "profiles" && len(parts) == 2 {
		saved, ok := s.profiles[parts[1]]
		if !ok {
			reply(http.StatusNotFound, nil)
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.profiles, parts[1])
		}
		reply(http.StatusOK, map[string]string{"id": parts[1], "status": saved.status, "updatedAt": "save " + strconv.Itoa(saved.saves)})
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		reply(http.StatusOK, map[string]any{"sessions": []any{}})
		return
	}
	if len(parts) == 1 {
		s.create(r, reply)
		return
	}
	for i := range s.browsers {
		b := &s.browsers[i]
		if b.ID != parts[1] {
			continue
		}
		switch {
		case len(parts) == 2:
		case parts[2] == "release":
			if b.Live && b.Saves {
				saved := s.profiles[b.ProfileID]
				if saved.saving = true; saved.status == "" {
					saved.status = steel.ProfileUploading
				}
				s.profiles[b.ProfileID] = saved
			}
			b.Live = false
		case parts[2] == "commands":
			var input struct {
				Commands []struct{ URL string }
			}
			_ = json.NewDecoder(r.Body).Decode(&input)
			b.Page = input.Commands[0].URL
		}
		reply(http.StatusOK, s.view(*b))
		return
	}
	reply(http.StatusNotFound, nil)
}

func (s *Server) create(r *http.Request, reply func(int, any)) {
	if s.refuse != 0 {
		status := s.refuse
		s.refuse = 0
		reply(status, map[string]string{"code": "profile_upload_failed"})
		return
	}
	var input struct {
		Timeout        int64
		ProfileID      string
		PersistProfile bool
		Recording      *bool
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil || input.Recording == nil || *input.Recording {
		reply(http.StatusBadRequest, nil)
		return
	}
	saved, ok := s.profiles[input.ProfileID]
	switch {
	case input.ProfileID != "" && !ok:
		reply(http.StatusNotFound, nil)
		return
	case input.ProfileID != "" && saved.status != steel.ProfileReady:
		reply(http.StatusConflict, nil)
		return
	}
	number := strconv.Itoa(len(s.browsers) + 1)
	if input.ProfileID == "" && input.PersistProfile {
		input.ProfileID = "profile-" + number
	}
	b := Browser{ID: "browser-" + number, ProfileID: input.ProfileID, Saves: input.PersistProfile, Live: true, Stale: saved.saving, TimeoutMS: input.Timeout}
	s.browsers = append(s.browsers, b)
	reply(http.StatusCreated, s.view(b))
}

func (s *Server) view(b Browser) map[string]any {
	status := "released"
	if b.Live {
		status = "live"
	}
	return map[string]any{"id": b.ID, "status": status, "profileId": b.ProfileID, "websocketUrl": s.Endpoint, "debugUrl": "https://view.steel.example/" + b.ID}
}
