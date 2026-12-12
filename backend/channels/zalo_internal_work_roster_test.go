package channels

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestInternalWorkGroupPageValidatesProviderPagination(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"complete page", `{"error":0,"data":{"offset":0,"count":50,"total":3,"member_count":2,"members":[{"oa_id":"16500"},{"user_id":"10002"}]}}`, true},
		{"missing total", `{"error":0,"data":{"offset":0,"count":50,"member_count":1,"members":[{"user_id":"10002"}]}}`, false},
		{"mismatched count", `{"error":0,"data":{"offset":0,"count":50,"total":2,"member_count":2,"members":[{"user_id":"10002"}]}}`, false},
		{"mismatched offset", `{"error":0,"data":{"offset":1,"count":50,"total":2,"member_count":1,"members":[{"user_id":"10002"}]}}`, false},
		{"provider refused", `{"error":-200,"data":{"offset":0,"count":50,"total":1,"member_count":1,"members":[{"user_id":"10002"}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "test"}, func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				if r.Method != http.MethodGet || r.URL.Path != "/v3.0/oa/group/listmember" ||
					q.Get("group_id") != "gmf-123" || q.Get("offset") != "0" || q.Get("count") != "50" {
					t.Fatalf("unexpected roster request %s %s", r.Method, r.URL)
				}
				return jsonResponse(tc.body), nil
			})
			page, err := adapter.GetInternalWorkGroupPage(t.Context(), "gmf-123", 0, 50)
			if tc.valid {
				if err != nil || len(page.Members) != 2 || page.Total != 3 {
					t.Fatalf("page = %+v, %v", page, err)
				}
			} else if !errors.Is(err, ErrInternalWorkUnavailable) {
				t.Fatalf("invalid envelope accepted: %+v, %v", page, err)
			}
		})
	}
}

func TestInternalWorkGroupPageDoesNotFollowRedirectOrForwardToken(t *testing.T) {
	var requests int
	var forwardedToken string
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "secret-access"}, func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host == "redirect.invalid" {
			forwardedToken = r.Header.Get("access_token")
		}
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect,
			Header:     http.Header{"Location": {"https://redirect.invalid/roster"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":0}`)),
			Request:    r,
		}, nil
	})
	_, err := adapter.GetInternalWorkGroupPage(t.Context(), "gmf-123", 0, 50)
	if !errors.Is(err, ErrInternalWorkUnavailable) || requests != 1 || forwardedToken != "" {
		t.Fatalf("err=%v requests=%d forwarded_token=%q", err, requests, forwardedToken)
	}
}

func TestInternalWorkGroupPageRefreshesOnlyAfterExplicitExpiredToken(t *testing.T) {
	store := &fakeTokenStore{pair: ZaloTokenPair{AccessToken: "fresh", RefreshToken: "fresh-refresh"}}
	var tokens []string
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "expired", RefreshToken: "old-refresh"}, func(r *http.Request) (*http.Response, error) {
		tokens = append(tokens, strings.Join(r.Header["access_token"], ""))
		if len(tokens) == 1 {
			return jsonResponse(`{"error":-216}`), nil
		}
		return jsonResponse(`{"error":0,"data":{"offset":0,"count":50,"total":1,"member_count":1,"members":[{"user_id":"mia-uid"}]}}`), nil
	})
	adapter.SetTokenStore(store)

	page, err := adapter.GetInternalWorkGroupPage(t.Context(), "gmf-123", 0, 50)
	if err != nil || len(page.Members) != 1 || len(tokens) != 2 || tokens[0] != "expired" || tokens[1] != "fresh" || len(store.staleSeen) != 1 {
		t.Fatalf("page=%+v err=%v tokens=%v stale=%v", page, err, tokens, store.staleSeen)
	}
}
