package pancake

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendInbox(t *testing.T) {
	status, answer := 200, `{"success":true,"id":"m_1"}`
	var asked *http.Request
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer server.Close()
	client := NewClient("100", "secret-token")
	client.BaseURL, client.MinInterval = server.URL, 0

	id, err := client.SendInbox(t.Context(), "100_200", "Dạ có ạ", nil, "")
	if err != nil || id != "m_1" || asked.Method != http.MethodPost || asked.URL.Path != "/v1/pages/100/conversations/100_200/messages" || asked.URL.Query().Get("page_access_token") != "secret-token" {
		t.Fatalf("id %q, err %v, asked %s", id, err, asked.URL.Path)
	}
	var in map[string]any
	if json.Unmarshal(body, &in) != nil || in["action"] != "reply_inbox" || in["message"] != "Dạ có ạ" || in["content_ids"] != nil || in["filename"] != nil {
		t.Errorf("text body = %s", body)
	}
	if _, err := client.SendInbox(t.Context(), "100_200", "", []string{"c1"}, "báo giá.pdf"); err != nil {
		t.Fatal(err)
	}
	in = nil
	if json.Unmarshal(body, &in) != nil || in["message"] != nil || in["filename"] != "báo giá.pdf" || len(in["content_ids"].([]any)) != 1 {
		t.Errorf("file body = %s", body)
	}
	for given, want := range map[string]string{`{"success":true,"id":77}`: "77", `{"success":true,"id":null}`: "", `{"success":true}`: "", `{"success":true,"id":{"a":1}}`: ""} {
		answer = given
		if id, err := client.SendInbox(t.Context(), "100_200", "", []string{"c1"}, ""); err != nil || id != want {
			t.Errorf("%s = %q, %v", given, id, err)
		}
	}
	answer = `{"success":true,"id":"m_1"}`
	if _, err := client.Upload(t.Context(), "báo giá.pdf", []byte("%PDF")); err != nil {
		t.Fatal(err)
	}
	if asked.URL.Path != "/v1/pages/100/upload_contents" || !strings.Contains(string(body), `name=file`) || !strings.Contains(string(body), "%PDF") {
		t.Errorf("upload = %s %s", asked.URL.Path, body)
	}

	for _, c := range []struct {
		status  int
		answer  string
		refused bool
		kind    string
	}{
		{200, `{"success":false,"message":"(#10) outside the allowed window","e_code":10,"e_subcode":2018278}`, true, ""},
		{400, `{"message":"bad"}`, true, ""},
		{429, ``, false, "rate_limit"},
		{401, ``, false, "auth"},
		{403, ``, false, "permission"},
		{502, `<html>`, false, "transport"},
		{302, ``, false, "transport"},
		{200, `<html>`, false, "invalid_response"},
		{200, `{"error_code":102,"message":"no"}`, false, "invalid_response"},
	} {
		status, answer = c.status, c.answer
		_, err := client.SendInbox(t.Context(), "100_200", "a", nil, "")
		var no *RefusedError
		var api *APIError
		if errors.As(err, &no) != c.refused || !c.refused && (!errors.As(err, &api) || api.Kind != c.kind) {
			t.Errorf("%d %s = %v", c.status, c.answer, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-token") {
			t.Errorf("the token is in %q", err)
		}
	}
	server.Close()
	if _, err := client.SendInbox(t.Context(), "100_200", "a", nil, ""); !errors.Is(err, ErrUnreachable) {
		t.Errorf("a closed server = %v", err)
	}
}
