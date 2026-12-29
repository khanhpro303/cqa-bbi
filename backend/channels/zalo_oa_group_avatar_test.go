package channels

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type groupAvatarTransport func(*http.Request) (*http.Response, error)

func (f groupAvatarTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchGMFGroupAvatar(t *testing.T) {
	answer := ""
	adapter := NewZaloOAAdapter(ZaloOACredentials{AccessToken: "token"})
	adapter.client = &http.Client{Transport: groupAvatarTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v3.0/oa/group/getgroup" || r.URL.Query().Get("group_id") != "abc" {
			t.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer))}, nil
	})}

	answer = `{"error":0,"data":{"group_info":{"avatar":"https://img.example/g.jpg"}}}`
	if got, err := adapter.FetchGMFGroupAvatar(context.Background(), "abc"); err != nil || got != "https://img.example/g.jpg" {
		t.Fatalf("got %q, %v", got, err)
	}
	answer = `{"error":-32,"message":"Your OA reached limit call api"}`
	if _, err := adapter.FetchGMFGroupAvatar(context.Background(), "abc"); !IsZaloQuotaError(err) {
		t.Fatalf("quota refusal not recognised: %v", err)
	}
}
