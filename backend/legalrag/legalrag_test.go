package legalrag

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearch(t *testing.T) {
	status, body := http.StatusOK, `{"doan":[{"so_hieu":"48/2024/QH15","dieu":"Điều 9","noi_dung":"Thuế suất 10%"}],"kho":"Cập nhật 01/01/2027"}`
	var asked map[string]string
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		asked = nil
		if r.URL.Path != "/tra-cuu" || r.Header.Get("Authorization") != "Bearer khoa" || json.NewDecoder(r.Body).Decode(&asked) != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Location", "/tra-cuu")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	t.Setenv("LEGAL_RAG_URL", server.URL+"/")
	t.Setenv("LEGAL_RAG_KEY", "")
	if _, err := Search(t.Context(), Query{Text: "thuế"}); Configured() || err == nil || calls != 0 {
		t.Fatalf("asked without a key: %v, %d calls", err, calls)
	}
	t.Setenv("LEGAL_RAG_KEY", "khoa")
	got, err := Search(t.Context(), Query{Text: " thuế suất ", Document: "48/2024/QH15", Article: "9"})
	if !Configured() || err != nil || len(got.Passages) != 1 || got.Passages[0].Number != "48/2024/QH15" || got.Store == "" {
		t.Fatalf("%+v, %v", got, err)
	}
	if asked["cau_hoi"] != "thuế suất" || asked["van_ban"] != "48/2024/QH15" || asked["dieu"] != "9" {
		t.Errorf("sent %v", asked)
	}

	before := calls
	for _, q := range []Query{{}, {Text: " "}, {Text: strings.Repeat("ế", MaxQuery+1)}, {Text: "a", Document: strings.Repeat("a", MaxDocument+1)}, {Text: "a", Clause: strings.Repeat("1", MaxNumber+1)}} {
		if _, err := Search(t.Context(), q); !errors.Is(err, ErrArguments) {
			t.Errorf("%.20q: %v", q.Text, err)
		}
	}
	if calls != before {
		t.Error("an invalid question was sent")
	}
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"fails": {http.StatusServiceUnavailable, `{}`}, "sends elsewhere": {http.StatusTemporaryRedirect, ``},
		"not JSON": {http.StatusOK, `<html>`}, "too long": {http.StatusOK, `"` + strings.Repeat("a", maxBody) + `"`},
	} {
		status, body, before = c.status, c.body, calls
		if _, err := Search(t.Context(), Query{Text: "bí mật"}); err == nil || calls != before+1 || strings.Contains(err.Error(), "bí mật") || strings.Contains(err.Error(), server.URL) {
			t.Errorf("%s: %v after %d calls", name, err, calls-before)
		}
	}
	server.Close()
	if _, err := Search(t.Context(), Query{Text: "bí mật"}); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("a service that is down: %v", err)
	}
}
